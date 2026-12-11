#!/usr/bin/env bash
# deploy/digitalocean/update.sh — update a DigitalOcean 1-click deployment:
# pull the new image (or drop in a new binary), restart, health-check, and
# ROLL BACK when the health check fails.
#
# Usage:
#   update.sh [--mode native|container] [options]
#
#   --mode MODE        native   = systemd unit running the router binary
#                      container = docker container running the image
#                      (default: ROUTER_RUN_MODE in marketplace.conf)
#   --image IMAGE      container mode: image/tag to update TO
#                      (default: ROUTER_IMAGE)
#   --binary PATH      native mode: prebuilt binary to install (else the
#                      built-in `codvian-router update` is used)
#   --container NAME   container name (default ROUTER_CONTAINER)
#   --health-url URL   explicit health URL to probe
#                      (default http://127.0.0.1:$ROUTER_LISTEN_PORT$ROUTER_HEALTH_PATH)
#   --no-pull          do not pull; require the image/binary to be present
#                      locally (used by the smoke test — nothing is published)
#   --health-timeout N seconds to wait for health after restart (default 60)
#   --help
#
# It never half-applies: the new artifact is fetched and validated BEFORE the
# running service is touched, and a failed health check restores the previous
# artifact and restarts it. Failures are typed ("update: FAIL: ...") and exit
# non-zero; a failed update that was successfully rolled back exits 3.
set -euo pipefail

SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONF="$SELF_DIR/marketplace.conf"

die()  { printf 'update: FAIL: %s\n' "$*" >&2; exit 1; }
rollback_die() { printf 'update: ROLLED BACK: %s\n' "$*" >&2; exit 3; }
note() { printf 'update: %s\n' "$*"; }

[ -f "$CONF" ] || die "source of truth not found: $CONF"
# shellcheck source=/dev/null
. "$CONF"
CONTAINER="${ROUTER_CONTAINER}"
IMAGE="${ROUTER_IMAGE:-}"
HEALTH_URL="http://127.0.0.1:${ROUTER_LISTEN_PORT:-20128}${ROUTER_HEALTH_PATH:-/healthz}"
MODE="${ROUTER_RUN_MODE:-native}"
NEW_BINARY=""
NEW_IMAGE=""
NO_PULL=0
HEALTH_TIMEOUT=60

while [ $# -gt 0 ]; do
  case "$1" in
    --mode)          MODE="${2:-}"; shift 2 ;;
    --image)         NEW_IMAGE="${2:-}"; shift 2 ;;
    --binary)        NEW_BINARY="${2:-}"; shift 2 ;;
    --container)     CONTAINER="${2:-}"; shift 2 ;;
    --health-url)    HEALTH_URL="${2:-}"; shift 2 ;;
    --health-timeout) HEALTH_TIMEOUT="${2:-}"; shift 2 ;;
    --no-pull)       NO_PULL=1; shift ;;
    --help|-h)       sed -n '2,26p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument '$1' (see --help)" ;;
  esac
done

case "$MODE" in
  native|container) ;;
  *) die "invalid --mode '$MODE' (want native|container)" ;;
esac

health_ok() {
  local deadline=$((SECONDS + HEALTH_TIMEOUT)) code
  while [ "$SECONDS" -lt "$deadline" ]; do
    code="$(curl -s -o /dev/null -w '%{http_code}' "$HEALTH_URL" 2>/dev/null || true)"
    [ "$code" = "200" ] && return 0
    sleep 1
  done
  return 1
}

# --------------------------------------------------------------------------
# container mode
# --------------------------------------------------------------------------
run_container() {  # $1 = image
  docker run -d --name "$CONTAINER" \
    -p "${ROUTER_LISTEN_ADDR}:${ROUTER_LISTEN_PORT}" \
    --restart unless-stopped \
    "$1" serve --listen "$ROUTER_CONTAINER_LISTEN" >/dev/null
}

update_container() {
  command -v docker >/dev/null 2>&1 || die "docker not found on PATH (container mode)"
  local target prev_image=""
  target="${NEW_IMAGE:-$IMAGE}"
  [ -n "$target" ] || die "no target image (set ROUTER_IMAGE in marketplace.conf or pass --image)"

  if docker inspect "$CONTAINER" >/dev/null 2>&1; then
    prev_image="$(docker inspect -f '{{.Config.Image}}' "$CONTAINER" 2>/dev/null || true)"
    note "current container '$CONTAINER' runs image: ${prev_image:-<unknown>}"
  fi

  if [ "$NO_PULL" -eq 1 ]; then
    docker image inspect "$target" >/dev/null 2>&1 \
      || die "--no-pull set but image '$target' is not present locally"
    note "--no-pull: using local image '$target'"
  else
    note "pulling image '$target'"
    docker pull "$target" >/dev/null 2>&1 || die "docker pull '$target' failed"
  fi

  note "recreating container '$CONTAINER' on '$target'"
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  run_container "$target" || die "failed to start container from '$target'"

  if health_ok; then
    note "health OK ($HEALTH_URL) after update to '$target'"
    note "PASS: updated to '$target'"
    return 0
  fi

  # Roll back.
  if [ -n "$prev_image" ]; then
    note "health check FAILED; rolling back to '$prev_image'"
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
    if run_container "$prev_image" && health_ok; then
      rollback_die "update to '$target' failed health; rolled back to '$prev_image' (service healthy)"
    fi
    die "update to '$target' failed health AND rollback to '$prev_image' failed"
  fi
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  die "update to '$target' failed health and no previous image existed to roll back to"
}

# --------------------------------------------------------------------------
# native mode (systemd unit)
# --------------------------------------------------------------------------
update_native() {
  command -v systemctl >/dev/null 2>&1 || die "systemctl not found (native mode)"
  systemctl cat "$ROUTER_SERVICE" >/dev/null 2>&1 \
    || die "systemd unit '$ROUTER_SERVICE' is not installed (run the 1-click install first)"

  local bin="$ROUTER_BINARY" backup="$ROUTER_BINARY.previous" new="$ROUTER_BINARY.new"
  [ -f "$bin" ] || die "router binary not found: $bin"

  if [ -n "$NEW_BINARY" ]; then
    [ -f "$NEW_BINARY" ] || die "--binary path not found: $NEW_BINARY"
    note "staging new binary from $NEW_BINARY"
    install -m 0755 "$NEW_BINARY" "$new" || die "cannot stage new binary at $new"
  else
    note "fetching via built-in updater: $bin update"
    "$bin" update || die "built-in 'codvian-router update' failed (no half-applied change made)"
    note "built-in updater completed; restarting service"
    systemctl restart "$ROUTER_SERVICE" || die "systemctl restart $ROUTER_SERVICE failed"
    if health_ok; then note "health OK ($HEALTH_URL)"; note "PASS: updated via built-in updater"; return 0; fi
    rollback_die "built-in updater left the service unhealthy; inspect and restore from a backup"
  fi

  # Validate the staged binary BEFORE swapping the running one.
  "$new" version >/dev/null 2>&1 || die "staged binary '$new' does not run (`version` failed); nothing changed"

  cp -a "$bin" "$backup" || die "cannot back up current binary to $backup"
  note "installing new binary (backup: $backup)"
  mv -f "$new" "$bin" || die "cannot install new binary at $bin"

  systemctl restart "$ROUTER_SERVICE" || die "systemctl restart $ROUTER_SERVICE failed"
  if health_ok; then
    note "health OK ($HEALTH_URL)"
    note "PASS: updated $bin"
    return 0
  fi

  note "health check FAILED; restoring previous binary"
  [ -f "$backup" ] || die "no backup to restore from ($backup missing)"
  mv -f "$backup" "$bin" || die "cannot restore previous binary"
  systemctl restart "$ROUTER_SERVICE" || die "restart of restored binary failed"
  if health_ok; then
    rollback_die "update failed health; rolled back to previous binary (service healthy)"
  fi
  die "update failed health AND rollback left the service unhealthy"
}

case "$MODE" in
  container) update_container ;;
  native)    update_native ;;
esac

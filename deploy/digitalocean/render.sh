#!/usr/bin/env bash
# deploy/digitalocean/render.sh — render (and verify) the three DigitalOcean
# 1-click config files from the ONE source of truth, marketplace.conf.
#
# Usage:
#   bash deploy/digitalocean/render.sh          # (re)write Caddyfile,
#                                               # codvian-router.service,
#                                               # docker-compose.yml
#   bash deploy/digitalocean/render.sh --check   # regenerate into a temp
#                                               # dir and FAIL when any
#                                               # committed copy differs
#                                               # (the drift gate)
#
# The three generated files carry the SAME binary path, the SAME data
# directory and the SAME listen address, all taken from marketplace.conf,
# so they cannot disagree. --check exits non-zero with a typed message on
# the first file that drifts and names the two differing values, so the fix
# is always "edit marketplace.conf, re-run render.sh".
#
# Exit: 0 = written (or, with --check, in sync); 1 = drift / write failure;
#       2 = usage error.
set -euo pipefail

SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONF="$SELF_DIR/marketplace.conf"

die() { printf 'render: FAIL: %s\n' "$*" >&2; exit 1; }

MODE="write"
case "${1:-}" in
  ""|--write) MODE="write" ;;
  --check)    MODE="check" ;;
  -h|--help)
    sed -n '2,20p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
    exit 0 ;;
  *) die "unknown argument '${1}' (want: --write [default], --check, --help)" ;;
esac

[ -f "$CONF" ] || die "source of truth not found: $CONF"

# Source of truth (marketplace.conf defines ROUTER_* variables). The short
# aliases below are the ONLY names the templates use; nothing here may add a
# second definition of the binary, data dir or port.
# shellcheck source=/dev/null
. "$CONF"

BINARY="${ROUTER_BINARY:-}"
DATA_DIR="${ROUTER_DATA_DIR:-}"
CONFIG_FILE="${ROUTER_CONFIG_FILE:-}"
LISTEN_ADDR="${ROUTER_LISTEN_ADDR:-}"
LISTEN_PORT="${ROUTER_LISTEN_PORT:-}"
LISTEN_HOST="${ROUTER_LISTEN_HOST:-}"
SERVICE="${ROUTER_SERVICE:-}"
IMAGE="${ROUTER_IMAGE:-}"
CONTAINER="${ROUTER_CONTAINER:-}"
DOMAIN="${ROUTER_DOMAIN:-}"
HEALTH_PATH="${ROUTER_HEALTH_PATH:-}"
CONTAINER_LISTEN="${ROUTER_CONTAINER_LISTEN:-}"

for v in BINARY DATA_DIR CONFIG_FILE LISTEN_ADDR LISTEN_PORT LISTEN_HOST \
         SERVICE IMAGE CONTAINER DOMAIN HEALTH_PATH CONTAINER_LISTEN; do
  [ -n "${!v:-}" ] || die "marketplace.conf is missing ROUTER_$(printf '%s' "$v" | tr '[:lower:]' '[:upper:]')"
done

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# --------------------------------------------------------------------------
# Caddyfile
# --------------------------------------------------------------------------
gen_caddyfile() {
  cat <<EOF
# GENERATED FILE — do not edit. Source of truth: deploy/digitalocean/marketplace.conf
# Regenerate with: bash deploy/digitalocean/render.sh
#
# Caddy reverse proxy for the Codvian Router 1-click deploy. Caddy
# terminates TLS and obtains + renews the certificate for the domain below
# automatically (ACME). The router stays on loopback and speaks plain HTTP;
# it is run by codvian-router.service with the binary
#   $BINARY
# over the data directory
#   $DATA_DIR
# and serves on $LISTEN_ADDR. This file, the systemd unit and
# docker-compose.yml all describe that one service.
$DOMAIN {
	encode gzip

	# Forward to the same listen address the unit and the container use.
	reverse_proxy $LISTEN_ADDR

	# Caddy sets X-Forwarded-Proto: https, so the dashboard session cookie
	# is issued with the Secure flag once TLS is terminated here.
}
EOF
}

# --------------------------------------------------------------------------
# systemd unit
# --------------------------------------------------------------------------
gen_service() {
  cat <<EOF
# GENERATED FILE — do not edit. Source of truth: deploy/digitalocean/marketplace.conf
# Regenerate with: bash deploy/digitalocean/render.sh
[Unit]
Description=Codvian Router — self-hosted LLM API gateway (DigitalOcean 1-click)
Documentation=https://github.com/raunakiitp/CodvianRouter/blob/main/docs/DEPLOYMENT.md
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
# The SAME binary and the SAME data directory the container form uses.
ExecStart=$BINARY --config $CONFIG_FILE serve --listen $LISTEN_ADDR
# Start on boot (WantedBy below) and come back on failure.
Restart=on-failure
RestartSec=3
# systemd creates and owns the data directory ($DATA_DIR).
StateDirectory=$(basename "$DATA_DIR")
Environment=HOME=$DATA_DIR
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=$DATA_DIR

[Install]
WantedBy=multi-user.target
EOF
}

# --------------------------------------------------------------------------
# docker-compose.yml
# --------------------------------------------------------------------------
gen_compose() {
  cat <<EOF
# GENERATED FILE — do not edit. Source of truth: deploy/digitalocean/marketplace.conf
# Regenerate with: bash deploy/digitalocean/render.sh
#
# Container form of the 1-click deploy — an ALTERNATIVE to the systemd unit;
# run ONE of the two (both bind $LISTEN_ADDR). The image carries the SAME
# binary ($BINARY) and this file mounts the SAME data directory
# ($DATA_DIR) the unit uses.
services:
  $SERVICE:
    image: $IMAGE
    container_name: $CONTAINER
    command: ["--config", "$CONFIG_FILE", "serve", "--listen", "$CONTAINER_LISTEN"]
    ports:
      - "$LISTEN_ADDR:$LISTEN_PORT"
    volumes:
      - $DATA_DIR:$DATA_DIR
      - $CONFIG_DIR_MOUNT:$CONFIG_DIR_MOUNT:ro
    restart: unless-stopped
    healthcheck:
      test: ["CMD", "/usr/local/bin/codvian-router-healthcheck"]
      interval: 30s
      timeout: 3s
      start_period: 10s
      retries: 3
EOF
}

# CONFIG_DIR_MOUNT is the config directory of the config file (used above).
CONFIG_DIR_MOUNT="$(dirname "$CONFIG_FILE")"

gen_caddyfile > "$WORK/Caddyfile"
gen_service   > "$WORK/$SERVICE.service"
gen_compose   > "$WORK/docker-compose.yml"

TARGETS="Caddyfile $SERVICE.service docker-compose.yml"

if [ "$MODE" = "check" ]; then
  drift=0
  for f in $TARGETS; do
    committed="$SELF_DIR/$f"
    if [ ! -f "$committed" ]; then
      printf 'render: FAIL: %s is missing (run: bash deploy/digitalocean/render.sh)\n' "$f" >&2
      drift=1
      continue
    fi
    if ! diff -u "$committed" "$WORK/$f" > "$WORK/$f.diff" 2>&1; then
      printf 'render: FAIL: %s drifted from marketplace.conf:\n' "$f" >&2
      cat "$WORK/$f.diff" >&2
      drift=1
    else
      printf 'render: OK %s matches marketplace.conf\n' "$f"
    fi
  done
  if [ "$drift" -ne 0 ]; then
    printf 'render: FAIL: generated config drifted from marketplace.conf; run `bash deploy/digitalocean/render.sh` and commit the result\n' >&2
    exit 1
  fi
  printf 'render: PASS: Caddyfile, %s.service and docker-compose.yml are in sync with marketplace.conf\n' "$SERVICE"
  exit 0
fi

for f in $TARGETS; do
  cp "$WORK/$f" "$SELF_DIR/$f"
  printf 'render: wrote %s\n' "$f"
done
printf 'render: PASS: regenerated Caddyfile, %s.service and docker-compose.yml from marketplace.conf\n' "$SERVICE"

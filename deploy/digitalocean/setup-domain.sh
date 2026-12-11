#!/usr/bin/env bash
# deploy/digitalocean/setup-domain.sh — point a domain at the droplet and
# obtain a TLS certificate (Caddy + ACME), without half-applying a config.
#
# Usage:
#   setup-domain.sh --domain gw.example.com [--email you@example.com]
#   setup-domain.sh --domain gw.example.com --check     # plan only, no changes
#
#   --domain HOST   public hostname to serve and certify (required)
#   --email  ADDR   ACME account email for Let's Encrypt expiry notices
#   --check         validate the input and print the plan; touch nothing
#                   (needs no root and no Caddy — used by the smoke test)
#   --help
#
# What it does (in order, so a failure never leaves a half-written config):
#   1. validate the domain name and its DNS A/AAAA record
#   2. rewrite ROUTER_DOMAIN in marketplace.conf (the single source of truth)
#      and re-render the Caddyfile from it
#   3. validate the rendered Caddyfile with `caddy validate`
#   4. install it as /etc/caddy/Caddyfile (backup kept) and reload Caddy,
#      which obtains/renews the certificate over ACME on first request
#   5. probe https://$DOMAIN$ROUTER_HEALTH_PATH until it answers 200
# Every failure is typed ("domain: FAIL: ..."); on a failed validate/install
# the previous Caddyfile is restored, so Caddy is never left broken.
set -euo pipefail

SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONF="$SELF_DIR/marketplace.conf"

die()  { printf 'domain: FAIL: %s\n' "$*" >&2; exit 1; }
note() { printf 'domain: %s\n' "$*"; }

[ -f "$CONF" ] || die "source of truth not found: $CONF"
# shellcheck source=/dev/null
. "$CONF"

CADDYFILE="${ROUTER_CADDYFILE:-/etc/caddy/Caddyfile}"
DOMAIN=""
EMAIL=""
CHECK=0
while [ $# -gt 0 ]; do
  case "$1" in
    --domain) DOMAIN="${2:-}"; shift 2 ;;
    --email)  EMAIL="${2:-}"; shift 2 ;;
    --check|--dry-run) CHECK=1; shift ;;
    --help|-h) sed -n '2,26p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument '$1' (see --help)" ;;
  esac
done

[ -n "$DOMAIN" ] || die "--domain is required (e.g. --domain gw.example.com)"
case "$DOMAIN" in
  *[A-Z]*) die "domain '$DOMAIN' must be lowercase" ;;
esac
printf '%s' "$DOMAIN" | grep -Eq '^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$' \
  || die "domain '$DOMAIN' is not a valid FQDN"

if [ "$CHECK" -eq 1 ]; then
  note "plan (check mode — nothing will be changed):"
  note "  domain        : $DOMAIN"
  note "  serves        : https://$DOMAIN -> reverse_proxy ${ROUTER_LISTEN_ADDR}"
  note "  certificate   : ACME (Let's Encrypt) via Caddy${EMAIL:+, account email $EMAIL}"
  note "  writes        : ROUTER_DOMAIN in $CONF, then re-renders Caddyfile"
  note "  installs      : $CADDYFILE"
  if command -v caddy >/dev/null 2>&1; then
    note "  caddy         : found on PATH ($(command -v caddy))"
  else
    note "  caddy         : NOT INSTALLED — certificate issuance requires Caddy"
    note "  (check mode never installs Caddy; run without --check on the droplet after installing it)"
  fi
  exit 0
fi

[ "$(id -u)" = "0" ] || die "must run as root (writes $CADDYFILE and reloads Caddy)"
command -v caddy >/dev/null 2>&1 \
  || die "caddy not installed; install Caddy first (the 1-click image ships it), then re-run"

# --- 1. DNS sanity (warn, do not fail: AAAA/A records may be mid-propagation)
if command -v getent >/dev/null 2>&1; then
  if getent hosts "$DOMAIN" >/dev/null 2>&1; then
    note "DNS resolves for $DOMAIN"
  else
    note "WARN: $DOMAIN does not resolve yet; ACME issuance will retry until it does"
  fi
fi

# --- 2. rewrite the source of truth and re-render.
tmp_conf="$CONF.tmp.$$"
sed "s|^ROUTER_DOMAIN=.*|ROUTER_DOMAIN=$DOMAIN|" "$CONF" > "$tmp_conf" \
  || die "could not stage updated marketplace.conf"
grep -q "^ROUTER_DOMAIN=$DOMAIN\$" "$tmp_conf" \
  || die "marketplace.conf has no ROUTER_DOMAIN line to update"
mv -f "$tmp_conf" "$CONF" || die "could not write marketplace.conf"
note "set ROUTER_DOMAIN=$DOMAIN in $CONF"
bash "$SELF_DIR/render.sh" >/dev/null || die "render.sh failed after domain change"
RENDERED="$SELF_DIR/Caddyfile"

# --- 3. validate the rendered config BEFORE installing it.
caddy validate --config "$RENDERED" >/dev/null 2>&1 \
  || { caddy validate --config "$RENDERED" >&2 || true; die "rendered Caddyfile failed 'caddy validate'; not installed"; }

# --- 4. install with a backup, then reload.
backup=""
if [ -f "$CADDYFILE" ]; then
  backup="$CADDYFILE.bak.$$"
  cp -a "$CADDYFILE" "$backup" || die "could not back up $CADDYFILE"
fi
install -m 0644 "$RENDERED" "$CADDYFILE" || die "could not install $CADDYFILE"
if systemctl reload caddy >/dev/null 2>&1 \
   || caddy reload --config "$CADDYFILE" >/dev/null 2>&1; then
  note "Caddy reloaded with the new config (certificate issued on first request)"
else
  if [ -n "$backup" ]; then
    install -m 0644 "$backup" "$CADDYFILE" 2>/dev/null || true
    systemctl reload caddy >/dev/null 2>&1 || true
    die "Caddy reload failed; restored the previous $CADDYFILE"
  fi
  die "Caddy reload failed and no previous $CADDYFILE existed to restore"
fi

# --- 5. probe over TLS (Caddy may take a moment to get the certificate).
note "waiting for https://$DOMAIN${ROUTER_HEALTH_PATH} to answer 200"
deadline=$((SECONDS + 90))
while [ "$SECONDS" -lt "$deadline" ]; do
  code="$(curl -s -o /dev/null -w '%{http_code}' "https://$DOMAIN${ROUTER_HEALTH_PATH}" 2>/dev/null || true)"
  [ "$code" = "200" ] && { note "PASS: https://$DOMAIN${ROUTER_HEALTH_PATH} answered 200"; exit 0; }
  sleep 2
done
die "https://$DOMAIN${ROUTER_HEALTH_PATH} never answered 200 (check DNS points at this droplet and port 80/443 are open)"

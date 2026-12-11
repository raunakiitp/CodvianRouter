#!/usr/bin/env bash
# scripts/smoke-desktop.sh — G59 desktop-app smoke test.
#
# Builds the tray-tagged binary, bootstraps an ISOLATED config, starts
# `codvian-router desktop` (the desktop app: supervised gateway + the
# dashboard in a browser), waits for GET /healthz to answer 200,
# confirms GET /dashboard answers 200, then stops the desktop cleanly
# and verifies the port is freed. Exits 0 ONLY if every step succeeded.
#
# No publishing, no Docker, no npm: a local build-and-probe loop only.
# The child env is isolated (HOME/USERPROFILE/APPDATA/... redirected)
# and --config is passed explicitly, so a machine with a real codvian
# config is never touched.
set -u
cd "$(dirname "$0")/.." || exit 1

fail() { printf 'smoke-desktop: FAIL: %s\n' "$*" >&2; exit 1; }
step() { printf 'smoke-desktop: %s\n' "$*"; }

# --- native path helper: native tools (go, the binary) must never
# receive an MSYS /tmp path; cygpath -m gives C:/-style forward slashes.
native_path() {
	if command -v cygpath >/dev/null 2>&1; then
		cygpath -m "$1"
	else
		printf '%s' "$1"
	fi
}

EXE=codvian-router-desktop
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*) EXE="$EXE.exe" ;;
esac

TMPD="$(mktemp -d "${TMPDIR:-/tmp}/smoke-desktop.XXXXXX")" || fail "mktemp -d"
NATIVED="$(native_path "$TMPD")"
BINDIR="$NATIVED/bin"
mkdir -p "$TMPD/bin" "$TMPD/home" || fail "mkdir"
CFG="$NATIVED/config.json"
KEY="$NATIVED/gateway.key"
PIDF="$NATIVED/router.pid"
BIN="$BINDIR/$EXE"

IS_MSYS=0
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*) IS_MSYS=1 ;;
esac

# kill_everything stops the desktop process and the gateway child the
# hard way (Windows pids come from the supervisor's own router.pid).
kill_everything() {
	if [ -n "${DESKTOP_PID:-}" ]; then
		kill "$DESKTOP_PID" >/dev/null 2>&1 || true
	fi
	if [ -f "$TMPD/router.pid" ]; then
		spid="$(sed -n 's/.*"supervisor_pid":\([0-9]*\).*/\1/p' "$TMPD/router.pid" | head -1)"
		gpid="$(sed -n 's/.*"gateway_pid":\([0-9]*\).*/\1/p' "$TMPD/router.pid" | head -1)"
		for pid in "$spid" "$gpid"; do
			[ -n "$pid" ] || continue
			if [ "$IS_MSYS" = 1 ]; then
				taskkill //F //PID "$pid" >/dev/null 2>&1 || true
			else
				kill "$pid" >/dev/null 2>&1 || true
			fi
		done
	fi
}
trap kill_everything EXIT
trap 'rm -rf "$TMPD" 2>/dev/null || true' TERM INT

# --- 1. build the tray-tagged desktop binary (isolated bin dir) ---
step "building the tray-tagged desktop binary"
GOFLAGS=-buildvcs=false CGO_ENABLED=0 go build -tags tray -o "$BIN" ./cmd/codvian-router \
	|| fail "go build -tags tray ./cmd/codvian-router"
[ -f "$TMPD/bin/$EXE" ] || fail "binary was not written to the isolated bin dir"
step "build OK: $BIN"

# --- 2. pick a free loopback port ---
PORT=""
for p in 20188 20189 20190 20191 20192 20193 20194 20195 20196 20197; do
	if ! curl -s -m 1 -o /dev/null "http://127.0.0.1:$p/" 2>/dev/null; then
		PORT="$p"
		break
	fi
done
[ -n "$PORT" ] || fail "no free loopback port in 20188-20197"

# --- 3. bootstrap an isolated config ---
step "bootstrapping isolated config (port $PORT)"
env HOME="$TMPD/home" USERPROFILE="$TMPD/home" APPDATA="$TMPD/home/appdata" \
	LOCALAPPDATA="$TMPD/home/appdata" XDG_CONFIG_HOME="$TMPD/home/config" \
	XDG_DATA_HOME="$TMPD/home/data" \
	"$BIN" init --config "$CFG" --key-file "$KEY" >"$TMPD/init.log" 2>&1 \
	|| {
	cat "$TMPD/init.log" >&2
	fail "init failed"
}
[ -f "$TMPD/config.json" ] || fail "init wrote no config file"
step "config OK"

# --- 4. start the desktop app ---
step "starting the desktop app"
env HOME="$TMPD/home" USERPROFILE="$TMPD/home" APPDATA="$TMPD/home/appdata" \
	LOCALAPPDATA="$TMPD/home/appdata" XDG_CONFIG_HOME="$TMPD/home/config" \
	XDG_DATA_HOME="$TMPD/home/data" \
	"$BIN" desktop --config "$CFG" --port "$PORT" >"$TMPD/desktop.log" 2>&1 &
DESKTOP_PID=$!
sleep 1
kill -0 "$DESKTOP_PID" 2>/dev/null || {
	cat "$TMPD/desktop.log" >&2
	fail "desktop process exited immediately"
}

# --- 5. wait for the dashboard health endpoint (/healthz -> 200) ---
step "waiting for GET /healthz to answer 200 (up to 60s)"
HEALTH_OK=0
for i in $(seq 1 120); do
	code="$(curl -s -o /dev/null -w '%{http_code}' -m 2 "http://127.0.0.1:$PORT/healthz" 2>/dev/null || true)"
	if [ "$code" = "200" ]; then
		HEALTH_OK=1
		break
	fi
	if ! kill -0 "$DESKTOP_PID" 2>/dev/null; then
		break
	fi
	sleep 0.5
done
[ "$HEALTH_OK" = 1 ] || {
	cat "$TMPD/desktop.log" >&2
	fail "GET /healthz never answered 200"
}
step "health OK (200)"

# --- 6. the dashboard itself must serve ---
step "checking GET /dashboard"
code="$(curl -s -o /dev/null -w '%{http_code}' -m 5 "http://127.0.0.1:$PORT/dashboard" 2>/dev/null || true)"
[ "$code" = "200" ] || {
	cat "$TMPD/desktop.log" >&2
	fail "GET /dashboard = $code, want 200"
}
step "dashboard OK (200)"

# --- 7. stop the desktop cleanly and verify it is gone ---
step "stopping the desktop app (codvian-router stop)"
env HOME="$TMPD/home" USERPROFILE="$TMPD/home" APPDATA="$TMPD/home/appdata" \
	LOCALAPPDATA="$TMPD/home/appdata" XDG_CONFIG_HOME="$TMPD/home/config" \
	XDG_DATA_HOME="$TMPD/home/data" \
	"$BIN" stop --config "$CFG" >"$TMPD/stop.log" 2>&1 \
	|| {
	cat "$TMPD/stop.log" >&2
	fail "stop command failed"
}
STOPPED=0
for i in $(seq 1 30); do
	if ! kill -0 "$DESKTOP_PID" 2>/dev/null; then
		STOPPED=1
		break
	fi
	sleep 0.5
done
[ "$STOPPED" = 1 ] || fail "the desktop process survived the stop command"
kill -0 "$DESKTOP_PID" 2>/dev/null && fail "the desktop process is still alive after stop"

# --- 8. the port must be freed ---
step "verifying the port is freed"
code="$(curl -s -o /dev/null -w '%{http_code}' -m 2 "http://127.0.0.1:$PORT/healthz" 2>/dev/null || true)"
if [ "$code" = "200" ]; then
	fail "something still answers /healthz on port $PORT after stop"
fi
step "port freed"

DESKTOP_PID=""
printf 'smoke-desktop: PASS (build, init, desktop up, /healthz 200, /dashboard 200, clean stop, port freed)\n'
exit 0

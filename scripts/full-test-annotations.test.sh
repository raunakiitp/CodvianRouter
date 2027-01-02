#!/usr/bin/env bash
# full-test-annotations.test.sh — fixture test for
# scripts/full-test-annotations.sh (the ci.sh full_test annotation
# parser). scripts/ci.sh runs this on every push so the parser
# cannot rot.
#
# All log samples below are SYNTHETIC fixtures written for this
# test, shaped like real `go test -race` output; none is a captured
# CI log. The timeout sample reproduces the shape of Go's
# per-package timeout dump (panic, "running tests:" list, goroutine
# stacks, package FAIL line) that previously produced annotations
# naming the package but never the running test.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

PARSER="scripts/full-test-annotations.sh"
fails=0
ok()  { echo "PASS: $1"; }
bad() { echo "FAIL: $1"; fails=$((fails + 1)); }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# expect_contains <desc> <output> <fixed-string>
expect_contains() {
  case "$2" in
    *"$3"*) ok "$1" ;;
    *) bad "$1 (missing: $3)" ;;
  esac
}
expect_absent() {
  case "$2" in
    *"$3"*) bad "$1 (unexpected: $3)" ;;
    *) ok "$1" ;;
  esac
}

# --- Case 1: synthetic package-timeout dump names the running test.
cat >"$work/timeout.log" <<'LOG'
ok  	github.com/raunakiitp/codvian-router/internal/compress	12.340s
panic: test timed out after 10m0s
running tests:
	TestSyntheticSlowServer (9m58s)
	TestSyntheticHelper (1m2s)

goroutine 123 [running]:
testing.(*M).startAlarm.func1()
	/usr/local/go/src/testing/testing.go:1234 +0x456

goroutine 456 [chan receive]:
github.com/raunakiitp/codvian-router/internal/server.TestSyntheticSlowServer(0xc000123456)
	/home/runner/work/internal/server/synthetic_test.go:789 +0xabc
created by testing.(*T).Run in goroutine 1
exit status 2
FAIL	github.com/raunakiitp/codvian-router/internal/server	600.286s
FAIL
LOG
out="$(bash "$PARSER" "$work/timeout.log")"
expect_contains "timeout: panic line annotated" "$out" \
  "::error::full_test panic: test timed out after 10m0s"
expect_contains "timeout: running-tests header annotated" "$out" \
  "::error::full_test running tests:"
expect_contains "timeout: running test named with elapsed" "$out" \
  "TestSyntheticSlowServer (9m58s)"
expect_contains "timeout: second running test named" "$out" \
  "TestSyntheticHelper (1m2s)"
expect_contains "timeout: goroutine header annotated" "$out" \
  "::error::full_test goroutine 456 [chan receive]:"
expect_contains "timeout: test stack frame annotated" "$out" \
  "internal/server.TestSyntheticSlowServer(0xc000123456)"
expect_contains "timeout: test file location annotated" "$out" \
  "synthetic_test.go:789"
expect_contains "timeout: package FAIL line still annotated" "$out" \
  "FAIL	github.com/raunakiitp/codvian-router/internal/server	600.286s"
expect_absent "timeout: passing package not annotated" "$out" \
  "internal/compress"
expect_absent "timeout: non-test frame not annotated" "$out" \
  "startAlarm"

# --- Case 2: ordinary assertion failure keeps the old annotation set.
cat >"$work/fail.log" <<'LOG'
--- FAIL: TestSyntheticBroken (0.01s)
    synthetic_test.go:42: want 1, got 2
FAIL
FAIL	github.com/raunakiitp/codvian-router/internal/compress	0.123s
ok  	github.com/raunakiitp/codvian-router/internal/server	3.210s
LOG
out="$(bash "$PARSER" "$work/fail.log")"
expect_contains "fail: --- FAIL annotated" "$out" \
  "::error::full_test --- FAIL: TestSyntheticBroken (0.01s)"
expect_contains "fail: package FAIL annotated" "$out" \
  "FAIL	github.com/raunakiitp/codvian-router/internal/compress	0.123s"
expect_absent "fail: no running-tests invented" "$out" "running tests:"
expect_absent "fail: assertion detail not annotated" "$out" "want 1, got 2"

# --- Case 3: clean log produces no annotations, exit 0.
printf 'ok  \tgithub.com/raunakiitp/codvian-router/internal/server\t3.210s\n' \
  >"$work/clean.log"
out="$(bash "$PARSER" "$work/clean.log")"
rc=$?
if [ "$rc" -eq 0 ] && [ -z "$out" ]; then
  ok "clean: no annotations, exit 0"
else
  bad "clean: want empty output exit 0, got exit $rc output: $out"
fi

# --- Case 4: caps hold (general 20, diagnostic 30) on a huge dump.
{
  echo "panic: test timed out after 10m0s"
  echo "running tests:"
  i=1
  while [ "$i" -le 40 ]; do
    printf '\tTestSyntheticCap%02d (9m00s)\n' "$i"
    i=$((i + 1))
  done
  i=1
  while [ "$i" -le 30 ]; do
    echo "--- FAIL: TestSyntheticGeneral$i (0.01s)"
    i=$((i + 1))
  done
} >"$work/cap.log"
out="$(bash "$PARSER" "$work/cap.log")"
total="$(printf '%s\n' "$out" | grep -c '^::error::full_test ')"
# 1 panic (general) + 30 diagnostic cap + 19 more general = 50.
if [ "$total" -eq 50 ]; then
  ok "caps: 50 annotations max (20 general + 30 diagnostic)"
else
  bad "caps: want 50 annotations, got $total"
fi

# --- Case 5: % in log text is escaped for the workflow command.
printf -- '--- FAIL: TestSyntheticPercent (0.01s) 100%%\n' >"$work/pct.log"
out="$(bash "$PARSER" "$work/pct.log")"
expect_contains "escape: % becomes %25" "$out" "100%25"

# --- Case 6: missing log file fails closed with exit 2.
bash "$PARSER" "$work/does-not-exist.log" >/dev/null 2>&1
rc=$?
if [ "$rc" -eq 2 ]; then
  ok "missing log: exit 2"
else
  bad "missing log: want exit 2, got $rc"
fi

if [ "$fails" -eq 0 ]; then
  echo "full-test-annotations.test.sh: PASS"
  exit 0
fi
echo "full-test-annotations.test.sh: FAIL ($fails case(s))"
exit 1

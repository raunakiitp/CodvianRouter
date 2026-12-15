#!/usr/bin/env bash
# Flaky-test quarantine enforcement (D10 / G42 CI breadth).
#
# .github/quarantine.list holds known-flaky tests, one per line:
#   <package>|<test function>|<first observed ISO date>|<reason / evidence>
# Blank lines and lines starting with # are comments.
#
# Modes:
#   --validate LIST   fail if any line is malformed or names a test that
#                     does not exist as `func TestX` in package ./<package>
#   --run LIST REPORT for each entry: `go test -count=10 -run "^TestX$" ./pkg`
#                     - any failure   -> still flaky: kept in quarantine, green
#                     - ten passes    -> STALE: the job fails until the entry
#                                        is removed (no permanent silent quarantine)
set -euo pipefail

mode="${1:-}"
list="${2:-}"
report="${3:-}"

fail() { echo "FAIL: $*" >&2; exit 1; }

[ "$mode" = "--validate" ] || [ "$mode" = "--run" ] || fail "usage: quarantine-run.sh --validate|--run LIST [REPORT]"
[ -f "$list" ] || fail "quarantine list not found: $list"

# test_exists PKG TEST -> 0 when func TEST exists in a *_test.go of ./PKG
test_exists() {
    local pkg="$1" test="$2" file
    for file in "./$pkg"/*_test.go; do
        [ -f "$file" ] || continue
        grep -Eq "^func[[:space:]]+${test}[[:space:]]*\(" "$file" && return 0
    done
    return 1
}

validate() {
    local ok=1 ln=1 line pkg test since reason
    while IFS= read -r line; do
        ln=$((ln + 1))
        [ -n "$line" ] || continue
        case "$line" in \#*) continue ;; esac
        IFS='|' read -r pkg test since reason <<< "$line"
        [ -n "$pkg" ] && [ -n "$test" ] && [ -n "$since" ] && [ -n "$reason" ] \
            || { echo "line $ln: missing fields (want package|test|since|reason)"; ok=0; continue; }
        case "$test" in Test*) ;; *)
            echo "line $ln: test name must be a Go test function: $test"; ok=0 ;; esac
        test_exists "$pkg" "$test" \
            || { echo "line $ln: $test not found in ./$pkg"; ok=0; continue; }
    done < "$list"
    [ "$ok" = 1 ] || fail "quarantine list validation failed"
    echo "PASS: quarantine list valid ($(grep -cEv '^[[:space:]]*$|^[[:space:]]*#' "$list") entries)"
}

run() {
    local stale=0 ln=1 line pkg test since reason out rc
    : > "$report"
    while IFS= read -r line; do
        ln=$((ln + 1))
        [ -n "$line" ] || continue
        case "$line" in \#*) continue ;; esac
        IFS='|' read -r pkg test since reason <<< "$line"
        echo "=== $pkg $test (quarantined since $since): $reason"
        set +e
        out="$(go test -count=10 -run "^${test}\$" "./$pkg" 2>&1)"
        rc=$?
        set -e
        echo "$out" | tee -a "$report"
        fails="$(echo "$out" | grep -c -- '^--- FAIL' || true)"
        if [ "${fails:-0}" -gt 0 ]; then
            echo "RESULT: still flaky ($fails failed of 10 runs) — remains quarantined" | tee -a "$report"
        elif [ "$rc" = 0 ]; then
            echo "RESULT: STALE — $test passed all 10 runs; remove from $list" | tee -a "$report"
            stale=1
        else
            fail "$pkg $test: go test exited $rc with no test failures (build or harness error, not flakiness)"
        fi
    done < "$list"
    if [ "$stale" = 1 ]; then
        echo "FAIL: quarantine list contains stale entries (tests no longer flaky)" | tee -a "$report"
        exit 1
    fi
    echo "PASS: all quarantined tests still flaky (or the list is empty)"
}

case "$mode" in
    --validate) validate ;;
    --run) run ;;
esac

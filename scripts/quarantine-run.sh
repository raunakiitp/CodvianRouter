#!/usr/bin/env bash
# Flaky-test quarantine enforcement (D10 / G42 CI breadth).
#
# .github/quarantine.list holds known-flaky tests, one per line:
#   <package>|<test function>|<first observed ISO date>|<reason / evidence>
# Blank lines and lines starting with # are comments.
#
# Modes:
#   --validate LIST   fail if any line is malformed, names a test that
#                     does not exist as `func TestX` in package ./<package>,
#                     or is older than QUARANTINE_MAX_AGE_DAYS (default 180)
#   --run LIST REPORT for each entry: `go test -count=10 -run "^TestX$" ./pkg`
#                     - any failure   -> still flaky: kept in quarantine, green
#                     - ten passes    -> STALE: the job fails until the entry
#                                        is removed (no permanent silent quarantine)
#                     - older than the max age -> FAILS before running: an
#                     entry must be removed or re-justified within the max age
set -euo pipefail

mode="${1:-}"
list="${2:-}"
report="${3:-}"
MAX_AGE_DAYS="${QUARANTINE_MAX_AGE_DAYS:-180}"

fail() { echo "FAIL: $*" >&2; exit 1; }

[ "$mode" = "--validate" ] || [ "$mode" = "--run" ] || fail "usage: quarantine-run.sh --validate|--run LIST [REPORT]"
[ -f "$list" ] || fail "quarantine list not found: $list"

# age_days YYYY-MM-DD -> integer whole days since that date (UTC calendar days).
# Returns 1 when the string is not a real calendar date.
age_days() {
    local since="$1" epoch
    [[ "$since" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]] || return 1
    epoch="$(date -d "$since" +%s 2>/dev/null)" || return 1
    # Reject normalized-but-invalid dates such as 2026-02-30.
    [[ "$(date -d "@$epoch" +%Y-%m-%d)" == "$since" ]] || return 1
    echo $(( ($(date +%s) - epoch) / 86400 ))
}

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
    local ok=1 ln=0 line pkg test since reason age
    while IFS= read -r line; do
        ln=$((ln + 1))
        [ -n "$line" ] || continue
        case "$line" in \#*) continue ;; esac
        IFS='|' read -r pkg test since reason <<< "$line"
        [ -n "$pkg" ] && [ -n "$test" ] && [ -n "$since" ] && [ -n "$reason" ] \
            || { echo "line $ln: missing fields (want package|test|since|reason)"; ok=0; continue; }
        case "$test" in Test*) ;; *)
            echo "line $ln: test name must be a Go test function: $test"; ok=0 ;; esac
        if ! age="$(age_days "$since")"; then
            echo "line $ln: since must be a real YYYY-MM-DD date: $since"
            ok=0
            continue
        fi
        if [ "$age" -gt "$MAX_AGE_DAYS" ]; then
            echo "line $ln: $test is $age days old (since $since), older than the ${MAX_AGE_DAYS}-day max age; remove it or re-investigate"
            ok=0
        fi
        test_exists "$pkg" "$test" \
            || { echo "line $ln: $test not found in ./$pkg"; ok=0; continue; }
    done < "$list"
    [ "$ok" = 1 ] || fail "quarantine list validation failed"
    echo "PASS: quarantine list valid ($(grep -cEv '^[[:space:]]*$|^[[:space:]]*#' "$list") entries, max age ${MAX_AGE_DAYS}d)"
}

run() {
    local stale=0 ln=0 line pkg test since reason out rc fails age
    : > "$report"
    while IFS= read -r line; do
        ln=$((ln + 1))
        [ -n "$line" ] || continue
        case "$line" in \#*) continue ;; esac
        IFS='|' read -r pkg test since reason <<< "$line"
        echo "=== $pkg $test (quarantined since $since): $reason"
        if ! age="$(age_days "$since")"; then
            echo "RESULT: INVALID date $since — remove or fix the entry" | tee -a "$report"
            stale=1
            continue
        fi
        if [ "$age" -gt "$MAX_AGE_DAYS" ]; then
            echo "RESULT: STALE BY AGE — $test is $age days old (max ${MAX_AGE_DAYS}); remove it or re-investigate" | tee -a "$report"
            stale=1
            continue
        fi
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
        echo "FAIL: quarantine list contains stale or over-age entries" | tee -a "$report"
        exit 1
    fi
    echo "PASS: all quarantined tests still flaky (or the list is empty), within the ${MAX_AGE_DAYS}-day max age"
}

case "$mode" in
    --validate) validate ;;
    --run) run ;;
esac
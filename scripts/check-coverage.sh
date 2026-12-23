#!/usr/bin/env bash
# G43 coverage gate.
#
# Recomputes TOTAL statement coverage over the whole module and fails when
# it falls below the recorded baseline in config/quality/quality-baseline.json.
#
#   coverage = 100 * (statements executed at least once) / (statements)
#   measured with `go test -count=1 -coverprofile=... ./...` then
#   `go tool cover -func`, which prints the merged profile's `total:` line.
#
# A test FAILURE inside the run does not abort this gate: the coverage
# profile is still written and the number is still meaningful; the run's
# failures are echoed as a warning (the `ci` job is the gate that fails on
# test failures). Set COVER_PROFILE=<path> to reuse an existing profile
# instead of re-running the suite (used by scripts/check-baseline.sh and by
# CI when another job has already produced one).
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
PROF="${COVER_PROFILE:-}"

if [ -z "$PROF" ]; then
  PROF="$WORK/cover.out"
  echo "coverage: measuring total statement coverage over ./... (set COVER_PROFILE to reuse a profile)"
  set +e
  GOFLAGS=-buildvcs=false go test $(bash scripts/quarantine-skip.sh) -count=1 -coverprofile="$PROF" ./... >"$WORK/test.log" 2>&1
  rc=$?
  set -e
  if [ "$rc" -ne 0 ]; then
    echo "coverage: WARNING — the test run reported failures (exit $rc); the profile is still complete." >&2
    grep -E '^(FAIL|--- FAIL)' "$WORK/test.log" | head -20 >&2 || true
  fi
else
  echo "coverage: reusing COVER_PROFILE=$PROF"
fi

if [ ! -s "$PROF" ]; then
  echo "coverage: no coverage profile produced at $PROF" >&2
  exit 1
fi

TOTAL="$(go tool cover -func="$PROF" | awk '/^total:/ {v=$NF; gsub(/%/,"",v); printf "%.2f", v}')"
if [ -z "$TOTAL" ]; then
  echo "coverage: could not read the 'total:' line from $PROF" >&2
  exit 1
fi
echo "coverage: total statement coverage = ${TOTAL}%"

printf '{"metrics":{"total_statement_coverage_percent":%s}}\n' "$TOTAL" > "$MEASURED"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" total_statement_coverage_percent
echo "coverage: PASS"

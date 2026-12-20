#!/usr/bin/env bash
# Measure ONE mutation-matrix job (a whole package, or a file bucket of
# a larger package) with the SAME bounded measurement definition the
# whole run uses. Never reduces the scope: a bucketed job excludes the
# other buckets' files, so the union of all jobs is the full package.
#
# Usage: scripts/mutation-package.sh <report-out> <package> [exclude-regexp]
# Env: GREMLINS_BIN, MUTATION_WORKERS (2), MUTATION_TIMEOUT_MAX (60s),
#      MUTATION_BUDGET_SECONDS (5400), MUTATION_TEST_PARALLEL (2),
#      GOMAXPROCS (2)
set -euo pipefail
cd "$(dirname "$0")/.."
REPORT="${1:?report path}"; PKG="${2:?package path}"; EXCLUDE="${3:-}"
GREMLINS="${GREMLINS_BIN:-gremlins}"
WORKERS="${MUTATION_WORKERS:-2}"
TIMEOUT_MAX="${MUTATION_TIMEOUT_MAX:-60s}"
BUDGET="${MUTATION_BUDGET_SECONDS:-5400}"
if ! command -v "$GREMLINS" >/dev/null 2>&1; then
  echo "mutation: $GREMLINS not found — install the pinned version with:" >&2
  echo "  go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0" >&2
  exit 1
fi
ARGS=(unleash --test-selection=true --timeout-max "$TIMEOUT_MAX" --workers "$WORKERS" -o "$REPORT")
if [ -n "$EXCLUDE" ]; then
  echo "mutation: bucket of $PKG excluding $(awk -F'|' '{print NF}' <<<"$EXCLUDE") file(s)"
  ARGS+=(--exclude-files "$EXCLUDE")
fi
echo "mutation: measuring $PKG (workers=$WORKERS timeout-max=$TIMEOUT_MAX budget=${BUDGET}s)"
set +e
timeout "${BUDGET}s" "$GREMLINS" "${ARGS[@]}" "$PKG"
GRC=$?
set -e
# One bounded retry when the measurement process was TERMINATED from
# the outside (SIGTERM 143 / SIGKILL 137) and wrote no report: the
# hosted fleet has been observed to shut a runner down mid-measurement
# (both #410 runs lost two buckets that way, with
# "The runner has received a shutdown signal" in the job log). The
# retry is ONCE, it never hides a budget failure (124) or a gremlins
# error (any other code), and it is reported in the log.
if { [ "$GRC" = "143" ] || [ "$GRC" = "137" ]; } && [ ! -s "$REPORT" ]; then
  echo "mutation: the measurement of $PKG was terminated externally (exit $GRC) with no report; retrying once" >&2
  set +e
  timeout "${BUDGET}s" "$GREMLINS" "${ARGS[@]}" "$PKG"
  GRC=$?
  set -e
fi
if [ "$GRC" = "124" ]; then
  echo "mutation: budget of ${BUDGET}s exceeded before the report was written for $PKG" >&2
  echo "mutation: the job FAILS - the measurement must complete, it is not advisory" >&2
  exit 1
fi
if [ "$GRC" != "0" ]; then
  echo "mutation: gremlins exited $GRC for $PKG" >&2
  exit "$GRC"
fi
[ -s "$REPORT" ] || { echo "mutation: no report written at $REPORT" >&2; exit 1; }
echo "mutation: $PKG measured -> $REPORT"

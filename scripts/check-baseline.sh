#!/usr/bin/env bash
# G43 baseline check (umbrella gate).
#
# Recomputes EVERY quality metric by running each gate script and fails
# when any metric is worse than the recorded baseline in
# config/quality/quality-baseline.json. Each gate owns one metric, calls
# `scripts/qualitymetrics compare` for it, and supports reusing a
# precomputed artifact through its env var (COVER_PROFILE,
# MUTATION_REPORT, STATICCHECK_REPORT, VULN_REPORT) so this umbrella can
# run cheaply when the artifacts already exist:
#
#   COVER_PROFILE=/tmp/cover.out MUTATION_REPORT=/tmp/mut.json \
#   VULN_REPORT=/tmp/vuln.json \
#     bash scripts/check-baseline.sh
#
# check-pr-policy.sh is intentionally NOT part of this umbrella: it gates a
# pull-request body, not a tree metric, so it runs as its own CI job.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
export PATH="$HOME/go/bin:$PATH"

BASELINE=config/quality/quality-baseline.json

if ! python3 -c "import json,sys; json.load(open(sys.argv[1], encoding='utf-8'))" "$BASELINE"; then
  echo "baseline: $BASELINE is not valid JSON" >&2
  exit 1
fi

GATES=(
  check-coverage.sh
  check-mutation.sh
  check-deadcode.sh
  check-complexity.sh
  check-duplication.sh
  check-docs-sync.sh
  check-i18n.sh
  check-vuln-ratchet.sh
)

FAILURES=0
for gate in "${GATES[@]}"; do
  echo "=================================================================="
  echo "== $gate =="
  if bash "scripts/$gate"; then
    echo "PASS: $gate"
  else
    rc=$?
    echo "FAIL: $gate (exit $rc)"
    FAILURES=$((FAILURES + 1))
  fi
  echo ""
done

echo "=================================================================="
if [ "$FAILURES" -ne 0 ]; then
  echo "baseline: FAIL — $FAILURES metric gate(s) worse than the recorded baseline"
  exit 1
fi
echo "baseline: PASS — every metric is at or better than $BASELINE"

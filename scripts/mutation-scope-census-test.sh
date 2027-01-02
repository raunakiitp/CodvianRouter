#!/usr/bin/env bash
# The proofs that the census verification is exact where it must be
# and tolerant only where runner load makes exactness a coin flip
# (G43, lane C7).
#
# Usage: scripts/mutation-scope-census-test.sh
#
# The census proves scope completeness: the plan's packages are
# exactly the declared packages, and per package the mutant
# population matches the record. That stays exact. The one tolerance:
# a mutant crossing the 60 s timeout boundary between two
# measurements of the same tree reclassifies between killed/lived
# and timed_out - the executed bucket (killed+lived+timed_out) must
# still match exactly, and killed/lived may move only as far as the
# timed_out movement explains. A killed->lived flip with the timeout
# count unchanged is a real test-strength change and must FAIL.
#
# Every case runs on synthetic plan/report/scope fixtures in a
# throwaway directory; the harness fails when a case does not behave
# as it must.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# build_case <dir> <measured-json> [recorded-rate-override] [plan-extra-pkg]
# The recorded census is one package: 20 mutants = 10 killed, 5 lived,
# 2 timed out, 2 not covered, 1 not viable (rate 66.67%).
build_case() {
  local dir="$1"; shift
  local measured="$1"; shift
  local rate_override="${1:-}"; shift || true
  local extra_pkg="${1:-}"
  mkdir -p "$dir/reports"
  python3 - "$dir" "$measured" "$rate_override" "$extra_pkg" <<'PY'
import json, os, sys
d, measured, rate_override, extra_pkg = sys.argv[1], json.loads(sys.argv[2]), sys.argv[3], sys.argv[4]
scope = {
    "schema": 1,
    "baseline": {
        "packages": ["./internal/router"],
        "floor_percent": 74.73,
        "census": {"internal/router": {
            "mutants": 20, "killed": 10, "lived": 5, "timed_out": 2,
            "not_covered": 2, "not_viable": 1,
            "killed_rate_percent": float(rate_override) if rate_override else 66.67}},
    },
    "packages": {},
}
json.dump(scope, open(os.path.join(d, "scope.json"), "w"), indent=1)
jobs = [{"name": "internal-router-0", "package": "./internal/router"}]
if extra_pkg:
    jobs.append({"name": "extra-0", "package": extra_pkg})
json.dump({"include": jobs}, open(os.path.join(d, "plan.json"), "w"))
statuses = []
for key, status in (("killed", "KILLED"), ("lived", "LIVED"),
                    ("timed_out", "TIMED OUT"), ("not_covered", "NOT COVERED"),
                    ("not_viable", "NOT VIABLE")):
    statuses += [status] * int(measured.get(key, 0))
doc = {"files": [{"file_name": "router.go",
                  "mutations": [{"status": s} for s in statuses]}]}
json.dump(doc, open(os.path.join(d, "reports", "mutation-report-internal-router-0.json"), "w"))
if extra_pkg:
    json.dump(doc, open(os.path.join(d, "reports", "mutation-report-extra-0.json"), "w"))
PY
}

FAILED=0
run_case() {
  local name="$1"; shift
  local expected="$1"; shift
  local dir="$WORK/case-$RANDOM-$RANDOM"
  build_case "$dir" "$@"
  local out rc
  out="$(python3 scripts/mutation-scope-census.py "$dir/plan.json" "$dir/reports" --scope="$dir/scope.json" 2>&1)"
  rc=$?
  echo "=== $name ==="
  # Defang workflow commands in the captured fixture output: the
  # deliberately-failing cases make the real gate print ::error /
  # ::notice annotations, and re-echoing them verbatim turns fixture
  # noise into check-run annotations indistinguishable from a real
  # failure. The exit code above is the assertion; the text stays
  # readable with a space after the colons.
  echo "$out" | sed -e 's/^/  /' -e 's/::\(error\|warning\|notice\)/:: \1/g'
  echo "exit=$rc (expected $expected)"
  if [ "$rc" != "$expected" ]; then
    echo "  !! the case did not behave as it must"
    FAILED=$((FAILED + 1))
  fi
  echo ""
}

BASE='{"killed":10,"lived":5,"timed_out":2,"not_covered":2,"not_viable":1}'

# 1. The measured census is the recorded one -> PASS.
run_case "case 1: exact census" 0 "$BASE"

# 2. One killed mutant times out under load (killed 10->9,
#    timed_out 2->3) -> PASS: reclassification, not a regression.
run_case "case 2: one killed->timed_out flip" 0 \
  '{"killed":9,"lived":5,"timed_out":3,"not_covered":2,"not_viable":1}'

# 3. One timed-out mutant resolves as lived (timed_out 2->1,
#    lived 5->6) -> PASS.
run_case "case 3: one timed_out->lived flip" 0 \
  '{"killed":10,"lived":6,"timed_out":1,"not_covered":2,"not_viable":1}'

# 4. A killed mutant now lives, timeout count unchanged -> FAIL.
run_case "case 4: killed->lived flip, timeout unchanged" 1 \
  '{"killed":9,"lived":6,"timed_out":2,"not_covered":2,"not_viable":1}'

# 5. Killed drops by 2 while timed_out rises by only 1 (one flip is
#    a real killed->lived hiding behind the timeout) -> FAIL.
run_case "case 5: killed drop exceeds the timeout explanation" 1 \
  '{"killed":8,"lived":6,"timed_out":3,"not_covered":2,"not_viable":1}'

# 6. The mutant population shrank (20 -> 19) -> FAIL: scope
#    completeness is exact.
run_case "case 6: mutant population shrank" 1 \
  '{"killed":10,"lived":5,"timed_out":2,"not_covered":1,"not_viable":1}'

# 7. Not-covered changed with the population intact -> FAIL.
run_case "case 7: not_covered changed" 1 \
  '{"killed":10,"lived":5,"timed_out":1,"not_covered":3,"not_viable":1}'

# 8. The plan measures a package the scope does not name -> FAIL.
run_case "case 8: plan measures an undeclared package" 1 "$BASE" "" "./internal/extra"

# 9. The recorded rate is not the rate its recorded counts imply
#    (the record itself is dishonest) -> FAIL.
run_case "case 9: recorded rate inconsistent with recorded counts" 1 "$BASE" "99.99"

echo "=================================================================="
if [ "$FAILED" -ne 0 ]; then
  echo "mutation-census-test: FAIL - $FAILED case(s) did not behave as they must"
  exit 1
fi
echo "mutation-census-test: PASS - every case behaved as it must"

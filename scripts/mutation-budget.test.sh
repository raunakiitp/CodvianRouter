#!/usr/bin/env bash
# Mutation budget floor test: proves the budget invariant. The budget must
# be at least the per-mutant timeout (COST_PER_MUTANT_SECONDS = 60s) times
# the mutant count divided by the worker count, with a floor of
# BUDGET_FLOOR (2700s) and a ceiling of 19000s. When the mutant-derived
# minimum exceeds the ceiling (router.go: 891 mutants), the budget is the
# ceiling: the bucket is then bounded by the job-timeout ceiling, not by
# the all-mutants-time-out worst case, and its measured cost must still fit
# (the planner guard checks cost against budget; this test checks the
# formula and the ceiling case explicitly).
#
# This test FAILS against the old budget_for formula and PASSES against the new one.
# It must be run after the planner emits a plan (the plan is passed as first arg).
#
# Usage: bash scripts/mutation-budget.test.sh <plan.json>
# Exit: 0 when the invariant holds, 1 otherwise.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

PLAN="${1:-}"
if [ -z "$PLAN" ] || [ ! -f "$PLAN" ]; then
  echo "FAIL: plan file not provided or does not exist" >&2
  exit 1
fi

python3 - "$PLAN" <<'PY'
import json, math, sys

plan = json.load(open(sys.argv[1], encoding="utf-8"))["include"]

# Constants from the planner
COST_PER_MUTANT_SECONDS = 60.0
BUDGET_FLOOR = 2700
BUDGET_CEILING = 19000

errors = []

for job in plan:
    name = job["name"]
    mutants = job["mutants"]
    workers = job["workers"]
    budget = job["budget"]
    cost_seconds = job["cost_seconds"]

    # Mutant-derived minimum budget (covered unless it exceeds the
    # 19000 ceiling, checked below):
    # ceil(mutants / workers) * COST_PER_MUTANT_SECONDS
    min_budget_by_mutants = math.ceil(mutants / workers) * COST_PER_MUTANT_SECONDS

    # The new formula: min(19000, max(BUDGET_FLOOR, ceil(mutants/workers)*60, int(cost_seconds*2.5/workers)))
    # Compute expected new budget
    cost_scaled = int(cost_seconds * 2.5 / workers)
    expected_new = min(BUDGET_CEILING, max(BUDGET_FLOOR, min_budget_by_mutants, cost_scaled))

    # Old formula (for the "no decrease" check)
    old_budget = int(cost_seconds * 2.5 / workers)
    if old_budget < BUDGET_FLOOR:
        old_budget = BUDGET_FLOOR
    if old_budget > BUDGET_CEILING:
        old_budget = BUDGET_CEILING

    # 1. Budget must be at least the mutant-derived minimum, unless capped at ceiling
    if min_budget_by_mutants <= BUDGET_CEILING:
        if budget < min_budget_by_mutants - 1e-9:
            errors.append(f"{name}: budget {budget} < mutant-derived minimum {min_budget_by_mutants} (mutants={mutants}, workers={workers})")
    else:
        # mutant-derived minimum exceeds ceiling; budget must be exactly ceiling
        if budget != BUDGET_CEILING:
            errors.append(f"{name}: mutant-derived minimum {min_budget_by_mutants} > ceiling {BUDGET_CEILING}, budget must be ceiling {BUDGET_CEILING} but got {budget}")

    # 2. Budget must be at least the floor
    if budget < BUDGET_FLOOR:
        errors.append(f"{name}: budget {budget} < floor {BUDGET_FLOOR}")

    # 3. Budget must not exceed ceiling
    if budget > BUDGET_CEILING:
        errors.append(f"{name}: budget {budget} > ceiling {BUDGET_CEILING}")

    # 4. Budget must match the new formula exactly (since planner now uses it)
    if budget != expected_new:
        errors.append(f"{name}: budget {budget} != expected new formula {expected_new} (mutants={mutants}, workers={workers}, cost={cost_seconds})")

    # 5. Budget must not decrease relative to old formula
    if budget < old_budget:
        errors.append(f"{name}: budget {budget} < old formula budget {old_budget} (decrease not allowed)")

    # Specific assertions:
    # - the 891-mutant router.go bucket is HEAVY (1 worker); its
    #   mutant-derived minimum (891*60 = 53460) exceeds the ceiling, so
    #   its budget is capped at exactly 19000
    if mutants == 891:
        if workers != 1:
            errors.append(f"{name}: 891-mutant bucket runs {workers} workers, heavy buckets run 1")
        if budget != 19000:
            errors.append(f"{name}: 891-mutant bucket budget {budget} != 19000 (must be capped)")
    # - a HEAVY bucket (1 worker) covers its full mutant-derived minimum
    #   unless capped: budget >= min(19000, mutants*60)
    if job.get("heavy"):
        if workers != 1:
            errors.append(f"{name}: heavy bucket runs {workers} workers, must run 1")
        if budget < min(BUDGET_CEILING, mutants * COST_PER_MUTANT_SECONDS) - 1e-9:
            errors.append(f"{name}: heavy bucket budget {budget} < min(ceiling, mutants*60)")
    # - small 22-mutant bucket still gets the 2700 floor
    if mutants == 22 and workers == 2:
        if budget != 2700:
            errors.append(f"{name}: 22-mutant bucket budget {budget} != 2700 (floor)")

# The heavy split must actually be present: the evalharness package is
# measured in at least 4 buckets and longcontext.go / fidelity.go are
# each alone at 1 worker (the single 192-mutant bucket lost its runner
# 5 of 5 times).
evalharness = [j for j in plan if j["name"].startswith("internal-compress-evalharness-")]
if len(evalharness) < 4:
    errors.append(f"evalharness measured in {len(evalharness)} bucket(s); the heavy split requires at least 4")
for heavy_file in ("longcontext.go", "fidelity.go", "benchmark.go"):
    hits = [j for j in evalharness if heavy_file in j["bucket"].split(",")]
    if len(hits) != 1:
        errors.append(f"{heavy_file} appears in {len(hits)} evalharness buckets, must be exactly 1")
    elif hits[0]["bucket"] != heavy_file or hits[0]["workers"] != 1:
        errors.append(f"{heavy_file} is not alone at 1 worker (bucket {hits[0]['name']}: {hits[0]['bucket']}, workers={hits[0]['workers']})")

if errors:
    for e in errors:
        print(f"FAIL: {e}", file=sys.stderr)
    sys.exit(1)

print("PASS: mutation budget floor invariant holds for all buckets")
print("      - every budget >= ceil(mutants/workers)*60, capped at the 19000 ceiling")
print("      - floor 2700 respected")
print("      - ceiling 19000 respected (capped buckets sit exactly at it)")
print("      - no budget decreased relative to old formula")
print("      - heavy buckets run 1 worker; evalharness split into >= 4 buckets")
PY
rc=$?
if [ "$rc" -ne 0 ]; then
  echo "FAIL: mutation budget floor test"
  exit 1
fi

echo "PASS: mutation budget floor test"
exit 0
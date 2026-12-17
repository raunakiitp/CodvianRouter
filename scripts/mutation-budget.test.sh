#!/usr/bin/env bash
# Mutation budget floor test: proves the invariant that a bucket is never cut
# short by its own budget. The budget must be at least the per-mutant timeout
# (COST_PER_MUTANT_SECONDS = 60s) times the mutant count divided by the worker
# count, with a floor of BUDGET_FLOOR (2700s) and a ceiling of 19000s.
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

    # Minimum budget required so the bucket is never cut short by its own budget:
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

    # Specific assertions from the task:
    # - 192-mutant / 2-worker bucket gets >= 5760
    if mutants == 192 and workers == 2:
        if budget < 5760:
            errors.append(f"{name}: 192-mutant/2-worker bucket budget {budget} < 5760")
    # - 891-mutant / 2-worker bucket capped at exactly 19000
    if mutants == 891 and workers == 2:
        if budget != 19000:
            errors.append(f"{name}: 891-mutant/2-worker bucket budget {budget} != 19000 (must be capped)")
    # - small 22-mutant bucket still gets the 2700 floor
    if mutants == 22 and workers == 2:
        if budget != 2700:
            errors.append(f"{name}: 22-mutant bucket budget {budget} != 2700 (floor)")

if errors:
    for e in errors:
        print(f"FAIL: {e}", file=sys.stderr)
    sys.exit(1)

print("PASS: mutation budget floor invariant holds for all buckets")
print("      - every budget >= ceil(mutants/workers)*60")
print("      - floor 2700 respected")
print("      - ceiling 19000 respected")
print("      - no budget decreased relative to old formula")
print("      - specific bucket checks passed")
PY
rc=$?
if [ "$rc" -ne 0 ]; then
  echo "FAIL: mutation budget floor test"
  exit 1
fi

echo "PASS: mutation budget floor test"
exit 0
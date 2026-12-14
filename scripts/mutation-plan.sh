#!/usr/bin/env bash
# Mutation matrix plan: the FULL measured scope (internal/router,
# internal/strategy, internal/compress/evalharness) split into jobs
# that can each finish inside a hosted runner, WITHOUT reducing the
# scope.
#
# Buckets are sized by MEASURED MUTANT DENSITY, not by file count:
# config/quality/mutation-density.json carries the per-file mutant
# counts of the last full-scope measurement, and a bucket may hold at
# most MUTATION_BUCKET_MUTANTS mutants (default 120). A file whose own
# count exceeds the target becomes a bucket of its own - a single file
# cannot be split further - and its worker count and budget are scaled
# to its measured size, so even that bucket finishes with margin.
#
# Same total scope: every source file of every measured package
# appears in exactly one bucket (the planner refuses to emit a plan
# that misses a file or places one twice).
#
# Env:
#   MUTATION_BUCKET_MUTANTS  max mutants per bucket (default 120)
#   MUTATION_BUCKET_FILES    fallback file cap when no density table
#                             exists or a file is missing from it
#   MUTATION_BUDGET_SECONDS  floor for a job's measurement budget
#   MUTATION_WORKERS         worker count for a light bucket
#   MUTATION_DENSITY_FILE    density table path
#
# Usage: scripts/mutation-plan.sh [plan-out.json] [gh]
#   with "gh" it prints the GitHub Actions step-output form:
#   matrix={"include":[...]}
set -euo pipefail
cd "$(dirname "$0")/.."
PLAN_OUT="${1:-}"
GH_OUT="${2:-}"
PER_MUTANTS="${MUTATION_BUCKET_MUTANTS:-120}"
PER_FILES="${MUTATION_BUCKET_FILES:-6}"
BUDGET_FLOOR="${MUTATION_BUDGET_SECONDS:-2700}"
WORKERS_LIGHT="${MUTATION_WORKERS:-2}"
DENSITY="${MUTATION_DENSITY_FILE:-config/quality/mutation-density.json}"
PACKAGES=(./internal/router ./internal/strategy ./internal/compress/evalharness)
python3 - "$PER_MUTANTS" "$PER_FILES" "$BUDGET_FLOOR" "$WORKERS_LIGHT" "$DENSITY" "$PLAN_OUT" "$GH_OUT" "${PACKAGES[@]}" <<'PY'
import json, os, sys

per_mutants = int(sys.argv[1]); per_files = int(sys.argv[2]); budget_floor = int(sys.argv[3])
workers_light = int(sys.argv[4]); density_path = sys.argv[5]; plan_out = sys.argv[6]; gh_out = sys.argv[7]
packages = sys.argv[8:]

density = {}
if os.path.exists(density_path):
    with open(density_path, encoding="utf-8") as f:
        density = json.load(f).get("files", {})


def pkg_dir(pkg):
    # ./internal/router -> internal/router (the density table key form)
    return pkg.strip("./")


def weight(pkg, name):
    """The measured mutant count of one file; a file missing from the
    table gets the table MEDIAN, so a new file is never assumed free."""
    key = pkg_dir(pkg) + "/" + name
    if key in density:
        return int(density[key])
    known = sorted(density.values())
    if known:
        return max(1, known[len(known) // 2])
    return per_files


def budget_for(mutants, workers):
    """The measurement budget for one bucket: the observed pace is
    about 7 s per mutant at two workers on a hosted runner, so the
    budget is ~20 s per mutant scaled by the worker count, with a
    floor and a ceiling that fits inside the job timeout."""
    pace = 20.0 * (2.0 / workers)
    budget = int(mutants * pace)
    if budget < budget_floor:
        budget = budget_floor
    if budget > 18000:
        budget = 18000
    return budget


include = []
union = []
for pkg in packages:
    d = pkg
    files = sorted(f for f in os.listdir(d) if f.endswith(".go") and not f.endswith("_test.go"))
    weights = {f: weight(pkg, f) for f in files}
    # Greedy density packing in descending weight order, then the
    # bucket list is emitted in file order for a stable plan.
    order = sorted(files, key=lambda f: (-weights[f], f))
    buckets = []
    current = []
    current_weight = 0
    for f in order:
        w = weights[f]
        if current and current_weight + w > per_mutants:
            buckets.append(current)
            current, current_weight = [], 0
        current.append(f)
        current_weight += w
    if current:
        buckets.append(current)
    buckets.sort(key=lambda b: b[0])
    for i, bucket in enumerate(buckets):
        mutants = sum(weights[f] for f in bucket)
        others = [f for f in files if f not in bucket]
        # A dense bucket gets more workers; the pace scales with them.
        workers = workers_light if mutants <= per_mutants * 2 else 4
        budget = budget_for(mutants, workers)
        name = pkg.strip("./").replace("/", "-") + "-" + str(i)
        include.append({
            "name": name,
            "package": pkg,
            "bucket": ",".join(sorted(bucket)),
            "exclude": "|".join(others),
            "mutants": mutants,
            "workers": workers,
            "budget": budget,
            "report": name,
        })
        union.extend(bucket)

# The scope check: every source file of every measured package is in
# exactly one bucket.
seen = set()
for b in union:
    if b in seen:
        raise SystemExit("mutation plan: %s appears in two buckets" % b)
    seen.add(b)
for pkg in packages:
    for f in os.listdir(pkg):
        if f.endswith(".go") and not f.endswith("_test.go") and f not in seen:
            raise SystemExit("mutation plan: %s/%s is in no bucket" % (pkg, f))

doc = {"include": include}
if plan_out:
    with open(plan_out, "w", encoding="utf-8") as f:
        json.dump(doc, f, indent=1)
if gh_out == "gh":
    print("matrix=" + json.dumps(doc))
else:
    print(json.dumps(doc))
PY

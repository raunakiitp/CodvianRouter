#!/usr/bin/env bash
# Mutation matrix plan: the FULL measured scope split into jobs that
# can each finish inside a hosted runner, WITHOUT reducing the scope.
#
# The scope is read from ONE file, config/quality/mutation-scope.json:
# the baseline population (internal/router, internal/strategy,
# internal/compress/evalharness - the three packages the recorded
# 74.73% baseline was measured over) plus every package a widening
# added, each with the per-package census that widening measured. The
# plan, the combine and the ratchet all read that file, so the measured
# scope and the recorded census can never drift apart.
#
# Buckets are sized by MEASURED COST, not by file count and not by
# mutant count alone: config/quality/mutation-cost.json carries the
# wall time the CI bucket logs spent on each file's mutants, and a
# bucket may hold at most MUTATION_BUCKET_COST_SECONDS of that cost
# (default 900 s) and at most MUTATION_BUCKET_MUTANTS mutants. The
# mutant count alone put a 20-minute bucket next to a 60-minute one -
# router.go's 891 mutants cost seconds each, longcontext.go's 15
# mutants each run the 10,000-token long-context benchmark and hit the
# 60 s per-mutant timeout - and the long bucket is the one the hosted
# fleet kills. A file whose own cost exceeds the target becomes a
# bucket of its own (a single file cannot be split further) and its
# budget is scaled to its measured cost, so even that bucket finishes
# with margin.
#
# Same total scope: every source file of every measured package
# appears in exactly one bucket (the planner refuses to emit a plan
# that misses a file or places one twice).
#
# Env:
#   MUTATION_BUCKET_MUTANTS  max mutants per bucket (default 200)
#   MUTATION_BUCKET_COST_SECONDS
#                            max MEASURED seconds of mutant work per
#                            bucket (default 900)
#   MUTATION_BUCKET_FILES    fallback file cap when no density table
#                             exists or a file is missing from it
#   MUTATION_BUDGET_SECONDS  floor for a job's measurement budget
#   MUTATION_WORKERS         worker count for a light bucket
#   MUTATION_DENSITY_FILE    density table path
#   MUTATION_COST_FILE       measured cost table path
#   MUTATION_SCOPE_FILE      measured scope + per-package census path
#
# Usage: scripts/mutation-plan.sh [plan-out.json] [gh]
#   with "gh" it prints the GitHub Actions step-output form:
#   matrix={"include":[...]}
set -euo pipefail
cd "$(dirname "$0")/.."
PLAN_OUT="${1:-}"
GH_OUT="${2:-}"
PER_MUTANTS="${MUTATION_BUCKET_MUTANTS:-200}"
# The bucket target in MEASURED SECONDS of mutant work (default 900 s
# = 15 min of measured cost per bucket).
PER_COST="${MUTATION_BUCKET_COST_SECONDS:-900}"
PER_FILES="${MUTATION_BUCKET_FILES:-6}"
BUDGET_FLOOR="${MUTATION_BUDGET_SECONDS:-2700}"
WORKERS_LIGHT="${MUTATION_WORKERS:-2}"
DENSITY="${MUTATION_DENSITY_FILE:-config/quality/mutation-density.json}"
COST="${MUTATION_COST_FILE:-config/quality/mutation-cost.json}"
SCOPE="${MUTATION_SCOPE_FILE:-config/quality/mutation-scope.json}"
python3 - "$PER_MUTANTS" "$PER_FILES" "$BUDGET_FLOOR" "$WORKERS_LIGHT" "$DENSITY" "$COST" "$PLAN_OUT" "$GH_OUT" "$SCOPE" <<'PY'
import json, re, os, sys

per_mutants = int(sys.argv[1]); per_files = int(sys.argv[2]); budget_floor = int(sys.argv[3])
per_cost = int(os.environ.get("MUTATION_BUCKET_COST_SECONDS", "900"))
workers_light = int(sys.argv[4]); density_path = sys.argv[5]; cost_path = sys.argv[6]
plan_out = sys.argv[7]; gh_out = sys.argv[8]; scope_path = sys.argv[9]

# The measured scope comes from ONE file: config/quality/mutation-scope.json.
# It carries the baseline population (the three packages the 74.73%
# baseline was measured over) and every package a widening added, with
# the per-package census that widening measured. The plan, the combine
# and the ratchet all read that file, so the measured scope and the
# recorded census can never drift apart.
scope = {}
if not os.path.exists(scope_path):
    raise SystemExit("mutation plan: no scope file at %s" % scope_path)
with open(scope_path, encoding="utf-8") as f:
    scope = json.load(f)
packages = list(scope.get("baseline", {}).get("packages", []))
packages += [p for p in scope.get("packages", {}) if p not in packages]
if not packages:
    raise SystemExit("mutation plan: %s lists no package" % scope_path)

density = {}
if os.path.exists(density_path):
    with open(density_path, encoding="utf-8") as f:
        density = json.load(f).get("files", {})

# The measured per-file COST (seconds) table: the wall time the CI
# bucket logs of run 49303626107 spent on that file's mutants. A file
# with no measured cost falls back to the package's measured median
# cost per mutant, so an unmeasured file is never treated as free.
#
# The baseline scope's rows are keyed by bare file name (that is what
# the CI log parser produced). The widened packages' rows are keyed by
# PACKAGE PATH in "files_by_path", because two packages can hold a file
# with the same name (internal/router/tree.go and
# internal/strategytree/tree.go) and a basename-only lookup would then
# charge one package the other package's measured cost. The path-keyed
# rows are merged in LAST, so a path key always wins.
cost = {}
if os.path.exists(cost_path):
    with open(cost_path, encoding="utf-8") as f:
        cost_doc = json.load(f)
    cost = dict(cost_doc.get("files", {}))
    cost.update(cost_doc.get("files_by_path", {}))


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


# The SLOWEST per-mutant cost measured on a hosted runner: the buckets
# that died to runner shutdowns had run 46 and 51 minutes without
# finishing, which puts the worst per-mutant cost at ~45 s (some
# packages' tests are heavy). The budget assumes that worst case, so
# a bucket is never cut short by its own budget.
COST_PER_MUTANT_SECONDS = 60.0


def file_cost(pkg, name, mutants):
    """The measured cost in seconds of one file's mutants.

    The cost table is keyed by PATH ("<package path>/<file>.go") for
    every file a widening measured, and by bare file name for the
    baseline scope's files. The PATH key wins: two packages can hold a
    file with the same name (internal/router/tree.go and
    internal/strategytree/tree.go), and a basename-only lookup would
    then charge one package the other package's measured cost.

    A file with no measured cost inherits the MEASURED median cost per
    mutant of its OWN package (the global median is the fallback), so an
    unmeasured file is never assumed free.
    """
    path_key = pkg_dir(pkg) + "/" + name
    row = cost.get(path_key) or cost.get(name)
    if row and row.get("total_seconds"):
        return float(row["total_seconds"])
    own = [orow for okey, orow in cost.items()
           if okey.startswith(pkg_dir(pkg) + "/")]
    per = []
    for orow in own:
        n = int(orow.get("mutants_observed") or 0)
        if n:
            per.append(float(orow.get("total_seconds") or 0.0) / n)
    if not per:
        for orow in cost.values():
            n = int(orow.get("mutants_observed") or 0)
            if n:
                per.append(float(orow.get("total_seconds") or 0.0) / n)
    if per:
        return sorted(per)[len(per) // 2] * max(1, mutants)
    return float(mutants) * COST_PER_MUTANT_SECONDS


def budget_for(cost_seconds, workers):
    """The measurement budget for one bucket: its MEASURED cost scaled
    by the worker count with a 2.5x margin, a floor and a ceiling that
    fits inside the job timeout."""
    budget = int(cost_seconds * 2.5 / workers)
    if budget < budget_floor:
        budget = budget_floor
    if budget > 19000:
        budget = 19000
    return budget


include = []
union = []
for pkg in packages:
    d = pkg
    files = sorted(f for f in os.listdir(d) if f.endswith(".go") and not f.endswith("_test.go"))
    weights = {f: weight(pkg, f) for f in files}
    # The measured COST (seconds) of each file's mutants. The bucket
    # target is in seconds, not in mutants: the mutant count alone put
    # a 20-minute bucket next to a 60-minute one, and the long one is
    # the bucket the hosted fleet kills.
    costs = {f: file_cost(pkg, f, weights[f]) for f in files}
    # Greedy packing in descending cost order; a bucket may hold at
    # most PER_COST_SECONDS of measured cost and at most per_mutants
    # mutants (the count bound keeps a cheap file's mutant count from
    # growing without limit). A file whose own cost exceeds the target
    # becomes a bucket of its own - a single file cannot be split
    # further.
    order = sorted(files, key=lambda f: (-costs[f], f))
    buckets = []
    current = []
    current_cost = 0.0
    current_mutants = 0
    for f in order:
        c = costs[f]
        w = weights[f]
        if current and (current_cost + c > per_cost or current_mutants + w > per_mutants):
            buckets.append(current)
            current, current_cost, current_mutants = [], 0.0, 0
        current.append(f)
        current_cost += c
        current_mutants += w
    if current:
        buckets.append(current)
    buckets.sort(key=lambda b: b[0])
    for i, bucket in enumerate(buckets):
        mutants = sum(weights[f] for f in bucket)
        bucket_cost = sum(costs[f] for f in bucket)
        others = [f for f in files if f not in bucket]
        # A dense bucket gets more workers; the pace scales with them.
        # A bucket at the target size runs on the runner's full width
        # (4 workers): the slow buckets are the ones that got killed
        # mid-measurement, and finishing sooner is what keeps them
        # inside the window where the hosted fleet stays healthy.
        # The SAME worker count for every bucket: the baseline was
        # measured with the same setting, and the killed -> timed-out
        # losses in run 49263876937 were concentrated in the only
        # bucket that ran on four workers (19 of 21 in router.go) -
        # four workers on a two-core hosted runner starve the tests
        # and push mutants into the 60 s timeout. One worker per core
        # is the condition the baseline measured under.
        workers = workers_light
        # The budget follows the MEASURED cost of the bucket with a 2.5x
        # margin, so a bucket is never cut short by its own budget and
        # a cheap bucket does not hold a runner for hours.
        budget = budget_for(bucket_cost, workers)
        name = pkg.strip("./").replace("/", "-") + "-" + str(i)
        include.append({
            "name": name,
            "package": pkg,
            "bucket": ",".join(sorted(bucket)),
            # The exclude patterns are ANCHORED: an unanchored
            # basename also matches every file whose name contains it
            # ("affinity.go" also excluded "cache_affinity.go"), so a
            # bucket silently dropped those mutants from the
            # measurement - 28 mutants of strategy/cache_affinity.go
            # were never measured in run 49263876937.
            "exclude": "|".join("(?:^|/)" + re.escape(f) + "$" for f in others),
            "mutants": mutants,
            "workers": workers,
            "budget": budget,
            "report": name,
        })
        union.extend((pkg, f) for f in bucket)

# The scope check: every source file of every measured package is in
# exactly one bucket. The identity of a file is its PACKAGE plus its
# name: two packages can hold a file with the same name
# (internal/router/tree.go and internal/strategytree/tree.go), and a
# name-only check would call that a duplicate.
seen = set()
for pkg, b in union:
    if (pkg, b) in seen:
        raise SystemExit("mutation plan: %s/%s appears in two buckets" % (pkg, b))
    seen.add((pkg, b))
for pkg in packages:
    for f in os.listdir(pkg):
        if f.endswith(".go") and not f.endswith("_test.go") and (pkg, f) not in seen:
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

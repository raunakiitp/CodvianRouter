#!/usr/bin/env bash
# Mutation matrix plan: the FULL measured scope (internal/router,
# internal/strategy, internal/compress/evalharness) split into jobs
# that can each finish inside a hosted runner, WITHOUT reducing the
# scope.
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
#   MUTATION_PLAN_VERBOSE    also print the per-file price table
#                            (the per-bucket cost/budget table is
#                            always printed on stderr)
#
# The plan is GUARDED: it is emitted only when every file's price is
# justified by the cost table (a row that observed NO mutant is the
# absence of a measurement, not a price), when no file with no
# measured price shares a bucket with another file, and when no
# bucket costs more than its own budget. A plan that fails the guard
# is REFUSED with a non-zero exit instead of becoming a matrix whose
# buckets cannot fit their own budget.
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
PACKAGES=(./internal/router ./internal/strategy ./internal/compress/evalharness)
python3 - "$PER_MUTANTS" "$PER_FILES" "$BUDGET_FLOOR" "$WORKERS_LIGHT" "$DENSITY" "$COST" "$PLAN_OUT" "$GH_OUT" "${PACKAGES[@]}" <<'PY'
import json, re, os, sys

per_mutants = int(sys.argv[1]); per_files = int(sys.argv[2]); budget_floor = int(sys.argv[3])
per_cost = int(os.environ.get("MUTATION_BUCKET_COST_SECONDS", "900"))
workers_light = int(sys.argv[4]); density_path = sys.argv[5]; cost_path = sys.argv[6]
plan_out = sys.argv[7]; gh_out = sys.argv[8]
packages = sys.argv[9:]

density = {}
if os.path.exists(density_path):
    with open(density_path, encoding="utf-8") as f:
        density = json.load(f).get("files", {})

# The measured per-file COST (seconds) table: the wall time the CI
# bucket logs of run 49303626107 spent on that file's mutants. A row
# is a PRICE only when it observed at least one mutant; a row with
# mutants_observed == 0 records the ABSENCE of a measurement (the log
# parser attributed no mutants to that file). A file with no price
# falls back to the WORST measured per-mutant cost in the WHOLE table
# times its mutant count, so an unmeasured file is never treated as
# free and never packs into a cheap bucket at a fantasy cost.
cost = {}
if os.path.exists(cost_path):
    with open(cost_path, encoding="utf-8") as f:
        cost = json.load(f).get("files", {})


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

# The WORST measured per-mutant cost in the cost table: the highest
# total_seconds/mutants_observed over the rows that observed at least
# one mutant. It is the conservative price of a file with NO
# measurement (every one of its mutants is priced as if it ran as
# long as the most expensive measured mutant), and the floor the plan
# guard checks every unpriced file against.
WORST_PER_MUTANT = max(
    [float(row.get("total_seconds") or 0.0) / int(row.get("mutants_observed") or 0)
     for row in cost.values() if int(row.get("mutants_observed") or 0)]
    or [COST_PER_MUTANT_SECONDS]
)


def measured_price(name):
    """The MEASURED price of one file from the cost table, or None
    when the table holds NO measurement for it: no row at all, or a row
    that observed no mutant (the log parser attributed no mutants to
    that file). A row that carries a non-zero total_seconds but no
    observed mutant is the ABSENCE of a measurement, not a price."""
    row = cost.get(name)
    if not row:
        return None
    if int(row.get("mutants_observed") or 0) <= 0:
        return None
    total = row.get("total_seconds")
    if not total:
        return None
    return float(total)


def file_cost(pkg, name, mutants):
    """The cost in seconds of one file's mutants, and whether that
    cost is a MEASUREMENT.

    The cost table is keyed by file name (the three measured packages
    share no file name, so the bare name is unambiguous here). A row
    is a price ONLY when it observed at least one mutant: a row with
    mutants_observed == 0 records the ABSENCE of a measurement - the
    log parser attributed no mutants to that file - so it is UNPRICED
    even when it carries a non-zero total_seconds (the 0.001 s
    sentinel of "nothing was measured here"). An unpriced file takes
    the conservative path: the WORST measured per-mutant cost in the
    whole table times its mutant count, so a file with no measurement
    is never treated as free.
    """
    price = measured_price(name)
    if price is not None:
        return price, True
    return WORST_PER_MUTANT * max(1, mutants), False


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
# The price of every planned file, with the mutant count it was priced
# with, kept per package so the guard below can check each price
# against the cost table it came from.
planned = {}
for pkg in packages:
    d = pkg
    files = sorted(f for f in os.listdir(d) if f.endswith(".go") and not f.endswith("_test.go"))
    weights = {f: weight(pkg, f) for f in files}
    # The measured COST (seconds) of each file's mutants. The bucket
    # target is in seconds, not in mutants: the mutant count alone put
    # a 20-minute bucket next to a 60-minute one, and the long one is
    # the bucket the hosted fleet kills.
    costs = {f: file_cost(pkg, f, weights[f]) for f in files}
    for f in files:
        planned[(pkg, f)] = (costs[f][0], costs[f][1], weights[f])
    # Greedy packing in descending cost order; a bucket may hold at
    # most PER_COST_SECONDS of measured cost and at most per_mutants
    # mutants (the count bound keeps a cheap file's mutant count from
    # growing without limit). A file whose own cost exceeds the target
    # becomes a bucket of its own - a single file cannot be split
    # further. A file with NO measured price is never packed with
    # another file either: its cost is a worst-case GUESS, and a
    # shared bucket blends that guess into a measured budget (a heavy
    # unpriced file lands next to cheap files and blows the bucket's
    # budget while the plan still claims to fit).
    order = sorted(files, key=lambda f: (-costs[f][0], f))
    buckets = []
    current = []
    current_cost = 0.0
    current_mutants = 0
    current_guessed = False
    for f in order:
        c, priced = costs[f]
        w = weights[f]
        if current and (current_guessed or not priced
                        or current_cost + c > per_cost
                        or current_mutants + w > per_mutants):
            buckets.append(current)
            current, current_cost, current_mutants = [], 0.0, 0
            current_guessed = False
        current.append(f)
        current_cost += c
        current_mutants += w
        if not priced:
            current_guessed = True
    if current:
        buckets.append(current)
    buckets.sort(key=lambda b: b[0])
    for i, bucket in enumerate(buckets):
        mutants = sum(weights[f] for f in bucket)
        bucket_cost = sum(costs[f][0] for f in bucket)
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
            # The measured (or, for an unpriced file, the conservative
            # worst-case) seconds of mutant work this bucket holds, so
            # the plan artifact carries its own cost next to the budget
            # it has to fit.
            "cost_seconds": round(bucket_cost, 3),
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

# The plan guard: the plan is published only when every price is
# justified by the cost table, when no file with no measured price
# shares a bucket with another file, and when no bucket costs more
# than its own budget. A plan that fails these checks is REFUSED
# (non-zero exit) instead of becoming a matrix whose buckets cannot
# fit their own budget.
errors = []
for (pkg, f), (price, _flag, mutants) in sorted(planned.items()):
    # The guard re-derives the truth from the cost table; it never
    # trusts the pricing path above.
    measured = measured_price(f)
    if measured is not None:
        if abs(price - measured) > 1e-9:
            errors.append("%s/%s is planned at %.3fs but its measured price is %.3fs"
                          % (pkg, f, price, measured))
    else:
        floor = WORST_PER_MUTANT * max(1, mutants)
        if price < floor - 1e-9:
            errors.append("%s/%s has NO measured price but is planned at %.3fs, "
                          "below the conservative floor %.3fs (the worst measured "
                          "per-mutant cost times its mutant count)"
                          % (pkg, f, price, floor))
for job in include:
    bucket_files = job["bucket"].split(",")
    if len(bucket_files) > 1:
        for f in bucket_files:
            if measured_price(f) is None:
                errors.append("%s has no measured price but shares bucket %s with "
                              "%d other file(s)" % (f, job["name"], len(bucket_files) - 1))
    if job["cost_seconds"] > job["budget"] + 1e-9:
        errors.append("bucket %s costs %.1fs, more than its own budget %ds"
                      % (job["name"], job["cost_seconds"], job["budget"]))
    if len(bucket_files) > 1 and job["cost_seconds"] > per_cost + 1e-9:
        errors.append("bucket %s costs %.1fs, more than the per-bucket target %ds"
                      % (job["name"], job["cost_seconds"], per_cost))
if errors:
    for e in errors:
        sys.stderr.write("mutation plan: REFUSED - %s\n" % e)
    raise SystemExit(1)

# The plan report (stderr): the per-bucket measured cost against the
# budget every bucket has to fit, and the totals.
sys.stderr.write("== mutation plan: per-bucket measured cost vs budget ==\n")
sys.stderr.write("%-40s %6s %8s %10s %10s %11s\n"
                 % ("bucket", "files", "mutants", "cost(s)", "budget(s)", "headroom(s)"))
total_cost = 0.0
total_budget = 0
total_mutants = 0
over_budget = 0
for job in include:
    headroom = job["budget"] - job["cost_seconds"]
    if headroom < 0:
        over_budget += 1
    total_cost += job["cost_seconds"]
    total_budget += job["budget"]
    total_mutants += job["mutants"]
    sys.stderr.write("%-40s %6d %8d %10.2f %10d %11.2f\n"
                     % (job["name"], len(job["bucket"].split(",")), job["mutants"],
                        job["cost_seconds"], job["budget"], headroom))
sys.stderr.write("totals: %d bucket(s), %d mutant(s), %.2fs measured cost, %ds budget, "
                 "%d bucket(s) over budget\n"
                 % (len(include), total_mutants, total_cost, total_budget, over_budget))
if os.environ.get("MUTATION_PLAN_VERBOSE") == "1":
    sys.stderr.write("== mutation plan: per-file prices ==\n")
    sys.stderr.write("%-32s %-28s %8s %10s  %s\n"
                     % ("package", "file", "mutants", "cost(s)", "price"))
    for (pkg, f), (price, _flag, mutants) in sorted(planned.items()):
        sys.stderr.write("%-32s %-28s %8d %10.2f  %s\n"
                         % (pkg.strip("./"), f, mutants, price,
                            "measured" if measured_price(f) is not None else "worst-case (unpriced)"))
sys.stderr.write("plan guard: PASS - every price is justified by the cost table, "
                 "every unpriced file is alone in its bucket, no bucket costs more "
                 "than its budget\n")

doc = {"include": include}
if plan_out:
    with open(plan_out, "w", encoding="utf-8") as f:
        json.dump(doc, f, indent=1)
if gh_out == "gh":
    print("matrix=" + json.dumps(doc))
else:
    print(json.dumps(doc))
PY

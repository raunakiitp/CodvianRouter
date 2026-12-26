#!/usr/bin/env bash
# Mutation matrix plan: the FULL measured scope split into jobs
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
# The density table (config/quality/mutation-density.json) is a
# COMPLETE census: every non-test source file of every measured
# package has a row, and a file with no mutants carries an explicit
# 0. The planner refuses the plan when any source file is missing
# from that table - it never median-fills a new file, because a
# guessed mutant count silently shrinks the matrix and hides the
# zero-mutant buckets that gremlins cannot report. A file with
# density 0 is a KNOWN-zero file: it is priced at 0, is never
# isolated by the unpriced-file rule, and must be packed into a
# bucket that also contains mutant-bearing files of the same package.
# A bucket whose summed density is 0 is refused (a bucket with no
# mutants to measure is a broken job, not a cheap one).
#
# Env:
#   MUTATION_BUCKET_MUTANTS  max mutants per bucket (default 200)
#   MUTATION_BUCKET_COST_SECONDS
#                            max MEASURED seconds of mutant work per
#                            bucket (default 900)
#   MUTATION_BUCKET_FILES    retained for compatibility; the density
#                            table is now mandatory and complete, so a
#                            missing file is refused instead of being
#                            capped
#   MUTATION_BUDGET_SECONDS  floor for a job's measurement budget
#   MUTATION_WORKERS         worker count for a light bucket
#   MUTATION_HEAVY_MAX_SECONDS
#                            measured slowest-mutant seconds at or above
#                            which a file is HEAVY: isolated in its own
#                            bucket and measured with 1 worker (default 45)
#   MUTATION_DENSITY_FILE    density table path (must be complete)
#   MUTATION_COST_FILE       measured cost table path
#   MUTATION_SCOPE_FILE      measured scope + per-package census path
#   MUTATION_PLAN_VERBOSE    also print the per-file price table
#                            (the per-bucket allocation table is
#                            always printed on stderr)
#
# The plan is GUARDED: it is emitted only when every source file has
# an explicit density row, when every file with a positive density
# and no measured price is alone in its bucket, when no bucket sums
# to 0 mutants, and when no bucket costs more than its own budget. A
# plan that fails the guard is REFUSED with a non-zero exit instead of
# becoming a matrix whose buckets cannot fit their own budget.
#
# The budget for each bucket is computed as:
#   budget = min(19000, max(BUDGET_FLOOR, ceil(mutants/workers) * COST_PER_MUTANT_SECONDS, int(cost_seconds * 2.5 / workers)))
# where COST_PER_MUTANT_SECONDS = 60.0 (the per-mutant timeout-max). The budget
# therefore covers the mutant-derived minimum (per-mutant timeout times mutant
# count divided by worker count) UNLESS that minimum exceeds the 19000 s
# ceiling, which exists to fit inside the 350-minute job timeout. A capped
# bucket (router.go: minimum 26760 s at 2 workers, 53460 s at 1) is cut short
# only against the all-mutants-time-out worst case; its measured cost
# (3881.9 s) sits far below the cap, and the plan guard still refuses any
# bucket whose measured cost exceeds its budget.
#
# HEAVY files: a file whose measured slowest mutant took at least
# MUTATION_HEAVY_MAX_SECONDS (default 45 s, near the 60 s timeout) runs the
# package's heaviest tests. Heavy files are isolated in their own bucket and
# measured with ONE worker: two concurrent heavy test processes multiply peak
# CPU/memory and starve each other into timeouts, and the evalharness bucket
# that packed three heavy files (benchmark.go, fidelity.go, longcontext.go)
# at 2 workers lost its hosted runner at ~4 minutes in 5 of 5 attempts while
# the same bucket completes locally. One worker halves the concurrent
# test-process load; isolation keeps a heavy file's mutants from sharing a
# job with other heavy work.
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
# The measured scope comes from ONE file, config/quality/mutation-scope.json:
# the baseline population (internal/router, internal/strategy,
# internal/compress/evalharness - the three packages the recorded
# 74.73% baseline was measured over) plus every package a widening
# added, each with the per-package census that widening measured. The
# plan, the combine and the ratchet all read that file, so the measured
# scope and the recorded census can never drift apart.
SCOPE="${MUTATION_SCOPE_FILE:-config/quality/mutation-scope.json}"
python3 - "$PER_MUTANTS" "$PER_FILES" "$BUDGET_FLOOR" "$WORKERS_LIGHT" "$DENSITY" "$COST" "$PLAN_OUT" "$GH_OUT" "$SCOPE" <<'PY'
import json, re, os, sys, math

per_mutants = int(sys.argv[1]); per_files = int(sys.argv[2]); budget_floor = int(sys.argv[3])
per_cost = int(os.environ.get("MUTATION_BUCKET_COST_SECONDS", "900"))
workers_light = int(sys.argv[4]); density_path = sys.argv[5]; cost_path = sys.argv[6]
plan_out = sys.argv[7]; gh_out = sys.argv[8]; scope_path = sys.argv[9]

# The measured scope comes from ONE file: config/quality/mutation-scope.json.
# It carries the baseline population (the three packages the 74.73%
# baseline was measured over) and every package a widening added, with
# the per-package census that widening measured.
if not os.path.exists(scope_path):
    sys.stderr.write("mutation plan: REFUSED - no scope file at %s\n" % scope_path)
    raise SystemExit(1)
with open(scope_path, encoding="utf-8") as f:
    scope = json.load(f)
packages = list(scope.get("baseline", {}).get("packages", []))
packages += [p for p in scope.get("packages", {}) if p not in packages]
if not packages:
    sys.stderr.write("mutation plan: REFUSED - %s lists no package\n" % scope_path)
    raise SystemExit(1)


def refuse(message):
    sys.stderr.write("mutation plan: REFUSED - %s\n" % message)
    raise SystemExit(1)


if not os.path.exists(density_path):
    refuse("density table %s does not exist; every source file must carry an explicit density (no median fill)" % density_path)
with open(density_path, encoding="utf-8") as f:
    density = json.load(f).get("files", {})
if not isinstance(density, dict):
    refuse("density table %s does not contain a 'files' object" % density_path)

# The measured per-file COST (seconds) table: the wall time the CI
# bucket logs of run 49303626107 spent on that file's mutants. A row
# is a PRICE only when it observed at least one mutant; a row with
# mutants_observed == 0 records the ABSENCE of a measurement (the
# log parser attributed no mutants to that file). A file with no price
# falls back to the WORST measured per-mutant cost in the WHOLE table
# times its mutant count, so an unmeasured file is never treated as
# free and never packs into a cheap bucket at a fantasy cost.
# The baseline scope's rows are keyed by bare file name (that is what
# the CI log parser produced). The widened packages' rows are keyed by
# PACKAGE PATH in "files_by_path", because two packages can hold a file
# with the same name (internal/router/tree.go and
# internal/strategytree/tree.go) and a basename-only lookup would then
# charge one package the other package's measured cost. The path-keyed
# rows are merged in LAST, so a path key always wins over a basename.
cost = {}
if os.path.exists(cost_path):
    with open(cost_path, encoding="utf-8") as f:
        cost_doc = json.load(f)
    cost = dict(cost_doc.get("files", {}))
    cost.update(cost_doc.get("files_by_path", {}))


def pkg_dir(pkg):
    # ./internal/router -> internal/router (the density table key form)
    return pkg.strip("./")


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

# HEAVY files: the cost table's slowest measured mutant for the file took
# at least HEAVY_MAX_SECONDS (near the 60 s per-mutant timeout), so its
# mutants run the package's heaviest tests. A heavy file is isolated in
# its own bucket and measured with ONE worker (see the header). A file
# with no measurement cannot be proven heavy and is not marked heavy; it
# is already isolated by the unpriced-file rule.
HEAVY_MAX_SECONDS = float(os.environ.get("MUTATION_HEAVY_MAX_SECONDS", "45"))


def cost_row(pkg, name):
    """The cost row for one file: the PATH key wins over the bare
    file name, so a widened package's tree.go never inherits the
    baseline scope's tree.go price (or its heaviness)."""
    return cost.get(pkg_dir(pkg) + "/" + name) or cost.get(name)


def is_heavy(pkg, name):
    row = cost_row(pkg, name)
    return bool(row) and int(row.get("mutants_observed") or 0) > 0 \
        and float(row.get("max_seconds") or 0.0) >= HEAVY_MAX_SECONDS


def measured_price(pkg, name):
    """The MEASURED price of one file from the cost table, or None
    when the table holds NO measurement for it: no row at all, or a row
    that observed no mutant (the log parser attributed no mutants to
    that file). A row that carries a non-zero total_seconds but no
    observed mutant is the ABSENCE of a measurement, not a price. The
    PATH key wins over the bare file name (see cost_row)."""
    row = cost_row(pkg, name)
    if not row:
        return None
    if int(row.get("mutants_observed") or 0) <= 0:
        return None
    total = row.get("total_seconds")
    if not total:
        return None
    return float(total)


def price_for(pkg, name, mutants):
    """(cost_seconds, priced, why) for one file.

    A file with density 0 is a KNOWN-zero file: its price is exactly
    0 (there are no mutants to run), and it is priced - it is not an
    unpriced guess. That is what lets it join a bucket with
    mutant-bearing files instead of being isolated on a worst-case
    guess. A file with a positive density takes its MEASURED price
    when the cost table observed at least one mutant for it, and the
    conservative worst-case floor otherwise."""
    if mutants == 0:
        return 0.0, True, "known-zero"
    measured = measured_price(pkg, name)
    if measured is not None:
        return measured, True, "measured"
    return WORST_PER_MUTANT * mutants, False, "worst-case"


def budget_for(cost_seconds, workers, mutants):
    """The measurement budget for one bucket: the maximum of
    - the MEASURED cost scaled by the worker count with a 2.5x margin,
    - the mutant-derived minimum: ceil(mutants / workers) * COST_PER_MUTANT_SECONDS,
    - the BUDGET_FLOOR.
    Capped at 19000 so it fits inside the 350-minute job timeout (21000s).
    The cap means the mutant-derived minimum is covered only up to 19000 s;
    a capped bucket relies on its measured cost, which the plan guard checks
    against the budget separately."""
    cost_scaled = int(cost_seconds * 2.5 / workers)
    mutant_min = math.ceil(mutants / workers) * COST_PER_MUTANT_SECONDS
    budget = max(budget_floor, cost_scaled, mutant_min)
    if budget > 19000:
        budget = 19000
    return budget


files_by_pkg = {}
for pkg in packages:
    d = pkg.strip("./")
    files_by_pkg[pkg] = sorted(f for f in os.listdir(d) if f.endswith(".go") and not f.endswith("_test.go"))

# The totality check: EVERY non-test source file of every measured
# package must have an explicit row in the density table. A missing
# row is refused outright - no median, no fallback - because the
# density table is the census that decides which files are zero.
missing = []
weights = {}
for pkg in packages:
    for f in files_by_pkg[pkg]:
        key = pkg_dir(pkg) + "/" + f
        if key not in density:
            missing.append(key)
            continue
        try:
            w = int(density[key])
        except (TypeError, ValueError):
            refuse("%s: density entry is not an integer: %r" % (key, density[key]))
        if w < 0:
            refuse("%s: negative mutant count %d" % (key, w))
        weights[key] = w
if missing:
    listed = ", ".join(missing[:20]) + (" ..." if len(missing) > 20 else "")
    refuse("%d source file(s) in scope are absent from %s; the plan refuses to guess a density "
           "(no median fill). Add an explicit row (0 when the file has no mutants): %s"
           % (len(missing), density_path, listed))

include = []
# The price of every planned file, with the mutant count it was priced
# with, kept per package so the guard below can check each price
# against the cost table it came from.
planned = {}
buckets_by_pkg = {}
prices_by_pkg = {}
for pkg in packages:
    d = pkg.strip("./")
    files = files_by_pkg[pkg]
    prices = {f: price_for(pkg, f, weights[d + "/" + f]) for f in files}
    prices_by_pkg[pkg] = prices
    for f in files:
        planned[(pkg, f)] = (prices[f][0], prices[f][1], weights[d + "/" + f])
    # Greedy packing in descending cost order; a bucket may hold at
    # most PER_COST_SECONDS of measured cost and at most per_mutants
    # mutants (the count bound keeps a cheap file's mutant count from
    # growing without limit). A file whose own cost exceeds the target
    # becomes a bucket of its own - a single file cannot be split
    # further. A file with NO measured price and a POSITIVE density is
    # never packed with another file either: its cost is a worst-case
    # GUESS, and a shared bucket blends that guess into a measured
    # budget (a heavy unpriced file lands next to cheap files and
    # blows the bucket's budget while the plan still claims to fit).
    # A file with density 0 is priced at 0 and is NOT subject to that
    # isolation: it is known to have no mutants, so it joins any
    # bucket with room, in its own package.
    pos = [f for f in files if weights[d + "/" + f] > 0]
    zeros = [f for f in files if weights[d + "/" + f] == 0]
    order = sorted(pos, key=lambda f: (-prices[f][0], f))
    buckets = []
    current = []
    current_cost = 0.0
    current_mutants = 0
    current_isolated = False
    for f in order:
        c, priced, _why = prices[f]
        w = weights[d + "/" + f]
        # An unpriced file (worst-case guess) and a HEAVY file (slowest
        # measured mutant near the timeout) are each isolated: neither
        # shares a bucket with another mutant-bearing file.
        isolated = (not priced) or is_heavy(pkg, f)
        if current and (current_isolated or isolated
                        or current_cost + c > per_cost
                        or current_mutants + w > per_mutants):
            buckets.append(current)
            current, current_cost, current_mutants = [], 0.0, 0
            current_isolated = False
        current.append(f)
        current_cost += c
        current_mutants += w
        if isolated:
            current_isolated = True
    if current:
        buckets.append(current)
    if not buckets:
        refuse("package %s has no mutant-bearing file; every bucket would sum to 0 mutants" % pkg)
    # Known-zero files join a bucket that also carries mutant-bearing
    # files of the same package. They are appended to the largest such
    # bucket (most mutants, then least cost) so the zero files stay
    # together and the bucket count does not grow. If every bucket in
    # the package is at the per-bucket caps, refuse rather than emit a
    # zero-mutant bucket or an over-cap one.
    for f in sorted(zeros):
        # A HEAVY bucket stays single-file: known-zero files never join
        # it, so the heavy file's job measures only its own mutants.
        candidates = [
            b for b in buckets
            if not any(is_heavy(pkg, g) for g in b)
            and sum(prices[g][0] for g in b) < per_cost
            and sum(weights[d + "/" + g] for g in b) < per_mutants
        ]
        if not candidates:
            refuse("cannot absorb known-zero file %s/%s: every bucket in %s is at the "
                   "per-bucket cost/mutant cap, and refusing rather than emitting a "
                   "zero-mutant bucket" % (d, f, pkg))
        target = max(candidates, key=lambda b: (
            sum(weights[d + "/" + g] for g in b),
            -sum(prices[g][0] for g in b),
        ))
        target.append(f)
    buckets_by_pkg[pkg] = buckets

for pkg in packages:
    buckets = sorted(buckets_by_pkg[pkg], key=lambda b: b[0])
    for i, bucket in enumerate(buckets):
        keys = [pkg.strip("./") + "/" + f for f in bucket]
        mutants = sum(weights[k] for k in keys)
        bucket_cost = sum(prices_by_pkg[pkg][f][0] for f in bucket)
        others = [f for f in files_by_pkg[pkg] if f not in bucket]
        # Worker count: light buckets run workers_light (2), the
        # condition the baseline measured under - the killed ->
        # timed-out losses in run 49263876937 were concentrated in the
        # only bucket that ran on four workers (19 of 21 in router.go),
        # because extra workers on a small hosted runner starve the
        # tests and push mutants into the 60 s timeout. A HEAVY bucket
        # runs ONE worker: its mutants run the package's heaviest
        # tests, and two concurrent heavy test processes multiply peak
        # CPU/memory - the evalharness bucket packing three heavy
        # files at 2 workers lost its runner at ~4 minutes in 5 of 5
        # attempts. One worker halves that concurrent load; the
        # bucket's budget formula scales with the worker count, so the
        # measurement still fits its budget.
        heavy_bucket = len(bucket) == 1 and is_heavy(pkg, bucket[0])
        workers = 1 if heavy_bucket else workers_light
        # The budget follows the MEASURED cost of the bucket with a 2.5x
        # margin, so a bucket is not cut short by its own budget
        # (subject to the 19000 s ceiling) and a cheap bucket does not
        # hold a runner for hours.
        budget = budget_for(bucket_cost, workers, mutants)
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
            # True when this bucket is one HEAVY file measured alone
            # with 1 worker (see the header); carried in the plan so
            # the budget test and reviewers can see the condition.
            "heavy": heavy_bucket,
            "budget": budget,
            # The measured (or, for an unpriced file, the conservative
            # worst-case) seconds of mutant work this bucket holds, so
            # the plan artifact carries its own cost next to the budget
            # it has to fit.
            "cost_seconds": round(bucket_cost, 3),
            "report": name,
        })

# The scope check: every source file of every measured package is in
# exactly one bucket. The identity of a file is its PACKAGE plus its
# name: two packages can hold a file with the same name
# (internal/router/tree.go and internal/strategytree/tree.go), and a
# name-only check would call that a duplicate.
seen = set()
for b in include:
    for f in b["bucket"].split(","):
        if (b["package"], f) in seen:
            raise SystemExit("mutation plan: %s/%s appears in two buckets" % (b["package"], f))
        seen.add((b["package"], f))
for pkg in packages:
    for f in files_by_pkg[pkg]:
        if (pkg, f) not in seen:
            raise SystemExit("mutation plan: %s/%s is in no bucket" % (pkg, f))

# The plan guard: the plan is published only when (a) every source
# file has an explicit density row (checked before planning, above),
# (b) no file with a POSITIVE density and no measured price shares a
# bucket with another file, (c) no bucket sums to 0 mutants - a
# known-zero file must sit in a bucket that also carries mutant-bearing
# files of its package, (d) no bucket costs more than its own
# budget, and (e) every HEAVY file is alone in its bucket (known-zero
# files included - a heavy bucket is single-file) and that bucket runs
# exactly 1 worker, while every non-heavy bucket runs workers_light.
# A plan that fails these checks is REFUSED (non-zero exit)
# instead of becoming a matrix whose buckets cannot fit their own
# budget.
errors = []
for job in include:
    pkg = job["package"]
    bucket_files = job["bucket"].split(",")
    keys = [pkg_dir(pkg) + "/" + f for f in bucket_files]
    bucket_mutants = sum(weights[k] for k in keys)
    if bucket_mutants == 0:
        errors.append("bucket %s sums to 0 mutants (known-zero files only); "
                      "a bucket must carry at least one mutant" % job["name"])
    for f in bucket_files:
        w = weights[pkg_dir(pkg) + "/" + f]
        if w == 0:
            # A known-zero file is priced at 0 by construction and is
            # allowed to share a bucket; it is not an unpriced guess.
            continue
        measured = measured_price(pkg, f)
        expected = measured if measured is not None else WORST_PER_MUTANT * w
        if abs(prices_by_pkg[pkg][f][0] - expected) > 1e-9:
            errors.append("%s/%s is planned at %.3fs but its price is %.3fs"
                          % (pkg, f, prices_by_pkg[pkg][f][0], expected))
        if measured is None and len(bucket_files) != 1:
            errors.append("%s has no measured price but shares bucket %s with "
                          "%d other file(s)" % (f, job["name"], len(bucket_files) - 1))
        if is_heavy(pkg, f) and len(bucket_files) != 1:
            errors.append("%s is HEAVY (slowest measured mutant >= %.0fs) but shares "
                          "bucket %s with %d other file(s); a heavy file is measured "
                          "alone" % (f, HEAVY_MAX_SECONDS, job["name"], len(bucket_files) - 1))
    heavy_bucket = len(bucket_files) == 1 and is_heavy(pkg, bucket_files[0])
    if heavy_bucket and job["workers"] != 1:
        errors.append("bucket %s is HEAVY but runs %d workers; a heavy bucket "
                      "runs exactly 1" % (job["name"], job["workers"]))
    if not heavy_bucket and job["workers"] != workers_light:
        errors.append("bucket %s is not heavy but runs %d workers; a light "
                      "bucket runs %d" % (job["name"], job["workers"], workers_light))
    if bool(job.get("heavy")) != heavy_bucket:
        errors.append("bucket %s carries heavy=%r but its contents say heavy=%r"
                      % (job["name"], job.get("heavy"), heavy_bucket))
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

# The plan report (stderr): the per-bucket allocation (id, files,
# mutant sum, budget, workers), the measured cost against the budget
# every bucket has to fit, and the totals.
sys.stderr.write("== mutation plan: per-bucket allocation ==\n")
sys.stderr.write("%-38s %-8s %-8s %-10s %-8s %s\n"
                 % ("bucket", "files", "mutants", "budget(s)", "workers", "contents"))
for job in include:
    sys.stderr.write("%-38s %-8d %-8d %-10d %-8d %s\n"
                     % (job["name"], len(job["bucket"].split(",")), job["mutants"],
                        job["budget"], job["workers"], job["bucket"]))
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
                            "measured" if measured_price(pkg, f) is not None else ("known-zero" if mutants == 0 else "worst-case (unpriced)")))
sys.stderr.write("plan guard: PASS - every source file has an explicit density row, "
                 "no bucket sums to 0 mutants, every unpriced mutant-bearing file is "
                 "alone in its bucket, every HEAVY file is alone at 1 worker, "
                 "no bucket costs more than its budget\n")

doc = {"include": include}
if plan_out:
    with open(plan_out, "w", encoding="utf-8") as f:
        json.dump(doc, f, indent=1)
if gh_out == "gh":
    print("matrix=" + json.dumps(doc))
else:
    print(json.dumps(doc))
PY
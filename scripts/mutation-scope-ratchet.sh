#!/usr/bin/env bash
# The per-package mutation ratchet (G43, lane C7).
#
# Usage: scripts/mutation-scope-ratchet.sh <combined-report>
#
# The recorded baseline in config/quality/quality-baseline.json was
# measured over ONE population: the three packages the baseline scope
# names. A widening adds packages to the MEASURED scope, and a package
# with a lower kill rate drags the GRAND TOTAL below the baseline - a
# comparison of two different populations, which measures nothing (and
# would make every widening look like a regression).
#
# So the ratchet compares LIKE WITH LIKE:
#   * the BASELINE population's aggregate rate against the recorded
#     baseline (74.73%), and
#   * every package a widening added against its OWN measured floor,
#     recorded in config/quality/mutation-scope.json.
#
# Three rules keep the record honest:
#   * a package the scope names but the run did not measure FAILS - a
#     missing package is a scope hole, not a pass, and
#   * the scope file's baseline floor must EQUAL the value in
#     config/quality/quality-baseline.json - the baseline file stays
#     untouched, and the scope file may not drift away from it, and
#   * the FLOORS themselves are checked against the ANCHOR COMMIT - the
#     base of the change - whose version of the scope file is not part
#     of the change (scripts/mutation-scope-anchor.py). A floor read out
#     of the file the change edits is self-referential: lowering the
#     floor in the same change that regresses the package would make
#     this gate pass. The anchor is what makes a lowered floor, a
#     removed package and a shrunken baseline population FAIL.
set -euo pipefail
cd "$(dirname "$0")/.."
REPORT="${1:?combined report path}"
SCOPE="${MUTATION_SCOPE_FILE:-config/quality/mutation-scope.json}"
QUALITY="${MUTATION_QUALITY_BASELINE:-config/quality/quality-baseline.json}"

# The floors the gate enforces come from the ANCHOR COMMIT, not from the
# file the change edits. The anchor is resolved from
# MUTATION_SCOPE_ANCHOR_COMMIT / MUTATION_SCOPE_ANCHOR_REF (the CI
# workflows set them and check out with fetch-depth: 0), then from
# GITHUB_BASE_REF, then from the merge-base with the default branch.
python3 scripts/mutation-scope-anchor.py --scope "$SCOPE" --quality "$QUALITY"
python3 - "$REPORT" "$SCOPE" "$QUALITY" <<'PY'
import json, os, sys
report_path, scope_path, quality_path = sys.argv[1], sys.argv[2], sys.argv[3]

scope = json.load(open(scope_path, encoding="utf-8"))
report = json.load(open(report_path, encoding="utf-8"))
census = report.get("packages")
if not census:
    print("mutation-scope: %s carries no per-package census - run scripts/mutation-combine.sh first" % report_path, file=sys.stderr)
    raise SystemExit(1)

baseline = scope["baseline"]
base_pkgs = [p.strip("./") for p in baseline["packages"]]
wide_pkgs = [p.strip("./") for p in scope.get("packages", {})]
missing = [p for p in base_pkgs + wide_pkgs if p not in census]
if missing:
    print("mutation-scope: %d package(s) of the measured scope were not measured: %s" % (len(missing), ", ".join(missing)), file=sys.stderr)
    raise SystemExit(1)
# The measured set and the declared set must be the SAME set: a run that
# measured a package the scope does not name is measuring outside the
# scope, and a scope that dropped a package is shrinking it. Either way
# the plan and the scope file must agree, package for package.
extra = [p for p in census if p not in set(base_pkgs + wide_pkgs)]
if extra:
    print("mutation-scope: %d package(s) were measured that the scope file does not name: %s" % (len(extra), ", ".join(sorted(extra))), file=sys.stderr)
    raise SystemExit(1)

failed = []
# The baseline file is the authority for the baseline metric; the scope
# file may not claim a different floor for the same population.
quality = json.load(open(quality_path, encoding="utf-8"))
metric = quality["metrics"]["mutation_killed_rate_percent"]
if not metric.get("measured") or metric.get("value") is None:
    print("mutation-scope: %s has no measured mutation_killed_rate_percent" % quality_path, file=sys.stderr)
    raise SystemExit(1)
if abs(float(metric["value"]) - float(baseline["floor_percent"])) > 1e-9:
    failed.append("the scope file's baseline floor %.2f%% does not match %s (%.2f%%) - the recorded baseline must not drift"
                  % (float(baseline["floor_percent"]), quality_path, float(metric["value"])))

print("mutation-scope: per-package ratchet")
print("  %-34s %8s %8s %8s %9s %9s" % ("package", "killed", "lived", "timeout", "rate", "floor"))
bk = sum(census[p]["killed"] for p in base_pkgs)
bl = sum(census[p]["lived"] for p in base_pkgs)
bt = sum(census[p]["timed_out"] for p in base_pkgs)
base_rate = 100.0 * bk / (bk + bl)
base_floor = float(baseline["floor_percent"])
print("  %-34s %8d %8d %8d %8.2f%% %8.2f%%" % ("BASELINE POPULATION", bk, bl, bt, base_rate, base_floor))
if base_rate < base_floor - 1e-9:
    failed.append("the baseline population's rate %.2f%% fell below the recorded baseline %.2f%%" % (base_rate, base_floor))
for pkg in scope.get("packages", {}):
    c = census[pkg.strip("./")]
    entry = scope["packages"][pkg]
    floor = float(entry["floor_percent"])
    rate = float(c["killed_rate_percent"])
    print("  %-34s %8d %8d %8d %8.2f%% %8.2f%%" % (pkg, c["killed"], c["lived"], c["timed_out"], rate, floor))
    if rate < floor - 1e-9:
        failed.append("%s rate %.2f%% fell below its recorded floor %.2f%%" % (pkg, rate, floor))
tk = sum(census[p]["killed"] for p in base_pkgs + wide_pkgs)
tl = sum(census[p]["lived"] for p in base_pkgs + wide_pkgs)
print("  %-34s %8d %8d %8s %8.2f%% %9s" % ("WHOLE MEASURED SCOPE", tk, tl, "-", 100.0 * tk / (tk + tl), "-"))
if failed:
    for f in failed:
        print("mutation-scope: FAIL - %s" % f, file=sys.stderr)
        print("::error title=mutation-scope::%s" % f)
    raise SystemExit(1)
print("mutation-scope: PASS - the baseline population is at or above its recorded baseline and every widened package is at or above its own measured floor")
PY

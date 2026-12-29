#!/usr/bin/env bash
# Combine the per-job mutation reports into the single killed rate the
# ratchet compares, and FAIL when any expected job is missing or any
# package's report is incomplete (a partial measurement must never read
# as a passing rate).
#
# Usage: scripts/mutation-combine.sh <reports-dir> <plan.json> <combined-out>
# Each job in the plan must have written mutation-report-<job name>.json;
# a missing report, a report whose files fall outside its job's bucket,
# or an empty report FAILS the combine.
set -euo pipefail
cd "$(dirname "$0")/.."
DIR="${1:?reports dir}"; PLAN="${2:?plan json}"; OUT="${3:?combined report path}"
python3 - "$DIR" "$PLAN" "$OUT" <<'PY'
import json, os, sys
d, plan_path, out = sys.argv[1], sys.argv[2], sys.argv[3]
plan = json.load(open(plan_path, encoding="utf-8"))["include"]
reports = {}
job_of = {}
for job in plan:
    name = "mutation-report-%s.json" % job["name"]
    path = os.path.join(d, name)
    if not os.path.exists(path):
        print("mutation-combine: job %s wrote no report (%s missing)" % (job["name"], name), file=sys.stderr)
        raise SystemExit(1)
    doc = json.load(open(path, encoding="utf-8"))
    if not isinstance(doc, dict) or not doc.get("files"):
        print("mutation-combine: %s carries no mutants — incomplete report" % name, file=sys.stderr)
        raise SystemExit(1)
    allowed = set(job.get("bucket", "").split(",")) if job.get("bucket") else None
    for f in doc["files"]:
        base = f["file_name"].split("/")[-1]
        if allowed is not None and base not in allowed:
            print("mutation-combine: %s lists %s which is outside its bucket" % (name, f["file_name"]), file=sys.stderr)
            raise SystemExit(1)
    reports[name] = doc
    job_of[name] = job
files = []
seen = {}
for name, doc in reports.items():
    pkg = job_of[name]["package"].strip("./")
    for f in doc["files"]:
        # The identity of a file is its PACKAGE plus its name: two
        # packages can hold a file with the same name
        # (internal/router/tree.go and internal/strategytree/tree.go),
        # and a name-only check would call that a duplicate.
        key = (pkg, f["file_name"].split("/")[-1])
        if key in seen:
            print("mutation-combine: %s/%s measured twice" % key, file=sys.stderr)
            raise SystemExit(1)
        seen[key] = True
        files.append(f)
# Every source file of every measured package is accounted for: either it
# produced mutants in ITS OWN job's report, or gremlins found no mutation
# there. The report carries the bare file name (gremlins does not repeat
# the package path), so the attribution is per JOB - the plan says which
# package each job measured, and a file name alone cannot.
unmutated = []
for name, doc in reports.items():
    job = job_of[name]
    pkg = job["package"]
    measured = set(f["file_name"].split("/")[-1] for f in doc["files"])
    for src in os.listdir(pkg):
        if not src.endswith(".go") or src.endswith("_test.go"):
            continue
        if job.get("bucket") and src not in set(job["bucket"].split(",")):
            continue
        if src not in measured:
            unmutated.append(pkg + "/" + src)
if unmutated:
    print("mutation-combine: %d source file(s) produced no mutant (gremlins found none there): %s" % (len(unmutated), ", ".join(unmutated[:5])), file=sys.stderr)
tot = {}
per_pkg = {}
for name, doc in reports.items():
    pkg = job_of[name]["package"].strip("./")
    for f in doc["files"]:
        for m in f["mutations"]:
            st = (m.get("status") or "?").upper()
            tot[st] = tot.get(st, 0) + 1
            per_pkg.setdefault(pkg, {}).setdefault(st, 0)
            per_pkg[pkg][st] += 1
print("mutation-combine: per-package mutant counts")
print("  %-34s %8s %8s %8s %8s %8s" % ("package", "killed", "lived", "timeout", "nocov", "noviable"))
census = {}
for pkg in sorted(per_pkg):
    c = per_pkg[pkg]
    print("  %-34s %8d %8d %8d %8d %8d" % (pkg, c.get("KILLED", 0), c.get("LIVED", 0), c.get("TIMED OUT", 0), c.get("NOT COVERED", 0), c.get("NOT VIABLE", 0)))
    k = c.get("KILLED", 0); l = c.get("LIVED", 0)
    census[pkg] = {
        "mutants": sum(c.values()),
        "killed": k,
        "lived": l,
        "timed_out": c.get("TIMED OUT", 0),
        "not_covered": c.get("NOT COVERED", 0),
        "not_viable": c.get("NOT VIABLE", 0),
        "killed_rate_percent": round(100.0 * k / (k + l), 2) if (k + l) else 0.0,
    }
print("  %-34s %8d %8d %8d %8d %8d" % ("TOTAL", tot.get("KILLED", 0), tot.get("LIVED", 0), tot.get("TIMED OUT", 0), tot.get("NOT COVERED", 0), tot.get("NOT VIABLE", 0)))
totals = {
    "mutants_killed": tot.get("KILLED", 0),
    "mutants_lived": tot.get("LIVED", 0),
    "mutants_not_viable": tot.get("NOT VIABLE", 0),
    "mutants_not_covered": tot.get("NOT COVERED", 0),
}
totals["mutants_total"] = totals["mutants_killed"] + totals["mutants_lived"] + totals["mutants_not_viable"]
if totals["mutants_killed"] + totals["mutants_lived"] == 0:
    print("mutation-combine: the combined run measured 0 killed and 0 lived", file=sys.stderr)
    raise SystemExit(1)
combined = dict(totals)
combined["files"] = files
combined["test_efficacy"] = 100.0 * totals["mutants_killed"] / (totals["mutants_killed"] + totals["mutants_lived"])
# The per-package census travels with the report: the ratchet compares
# the BASELINE population against the recorded baseline and every
# widened package against its own measured floor, so it needs the
# counts PER PACKAGE, not only the grand total.
combined["packages"] = census
json.dump(combined, open(out, "w", encoding="utf-8"), indent=1)
rate = combined["test_efficacy"]
print("mutation-combine: combined killed=%d lived=%d rate=%.2f%% over %d files from %d report(s)" % (totals["mutants_killed"], totals["mutants_lived"], rate, len(files), len(reports)))
PY

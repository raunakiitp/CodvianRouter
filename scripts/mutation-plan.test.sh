#!/usr/bin/env bash
# The mutation plan's own test: the plan must price a file the cost
# table observed NO mutant for with the conservative worst-case
# price, must keep that file out of a shared bucket, and must never
# emit a bucket that costs more than its own budget.
#
# A cost row with mutants_observed == 0 is the ABSENCE of a
# measurement - the log parser attributed no mutants to that file -
# and not a measured price of ~0. Treating it as a price put
# corpus.go and golden.go in ONE bucket costed at 0.002 s for 36
# mutants, and that bucket took the budget floor while its real cost
# could be minutes.
#
# Usage: bash scripts/mutation-plan.test.sh
# Exit: 0 when the plan holds, 1 otherwise.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

# The scratch directory is created BY python3 so the path is one the
# native python3 that writes the plan can read (a shell-only temp path
# is not portable between a POSIX shell and a native interpreter).
WORK="$(python3 -c 'import tempfile; print(tempfile.mkdtemp(prefix="mutation-plan-test-"))')"
cleanup() {
  python3 -c 'import shutil, sys; shutil.rmtree(sys.argv[1], ignore_errors=True)' "$WORK" 2>/dev/null
}
trap cleanup EXIT
PLAN="$WORK/plan.json"

# The plan itself refuses a plan whose prices are not justified by the
# cost table, so a refusal here is already a failure.
if ! bash scripts/mutation-plan.sh "$PLAN" >"$WORK/stdout" 2>"$WORK/stderr"; then
  echo "FAIL: the planner refused its own plan:" >&2
  cat "$WORK/stderr" >&2
  exit 1
fi

python3 - "$PLAN" config/quality/mutation-cost.json <<'PY'
import json, sys

plan = json.load(open(sys.argv[1], encoding="utf-8"))["include"]
cost = json.load(open(sys.argv[2], encoding="utf-8"))["files"]

# The conservative floor: the worst measured per-mutant cost in the
# table (the highest total_seconds/mutants_observed over the rows that
# observed at least one mutant).
per = [float(r.get("total_seconds") or 0.0) / int(r.get("mutants_observed") or 0)
       for r in cost.values() if int(r.get("mutants_observed") or 0)]
worst = max(per)

errors = []
for job in plan:
    if job["cost_seconds"] > job["budget"]:
        errors.append("bucket %s costs %.3fs, more than its own budget %ds"
                      % (job["name"], job["cost_seconds"], job["budget"]))

planned = {}
for job in plan:
    for f in job["bucket"].split(","):
        planned[f] = job

for name, row in sorted(cost.items()):
    if int(row.get("mutants_observed") or 0):
        continue  # a measured row: a real price, checked by the planner's guard
    if name not in planned:
        continue  # not a file of the measured scope
    job = planned[name]
    files = job["bucket"].split(",")
    if len(files) != 1:
        errors.append("%s observed no mutant (no measured price) but shares bucket "
                      "%s with %d other file(s)" % (name, job["name"], len(files) - 1))
    floor = worst * max(1, job["mutants"])
    if job["cost_seconds"] < floor - 1e-6:
        errors.append("%s observed no mutant but is planned at %.3fs, below the "
                      "conservative floor %.3fs" % (name, job["cost_seconds"], floor))

for e in errors:
    print("FAIL: %s" % e, file=sys.stderr)
raise SystemExit(1 if errors else 0)
PY
rc=$?
if [ "$rc" -ne 0 ]; then
  echo "FAIL: mutation plan price test"
  exit 1
fi

echo "PASS: mutation plan price test (a row that observed no mutant is priced with the conservative floor and kept out of a shared bucket; no bucket costs more than its budget)"
exit 0

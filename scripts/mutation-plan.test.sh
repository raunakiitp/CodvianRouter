#!/usr/bin/env bash
# The mutation plan's own test:
#   (a) a file the cost table observed NO mutant for (and a positive
#       density) is priced with the conservative worst-case price and
#       kept out of a shared bucket; no bucket costs more than its
#       own budget;
#   (b) a KNOWN-zero file (density 0) is packed into a bucket that
#       also carries mutant-bearing files of the same package, and no
#       emitted bucket sums to zero mutants;
#   (c) a source file absent from the density census refuses the plan
#       with a non-zero exit and no plan file;
#   (d) a HEAVY file (measured slowest mutant >= 45 s) is alone in its
#       bucket at 1 worker, and the evalharness package is split so
#       longcontext.go and fidelity.go are each measured alone (the
#       single packed evalharness bucket lost its hosted runner 5 of
#       5 times).
#
# A cost row with mutants_observed == 0 is the ABSENCE of a
# measurement - the log parser attributed no mutants to that file -
# and not a measured price of ~0. Treating it as a price put
# corpus.go and golden.go in ONE bucket costed at 0.002 s for 36
# mutants, and that bucket took the budget floor while its real cost
# could be minutes. A density 0 row is different: it is a measured
# "no mutants here", so the planner prices it at 0 and may share a
# bucket; it must never be median-filled or isolated on a guess.
#
# Usage: bash scripts/mutation-plan.test.sh
# Exit: 0 when the plan holds, 1 otherwise.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

# The scratch directory is relative to the repo root and removed by
# the trap. An absolute temp path is avoided: the planner is
# bash -> python3, and path conversion between the two can mangle an
# absolute Windows path in this environment.
WORK="$(mktemp -d "./mutation-plan-test.XXXXXX")" || exit 1
cleanup() {
  rm -rf "$WORK"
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

python3 - "$PLAN" config/quality/mutation-cost.json config/quality/mutation-density.json <<'PY'
import json, sys

plan = json.load(open(sys.argv[1], encoding="utf-8"))["include"]
cost = json.load(open(sys.argv[2], encoding="utf-8"))["files"]
density = json.load(open(sys.argv[3], encoding="utf-8"))["files"]

# A file with density 0 is a KNOWN-zero file: the planner prices it at
# 0 and allows it to share a bucket with mutant-bearing files. Only a
# POSITIVE-density file with no measured price must stay alone.
zero = {k.rsplit("/", 1)[-1] for k, v in density.items() if v == 0}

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
    if name in zero:
        continue  # known-zero: priced at 0 and allowed to share a bucket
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

# (i) Zero-density fixture: a known-zero file must be packed into a
# bucket that also contains mutant-bearing files of the same package,
# and no emitted bucket may sum to zero mutants.
ZERO_DENSITY="$WORK/zero-density.json"
if ! python3 - "$ZERO_DENSITY" <<'PY'
import json, sys

density = json.load(open('config/quality/mutation-density.json', encoding='utf-8'))['files']
zero_files = sorted(k for k, v in density.items() if v == 0)
if not zero_files:
    print('FAIL: the census has no known-zero file to fixture', file=sys.stderr)
    sys.exit(1)

# Pin the five known-zero source files at 0 in an otherwise complete
# census, so the fixture proves the planner absorbs them rather than
# isolating them or inventing mutants for them.
fixture = dict(density)
for f in ['internal/router/clock.go', 'internal/strategy/chainstate.go',
          'internal/strategy/reset.go',
          'internal/compress/evalharness/corpus.go',
          'internal/compress/evalharness/golden.go']:
    fixture[f] = 0
json.dump({'schema': 1, 'measured_on': 'fixture', 'source': 'zero-density fixture',
           'files': fixture}, open(sys.argv[1], 'w', encoding='utf-8'))
print('known-zero files: %d' % len(zero_files))
PY
then
  echo "FAIL: mutation plan zero-density fixture (could not build the census)"
  exit 1
fi

if ! MUTATION_DENSITY_FILE="$ZERO_DENSITY" bash scripts/mutation-plan.sh "$WORK/zero-plan.json" \
     >"$WORK/zero-out.txt" 2>"$WORK/zero-err.txt"; then
  echo "FAIL: the planner refused the zero-density fixture:" >&2
  cat "$WORK/zero-err.txt" >&2
  exit 1
fi

python3 - "$WORK/zero-plan.json" "$ZERO_DENSITY" <<'PY'
import json, sys

plan = json.load(open(sys.argv[1], encoding="utf-8"))["include"]
density = json.load(open(sys.argv[2], encoding="utf-8"))["files"]
base = {k.rsplit("/", 1)[-1]: v for k, v in density.items()}
zero_files = sorted(k for k, v in density.items() if v == 0)

errors = []
for job in plan:
    if job["mutants"] == 0:
        errors.append("bucket %s sums to 0 mutants" % job["name"])
    files = job["bucket"].split(",")
    for f in files:
        if base[f] == 0 and len(files) == 1:
            errors.append("known-zero %s is isolated in bucket %s" % (f, job["name"]))
        if base[f] == 0 and job["mutants"] == 0:
            errors.append("known-zero %s is in a zero-mutant bucket %s" % (f, job["name"]))
for f in zero_files:
    hits = [j for j in plan if f.rsplit("/", 1)[-1] in j["bucket"].split(",")]
    if len(hits) != 1:
        errors.append("known-zero %s appears in %d buckets" % (f, len(hits)))
    elif all(base[g] == 0 for g in hits[0]["bucket"].split(",")):
        errors.append("known-zero %s shares a bucket with no mutant-bearing file" % f)
if errors:
    print("FAIL: zero-density fixture")
    for e in errors:
        print("  " + e, file=sys.stderr)
    sys.exit(1)
print("PASS: zero-density fixture - %d buckets, no zero-mutant bucket, all %d known-zero files packed with mutant-bearing files"
      % (len(plan), len(zero_files)))
PY
rc=$?
if [ "$rc" -ne 0 ]; then
  echo "FAIL: mutation plan zero-density fixture"
  exit 1
fi

# (ii) Totality fixture: a source file absent from the census must
# refuse the plan with a non-zero exit and no plan file.
TOT_DENSITY="$WORK/totality-density.json"
if ! python3 - "$TOT_DENSITY" <<'PY'
import json, sys

density = json.load(open('config/quality/mutation-density.json', encoding='utf-8'))['files']
victim = 'internal/router/clock.go'
if victim not in density:
    print('FAIL: fixture victim %s is not in the census' % victim, file=sys.stderr)
    sys.exit(1)
del density[victim]
json.dump({'schema': 1, 'measured_on': 'fixture', 'source': 'totality fixture',
           'files': density}, open(sys.argv[1], 'w', encoding='utf-8'))
PY
then
  echo "FAIL: mutation plan totality fixture (could not build the census)"
  exit 1
fi

if MUTATION_DENSITY_FILE="$TOT_DENSITY" bash scripts/mutation-plan.sh "$WORK/totality-plan.json" \
     >"$WORK/tot-out.txt" 2>"$WORK/tot-err.txt"; then
  echo "FAIL: the planner emitted a plan although internal/router/clock.go is absent from the census" >&2
  exit 1
fi
if ! grep -q 'internal/router/clock.go' "$WORK/tot-err.txt"; then
  echo "FAIL: the refusal does not name the missing file internal/router/clock.go" >&2
  cat "$WORK/tot-err.txt" >&2
  exit 1
fi
if [ -e "$WORK/totality-plan.json" ]; then
  echo "FAIL: a plan file was written despite the refusal" >&2
  exit 1
fi
echo "PASS: totality fixture - refusal is non-zero, names internal/router/clock.go, and no plan file was written"

# (iii) Heavy fixture: every HEAVY file (cost row observed a mutant and
# its slowest measured mutant took >= 45 s) must be alone in its bucket
# at 1 worker with heavy=true; every other bucket runs 2 workers with
# heavy=false. The evalharness package must be split into at least 4
# buckets with longcontext.go and fidelity.go each alone.
python3 - "$PLAN" config/quality/mutation-cost.json config/quality/mutation-density.json <<'PY'
import json, sys

plan = json.load(open(sys.argv[1], encoding='utf-8'))['include']
cost = json.load(open(sys.argv[2], encoding='utf-8'))['files']
density = json.load(open(sys.argv[3], encoding='utf-8'))['files']

heavy = {name for name, row in cost.items()
         if int(row.get('mutants_observed') or 0) > 0
         and float(row.get('max_seconds') or 0.0) >= 45.0}
if not heavy:
    print('FAIL: heavy fixture - cost table has no heavy file to check', file=sys.stderr)
    sys.exit(1)

errors = []
for job in plan:
    files = job['bucket'].split(',')
    is_heavy = len(files) == 1 and files[0] in heavy
    if is_heavy:
        if job['workers'] != 1:
            errors.append('bucket %s is heavy (%s) but runs %d workers' % (job['name'], files[0], job['workers']))
        if job.get('heavy') is not True:
            errors.append('bucket %s is heavy but carries heavy=%r' % (job['name'], job.get('heavy')))
    else:
        if job['workers'] != 2:
            errors.append('bucket %s is not heavy but runs %d workers' % (job['name'], job['workers']))
        if job.get('heavy') is not False:
            errors.append('bucket %s is not heavy but carries heavy=%r' % (job['name'], job.get('heavy')))
    for f in files:
        if f in heavy and len(files) != 1:
            errors.append('heavy file %s shares bucket %s with %d other file(s)' % (f, job['name'], len(files) - 1))

evalharness = [j for j in plan if j['name'].startswith('internal-compress-evalharness-')]
if len(evalharness) < 4:
    errors.append('evalharness measured in %d bucket(s); heavy split requires at least 4' % len(evalharness))
for heavy_file in ('longcontext.go', 'fidelity.go', 'benchmark.go'):
    hits = [j for j in evalharness if heavy_file in j['bucket'].split(',')]
    if len(hits) != 1 or hits[0]['bucket'] != heavy_file or hits[0]['workers'] != 1:
        errors.append('%s is not alone at 1 worker in evalharness' % heavy_file)

if errors:
    for e in errors:
        print('FAIL: %s' % e, file=sys.stderr)
    sys.exit(1)
print('PASS: heavy fixture - %d heavy file(s) each alone at 1 worker; evalharness split into %d buckets'
      % (len(heavy), len(evalharness)))
PY
rc=$?
if [ "$rc" -ne 0 ]; then
  echo "FAIL: mutation plan heavy fixture"
  exit 1
fi

echo "PASS: mutation plan zero/totality/heavy regression tests (no zero-mutant bucket; a file absent from the census refuses the plan; heavy files isolated at 1 worker)"
exit 0
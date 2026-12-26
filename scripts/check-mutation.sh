#!/usr/bin/env bash
# G43 mutation gate.
#
# Runs gremlins (github.com/go-gremlins/gremlins) over the
# routing-critical packages — the SAME tool, packages and command as the
# G39 nightly mutation lane (scripts/mutation.sh) — and fails when the
# measured killed rate falls below the recorded baseline
# `mutation_killed_rate_percent` in config/quality/quality-baseline.json.
#
#   killed_rate_percent = 100 * killed / (killed + survived)
#
# Relationship to G39: the nightly workflow (nightly-mutation.yml) runs
# gremlins as an advisory nightly over docs/mutation-baseline.json; this
# gate is the PR-blocking job over config/quality/quality-baseline.json.
# Both invoke the identical command, so the two baselines are the same
# quantity and can be re-measured with either.
#
# Dependency: gremlins is NOT vendored. Install the pinned version with
#   go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0
# When the binary is absent the gate fails loudly with that hint rather
# than skipping (a skipped quality gate proves nothing). Set
# MUTATION_REPORT=<path> to reuse a gremlins JSON report, and
# GREMLINS_BIN=<path> to point at a non-PATH binary.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

# Scope: the full measured set - the router, the strategy family, the
# compression harness and every package a widening added. This is the
# set the baseline was measured over, and narrowing it would measure a
# different quantity than the recorded baseline (the ratchet would
# compare two different scopes).
#
# The package list comes from config/quality/mutation-scope.json - ONE
# file, read by the plan, the combine and both ratchets, so the
# measured scope and the recorded census can never drift apart. The
# planner (scripts/mutation-plan.sh) owns the list; this gate measures
# the scope the way the CI matrix measures it.
SCOPE_FILE="${MUTATION_SCOPE_FILE:-config/quality/mutation-scope.json}"
GREMLINS="${GREMLINS_BIN:-gremlins}"
WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
REPORT="${MUTATION_REPORT:-}"

if [ -z "$REPORT" ]; then
  if ! command -v "$GREMLINS" >/dev/null 2>&1; then
    echo "mutation: $GREMLINS not found — install the pinned version with:" >&2
    echo "  go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0" >&2
    exit 1
  fi
  # The SAME bucketed definition the CI matrix and the nightly use:
  # plan the measured scope into buckets, measure every bucket with the
  # shared bounded runner, then combine them. A single gremlins run over
  # the whole scope does not produce the per-package census the ratchet
  # reads - the census is what keeps the baseline comparison on its own
  # population, so the gate measures the same way it is measured in CI.
  #
  # Root cause of the previous runner death ("the hosted runner lost
  # communication with the server"): gremlins compiled every mutant in
  # parallel and starved the runner's CPU/memory. The fix is bounded
  # parallelism, not a smaller measurement: two workers, one compile at a
  # time per worker, and a per-mutant test timeout that fits a loaded
  # runner. Each bucket's budget is generous; when it IS exceeded the
  # gate FAILS with the reason - it is never downgraded to advisory.
  PLAN="$WORK/plan.json"
  bash scripts/mutation-plan.sh "$PLAN" > /dev/null
  JOBS="$(python3 -c 'import json,sys; [print(j["name"]+"\t"+j["package"]+"\t"+(j.get("exclude") or "")+"\t"+str(j.get("budget") or 5400)) for j in json.load(open(sys.argv[1]))["include"]]' "$PLAN")"
  while IFS=$'\t' read -r jname jpkg jexclude jbudget; do
    [ -n "$jname" ] || continue
    echo "mutation: measuring $jname ($jpkg)"
    MUTATION_BUDGET_SECONDS="${jbudget:-5400}" \
      bash scripts/mutation-package.sh "$WORK/mutation-report-$jname.json" "$jpkg" "$jexclude"
  done <<< "$JOBS"
  REPORT="$WORK/mutation-combined.json"
  bash scripts/mutation-combine.sh "$WORK" "$PLAN" "$REPORT"
elif [ ! -f "$REPORT" ]; then
  echo "mutation: MUTATION_REPORT=$REPORT does not exist" >&2
  exit 1
fi

if [ ! -s "$REPORT" ]; then
  echo "mutation: no gremlins report at $REPORT (the run did not complete)" >&2
  exit 1
fi

# First-run recording (the G39 pattern): when the baseline still marks this
# metric unmeasured there is nothing to compare against, so the FIRST
# MEASURED killed rate is recorded into the baseline and the run passes.
# That write is a deliberate, reviewable baseline update — never generated
# on a later run, when the metric is already measured.
BASELINE_STATE="$(python3 - "$BASELINE" <<'PY'
import json, sys
doc = json.load(open(sys.argv[1], encoding="utf-8"))
m = doc["metrics"]["mutation_killed_rate_percent"]
print("measured" if m.get("measured") and m.get("value") is not None else "unmeasured")
PY
)"

# Extract killed/survived by status wherever the field appears, so a minor
# gremlins format change cannot silently read as zeros.
#
# When the report carries the per-package census (the combined report the
# CI matrix produces), the counts are taken over the BASELINE POPULATION
# - the packages the recorded baseline was measured over. A widening adds
# packages to the measured scope; comparing the widened grand total with
# the baseline would compare two different populations, so the baseline
# comparison stays on its own population and every widened package is
# ratcheted separately (scripts/mutation-scope-ratchet.sh).
COUNTS="$(python3 - "$REPORT" "$SCOPE_FILE" <<'PY'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    doc = json.load(f)
census = doc.get("packages") if isinstance(doc, dict) else None
if census:
    base = []
    try:
        scope = json.load(open(sys.argv[2], encoding="utf-8"))
        base = [p.strip("./") for p in scope.get("baseline", {}).get("packages", [])]
    except Exception:
        base = []
    picked = {p: census[p] for p in base if p in census}
    if picked:
        counts = {}
        for row in picked.values():
            for key in ("killed", "lived", "timed_out", "not_viable", "not_covered"):
                counts[key] = counts.get(key, 0) + int(row.get(key) or 0)
        print(json.dumps(counts))
        raise SystemExit(0)
counts = {}
def walk(node):
    if isinstance(node, dict):
        for key in ("status", "Status", "result", "Result"):
            if key in node and isinstance(node[key], str):
                counts[node[key].upper()] = counts.get(node[key].upper(), 0) + 1
        for v in node.values():
            walk(v)
    elif isinstance(node, list):
        for v in node:
            walk(v)
walk(doc)
print(json.dumps({"killed": counts.get("KILLED", 0), "lived": counts.get("LIVED", 0)}))
PY
)"
RATE="$(python3 -c "
import json, sys
c = json.loads(sys.argv[1])
killed, survived = c['killed'], c['lived']
total = killed + survived
if total == 0:
    sys.exit('mutation: gremlins measured 0 killed and 0 survived — refusing to compare an empty run')
print(f'{100.0 * killed / total:.2f}')
" "$COUNTS")"

KILLED="$(python3 -c "import json,sys;print(json.loads(sys.argv[1])['killed'])" "$COUNTS")"
SURVIVED="$(python3 -c "import json,sys;print(json.loads(sys.argv[1])['lived'])" "$COUNTS")"
echo "mutation: killed=$KILLED lived=$SURVIVED killed_rate=${RATE}% (the BASELINE population's rate)"

if [ "$BASELINE_STATE" = "unmeasured" ]; then
  python3 - "$BASELINE" "$RATE" "$KILLED" "$SURVIVED" <<'PY'
import json, sys
path, rate, killed, survived = sys.argv[1], float(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4])
doc = json.load(open(path, encoding="utf-8"))
m = doc["metrics"]["mutation_killed_rate_percent"]
m["value"] = round(rate, 2)
m["measured"] = True
m.pop("reason", None)
doc["unmeasured"] = [k for k in doc.get("unmeasured", []) if k != "mutation_killed_rate_percent"]
with open(path, "w", encoding="utf-8") as f:
    json.dump(doc, f, indent=2)
    f.write("\n")
print(f"mutation: recorded the FIRST MEASURED killed rate {rate:.2f}% (killed={killed} survived={survived}) into {path}")
print("mutation: PASS — commit this deliberate baseline update so later runs ratchet against it")
PY
  exit 0
fi

printf '{"metrics":{"mutation_killed_rate_percent":%s}}\n' "$RATE" > "$MEASURED"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" mutation_killed_rate_percent
# Every package a widening added is ratcheted against its OWN measured
# floor: the baseline comparison above covers the baseline population
# only, and a widened package must not pass unchecked.
MUTATION_SCOPE_FILE="$SCOPE_FILE" bash "$SELF/mutation-scope-ratchet.sh" "$REPORT"
echo "mutation: PASS"

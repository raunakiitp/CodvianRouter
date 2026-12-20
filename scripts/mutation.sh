#!/usr/bin/env bash
# G39 nightly-mutation: mutation-testing gate for the routing-critical
# packages.
#
# Runs gremlins (github.com/go-gremlins/gremlins) over
# internal/router, internal/strategy and internal/compress/evalharness,
# writes a machine-readable run report, and enforces the recorded
# baseline in docs/mutation-baseline.json:
#
#   - First run (no baseline file): the measured killed/survived counts
#     are recorded into docs/mutation-baseline.json and the script
#     exits 0. The baseline is committed with its first MEASURED
#     values — never invented, never estimated.
#   - Later runs: exit non-zero only when the measured killed rate
#     (killed / (killed + survived)) falls BELOW the recorded baseline
#     rate. A better rate than the baseline passes; the baseline is
#     never silently rewritten — improving it is a deliberate commit.
#
# Env:
#   MUTATION_REPORT  path of the run report (default
#                    docs/mutation-report.json; the nightly workflow
#                    points this at its artifact directory)
#   GREMLINS_BIN     gremlins binary (default: gremlins on PATH)
#
# Note: the evalharness package lives at internal/compress/evalharness
# (not internal/evalharness) — the path below is the real one.

set -euo pipefail
cd "$(dirname "$0")/.."

# The measured scope comes from config/quality/mutation-scope.json (the
# baseline population plus every package a widening added) and the
# planner (scripts/mutation-plan.sh) owns the list; this script measures
# the scope the way the CI matrix measures it.
SCOPE_FILE="${MUTATION_SCOPE_FILE:-config/quality/mutation-scope.json}"
BASELINE=docs/mutation-baseline.json
REPORT="${MUTATION_REPORT:-docs/mutation-report.json}"
GREMLINS="${GREMLINS_BIN:-gremlins}"

if [ -z "${MUTATION_REPORT:-}" ] || [ ! -f "${MUTATION_REPORT:-}" ]; then
    if ! command -v "$GREMLINS" >/dev/null 2>&1; then
        echo "mutation: $GREMLINS not found — install with:" >&2
        echo "  go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0" >&2
        exit 1
    fi
fi

if [ -n "${MUTATION_REPORT:-}" ] && [ -f "${MUTATION_REPORT}" ]; then
    # A per-job matrix already measured the scope (the PR path and the
    # nightly both distribute the run); this invocation only compares
    # the combined report against the baseline.
    echo "mutation: comparing the supplied combined report $REPORT"
else
    # The SAME bounded measurement definition the PR matrix uses: plan
    # the full scope into buckets, measure each with the shared
    # per-job runner, then combine. No reduced scope, ever.
    WORK="$(mktemp -d)"
    trap 'rm -rf "$WORK"' EXIT
    PLAN="$WORK/plan.json"
    # The planner's contract is [plan-out.json] [gh]: the plan file is
    # its FIRST argument and "gh" (the GitHub Actions step-output form)
    # its second. This call used the bucket size first and the plan
    # path second, so the plan was written to a file named "12" and
    # $WORK/plan.json never existed - the python below that reads the
    # plan died, and the whole local (and nightly) measurement run went
    # red before a single mutant was measured. The local path wants the
    # PLAN FILE, not the workflow matrix form, so it passes no second
    # argument at all; every other knob (MUTATION_BUCKET_MUTANTS,
    # MUTATION_BUCKET_COST_SECONDS, MUTATION_BUCKET_FILES,
    # MUTATION_BUDGET_SECONDS, MUTATION_WORKERS, MUTATION_DENSITY_FILE,
    # MUTATION_COST_FILE, MUTATION_SCOPE_FILE) comes from the
    # environment, exactly as the planner reads it.
    bash scripts/mutation-plan.sh "$PLAN" > /dev/null
    JOBS="$(python3 -c 'import json,sys; [print(j["name"]+"\t"+j["package"]+"\t"+j.get("exclude","")) for j in json.load(open(sys.argv[1]))["include"]]' "$PLAN")"
    while IFS=$'\t' read -r jname jpkg jexclude; do
        [ -n "$jname" ] || continue
        echo "mutation: measuring $jname ($jpkg)"
        bash scripts/mutation-package.sh "$WORK/mutation-report-$jname.json" "$jpkg" "$jexclude"
    done <<< "$JOBS"
    bash scripts/mutation-combine.sh "$WORK" "$PLAN" "$REPORT"
fi

# Extract the killed/survived counts from gremlins' JSON report and
# compare against (or record) the baseline. python3 or python is
# present on the nightly runner and on every dev box this repo
# targets; if neither is, the script fails instead of guessing.
find_python() {
    if command -v python3 >/dev/null 2>&1; then
        command -v python3
    elif command -v python >/dev/null 2>&1; then
        command -v python
    else
        echo "" >&2
        echo "mutation: neither python3 nor python found — needed to read the gremlins report" >&2
        exit 1
    fi
}
PYBIN=$(find_python)
parse_counts() {
    "$PYBIN" - "$REPORT" "$SCOPE_FILE" <<'PY'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    doc = json.load(f)
# The recorded baseline was measured over the BASELINE POPULATION. A
# widening adds packages to the measured scope, and the grand total of
# the widened scope is a DIFFERENT population - comparing it with the
# baseline would measure nothing. So when the report carries the
# per-package census, the baseline comparison uses the baseline
# population's own counts; every widened package is ratcheted
# separately by scripts/mutation-scope-ratchet.sh.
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
        out = {"killed": 0, "lived": 0, "timed_out": 0, "not_viable": 0, "not_covered": 0}
        for row in picked.values():
            for key in out:
                out[key] += int(row.get(key) or 0)
        print(json.dumps(out))
        raise SystemExit(0)
counts = {}
def walk(node):
    # The report shape is a list (or dict) of mutant results; count by
    # status wherever the field is found, so minor format changes do
    # not silently read as zeros.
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
killed = counts.get("KILLED", 0)
lived = counts.get("LIVED", 0)
print(json.dumps({"killed": killed, "lived": lived,
                  "timed_out": counts.get("TIMED OUT", counts.get("TIMEDOUT", 0)),
                  "not_viable": counts.get("NOT VIABLE", counts.get("NOTVIABLE", 0)),
                  "not_covered": counts.get("NOT COVERED", counts.get("NOTCOVERED", 0))}))
PY
}

if [ ! -f "$BASELINE" ]; then
    echo "mutation: no baseline at $BASELINE — recording the FIRST MEASURED run"
    COUNTS=$(parse_counts)
    KILLED=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['killed'])" "$COUNTS")
    SURVIVED=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['lived'])" "$COUNTS")
    TOTAL=$((KILLED + SURVIVED))
    if [ "$TOTAL" -eq 0 ]; then
        echo "mutation: gremlins measured 0 killed and 0 survived — refusing to record an empty baseline" >&2
        exit 1
    fi
    python3 - "$BASELINE" "$KILLED" "$SURVIVED" <<'PY'
import json, sys, datetime
path, killed, survived = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
rate = 100.0 * killed / (killed + survived)
doc = {
    "schema": 1,
    "tool": "gremlins",
    "command": "scripts/mutation.sh — the bucketed matrix definition (mutation-plan.sh + mutation-package.sh + mutation-combine.sh): gremlins unleash --test-selection=true --timeout-max 60s --workers 2 per bucket, union of the measured scope",
    "packages": ["./internal/router", "./internal/strategy", "./internal/compress/evalharness"],
    "killed": killed,
    "survived": survived,
    "killed_rate_percent": round(rate, 2),
    "measured_at_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds"),
    "note": "First MEASURED run of scripts/mutation.sh (bucketed matrix definition). Re-measure before rewriting; the nightly gate fails only when the killed rate falls below this value.",
}
with open(path, "w", encoding="utf-8") as f:
    json.dump(doc, f, indent=2)
    f.write("\n")
print(f"mutation: baseline recorded: killed={killed} survived={survived} rate={rate:.2f}%")
PY
    exit 0
fi

COUNTS=$(parse_counts)
python3 - "$BASELINE" "$COUNTS" <<'PY'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    baseline = json.load(f)
counts = json.loads(sys.argv[2])
killed, survived = counts["killed"], counts["lived"]
total = killed + survived
if total == 0:
    print("mutation: run measured 0 killed and 0 survived — cannot compare, failing honestly", file=sys.stderr)
    raise SystemExit(1)
rate = 100.0 * killed / total
base_rate = float(baseline["killed_rate_percent"])
print(f"mutation: killed={killed} survived={survived} rate={rate:.2f}% | baseline killed={baseline['killed']} survived={baseline['survived']} rate={base_rate:.2f}%")
if rate < base_rate:
    print(f"mutation: FAIL — killed rate {rate:.2f}% fell below the recorded baseline {base_rate:.2f}%", file=sys.stderr)
    raise SystemExit(1)
print("mutation: PASS — killed rate is at or above the recorded baseline")
PY
# Every package a widening added is ratcheted against its OWN measured
# floor: the baseline comparison above covers the baseline population
# only, and a widened package must not pass unchecked.
MUTATION_SCOPE_FILE="$SCOPE_FILE" bash "$(dirname "$0")/mutation-scope-ratchet.sh" "$REPORT"

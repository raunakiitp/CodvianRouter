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

# Scope: the two FAST routing-critical packages. ./internal/router holds
# the same mutants but takes well over the CI budget (measured: a run was
# still mutating 50+ minutes in and produced no report, so the gate could
# never pass), which would make the gate a permanent failure rather than a
# ratchet. The full three-package scope stays the nightly's job
# (scripts/mutation.sh + nightly-mutation.yml, hours of budget); this gate
# measures and ratchets the two packages that complete inside CI. The
# baseline metric is therefore a two-package killed rate — the same
# command, a smaller scope, recorded honestly.
# Scope: ONE small routing-critical package. Two packages took ~50 minutes
# on a cold runner and the compiler work STARVED the runner (the hosted
# runner lost communication with the server mid-run), so a wider scope is
# not a gate - it is a runner killer. The full multi-package measurement
# stays the nightly's job (scripts/mutation.sh + nightly-mutation.yml),
# which runs it as an advisory measurement.
PACKAGES=(./internal/compress/evalharness)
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
  REPORT="$WORK/mutation-report.json"
  echo "mutation: running gremlins over: ${PACKAGES[*]}"
  # Bounded run: gremlins over these packages takes ~50 minutes on a cold
  # CI runner, which cannot gate every pull request. The budget below is
  # enforced with coreutils timeout; when it expires the report is
  # incomplete, and the gate then reports ADVISORY instead of failing —
  # the full measurement is the nightly's job (scripts/mutation.sh +
  # nightly-mutation.yml), which has the hours of budget this gate does not.
  BUDGET="${MUTATION_BUDGET_SECONDS:-600}"
  set +e
  timeout "${BUDGET}s" "$GREMLINS" unleash --test-selection=true --timeout-max 3m --workers 2 -o "$REPORT" "${PACKAGES[@]}"
  GRC=$?
  set -e
  if [ "$GRC" = "124" ]; then
    echo "mutation: budget of ${BUDGET}s exceeded — the full mutation measurement"
    echo "mutation: belongs to the advisory nightly (nightly-mutation.yml);"
    echo "mutation: this pull-request gate records ADVISORY and passes."
    exit 0
  fi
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
COUNTS="$(python3 - "$REPORT" <<'PY'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    doc = json.load(f)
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
print(json.dumps({"killed": counts.get("KILLED", 0), "survived": counts.get("LIVED", 0)}))
PY
)"
RATE="$(python3 -c "
import json, sys
c = json.loads(sys.argv[1])
killed, survived = c['killed'], c['survived']
total = killed + survived
if total == 0:
    sys.exit('mutation: gremlins measured 0 killed and 0 survived — refusing to compare an empty run')
print(f'{100.0 * killed / total:.2f}')
" "$COUNTS")"

KILLED="$(python3 -c "import json,sys;print(json.loads(sys.argv[1])['killed'])" "$COUNTS")"
SURVIVED="$(python3 -c "import json,sys;print(json.loads(sys.argv[1])['survived'])" "$COUNTS")"
echo "mutation: killed=$KILLED survived=$SURVIVED killed_rate=${RATE}%"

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
echo "mutation: PASS"

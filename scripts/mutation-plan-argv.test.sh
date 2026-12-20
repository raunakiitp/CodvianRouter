#!/usr/bin/env bash
# The local mutation measurement path's PLANNER INVOCATION contract.
#
# scripts/mutation-plan.sh takes the plan file as its FIRST argument and
# the GitHub Actions output form ("gh") as its SECOND:
#
#   Usage: scripts/mutation-plan.sh [plan-out.json] [gh]
#
# scripts/mutation.sh called it with the bucket size first and the plan
# path second, so the plan was written to a file named "12" and
# $WORK/plan.json never existed: the very next step - the python that
# reads the plan - died, and the whole local (and nightly) mutation run
# went red before a single mutant was measured.
#
# This test runs the REAL scripts/mutation.sh (copied byte for byte into
# a sandbox) against a planner stub that records the argv it was called
# with and writes the plan exactly where the planner's contract says the
# plan goes - its FIRST argument. It asserts:
#
#   1. the planner's FIRST argument is the plan path, and the plan file
#      is there and parses as JSON,
#   2. the planner was NOT asked for the "gh" matrix form (the local
#      path wants the plan file, not the workflow step output),
#   3. the plan the COMBINE step receives is that same plan file.
#
# The stub planner is the honest shape of the real one: it writes the
# plan to $1 and prints the GitHub Actions form only when $2 is "gh".
# A stub that wrote the plan anywhere else would hide the very defect
# this test looks for.
#
# Usage: bash scripts/mutation-plan-argv.test.sh
# Exit: 0 when the invocation holds, 1 otherwise.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

fails=0
ok()  { echo "PASS: $1"; }
bad() { echo "FAIL: $1"; fails=$((fails + 1)); }

# --- the contract the invocation has to match ------------------------------
# The real planner states its own contract in its usage line; the first
# optional argument is the plan file, the second one is "gh". When the
# planner's contract changes, this test says so instead of guessing.
USAGE="$(grep -m1 '^# Usage: scripts/mutation-plan.sh' scripts/mutation-plan.sh || true)"
case "$USAGE" in
  *"plan-out.json"*"gh"*) ok "the planner's own usage line states [plan-out.json] [gh]" ;;
  *) bad "the planner's usage line does not state [plan-out.json] [gh] (got: $USAGE)" ;;
esac

# --- the sandbox ----------------------------------------------------------
# The scratch directory is created BY python3 so the path is one the
# native python3 that reads the plan can open (a shell-only temp path
# is not portable between a POSIX shell and a native interpreter).
SANDBOX="$(python3 -c 'import tempfile; print(tempfile.mkdtemp(prefix="mutation-plan-argv-test-"))')"
cleanup() {
  python3 -c 'import shutil, sys; shutil.rmtree(sys.argv[1], ignore_errors=True)' "$SANDBOX" 2>/dev/null
}
trap cleanup EXIT
mkdir -p "$SANDBOX/scripts" "$SANDBOX/bin" "$SANDBOX/docs" "$SANDBOX/tmp"

# The REAL script under test, byte for byte.
cp scripts/mutation.sh "$SANDBOX/scripts/mutation.sh" || exit 2

ARGV_FILE="$SANDBOX/planner-argv.txt"
COMBINE_PLAN_FILE="$SANDBOX/combine-plan.txt"
COMBINE_VERIFIED_FILE="$SANDBOX/combine-verified-plan.txt"
PLAN_COPY="$SANDBOX/plan-written-by-the-planner.json"
export MUTATION_TEST_PLANNER_ARGV="$ARGV_FILE"
export MUTATION_TEST_COMBINE_PLAN="$COMBINE_PLAN_FILE"
export MUTATION_TEST_COMBINE_VERIFIED="$COMBINE_VERIFIED_FILE"
export MUTATION_TEST_PLAN_COPY="$PLAN_COPY"

# The planner STUB: records its argv, writes the plan to its FIRST
# argument, prints the GitHub Actions form only when asked for it.
# It also keeps a copy of the plan it wrote, because the work
# directory of the run is removed when the run ends and the test has
# to be able to look at the plan the run actually produced.
cat > "$SANDBOX/scripts/mutation-plan.sh" <<'PLANNER_STUB'
#!/usr/bin/env bash
set -uo pipefail
ARGV_FILE="${MUTATION_TEST_PLANNER_ARGV:-}"
if [ -n "$ARGV_FILE" ]; then
  : > "$ARGV_FILE"
  for a in "$@"; do printf '%s\n' "$a" >> "$ARGV_FILE"; done
fi
PLAN_OUT="${1:-}"
if [ -z "$PLAN_OUT" ]; then
  echo "planner stub: called without a plan-out argument" >&2
  exit 1
fi
cat > "$PLAN_OUT" <<'PLAN_JSON'
{"include": [{"name": "stub-bucket-0", "package": "./internal/router", "bucket": "router.go", "exclude": "(?:^|/)other.go$", "mutants": 1, "workers": 2, "budget": 2700, "cost_seconds": 1.0, "report": "stub-bucket-0"}]}
PLAN_JSON
if [ -n "${MUTATION_TEST_PLAN_COPY:-}" ]; then
  cp "$PLAN_OUT" "$MUTATION_TEST_PLAN_COPY"
fi
if [ "${2:-}" = "gh" ]; then
  echo 'matrix={"include": []}'
else
  cat "$PLAN_OUT"
fi
PLANNER_STUB

# The measurement STUB: one bounded job, one report.
cat > "$SANDBOX/scripts/mutation-package.sh" <<'PACKAGE_STUB'
#!/usr/bin/env bash
set -uo pipefail
REPORT="${1:?report path}"
cat > "$REPORT" <<'REPORT_JSON'
{"files": [{"file_name": "internal/router/router.go", "mutations": []}]}
REPORT_JSON
exit 0
PACKAGE_STUB

# The combine STUB: it records the plan path it was handed, refuses a
# plan that is missing, unparsable or empty, and writes the combined
# report the caller compares against the baseline.
cat > "$SANDBOX/scripts/mutation-combine.sh" <<'COMBINE_STUB'
#!/usr/bin/env bash
set -uo pipefail
DIR="${1:?reports dir}"; PLAN="${2:?plan json}"; OUT="${3:?combined report path}"
if [ -n "${MUTATION_TEST_COMBINE_PLAN:-}" ]; then
  printf '%s\n' "$PLAN" > "$MUTATION_TEST_COMBINE_PLAN"
fi
[ -f "$PLAN" ] || { echo "combine stub: no plan at $PLAN" >&2; exit 1; }
python3 - "$PLAN" <<'PLAN_CHECK' || exit 1
import json, sys
doc = json.load(open(sys.argv[1], encoding="utf-8"))
inc = doc["include"]
if not inc:
    raise SystemExit("the plan holds no bucket")
for job in inc:
    for key in ("name", "package", "exclude"):
        if key not in job:
            raise SystemExit("bucket %r has no %s" % (job.get("name"), key))
PLAN_CHECK
if [ -n "${MUTATION_TEST_COMBINE_VERIFIED:-}" ]; then
  printf '%s\n' "$PLAN" >> "$MUTATION_TEST_COMBINE_VERIFIED"
fi
cat > "$OUT" <<'COMBINED_JSON'
{"mutants_killed": 1, "mutants_lived": 0, "mutants_not_viable": 0, "mutants_not_covered": 0, "mutants_total": 1, "files": [{"file_name": "internal/router/router.go", "mutations": [{"status": "KILLED"}]}], "test_efficacy": 100.0}
COMBINED_JSON
exit 0
COMBINE_STUB

# The measurement binary the script looks for before it plans anything.
cat > "$SANDBOX/bin/gremlins" <<'GREMLINS_STUB'
#!/usr/bin/env bash
exit 0
GREMLINS_STUB
chmod +x "$SANDBOX/bin/gremlins"

# --- the run --------------------------------------------------------------
# TMPDIR points INSIDE the sandbox and is a native path, so the mktemp
# inside scripts/mutation.sh hands the script a work directory the
# native python3 that reads the plan can open.
TMPDIR="$SANDBOX/tmp" export TMPDIR
GREMLINS_BIN="$SANDBOX/bin/gremlins" export GREMLINS_BIN

SCRIPT_RC=0
bash "$SANDBOX/scripts/mutation.sh" > "$SANDBOX/run.log" 2>&1 || SCRIPT_RC=$?

if [ "$SCRIPT_RC" -eq 0 ]; then
  ok "the local measurement path runs end to end (exit 0)"
else
  bad "the local measurement path dies (exit $SCRIPT_RC); the run log follows:"
  sed 's/^/    | /' "$SANDBOX/run.log"
fi

# --- the planner's argv ---------------------------------------------------
if [ -f "$ARGV_FILE" ]; then
  ARGC="$(wc -l < "$ARGV_FILE" | tr -d ' ')"
  PLAN_ARG="$(sed -n '1p' "$ARGV_FILE")"
  SECOND_ARG="$(sed -n '2p' "$ARGV_FILE")"
else
  ARGC=0
  PLAN_ARG=""
  SECOND_ARG=""
  bad "the planner was never called"
fi

if [ "$ARGC" -eq 1 ]; then
  ok "the planner was called with exactly one argument (the plan path)"
elif [ "$ARGC" -eq 0 ]; then
  bad "the planner was never called"
else
  bad "the planner was called with $ARGC argument(s); the local path passes the plan file and nothing else"
fi

# The FIRST argument must be the PLAN PATH: a path that ends in the
# plan file name. The old shape passed the bucket size here ("12"),
# which is neither a path nor the plan the next step reads.
case "$PLAN_ARG" in
  */plan.json)
    ok "the planner's first argument is the plan path ($PLAN_ARG)" ;;
  "")
    bad "the planner's first argument is empty" ;;
  *)
    bad "the planner's first argument is not the plan path (got '$PLAN_ARG')" ;;
esac

# The plan the planner wrote. The run removes its work directory when
# it ends, so the stub kept a copy of the plan it wrote; the copy is
# the plan the run produced.
if [ -f "$PLAN_COPY" ]; then
  ok "the planner wrote the plan to the path it was given"
  if python3 -c 'import json,sys; d=json.load(open(sys.argv[1],encoding="utf-8")); sys.exit(0 if d.get("include") else 1)' "$PLAN_COPY" 2>/dev/null; then
    ok "the plan the planner wrote parses as JSON and holds buckets"
  else
    bad "the plan the planner wrote does not parse as JSON with buckets"
  fi
else
  bad "no plan file exists at the path the planner was given"
fi

# The local path wants the PLAN FILE, not the workflow step output.
if [ "$SECOND_ARG" = "gh" ]; then
  bad "the planner was asked for the 'gh' matrix form by the local path"
else
  ok "the local path did not ask the planner for the 'gh' matrix form"
fi

# --- the combine step -----------------------------------------------------
if [ -f "$COMBINE_PLAN_FILE" ]; then
  COMBINE_PLAN="$(cat "$COMBINE_PLAN_FILE")"
  if [ "$COMBINE_PLAN" = "$PLAN_ARG" ]; then
    ok "the combine step received the plan the planner wrote ($COMBINE_PLAN)"
  else
    bad "the combine step received '$COMBINE_PLAN', not the plan the planner wrote"
  fi
  # The combine step refuses a plan that is missing, unparsable or
  # empty; it recorded the plan only after it had read it.
  if [ -f "$COMBINE_VERIFIED_FILE" ] && grep -Fxq "$COMBINE_PLAN" "$COMBINE_VERIFIED_FILE"; then
    ok "the combine step read a real plan (it refuses a missing or empty one)"
  else
    bad "the combine step did not read a real plan"
  fi
else
  bad "the combine step never ran (no plan was handed to it)"
fi

echo
if [ "$fails" -eq 0 ]; then
  echo "PASS: mutation plan invocation test (the planner gets the plan path first, the local path never asks for the gh matrix form, and the combine step consumes that plan)"
  exit 0
fi
echo "FAIL: mutation plan invocation test ($fails assertion(s) failed)"
exit 1

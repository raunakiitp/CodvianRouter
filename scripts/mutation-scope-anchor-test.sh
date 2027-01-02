#!/usr/bin/env bash
# The proofs that the mutation scope's floors are anchored (G43, lane C7).
#
# Usage: scripts/mutation-scope-anchor-test.sh
#
# The floors live in config/quality/mutation-scope.json - the file the
# change also edits. A gate that reads a floor out of that file is
# self-referential: lowering the floor in the same change that regresses
# the package makes the gate pass. The gate is anchored to the ANCHOR
# COMMIT - the base of the change - instead, so:
#
#   * a package's floor may not be lowered            -> FAIL
#   * the scope file's baseline floor may not be
#     lowered                                          -> FAIL
#   * the scope floor AND the quality baseline file's
#     value may not be lowered together                -> FAIL
#   * a package may not be removed from the measured
#     scope (the scope may widen, it may not shrink)  -> FAIL
#   * a new package with its own first measured floor  -> PASS
#   * a genuine per-package regression below the floor  -> FAIL
#   * a push/schedule event anchoring the change to itself -> FAIL
#     (the guard steps back to the commit before the change)
#
# Every case runs in a throwaway git repository whose ANCHOR COMMIT holds
# the scope file with the real floors, so the anchor is a commit the
# change does not contain. The gate's exit code is printed for every
# case; the harness itself fails when a case does not behave as it must.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
REPO="$WORK/repo"
mkdir -p "$REPO/config/quality" "$REPO/docs" "$REPO/scripts"
cp config/quality/mutation-scope.json "$REPO/config/quality/mutation-scope.json"
cp config/quality/quality-baseline.json "$REPO/config/quality/quality-baseline.json"
cp docs/mutation-baseline.json "$REPO/docs/mutation-baseline.json"
cp scripts/mutation-scope-anchor.py scripts/mutation-scope-ratchet.sh "$REPO/scripts/"
cd "$REPO"
git init -q .
git config user.email "yadavraunak2004@gmail.com"
git config user.name "Raunak yadav"
git add config docs scripts
git commit -qm "anchor: the measured scope with its floors"
ANCHOR="$(git rev-parse HEAD)"
# The change under test is a SECOND commit, so HEAD is never the anchor
# commit itself - exactly the shape a pull request (and a push) has.
git commit -q --allow-empty -m "change: the commit under test"

# The packages the scope names must exist in the tree (the anchor guard
# checks that), so the fixture has their directories.
python3 - <<'PY'
import json, os
scope = json.load(open("config/quality/mutation-scope.json", encoding="utf-8"))
for pkg in list(scope["baseline"]["packages"]) + list(scope.get("packages", {})):
    os.makedirs(pkg.strip("./"), exist_ok=True)
PY

# The combined report the ratchet reads: the recorded census of exactly
# the packages the scope file declares. An optional argument names the
# package whose measurement is genuinely regressed (half of its mutants
# live) - the report, not the record, is what changes.
build_report() {
  python3 - "${1:-}" <<'PY'
import json, sys
scope = json.load(open("config/quality/mutation-scope.json", encoding="utf-8"))
keys = ("mutants", "killed", "lived", "timed_out", "not_covered", "not_viable",
        "killed_rate_percent")
census = {}
for pkg, entry in scope["baseline"]["census"].items():
    census[pkg] = {k: entry[k] for k in keys}
for key, entry in scope.get("packages", {}).items():
    census[key.strip("./")] = {k: entry[k] for k in keys}
target = sys.argv[1] if len(sys.argv) > 1 else ""
if target:
    row = census[target]
    total = int(row["killed"]) + int(row["lived"])
    row["killed"] = total // 2
    row["lived"] = total - row["killed"]
    row["killed_rate_percent"] = round(100.0 * row["killed"] / total, 2)
json.dump({"packages": census}, open("report.json", "w", encoding="utf-8"), indent=1)
PY
}

# run_case <name> <expected exit code> <gate command...>
FAILED=0
run_case() {
  local name="$1"; shift
  local expected="$1"; shift
  git checkout -q -- config docs
  "$@"
  build_report "${REGRESS_PKG:-}"
  local out rc
  out="$(MUTATION_SCOPE_ANCHOR_COMMIT="$ANCHOR" bash scripts/mutation-scope-ratchet.sh report.json 2>&1)"
  rc=$?
  echo "=== $name ==="
  # Defang workflow commands in the captured fixture output: the
  # deliberately-failing cases make the real gate print ::error /
  # ::notice annotations, and re-echoing them verbatim turns fixture
  # noise into check-run annotations indistinguishable from a real
  # failure. The exit code above is the assertion; the text stays
  # readable with a space after the colons.
  echo "$out" | sed -e 's/^/  /' -e 's/::\(error\|warning\|notice\)/:: \1/g'
  echo "exit=$rc (expected $expected)"
  if [ "$rc" != "$expected" ]; then
    echo "  !! the case did not behave as it must"
    FAILED=$((FAILED + 1))
  fi
  echo ""
}

# 1. The honest scope passes.
run_case "case 1: the honest scope" 0 true

# 2. A package's floor is lowered -> FAIL.
lower_package_floor() {
  python3 - <<'PY'
import json
path = "config/quality/mutation-scope.json"
doc = json.load(open(path, encoding="utf-8"))
doc["packages"]["./internal/degrade"]["floor_percent"] = 10.0
json.dump(doc, open(path, "w", encoding="utf-8"), indent=2)
PY
}
run_case "case 2: a package's floor lowered (80.71% -> 10.00%)" 1 lower_package_floor

# 3. The scope file's baseline floor is lowered -> FAIL.
lower_scope_floor() {
  python3 - <<'PY'
import json
path = "config/quality/mutation-scope.json"
doc = json.load(open(path, encoding="utf-8"))
doc["baseline"]["floor_percent"] = 10.0
json.dump(doc, open(path, "w", encoding="utf-8"), indent=2)
PY
}
run_case "case 3: the scope file's baseline floor lowered (74.73% -> 10.00%)" 1 lower_scope_floor

# 4. The scope floor AND the quality baseline file's value are lowered
#    together -> FAIL (the anchor still holds 74.73%).
lower_both_floors() {
  python3 - <<'PY'
import json
scope_path = "config/quality/mutation-scope.json"
doc = json.load(open(scope_path, encoding="utf-8"))
doc["baseline"]["floor_percent"] = 10.0
json.dump(doc, open(scope_path, "w", encoding="utf-8"), indent=2)
quality_path = "config/quality/quality-baseline.json"
q = json.load(open(quality_path, encoding="utf-8"))
q["metrics"]["mutation_killed_rate_percent"]["value"] = 10.0
json.dump(q, open(quality_path, "w", encoding="utf-8"), indent=2)
PY
}
run_case "case 4: the scope floor AND quality-baseline.json's value lowered together" 1 lower_both_floors

# 5. A package is removed from the measured scope -> FAIL (the scope may
#    widen, it may not shrink).
remove_package() {
  python3 - <<'PY'
import json
path = "config/quality/mutation-scope.json"
doc = json.load(open(path, encoding="utf-8"))
doc["packages"].pop("./internal/degrade", None)
json.dump(doc, open(path, "w", encoding="utf-8"), indent=2)
PY
}
run_case "case 5: a package removed from the scope file" 1 remove_package

# 6. A new package with its own first measured floor -> PASS.
add_package() {
  python3 - <<'PY'
import json, os
os.makedirs("internal/widened", exist_ok=True)
path = "config/quality/mutation-scope.json"
doc = json.load(open(path, encoding="utf-8"))
doc["packages"]["./internal/widened"] = {
    "mutants": 100, "killed": 90, "lived": 10, "timed_out": 0,
    "not_covered": 0, "not_viable": 0, "killed_rate_percent": 90.0,
    "files": {}, "floor_percent": 90.0,
}
json.dump(doc, open(path, "w", encoding="utf-8"), indent=2)
PY
}
run_case "case 6: a new package added with its own floor" 0 add_package

# 7. A genuine per-package regression below the floor -> FAIL. The
#    measurement regresses; the record stays honest.
REGRESS_PKG="internal/degrade"
run_case "case 7: a genuine per-package regression below the floor" 1 true
unset REGRESS_PKG

# 8-10. Push and schedule events have no pull-request base. The
# workflows pass github.event.before (empty on a schedule, all-zero on
# a branch-creating push), and the merge-base of a pushed default
# branch with itself is HEAD - the change anchoring ITSELF. The guard
# must step back to the commit before the change instead.
run_push_case() {
  local name="$1"; shift
  local expected="$1"; shift
  local anchor_env="$1"; shift
  build_report ""
  local out rc
  out="$(MUTATION_SCOPE_ANCHOR_COMMIT="$anchor_env" MUTATION_SCOPE_ANCHOR_REF="" bash scripts/mutation-scope-ratchet.sh report.json 2>&1)"
  rc=$?
  echo "=== $name ==="
  # Defang workflow commands in the captured fixture output: the
  # deliberately-failing cases make the real gate print ::error /
  # ::notice annotations, and re-echoing them verbatim turns fixture
  # noise into check-run annotations indistinguishable from a real
  # failure. The exit code above is the assertion; the text stays
  # readable with a space after the colons.
  echo "$out" | sed -e 's/^/  /' -e 's/::\(error\|warning\|notice\)/:: \1/g'
  echo "exit=$rc (expected $expected)"
  if [ "$rc" != "$expected" ]; then
    echo "  !! the case did not behave as it must"
    FAILED=$((FAILED + 1))
  fi
  echo ""
}

# 8. A lowered floor COMMITTED and pushed: no base, no before, and
#    origin/main is HEAD itself. Anchoring to HEAD would pass; the
#    guard must anchor to the commit before the change and FAIL.
lower_package_floor
git add config
git commit -qm "push: a lowered floor, committed"
git update-ref refs/remotes/origin/main HEAD
run_push_case "case 8: push event, lowered floor committed (self-anchor refused)" 1 ""
git reset -q --hard HEAD^1

# 9. The same push shape with honest floors -> PASS (the commit before
#    the change holds the same floors).
git commit -q --allow-empty -m "push: an honest change"
git update-ref refs/remotes/origin/main HEAD
run_push_case "case 9: push event, honest floors" 0 ""
git reset -q --hard HEAD^1

# 10. A branch-creating push passes an all-zero before: it names no
#     commit and must fall through to the commit before the change.
lower_package_floor
git add config
git commit -qm "push: a lowered floor on a new branch"
git update-ref refs/remotes/origin/main HEAD
run_push_case "case 10: all-zero before falls through" 1 "0000000000000000000000000000000000000000"
git reset -q --hard HEAD^1

echo "=================================================================="
if [ "$FAILED" -ne 0 ]; then
  echo "mutation-anchor-test: FAIL - $FAILED case(s) did not behave as they must"
  exit 1
fi
echo "mutation-anchor-test: PASS - every case behaved as it must"

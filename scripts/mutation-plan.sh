#!/usr/bin/env bash
# Mutation matrix plan: the FULL measured scope (internal/router,
# internal/strategy, internal/compress/evalharness) split into jobs that
# can each finish inside a hosted runner, WITHOUT reducing the scope.
#
# One package per job where the package is small; a large package is
# split by FILE GROUPS: each bucket runs the package with every other
# bucket's source files excluded (gremlins --exclude-files), so the
# union of the buckets is exactly the package's source set — same total
# scope, more jobs.
#
# Usage: scripts/mutation-plan.sh [files-per-bucket] [plan-out.json] [gh]
#   gh  appends a single-line  matrix=<json>  line (GitHub Actions
#       step-output form) instead of printing the bare JSON.
# Prints a GitHub Actions matrix JSON: {"include":[{...}]}; with a
# second argument it also writes the same JSON to that path, which the
# combine step uses to know exactly which job reports must exist.
set -euo pipefail
cd "$(dirname "$0")/.."
PER="${1:-${MUTATION_BUCKET_FILES:-12}}"
PLAN_OUT="${2:-}"
GH_OUT="${3:-}"
PACKAGES=(./internal/router ./internal/strategy ./internal/compress/evalharness)
python3 - "$PER" "$PLAN_OUT" "$GH_OUT" "${PACKAGES[@]}" <<'PY'
import json, os, sys
per = int(sys.argv[1]); plan_out = sys.argv[2]; gh_out = sys.argv[3]; packages = sys.argv[4:]
include = []
for pkg in packages:
    d = pkg
    files = sorted(f for f in os.listdir(d) if f.endswith(".go") and not f.endswith("_test.go"))
    # A small package stays ONE job: splitting it would repeat the
    # package's coverage gathering per bucket for no gain (its mutant
    # count already fits the budget).
    if len(files) <= 12 or len(files) <= per:
        include.append({"name": pkg.strip("./").replace("/", "-"), "package": pkg, "bucket": "", "report": pkg.strip("./").replace("/", "-")})
        continue
    buckets = [files[i:i+per] for i in range(0, len(files), per)]
    for i, b in enumerate(buckets):
        others = [f for f in files if f not in b]
        include.append({"name": "%s-%d" % (pkg.strip("./").replace("/", "-"), i),
                        "package": pkg, "bucket": ",".join(b),
                        "report": "%s-%d" % (pkg.strip("./").replace("/", "-"), i),
                        "exclude": "|".join(others)})
doc = {"include": include}
if sys.argv[2]:
    json.dump(doc, open(sys.argv[2], "w", encoding="utf-8"), indent=1)
if gh_out == "gh":
    print("matrix=" + json.dumps(doc))
else:
    json.dump(doc, sys.stdout)
PY

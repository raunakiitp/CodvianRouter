#!/usr/bin/env bash
# ci.sh — the CI gate for Codvian Router (Master Prompt v1, M0.3).
#
# Steps (each reported PASS/FAIL; all steps run even if one fails,
# so a single invocation shows every failure, not just the first):
#   1. gofmt  — no unformatted Go files under cmd/ and internal/
#   2. go build ./...
#   3. go vet ./...
#   4. go test ./... -race -count=1
#   5. docker go-version match — both Dockerfiles' golang:<ver>-bookworm
#      builder must equal the exact Go patch .github/workflows/release.yml
#      pins (PKG-6); a drift means the local image and the release image
#      are built by different toolchains.
#
# Optional benchmark smoke (NOT run by default — the full system
# benchmark is scripts/bench.sh, which needs a quiet machine):
#   CI_BENCH_SMOKE=1 ./scripts/ci.sh
# runs `go test -bench=. -benchtime=1x -run='^$' ./...` (one
# iteration per benchmark, no unit tests) as an extra step.
#
# Usage: ./scripts/ci.sh        (run from anywhere; it cds to the repo root)
# Exit:  0 when every step passes, 1 otherwise. Final line is
#        "CI: PASS" or "CI: FAIL (N step(s) failed)".
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
export PATH="$HOME/go/bin:$PATH"

FAILURES=0
FAILED_STEPS=""

# note_failure <name> [exit-code]: record one failed step. On GitHub
# Actions also emit a workflow-command annotation naming the step, so
# a failing ci job is identifiable from the annotations API alone and
# fixture output can never be mistaken for the real failure. This is
# the single step-failure annotation: run_step routes through here
# instead of printing its own ::error line, so one failed step yields
# exactly one annotation.
note_failure() {
  FAILURES=$((FAILURES + 1))
  FAILED_STEPS="$FAILED_STEPS
  - $1${2:+ (exit $2)}"
  if [ "${GITHUB_ACTIONS:-}" = "true" ]; then
    echo "::error title=ci step failed::$1${2:+ (exit $2)}"
  fi
}

# run_step <name> <command...>: run one gate step, print PASS/FAIL.
run_step() {
  local name="$1"
  shift
  echo "== $name =="
  if "$@"; then
    echo "PASS: $name"
  else
    local rc=$?
    echo "FAIL: $name (exit $rc)"
    note_failure "$name" "$rc"
  fi
  echo ""
}

# --- 1. gofmt: list unformatted files; any output means FAIL. ---
echo "== gofmt =="
UNFORMATTED="$(gofmt -l cmd internal)"
if [ -z "$UNFORMATTED" ]; then
  echo "PASS: gofmt"
else
  echo "unformatted files:"
  echo "$UNFORMATTED"
  echo "FAIL: gofmt (run: gofmt -w <file>)"
  note_failure "gofmt"
fi
echo ""

# --- 2-4. build, vet, test. ---
run_step "go build ./..." go build ./...
run_step "scripts/check-secrets.sh" bash scripts/check-secrets.sh
run_step "go vet ./..." go vet ./...
# AUD-TEST-008 / P2-TEST-06: the spawn-capable route classification gate
# existed as a script but no CI job ran it. It is a real gate (the table
# must classify every spawn-capable route LOCAL_ONLY), so CI runs it.
run_step "scripts/check-route-guard.sh" sh scripts/check-route-guard.sh

# README figures: the catalog table, diagram count, base-URL split,
# metadata-only prose, testing counts, and route tally are generated
# from the live tree; fail when they drift (see
# scripts/gen-readme-figures.go and scripts/check-readme-figures.sh).
run_step "scripts/check-readme-figures.sh (README figures gate)" bash scripts/check-readme-figures.sh

# A2A4-L2: the naming gate is a real gate (the repo must stay free of
# prohibited brand references), so CI runs the whole-tree scan over every
# tracked file. The Go mirror test (internal/catalog/repo_brand_gate_test.go)
# enforces the same rule inside `go test`; this step makes the standalone
# script authoritative too and catches anything the test's exclusions hide.
gate_naming() {
  git ls-files -z | tr '\0' '\n' | python3 scripts/check-naming.py
}
run_step "scripts/check-naming.py (whole-tree naming gate)" gate_naming

# G6: fail a PR whose commits are not authored by an accepted identity.
# On pull_request events the checkout is GitHub's synthetic merge commit,
# authored by the PR author: for a Dependabot PR whose head was
# re-authored by the maintainer, that synthetic commit is bot-authored, so
# git mode (origin/main..HEAD over the depth-1 checkout) fails it while
# never examining the real head commit (PR #476, ci job 158829370183).
# On PR events, check the PR's real commits via the API (--pr mode, needs
# GH_TOKEN + PR_NUMBER from the workflow); push/local keeps git mode. A
# pull_request event without a PR number is a wiring error and fails
# closed instead of silently judging the synthetic merge commit.
commit_authors_gate() {
  if [ "${GITHUB_EVENT_NAME:-}" = "pull_request" ]; then
    if [ -z "${PR_NUMBER:-}" ]; then
      echo "FAIL: pull_request event but PR_NUMBER is empty; cannot check the PR's real commits"
      return 1
    fi
    bash scripts/check-commit-authors.sh --pr "$PR_NUMBER"
  else
    bash scripts/check-commit-authors.sh
  fi
}
run_step "scripts/check-commit-authors.sh (commit authorship gate)" commit_authors_gate
run_step "scripts/check-commit-authors.test.sh (authorship gate fixture test)" \
  bash scripts/check-commit-authors.test.sh

# G44: unit-test the pr-evidence gate's fixture + decision logic on every
# push; the PR-level enforcement job (pr-evidence) in
# .github/workflows/ci.yml FAILS the check when a production change for a
# linked issue records no fix validation, but the job is ADVISORY ONLY until a
# maintainer adds it to the branch-protection required checks (Settings →
# Branches → Branch protection rules → Require status checks to pass). The code
# cannot enforce that; it is a maintainer action.
run_step "scripts/check-pr-evidence.test.sh (pr-evidence unit test)" bash scripts/check-pr-evidence.test.sh

# A2-fix: the mutation plan's own test. A cost row that observed NO
# mutant is the absence of a measurement, not a price: the plan must
# price such a file with the conservative worst-case cost and keep it
# out of a shared bucket, and no bucket may cost more than its budget.
run_step "scripts/mutation-plan.test.sh (mutation plan price test)" bash scripts/mutation-plan.test.sh

# The local measurement path's planner invocation contract. The
# planner takes the plan file as its FIRST argument (the second is the
# GitHub Actions output form); the local path used to pass the bucket
# size first and the plan path second, so the plan was written to a
# file named "12", $WORK/plan.json never existed and the whole local
# (and nightly) mutation run died before it measured anything.
run_step "scripts/mutation-plan-argv.test.sh (mutation plan invocation test)" \
  bash scripts/mutation-plan-argv.test.sh
run_step "scripts/mutation-scope-census-test.sh (census tolerance test)" \
  bash scripts/mutation-scope-census-test.sh
run_step "scripts/mutation-scope-anchor-test.sh (anchored floors test)" \
  bash scripts/mutation-scope-anchor-test.sh
# The full_test annotation parser's fixture test: a per-package
# timeout must annotate the running test's name from Go's goroutine
# dump, not just the package, or the next timeout is undiagnosable
# from the annotations API when the job log is unreachable.
run_step "scripts/full-test-annotations.test.sh (full_test annotation parser test)" \
  bash scripts/full-test-annotations.test.sh

# A2-fix: the mutation budget floor invariant. The budget must cover
# ceil(mutants/workers) * COST_PER_MUTANT_SECONDS (60s) up to the 19000s
# ceiling, with a floor of 2700s. The budget test takes the GENERATED
# plan as its first argument and exits 1 without one, so this step
# generates the plan first and passes it - invoking the test bare made
# the step fail on a missing plan file instead of on the invariant.
mutation_budget_test() {
  local plan
  plan="$(mktemp)"
  if ! bash scripts/mutation-plan.sh "$plan" >/dev/null; then
    rm -f "$plan"
    echo "FAIL: mutation-plan.sh refused to generate the plan for the budget test"
    return 1
  fi
  bash scripts/mutation-budget.test.sh "$plan"
  local rc=$?
  rm -f "$plan"
  return $rc
}
run_step "scripts/mutation-budget.test.sh (mutation budget floor test)" \
  mutation_budget_test

# --- otel build tag (AUD-TEST-002): the tagged sources only compile with
# -tags otel, and nothing in CI ever built them.
run_step "go build -tags otel ./..." go build -tags otel ./...
otel_test() { go test -tags otel -count=1 $(bash scripts/quarantine-skip.sh) ./internal/observability/; }
run_step "go test -tags otel ./internal/observability/" otel_test

# --- 5. docker go-version match (PKG-6). ---
# The Dockerfiles build with golang:<ver>-bookworm; release.yml pins an
# exact Go patch (go-version). Fail closed when the pin cannot be read.
echo "== docker go-version match =="
PINNED_GO="$(sed -n 's/^[[:space:]]*go-version:[[:space:]]*"\([^"]*\)".*/\1/p' .github/workflows/release.yml | head -n 1)"
DOCKER_GO_OK=1
if [ -z "$PINNED_GO" ]; then
  echo "FAIL: no go-version pin found in .github/workflows/release.yml"
  DOCKER_GO_OK=0
fi
for DF in Dockerfile Dockerfile.release; do
  TAG="$(grep -o 'golang:[0-9][0-9.]*-bookworm' "$DF" | head -n 1 | sed 's/^golang://; s/-bookworm$//')"
  if [ "$TAG" != "$PINNED_GO" ]; then
    echo "FAIL: $DF builds with golang:$TAG-bookworm, release.yml pins $PINNED_GO"
    DOCKER_GO_OK=0
  fi
done
if [ "$DOCKER_GO_OK" -eq 1 ]; then
  echo "PASS: docker go-version match (golang:$PINNED_GO-bookworm in both Dockerfiles)"
else
  echo "FAIL: docker go-version match"
  note_failure "docker go-version match"
fi
echo ""

# --- P2-DEPLOY-02: Docker FROM digest pinning check ---
# Reject any FROM line without a @sha256: digest so container images
# are reproducible and verifiable. Keep the tag as a comment for readability.
echo "== docker FROM digest pinning =="
DOCKER_FROM_OK=1
while IFS= read -r df; do
  if [ -f "$df" ]; then
    while IFS= read -r line; do
      case "$line" in
        FROM*)
          case "$line" in
            *@sha256:*) ;;
            *)
              echo "FAIL: $df: unpinned FROM: $line"
              DOCKER_FROM_OK=0
              ;;
          esac
          ;;
      esac
    done < "$df"
  fi
done < <(printf '%s\n' "Dockerfile" "Dockerfile.release")
if [ "$DOCKER_FROM_OK" -eq 1 ]; then
  echo "PASS: docker FROM digest pinning (both Dockerfiles use @sha256: digests)"
else
  echo "FAIL: docker FROM digest pinning"
  note_failure "docker FROM digest pinning"
fi
echo ""

# --- Benchmark smoke (one iteration each, no unit tests).
# P2-TEST-01: benchmarks must execute in CI, not merely compile.
run_step "go test -bench=. -benchtime=1x -run=^\\$ ./... (bench-smoke)" \
  go test -bench=. -benchtime=1x -run='^$' ./...

# go test writes its own per-package output; the PASS/FAIL line
# above is the gate verdict for the whole suite.
#
# -p=2 caps how many package test binaries run at once. The suite
# is ~79 packages; at the default parallelism (one binary per CPU)
# the largest package (internal/server, 768 test functions) runs
# its -race suite against that many competing race binaries and
# its wall time straddles Go's default 10m per-package timeout —
# it crossed 600s on both event runs of one head while passing in
# its 8-package unit shard the same day. Halving package-level
# concurrency gives the big suite steadier CPU; every package,
# test, assertion, and the 10m timeout itself are unchanged, only
# scheduling differs, and the ci job has wall-clock headroom.
#
# On failure, scripts/full-test-annotations.sh annotates the
# failure lines — including, on a timeout, the running-test and
# goroutine lines from Go's dump — so the annotations API names
# the test even when the job log cannot be fetched.
full_test() {
  local log
  log="$(mktemp)"
  go test -p=2 $(bash scripts/quarantine-skip.sh) ./... -race -count=1 2>&1 | tee "$log"
  local rc=${PIPESTATUS[0]}
  if [ "$rc" -ne 0 ]; then
    bash scripts/full-test-annotations.sh "$log"
  fi
  rm -f "$log"
  return "$rc"
}
run_step "go test -p=2 ./... -race -count=1" full_test

if [ "$FAILURES" -eq 0 ]; then
  echo "CI: PASS"
  exit 0
else
  echo "CI: FAIL ($FAILURES step(s) failed)"
  echo "failed step(s):$FAILED_STEPS"
  exit 1
fi

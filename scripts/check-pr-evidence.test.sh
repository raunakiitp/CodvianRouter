#!/bin/bash
# Codvian Router — unit test for scripts/check-pr-evidence.sh (G44).
#
# Asserts the fixture paths (the acceptance commands) and the decision core
# the fixtures and the live path share: classify(), body_links_issue(),
# body_has_evidence(), verdict(). Runs from the repo root; exit 0 = all pass.
# scripts/ci.sh runs this on every push, so the gate cannot rot on non-PR
# events either.
set -u
cd "$(dirname "$0")/.." || exit 2

SCRIPT="scripts/check-pr-evidence.sh"
fails=0

ok()  { echo "PASS: $1"; }
bad() { echo "FAIL: $1"; fails=$((fails + 1)); }

# call_fn <fn> <args...> — source the gate (functions only: $0 is set to a
# dummy so the script's "am I the entry point?" guard stays false) and call
# one function. Prints the function's output; returns its exit code.
call_fn() {
  local fn="$1"; shift
  bash -c 'set -e; src="$1"; shift; . "$src"; "$@"' _ "$SCRIPT" "$fn" "$@"
}

# expect_rc <desc> <want> <cmd...>
expect_rc() {
  local desc="$1" want="$2"; shift 2
  local rc=0
  "$@" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then ok "$desc"; else bad "$desc (want exit $want, got $rc)"; fi
  return 0
}

# expect_out <desc> <needle> <want_rc> <cmd...>
expect_out() {
  local desc="$1" needle="$2" want="$3"; shift 3
  local out rc=0
  out="$("$@" 2>&1)" || rc=$?
  if [ "$rc" -eq "$want" ] && grep -qi -- "$needle" <<<"$out"; then
    ok "$desc"
  else
    bad "$desc (want exit $want + /$needle/, got exit $rc; output: $out)"
  fi
  return 0
}

echo "== fixture paths =="
expect_out "fixture pass exits 0" "PASS" 0 bash "$SCRIPT" --fixture pass
expect_out "fixture fail-no-test exits 1 with the rule message" \
  "no failing-then-passing test or documented live test recorded" 1 bash "$SCRIPT" --fixture fail-no-test
expect_rc "unknown fixture exits 2" 2 bash "$SCRIPT" --fixture nonsense
expect_rc "--help exits 0" 0 bash "$SCRIPT" --help

# The live path must fail closed: with a `gh` that cannot resolve the repo it
# must exit 2 with a clear error, never fall through and classify an error
# response as changed files.
TMPD="$(mktemp -d)"
printf '#!/bin/sh\nexit 1\n' > "$TMPD/gh"
chmod +x "$TMPD/gh"
expect_out "unresolved repository fails closed (exit 2)" "cannot determine the repository" 2 \
  env -u GITHUB_REPOSITORY PATH="$TMPD:$PATH" bash "$SCRIPT" --pr 1
rm -rf "$TMPD"

echo "== decision core =="
# vcase <desc> <want_rc> <needle> <linked> <production> <docs_only> <evidence>
# Each case runs in a subshell so the sourced script's `set -e` cannot leak.
vcase() {
  local desc="$1" want="$2" needle="$3"; shift 3
  local out rc=0
  out="$(call_fn verdict "$@" 2>&1)" || rc=$?
  if [ "$rc" -eq "$want" ] && grep -qi -- "$needle" <<<"$out"; then
    ok "$desc"
  else
    bad "$desc (want exit $want + /$needle/, got exit $rc; output: $out)"
  fi
  return 0
}

vcase "production PR with evidence passes"          0 "PASS"                 yes yes no  yes
vcase "production PR without evidence fails"        1 "no failing-then-passing test" yes yes no  no
vcase "docs-only PR is exempt"                      0 "docs-only"            yes no  yes no
vcase "PR with no linked issue is exempt"           0 "no linked issue"      no  yes no  no
vcase "linked issue but test-only change is exempt" 0 "no non-docs non-test" yes no  no  no

echo "== body branch logic =="
bcase() { # <desc> <want_rc> <fn> <input>
  local desc="$1" want="$2" fn="$3" input="$4"
  local rc=0
  call_fn "$fn" "$input" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then ok "$desc"; else bad "$desc (want exit $want, got $rc)"; fi
  return 0
}

bcase "named failing-then-passing test is evidence"  0 body_has_evidence 'Failing-then-passing test: TestRouterFailover'
bcase "failing-then-passing without a test name is not evidence" 1 body_has_evidence 'Failing-then-passing test, honest!'
bcase "live test with a pasted log is evidence"      0 body_has_evidence 'Documented live test:
$ ./codvian-router --config t.yml
upstream ok'
bcase "live test with a fenced block is evidence"    0 body_has_evidence 'Documented live test:
```
curl -s localhost:8080/healthz
{"status":"ok"}
```'
bcase "live test claim without a log is not evidence" 1 body_has_evidence 'I ran a live test locally and it worked.'
bcase "prose-only body is not evidence"              1 body_has_evidence 'It worked locally without a test.'
bcase "Fixes #12 links an issue"                     0 body_links_issue 'Fixes #12'
bcase "a fix with no issue number does not link an issue" 1 body_links_issue 'This is a fix, no number here.'

echo "== PR body end-to-end: gate fails without evidence, passes with it =="
# pverdict <desc> <want_rc> <needle> <body> — mirrors the live path:
# body_has_evidence() then verdict(linked=yes, production=yes, docs_only=no).
pverdict() {
  local desc="$1" want="$2" needle="$3" body="$4" ev out rc=0
  if call_fn body_has_evidence "$body" >/dev/null 2>&1; then ev=yes; else ev=no; fi
  out="$(call_fn verdict yes yes no "$ev" 2>&1)" || rc=$?
  if [ "$rc" -eq "$want" ] && echo "$out" | grep -qi -- "$needle"; then
    ok "$desc"
  else
    bad "$desc (want exit $want + /$needle/, got exit $rc; output: $out)"
  fi
  return 0
}

# Same fix body, once without evidence (FAILS) and once with evidence (PASSES).
pverdict "production fix body without evidence FAILS" \
  1 "FAIL: no failing-then-passing test" \
  $'Fixes #42\n\nIt worked locally without a test.\n'
pverdict "production fix body with failing-then-passing test PASSES" \
  0 "PASS" \
  $'Fixes #42\n\nFailing-then-passing test: TestRouterFailover\n\nAdded TestRouterFailover in internal/router/router_test.go; it failed on main and passes with this fix.\n'
pverdict "production fix body with documented live test PASSES" \
  0 "PASS" \
  $'Fixes #42\n\nDocumented live test:\n```\n$ go test -count=1 -run TestRouterFailover ./internal/router/\n--- PASS: TestRouterFailover (0.02s)\nok   codvian-router/internal/router	0.025s\n```\n'

cclass() { # <desc> <want> <path>
  local desc="$1" want="$2" got rc=0
  got="$(call_fn classify "$3" 2>&1)" || rc=$?
  if [ "$rc" -eq 0 ] && [ "$got" = "$want" ]; then ok "$desc"; else bad "$desc (want $want, got $got rc=$rc)"; fi
  return 0
}

echo "== file classification =="
cclass "docs/RUNBOOK.md is docs"                 docs       "docs/RUNBOOK.md"
cclass "CONTRIBUTING.md is docs"                 docs       "CONTRIBUTING.md"
cclass "internal/router/router.go is production" production "internal/router/router.go"
cclass "internal/router/router_test.go is test"  test       "internal/router/router_test.go"
cclass "tests/cases/foo.json is test"            test       "tests/cases/foo.json"
cclass "scripts/check-pr-evidence.sh is production" production "scripts/check-pr-evidence.sh"

echo
if [ "$fails" -eq 0 ]; then
  echo "PASS: check-pr-evidence unit test"
  exit 0
fi
echo "FAIL: check-pr-evidence unit test ($fails assertion(s) failed)"
exit 1

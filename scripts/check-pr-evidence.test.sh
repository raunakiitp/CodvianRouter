#!/bin/bash
# Codvian Router — unit test for scripts/check-pr-evidence.sh (G44).
#
# Asserts the fixture paths (the acceptance commands) and the decision core
# the fixtures and the live path share: classify(), body_links_issue(),
# body_has_evidence(), verdict(), test_exists(). Runs from the repo root; exit 0 = all pass.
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
# vcase <desc> <want_rc> <needle> <linked> <production> <docs_only> <evidence> <override>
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

vcase "production PR with evidence passes"          0 "PASS"                 yes yes no  yes no
vcase "production PR without evidence fails"        1 "no failing-then-passing test" yes yes no  no no
vcase "docs-only PR is exempt"                      0 "docs-only"            yes no  yes no no
vcase "PR with no linked issue fails"               1 "no linked issue"      no  yes no  no no
vcase "PR with no linked issue but override exempt" 0 "evidence-override"    no  yes no  no yes
vcase "linked issue but test-only change is exempt" 0 "no non-docs non-test" yes no  no  no no

echo "== body branch logic =="
bcase() { # <desc> <want_rc> <fn> <input>
  local desc="$1" want="$2" fn="$3" input="$4"
  local rc=0
  call_fn "$fn" "$input" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then ok "$desc"; else bad "$desc (want exit $want, got $rc)"; fi
  return 0
}

bcase "named failing-then-passing test is evidence"  0 body_has_evidence 'Failing-then-passing test: TestBenchComparePass'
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

# test_exists tests (requires a real test in the repo)
echo "== test_exists =="
bcase "existing test TestBenchComparePass exists" 0 test_exists "TestBenchComparePass"
bcase "non-existent test StaleTestName does not exist" 1 test_exists "StaleTestName"
bcase "existing *_test.go path entry exists as a file" 0 test_exists "cmd/bench-compare/main_test.go"
bcase "missing *_test.go path entry does not exist" 1 test_exists "cmd/bench-compare/no_such_test.go"

echo "== body_has_evidence entry shapes =="
# name-only, path-only, name+path, mixed valid+bad, all-bad.
bcase "name-only failing-then-passing evidence passes" 0 body_has_evidence 'Failing-then-passing test: TestBenchComparePass'
bcase "path-only failing-then-passing evidence passes" 0 body_has_evidence 'Failing-then-passing test: cmd/bench-compare/main_test.go'
bcase "name+path failing-then-passing evidence passes" 0 body_has_evidence 'Failing-then-passing test: TestBenchComparePass (cmd/bench-compare/main_test.go)'
bcase "valid name plus bad entry still passes (bad reported, not poisoning)" 0 body_has_evidence 'Failing-then-passing test: TestBenchComparePass, also TestNoSuchTestAnywhere'
bcase "valid path plus bad entry still passes (bad reported, not poisoning)" 0 body_has_evidence 'Failing-then-passing test: cmd/bench-compare/main_test.go and TestNoSuchTestAnywhere'
bcase "all entries bad fails" 1 body_has_evidence 'Failing-then-passing test: TestNoSuchTestAnywhere, cmd/bench-compare/no_such_test.go'
# Bad entries must be reported on stderr, not silently dropped.
expect_out "bad entry is reported while valid entry passes" "does not exist in the repository" 0 \
  call_fn body_has_evidence 'Failing-then-passing test: TestBenchComparePass, also TestNoSuchTestAnywhere'

echo "== PR body end-to-end: gate fails without evidence, passes with it =="
# pverdict <desc> <want_rc> <needle> <body> — mirrors the live path:
# body_has_evidence() then verdict(linked=yes, production=yes, docs_only=no, override=no).
pverdict() {
  local desc="$1" want="$2" needle="$3" body="$4" ev out rc=0
  if call_fn body_has_evidence "$body" >/dev/null 2>&1; then ev=yes; else ev=no; fi
  out="$(call_fn verdict yes yes no "$ev" no 2>&1)" || rc=$?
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
  $'Fixes #42\n\nFailing-then-passing test: TestBenchComparePass\n'
pverdict "production fix body with path-only failing-then-passing test PASSES" \
  0 "PASS" \
  $'Fixes #42\n\nFailing-then-passing test: cmd/bench-compare/main_test.go\n'
pverdict "production fix body with valid+bad entries PASSES" \
  0 "PASS" \
  $'Fixes #42\n\nFailing-then-passing test: TestBenchComparePass, also TestNoSuchTestAnywhere\n'
pverdict "production fix body with documented live test PASSES" \
  0 "PASS" \
  $'Fixes #42\n\nDocumented live test:\n```\n$ go test -count=1 -run TestBenchComparePass ./cmd/bench-compare/\n--- PASS: TestBenchComparePass (0.02s)\nok   codvian-router/cmd/bench-compare\t0.025s\n```\n'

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

# ============================================================
# LIVE PATH TESTS (mock gh API)
# ============================================================
echo "== live path tests (mock gh) =="

# Helper to run check_pr with a mock gh in PATH
run_check_pr_with_mock() {
  local mock_gh_script="$1" pr="$2"
  local tmpd
  tmpd="$(mktemp -d)"
  printf '%s\n' "$mock_gh_script" > "$tmpd/gh"
  chmod +x "$tmpd/gh"
  # We need to set GITHUB_REPOSITORY to a dummy value so the script doesn't try to resolve it.
  # Also need to ensure the repo root is the current directory (for test_exists grep).
  GITHUB_REPOSITORY="owner/repo" PATH="$tmpd:$PATH" bash "$SCRIPT" --pr "$pr" 2>&1
  local rc=$?
  rm -rf "$tmpd"
  return $rc
}

# Mock gh that returns a PR body with evidence and one production file.
# Handles gh api --paginate ... --jq ...
mock_gh_pass() {
  cat <<'EOF'
#!/bin/bash
# Mock gh: parse arguments to find the endpoint and jq filter.
# Arguments: api [--paginate] <endpoint> [--jq <filter>]
endpoint=""
jq_filter=""
while [ $# -gt 0 ]; do
  case "$1" in
    api) shift; ;;
    --paginate) shift; ;;
    --jq) jq_filter="$2"; shift 2; ;;
    *) endpoint="$1"; shift; ;;
  esac
done
case "$endpoint" in
  "repos/owner/repo/pulls/42")
    if [ "$jq_filter" = '.body // ""' ]; then
      printf 'Fixes #42\n\nFailing-then-passing test: TestBenchComparePass\n'
    else
      echo '{"body": "Fixes #42\n\nFailing-then-passing test: TestBenchComparePass\n"}'
    fi
    ;;
  "repos/owner/repo/pulls/42/files?per_page=100")
    if [ "$jq_filter" = '.[].filename' ]; then
      printf 'cmd/bench-compare/main.go\n'
    else
      echo '[{"filename": "cmd/bench-compare/main.go"}]'
    fi
    ;;
  "repos/owner/repo/issues/42/labels")
    echo '[]'
    ;;
  *)
    echo "unexpected endpoint: $endpoint" >&2
    exit 1
    ;;
esac
EOF
}

# Mock gh that returns a PR body without evidence.
mock_gh_fail_no_evidence() {
  cat <<'EOF'
#!/bin/bash
endpoint=""
jq_filter=""
while [ $# -gt 0 ]; do
  case "$1" in
    api) shift; ;;
    --paginate) shift; ;;
    --jq) jq_filter="$2"; shift 2; ;;
    *) endpoint="$1"; shift; ;;
  esac
done
case "$endpoint" in
  "repos/owner/repo/pulls/43")
    if [ "$jq_filter" = '.body // ""' ]; then
      printf 'Fixes #43\n\nIt worked locally without a test.\n'
    else
      echo '{"body": "Fixes #43\n\nIt worked locally without a test.\n"}'
    fi
    ;;
  "repos/owner/repo/pulls/43/files?per_page=100")
    if [ "$jq_filter" = '.[].filename' ]; then
      printf 'internal/router/router.go\n'
    else
      echo '[{"filename": "internal/router/router.go"}]'
    fi
    ;;
  "repos/owner/repo/issues/43/labels")
    echo '[]'
    ;;
  *)
    echo "unexpected endpoint: $endpoint" >&2
    exit 1
    ;;
esac
EOF
}

# Mock gh that returns empty files array.
mock_gh_empty_files() {
  cat <<'EOF'
#!/bin/bash
endpoint=""
jq_filter=""
while [ $# -gt 0 ]; do
  case "$1" in
    api) shift; ;;
    --paginate) shift; ;;
    --jq) jq_filter="$2"; shift 2; ;;
    *) endpoint="$1"; shift; ;;
  esac
done
case "$endpoint" in
  "repos/owner/repo/pulls/44")
    if [ "$jq_filter" = '.body // ""' ]; then
      printf 'Fixes #44\n\nFailing-then-passing test: TestBenchComparePass\n'
    else
      echo '{"body": "Fixes #44\n\nFailing-then-passing test: TestBenchComparePass\n"}'
    fi
    ;;
  "repos/owner/repo/pulls/44/files?per_page=100")
    if [ "$jq_filter" = '.[].filename' ]; then
      # empty output
      :
    else
      echo '[]'
    fi
    ;;
  "repos/owner/repo/issues/44/labels")
    echo '[]'
    ;;
  *)
    echo "unexpected endpoint: $endpoint" >&2
    exit 1
    ;;
esac
EOF
}

# Mock gh that returns API error (non-zero exit).
mock_gh_api_error() {
  cat <<'EOF'
#!/bin/bash
endpoint=""
jq_filter=""
while [ $# -gt 0 ]; do
  case "$1" in
    api) shift; ;;
    --paginate) shift; ;;
    --jq) jq_filter="$2"; shift 2; ;;
    *) endpoint="$1"; shift; ;;
  esac
done
case "$endpoint" in
  "repos/owner/repo/pulls/45")
    exit 1
    ;;
  *)
    exit 1
    ;;
esac
EOF
}

# Mock gh with override label.
mock_gh_override_label() {
  cat <<'EOF'
#!/bin/bash
endpoint=""
jq_filter=""
while [ $# -gt 0 ]; do
  case "$1" in
    api) shift; ;;
    --paginate) shift; ;;
    --jq) jq_filter="$2"; shift 2; ;;
    *) endpoint="$1"; shift; ;;
  esac
done
case "$endpoint" in
  "repos/owner/repo/pulls/46")
    if [ "$jq_filter" = '.body // ""' ]; then
      printf 'No issue link here.\n\nSome changes.\n'
    else
      echo '{"body": "No issue link here.\n\nSome changes.\n"}'
    fi
    ;;
  "repos/owner/repo/pulls/46/files?per_page=100")
    if [ "$jq_filter" = '.[].filename' ]; then
      printf 'internal/router/router.go\n'
    else
      echo '[{"filename": "internal/router/router.go"}]'
    fi
    ;;
  "repos/owner/repo/issues/46/labels")
    if [ "$jq_filter" = '.[].name' ]; then
      printf 'evidence-override\n'
    else
      echo '[{"name": "evidence-override"}]'
    fi
    ;;
  *)
    echo "unexpected endpoint: $endpoint" >&2
    exit 1
    ;;
esac
EOF
}

# Test 1: live path with evidence -> PASS (exit 0)
mock_script=$(mock_gh_pass)
rc=0; out=$(run_check_pr_with_mock "$mock_script" 42) || rc=$?
if [ "${rc:-0}" -eq 0 ] && echo "$out" | grep -qi "PASS"; then
  ok "live path with evidence passes"
else
  bad "live path with evidence passes (exit ${rc:-0}; output: $out)"
fi

# Test 2: live path without evidence -> FAIL (exit 1)
mock_script=$(mock_gh_fail_no_evidence)
rc=0; out=$(run_check_pr_with_mock "$mock_script" 43) || rc=$?
if [ "${rc:-0}" -eq 1 ] && echo "$out" | grep -qi "FAIL"; then
  ok "live path without evidence fails"
else
  bad "live path without evidence fails (exit ${rc:-0}; output: $out)"
fi

# Test 3: live path with empty files -> FAIL (exit 1)
mock_script=$(mock_gh_empty_files)
rc=0; out=$(run_check_pr_with_mock "$mock_script" 44) || rc=$?
if [ "${rc:-0}" -eq 1 ] && echo "$out" | grep -qi "empty files response"; then
  ok "live path with empty files fails"
else
  bad "live path with empty files fails (exit ${rc:-0}; output: $out)"
fi

# Test 4: live path with API error -> exit 2
mock_script=$(mock_gh_api_error)
rc=0; out=$(run_check_pr_with_mock "$mock_script" 45) || rc=$?
if [ "${rc:-0}" -eq 2 ] && echo "$out" | grep -qi "gh api failed"; then
  ok "live path with API error exits 2"
else
  bad "live path with API error exits 2 (exit ${rc:-0}; output: $out)"
fi

# Test 5: live path with override label -> EXEMPT (exit 0)
mock_script=$(mock_gh_override_label)
set -x
rc=0; out=$(run_check_pr_with_mock "$mock_script" 46) || rc=$?
set +x
if [ "${rc:-0}" -eq 0 ] && echo "$out" | grep -qi "evidence-override"; then
  ok "live path with override label exempt"
else
  bad "live path with override label exempt (exit ${rc:-0}; output: $out)"
fi

echo
if [ "$fails" -eq 0 ]; then
  echo "PASS: check-pr-evidence unit test"
  exit 0
fi
echo "FAIL: check-pr-evidence unit test ($fails assertion(s) failed)"
exit 1
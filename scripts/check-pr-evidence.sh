#!/bin/bash
# Codvian Router — pr-evidence gate (G44: bug-fix validation rule).
#
# CONTRIBUTING.md requires that every fix for a reported issue be validated
# by a failing-then-passing test (test-driven development, preferred) OR by a
# documented live test on a running build, with the validation recorded in the
# pull request. This script is the enforcement: it reads a pull request's body
# and changed files and decides, deterministically, whether the rule applies
# and whether the validation was recorded.
#
# Decision table (see verdict()):
#   - docs-only pull request ............ EXEMPT (no production code changed)
#   - pull request with no linked issue .. FAIL (the rule is about fixes for
#                                                   reported issues) unless the PR
#                                                   carries the label "evidence-override"
#   - linked issue, but no non-docs
#     non-test production change ........ EXEMPT (nothing to validate)
#   - linked issue + production change:
#       * body records a failing-then-passing test, or a documented live test
#         with commands and output .......... PASS
#       * otherwise ......................... FAIL (exit 1), because "it
#         worked locally without a test" does not count.
#
# Every verdict prints its reason, so an exemption is visible in the log
# rather than inferred from a green check.
#
# Usage:
#   scripts/check-pr-evidence.sh --pr <number>   # inspect one pull request
#   scripts/check-pr-evidence.sh                 # PR_NUMBER / GITHUB_REPOSITORY
#   scripts/check-pr-evidence.sh --fixture pass
#   scripts/check-pr-evidence.sh --fixture fail-no-test
#
# Exit codes: 0 = pass or exemption, 1 = evidence missing, 2 = usage error.
# The fixture paths exercise the same verdict() the live path uses;
# scripts/check-pr-evidence.test.sh asserts both and runs in scripts/ci.sh.

set -euo pipefail

PROG="$(basename "$0")"

# classify <path> — print docs | test | production for one changed file.
# Kept deliberately narrow: only recognisable docs and test paths are treated
# as exempt; anything else counts as production, so an unclassifiable path
# fails closed (asks for evidence) rather than open.
classify() {
  local path="$1" base
  base="${path##*/}"
  case "${path,,}" in
    docs/*|docs) echo docs; return ;;
  esac
  case "${base,,}" in
    *.md|*.markdown|*.mdx|*.rst|*.adoc|*.txt) echo docs; return ;;
  esac
  case "$base" in
    *_test.go) echo test; return ;;
  esac
  case "${path,,}" in
    tests/*|*/tests/*|*/testdata/*|testdata/*) echo test; return ;;
  esac
  case "${base,,}" in
    *.test.*|*_test.py|*_test.js|*_test.ts|*_test.sh) echo test; return ;;
  esac
  echo production
}

# body_links_issue <body> — 0 when the body references at least one issue
# number ("Fixes #12", "#12", ...).
body_links_issue() {
  grep -Eq '#[0-9]+' <<<"$1"
}

# test_exists <entry> — 0 when the named test exists in the repository.
# Two entry shapes are evidence:
#   - a *_test.<ext> path (contains "/" or ends _test.<ext>): the file must
#     exist in the repository (checked as file existence, repo-root relative
#     or as given);
#   - a TestXxx name: a test function with that name must exist (searched in
#     *_test.go files, best-effort other languages).
# This fails closed: a stale or non-existent entry is not evidence.
test_exists() {
  local entry="$1"
  case "$entry" in
    */*|*_test.go|*_test.py|*_test.ts|*_test.js|*_test.sh)
      # Path entry: existence of the file itself is the evidence check.
      if [ -f "$entry" ]; then
        return 0
      fi
      # A bare *_test.<ext> filename (no directory) may live anywhere.
      if find . -name "${entry##*/}" -type f -print -quit 2>/dev/null | grep -q .; then
        return 0
      fi
      return 1
      ;;
  esac
  # Name entry: search for Go test functions: func TestName(...)
  if grep -r "func ${entry}(" --include="*_test.go" . >/dev/null 2>&1; then
    return 0
  fi
  # Also search for other language test patterns (best effort)
  if grep -r "${entry}" --include="*_test.py" --include="*_test.js" --include="*_test.ts" --include="*_test.sh" . >/dev/null 2>&1; then
    return 0
  fi
  return 1
}

# body_has_evidence <body> — 0 when the body records a validation that
# satisfies the rule:
#   (a) it names the failing-then-passing test (the rule tags it
#       "failing-then-passing" and gives a test name — a Go TestXxx or a
#       *_test.<ext> path), AND that test exists in the repository, or
#   (b) it documents a live test and pastes the log (a fenced code block or
#       shell-prompt lines), which is what "commands and output pasted" means.
# A bare claim is not evidence: prose alone matches neither branch.
body_has_evidence() {
  local body="$1"
  if grep -qi 'failing-then-passing' <<<"$body"; then
    # Extract test name(s) — look for TestXxx or *_test.ext
    local test_names
    test_names=$(grep -oE 'Test[A-Za-z0-9_]{2,}|[A-Za-z0-9_./-]+_test\.(go|py|ts|js|sh)' <<<"$body" | sort -u)
    if [ -n "$test_names" ]; then
      # One valid entry is evidence. Non-existent entries are reported (so a
      # stale name stays visible) but do not poison a body that also names a
      # real test; the body fails only when zero entries exist.
      local any_exist=no
      while IFS= read -r tn; do
        [ -z "$tn" ] && continue
        if test_exists "$tn"; then
          any_exist=yes
        else
          echo "pr-evidence: test '$tn' referenced in body does not exist in the repository" >&2
        fi
      done <<<"$test_names"
      if [ "$any_exist" = yes ]; then
        return 0
      fi
    fi
  fi
  if grep -qi 'live test' <<<"$body"; then
    if grep -q '```' <<<"$body" || grep -Eq '^[[:space:]]*[$#>] ' <<<"$body"; then
      return 0
    fi
  fi
  return 1
}

# pr_has_override_label <slug> <pr> — 0 when the PR has the label "evidence-override".
pr_has_override_label() {
  local slug="$1" pr="$2"
  local labels
  labels=$(gh api "repos/$slug/issues/$pr/labels" --jq '.[].name' 2>/dev/null) || return 1
  echo "$labels" | grep -qx 'evidence-override'
}

# verdict <linked_issue> <production_change> <docs_only> <has_evidence> <override_label>
# Prints the decision and its reason; returns 0 for pass/exempt, 1 for fail.
verdict() {
  local linked_issue="$1" production="$2" docs_only="$3" evidence="$4" override="$5"
  if [ "$docs_only" = yes ]; then
    echo "EXEMPT: docs-only pull request — no production code changed, so the fix-validation rule does not apply."
    return 0
  fi
  if [ "$linked_issue" != yes ]; then
    if [ "$override" = yes ]; then
      echo "EXEMPT: no linked issue but PR has 'evidence-override' label."
      return 0
    fi
    echo "FAIL: no linked issue — the fix-validation rule applies to fixes for reported issues. Add an issue link (e.g., Fixes #123) or the 'evidence-override' label."
    return 1
  fi
  if [ "$production" != yes ]; then
    echo "EXEMPT: linked issue but no non-docs non-test production code changed."
    return 0
  fi
  if [ "$evidence" = yes ]; then
    echo "PASS: fix validation recorded — failing-then-passing test or documented live test found in the pull request body."
    return 0
  fi
  echo "FAIL: no failing-then-passing test or documented live test recorded"
  return 1
}

# check_pr <number> — live path: read the PR body + changed files from the
# GitHub API (needs gh + GH_TOKEN in CI) and print the verdict.
check_pr() {
  local pr="$1" slug body files total=0 docs_only=yes production=no linked evidence override rc=0

  slug="${GITHUB_REPOSITORY:-}"
  if [ -z "$slug" ]; then
    slug="$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null)" || slug=""
  fi
  # Fail closed: an unresolved repository must stop the gate, not let a 404
  # response body fall through the file classifier.
  if [ -z "$slug" ]; then
    echo "pr-evidence: cannot determine the repository; set GITHUB_REPOSITORY (owner/repo)." >&2
    return 2
  fi

  # Both API reads are required; a failure here is an error, never "no
  # changes" or "no evidence".
  if ! body="$(gh api "repos/$slug/pulls/$pr" --jq '.body // ""')"; then
    echo "pr-evidence: could not read pull request #$pr in $slug (gh api failed)." >&2
    return 2
  fi
  if ! files="$(gh api --paginate "repos/$slug/pulls/$pr/files?per_page=100" --jq '.[].filename')"; then
    echo "pr-evidence: could not read the changed files of pull request #$pr in $slug (gh api failed)." >&2
    return 2
  fi

  while IFS= read -r f; do
    [ -z "$f" ] && continue
    total=$((total + 1))
    case "$(classify "$f")" in
      docs) : ;;
      test) docs_only=no ;;
      production) docs_only=no; production=yes ;;
    esac
  done <<<"$files"

  if [ "$total" -eq 0 ]; then
    echo "FAIL: empty files response for pull request #$pr (no changed files reported)." >&2
    return 1
  fi

  if body_links_issue "$body"; then linked=yes; else linked=no; fi
  if body_has_evidence "$body"; then evidence=yes; else evidence=no; fi
  if pr_has_override_label "$slug" "$pr"; then override=yes; else override=no; fi

  echo "pr-evidence: pull request #$pr ($total changed file(s); docs_only=$docs_only production=$production linked_issue=$linked evidence=$evidence override=$override)"
  verdict "$linked" "$production" "$docs_only" "$evidence" "$override" || rc=$?
  return "$rc"
}

usage() {
  echo "usage: $PROG [--pr <number>] | [--fixture pass|fail-no-test]" >&2
}

main() {
  if [ "$#" -eq 0 ]; then
    : "${PR_NUMBER:?PR_NUMBER is not set: pass --pr <number> or set PR_NUMBER}"
    check_pr "$PR_NUMBER"
    return $?
  fi

  case "$1" in
    --pr)
      [ "$#" -ge 2 ] || { usage; return 2; }
      check_pr "$2"
      return $?
      ;;
    --fixture)
      case "${2:-}" in
        pass) verdict yes yes no yes no; return $? ;;
        fail-no-test) verdict yes yes no no no; return $? ;;
        *) echo "$PROG: unknown fixture '${2:-}'" >&2; usage; return 2 ;;
      esac
      ;;
    -h|--help)
      usage
      return 0
      ;;
    *)
      echo "$PROG: unknown argument '$1'" >&2
      usage
      return 2
      ;;
  esac
}

# Run only when executed directly, so the unit test can source the functions.
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  rc=0
  main "$@" || rc=$?
  exit "$rc"
fi
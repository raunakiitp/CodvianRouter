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
#   - pull request with no linked issue .. EXEMPT (the rule is about fixes for
#                                                   reported issues)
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

# body_has_evidence <body> — 0 when the body records a validation that
# satisfies the rule:
#   (a) it names the failing-then-passing test (the rule tags it
#       "failing-then-passing" and gives a test name — a Go TestXxx or a
#       *_test.<ext> path), or
#   (b) it documents a live test and pastes the log (a fenced code block or
#       shell-prompt lines), which is what "commands and output pasted" means.
# A bare claim is not evidence: prose alone matches neither branch.
body_has_evidence() {
  local body="$1"
  if grep -qi 'failing-then-passing' <<<"$body"; then
    if grep -Eq 'Test[A-Za-z0-9_]{2,}|[A-Za-z0-9_./-]+_test\.(go|py|ts|js|sh)' <<<"$body"; then
      return 0
    fi
  fi
  if grep -qi 'live test' <<<"$body"; then
    if grep -q '```' <<<"$body" || grep -Eq '^[[:space:]]*[$#>] ' <<<"$body"; then
      return 0
    fi
  fi
  return 1
}

# verdict <linked_issue> <production_change> <docs_only> <has_evidence>
# Prints the decision and its reason; returns 0 for pass/exempt, 1 for fail.
verdict() {
  local linked_issue="$1" production="$2" docs_only="$3" evidence="$4"
  if [ "$docs_only" = yes ]; then
    echo "EXEMPT: docs-only pull request — no production code changed, so the fix-validation rule does not apply."
    return 0
  fi
  if [ "$linked_issue" != yes ]; then
    echo "EXEMPT: no linked issue — the fix-validation rule applies to fixes for reported issues."
    return 0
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
  local pr="$1" slug body files total=0 docs_only=yes production=no linked evidence rc=0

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
    echo "EXEMPT: no changed files in pull request #$pr."
    return 0
  fi

  if body_links_issue "$body"; then linked=yes; else linked=no; fi
  if body_has_evidence "$body"; then evidence=yes; else evidence=no; fi

  echo "pr-evidence: pull request #$pr ($total changed file(s); docs_only=$docs_only production=$production linked_issue=$linked evidence=$evidence)"
  verdict "$linked" "$production" "$docs_only" "$evidence" || rc=$?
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
        pass) verdict yes yes no yes; return $? ;;
        fail-no-test) verdict yes yes no no; return $? ;;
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

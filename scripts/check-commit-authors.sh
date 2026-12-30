#!/usr/bin/env bash
# scripts/check-commit-authors.sh
#
# Commit-authorship gate: FAILS if any commit in the checked range is not
# authored by an accepted identity. Run on PR heads so no foreign-authored
# commit can reach protected main, and run locally before every commit.
#
# Accepted identities (any one suffices per commit):
#   * GitHub login raunakiitp                 (--pr / CI mode, from gh API)
#   * name/email "Raunak yadav <yadavraunak2004@gmail.com>"  (merge commits included)
#   * name/email raunakiitp <raunakiitp@users.noreply.github.com>  (owner git identity)
#   * name/email "Raunak yadav <226301300+raunakiitp@users.noreply.github.com>"
#     (owner's canonical GitHub noreply identity: 226301300 is raunakiitp's
#     GitHub user id, so this is the same owner the --pr login check accepts;
#     git mode must accept it too or API-authored owner commits fail push CI)
#
# Frozen exception (recorded, never re-authored: main is protected and
# history rewrite is forbidden):
#   * 2767683 "--global <--global>" feat(cache): cache.Prepare single live
#     prompt-cache marker path (PR #156, on main via merge 25e7574).
#
# Usage:
#   scripts/check-commit-authors.sh [ <rev-range> ]
#     default range: origin/main..HEAD  (fetches origin/main if missing)
#   scripts/check-commit-authors.sh --pr <number>
#     CI mode: lists the PR's real commits via the gh API (needs GH_TOKEN).
#     scripts/ci.sh invokes this on pull_request events, where the checkout
#     is GitHub's synthetic merge commit (authored by the PR author, e.g.
#     dependabot[bot] even when the head was re-authored by the maintainer)
#     and git mode would judge that synthetic commit instead of the head.
#
# Exit: 0 = every commit authored by an accepted identity (or empty range)
#       1 = at least one commit by an unaccepted identity
set -uo pipefail

OWNER="raunakiitp"
REPO="CodvianRouter"
FROZEN_EXCEPTION="2767683fffd38bae4b1f7f3b1c05495f301712ac"

accept_git_identity() {
  # $1 = author name, $2 = author email
  [ "${1:-}" = "raunakiitp" ] && [ "${2:-}" = "raunakiitp@users.noreply.github.com" ] && return 0
  [ "${1:-}" = "Raunak yadav" ] && [ "${2:-}" = "yadavraunak2004@gmail.com" ] && return 0
  [ "${1:-}" = "Raunak yadav" ] && [ "${2:-}" = "226301300+raunakiitp@users.noreply.github.com" ] && return 0
  return 1
}

check_git_commit() {
  # $1 = sha: verify git name/email, plus the recorded frozen exception
  local sha="$1" name email
  IFS='|' read -r name email < <(git log -1 --format='%an|%ae' "$sha")
  if accept_git_identity "$name" "$email"; then
    echo "PASS: $sha ($name <$email>)"
    return 0
  fi
  if [ "$sha" = "$FROZEN_EXCEPTION" ]; then
    echo "PASS: $sha ($name <$email>) [frozen exception: --global <--global>, PR #156, on main via merge 25e7574, never re-authored]"
    return 0
  fi
  echo "FAIL: $sha not authored by an accepted identity (name=$name email=$email)"
  echo "      accepted: GitHub login $OWNER, or Raunak yadav <yadavraunak2004@gmail.com>, or raunakiitp <raunakiitp@users.noreply.github.com>, or Raunak yadav <226301300+raunakiitp@users.noreply.github.com>"
  return 1
}

fail=0
if [ "${1:-}" = "--pr" ]; then
  pr="${2:-}"
  [ -n "$pr" ] || { echo "FAIL: --pr requires a PR number"; exit 2; }
  # Fail closed: if the API call fails or returns no commits, authorship is
  # unverified and the gate must not pass vacuously. --paginate so PRs with
  # more than one page of commits are checked in full, not just page one.
  if ! commits="$(gh api --paginate -X GET "/repos/$OWNER/$REPO/pulls/$pr/commits" --jq '.[] | "\(.sha)|\(.author.login // "none")|\(.commit.author.name // "none")|\(.commit.author.email // "none")"')"; then
    echo "FAIL: could not list PR #$pr commits via the gh API; authorship unverified"
    exit 1
  fi
  if [ -z "$commits" ]; then
    echo "FAIL: PR #$pr returned no commits via the gh API; authorship unverified"
    exit 1
  fi
  while IFS='|' read -r sha login name email; do
    [ -n "$sha" ] || continue
    ok=0
    [ "$login" = "$OWNER" ] && ok=1
    accept_git_identity "$name" "$email" && ok=1
    [ "$sha" = "$FROZEN_EXCEPTION" ] && ok=1
    if [ "$ok" -eq 1 ]; then
      echo "PASS: $sha (login=${login:-<none>} $name <$email>)"
    else
      echo "FAIL: $sha not authored by an accepted identity (login=${login:-<none>} name=$name email=$email)"
      fail=1
    fi
  done <<< "$commits"
else
  range="${1:-origin/main..HEAD}"
  base="${range%%\.\.*}"
  if ! git rev-parse --verify --quiet "$base" >/dev/null 2>&1; then
    echo "fetching origin/main..."
    if ! git fetch -q origin main; then
      echo "WARN: origin/main unavailable; cannot determine PR range in git mode"
      echo "      (on pull_request events scripts/ci.sh enforces authorship via --pr mode instead)"
      exit 0
    fi
  fi
  while IFS='|' read -r sha name email; do
    [ -n "$sha" ] || continue
    check_git_commit "$sha" || fail=1
  done < <(git log --format='%H|%an|%ae' "$range")
fi

if [ "$fail" -eq 0 ]; then
  echo "RESULT: all commits authored by an accepted identity"
  exit 0
fi
echo "RESULT: unaccepted commit authorship found"
exit 1

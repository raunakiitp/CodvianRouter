#!/bin/bash
# Codvian Router — fixture test for the commit-authorship gate wiring
# (scripts/check-commit-authors.sh + the scripts/ci.sh step + the ci job
# env in .github/workflows/ci.yml).
#
# Regression covered: on pull_request events the ci job checks out
# GitHub's synthetic merge commit, authored by the PR author. For a
# Dependabot PR whose head was re-authored by the maintainer, git mode
# (origin/main..HEAD) failed that bot-authored synthetic commit while
# never examining the real head (PR #476, ci job 158829370183). The gate
# must judge the PR's real commits (--pr mode) on PR events — and must
# still fail a PR whose real commits are bot/foreign-authored. Adding a
# bot to the accepted identities is not the fix and this test fails if
# that ever happens.
#
# Runs from anywhere; exit 0 = all pass. scripts/ci.sh runs this on
# every push and PR, so the wiring cannot rot on either event.
set -u
cd "$(dirname "$0")/.." || exit 2
ROOT="$PWD"
SCRIPT="scripts/check-commit-authors.sh"
fails=0

ok()  { echo "PASS: $1"; }
bad() { echo "FAIL: $1"; fails=$((fails + 1)); }

# expect_rc <desc> <want> <cmd...>
expect_rc() {
  local desc="$1" want="$2"; shift 2
  local rc=0
  "$@" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then ok "$desc"; else bad "$desc (want exit $want, got $rc)"; fi
  return 0
}

TMPD="$(mktemp -d)"
trap 'rm -rf "$TMPD"' EXIT

# Stub `gh`: prints the fixture file (post---jq lines
# "sha|login|name|email") or fails, per GH_FIXTURE / GH_FIXTURE_RC.
mkdir -p "$TMPD/bin"
cat > "$TMPD/bin/gh" <<'STUB'
#!/bin/sh
if [ "${GH_FIXTURE_RC:-0}" != "0" ]; then
  echo "gh: fixture failure" >&2
  exit "$GH_FIXTURE_RC"
fi
cat "$GH_FIXTURE"
STUB
chmod +x "$TMPD/bin/gh"
export PATH="$TMPD/bin:$PATH"

RAUNAK_LINE="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa|raunakiitp|Raunak yadav|226301300+raunakiitp@users.noreply.github.com"
BOT_LINE="bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|dependabot[bot]|dependabot[bot]|49699333+dependabot[bot]@users.noreply.github.com"
FOREIGN_LINE="cccccccccccccccccccccccccccccccccccccccc|someone-else|Some One|someone@example.com"

echo "== --pr mode judges the PR's real commits =="
printf '%s\n' "$RAUNAK_LINE" > "$TMPD/commits"
GH_FIXTURE="$TMPD/commits" GH_FIXTURE_RC=0 \
  expect_rc "maintainer-authored PR commit passes" 0 bash "$SCRIPT" --pr 476

printf '%s\n' "$BOT_LINE" > "$TMPD/commits"
GH_FIXTURE="$TMPD/commits" GH_FIXTURE_RC=0 \
  expect_rc "bot-authored PR commit still fails (gate not weakened)" 1 bash "$SCRIPT" --pr 476

printf '%s\n%s\n' "$RAUNAK_LINE" "$FOREIGN_LINE" > "$TMPD/commits"
GH_FIXTURE="$TMPD/commits" GH_FIXTURE_RC=0 \
  expect_rc "one foreign-authored PR commit fails the PR" 1 bash "$SCRIPT" --pr 476

echo "== --pr mode fails closed when authorship is unverified =="
printf '%s\n' "$RAUNAK_LINE" > "$TMPD/commits"
GH_FIXTURE="$TMPD/commits" GH_FIXTURE_RC=1 \
  expect_rc "gh API failure fails closed, never passes vacuously" 1 bash "$SCRIPT" --pr 476

: > "$TMPD/commits"
GH_FIXTURE="$TMPD/commits" GH_FIXTURE_RC=0 \
  expect_rc "empty PR commit list fails closed" 1 bash "$SCRIPT" --pr 476

echo "== synthetic PR merge commit: git mode fails it, --pr mode ignores it =="
# Temp repo shaped like the #476 checkout: base, maintainer-authored
# head, and a bot-authored synthetic merge of head into base as HEAD.
REPO="$TMPD/repo"
mkdir -p "$REPO"
git -C "$REPO" init -q -b main
git -C "$REPO" config user.name "Raunak yadav"
git -C "$REPO" config user.email "226301300+raunakiitp@users.noreply.github.com"
echo base > "$REPO/f.txt"
git -C "$REPO" add f.txt
git -C "$REPO" commit -qm "base"
BASE_SHA="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" checkout -q -b head
echo head >> "$REPO/f.txt"
git -C "$REPO" commit -qam "maintainer-authored head"
HEAD_SHA="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" checkout -q main
GIT_AUTHOR_NAME="dependabot[bot]" \
GIT_AUTHOR_EMAIL="49699333+dependabot[bot]@users.noreply.github.com" \
GIT_COMMITTER_NAME="GitHub" GIT_COMMITTER_EMAIL="noreply@github.com" \
  git -C "$REPO" merge -q --no-ff -m "Merge $HEAD_SHA into $BASE_SHA" head

# The old wiring (git mode over the synthetic checkout) reproduces #476.
expect_rc "git mode over synthetic bot-authored merge fails (the #476 defect)" 1 \
  bash -c 'cd "$1" && bash "$2" "$3..HEAD"' _ "$REPO" "$ROOT/$SCRIPT" "$BASE_SHA"

# The fix: --pr mode sees only the real (maintainer-authored) head commit.
printf '%s|raunakiitp|Raunak yadav|226301300+raunakiitp@users.noreply.github.com\n' \
  "$HEAD_SHA" > "$TMPD/commits"
GH_FIXTURE="$TMPD/commits" GH_FIXTURE_RC=0 \
  expect_rc "--pr mode passes the re-authored head, synthetic merge ignored" 0 \
  bash -c 'cd "$1" && bash "$2" --pr 476' _ "$REPO" "$ROOT/$SCRIPT"

echo "== wiring: ci.sh selects --pr on PR events, ci job passes the number =="
if grep -q 'GITHUB_EVENT_NAME:-}" = "pull_request"' scripts/ci.sh \
   && grep -q 'check-commit-authors.sh --pr "$PR_NUMBER"' scripts/ci.sh; then
  ok "scripts/ci.sh runs --pr mode on pull_request events"
else
  bad "scripts/ci.sh does not run check-commit-authors.sh --pr on pull_request events"
fi

# The ci job block only (pr-evidence passes the same env; that must not
# satisfy this assertion if the ci job loses it).
CI_JOB="$(awk '/^  [A-Za-z]/ { injob = ($0 ~ /^  ci:$/) } injob { print }' .github/workflows/ci.yml)"
if printf '%s\n' "$CI_JOB" | grep -q 'PR_NUMBER: ${{ github.event.pull_request.number }}' \
   && printf '%s\n' "$CI_JOB" | grep -q 'GH_TOKEN: ${{ github.token }}'; then
  ok "ci job passes PR_NUMBER + GH_TOKEN to scripts/ci.sh"
else
  bad "ci job in .github/workflows/ci.yml does not pass PR_NUMBER + GH_TOKEN"
fi

if grep -E 'return 0|OWNER=' "$SCRIPT" | grep -qi 'dependabot\|\[bot\]'; then
  bad "check-commit-authors.sh accepts a bot identity"
else
  ok "no bot identity in the accepted list"
fi

if [ "$fails" -eq 0 ]; then
  echo "RESULT: authorship gate fixture test PASS"
  exit 0
fi
echo "RESULT: authorship gate fixture test FAIL ($fails case(s))"
exit 1

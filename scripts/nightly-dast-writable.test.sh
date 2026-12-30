#!/usr/bin/env bash
# Nightly DAST report-directory contract test.
#
# The OWASP ZAP image runs as its own non-root `zap` user, which
# cannot write the runner-owned GitHub Actions workspace. When
# nightly-dast.yml mounted "$PWD" at /zap/wrk, the scan produced no
# report on every one of its first 7 nightly runs (2026-12-24 to
# 2026-12-30): the advisory step took its no-reports branch, exited 1,
# and the uploaded artifact held only zap-output.txt (~2.4 KB).
#
# The contract this guard pins:
#   1. A dedicated zap-wrk/ directory is created and made
#      world-writable (chmod 0777) BEFORE the docker run, so the
#      container user can write reports into it. Only that directory
#      is world-writable, never the whole workspace.
#   2. The container mounts "$PWD/zap-wrk:/zap/wrk:rw" — and never
#      the whole-workspace mount "$PWD:/zap/wrk" that caused the
#      defect.
#   3. Advisory semantics are unchanged: ZAP findings never fail the
#      job (exit 0 when a report exists), and the no-reports branch
#      still fails the step (exit 1) when neither
#      zap-wrk/zap-report.json nor zap-wrk/zap-report.html exists.
#   4. The upload step publishes zap-wrk/zap-report.html,
#      zap-wrk/zap-report.json and zap-output.txt.
#
# Usage: scripts/nightly-dast-writable.test.sh [workflow-path]
# With no argument it checks .github/workflows/nightly-dast.yml and
# then runs bite fixtures: mutated copies (chmod removed, whole-
# workspace mount restored, no-reports branch pointed at the old
# paths) that the same checks MUST reject. A bite that passes fails
# this test, so the guard cannot silently go soft.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

failures=0
note_fail() {
  echo "FAIL: $1" >&2
  failures=$((failures + 1))
}

# check_workflow <file> — 0 when the file satisfies the contract.
# Prints one FAIL line per broken clause; returns non-zero if any.
check_workflow() {
  local file="$1" rc=0
  local mkdir_line chmod_line docker_line
  mkdir_line="$(grep -n -F 'mkdir -p zap-wrk' "$file" | head -1 | cut -d: -f1)"
  chmod_line="$(grep -n -F 'chmod 0777 zap-wrk' "$file" | head -1 | cut -d: -f1)"
  docker_line="$(grep -n -F 'docker run' "$file" | head -1 | cut -d: -f1)"

  if [ -z "$mkdir_line" ]; then
    echo "FAIL: $file does not create the dedicated report directory (mkdir -p zap-wrk)" >&2; rc=1
  fi
  if [ -z "$chmod_line" ]; then
    echo "FAIL: $file does not make zap-wrk world-writable (chmod 0777 zap-wrk); the container zap user cannot write it" >&2; rc=1
  fi
  if [ -n "$mkdir_line" ] && [ -n "$docker_line" ] && [ "$mkdir_line" -ge "$docker_line" ]; then
    echo "FAIL: $file creates zap-wrk after the docker run (line $mkdir_line >= $docker_line)" >&2; rc=1
  fi
  if [ -n "$chmod_line" ] && [ -n "$docker_line" ] && [ "$chmod_line" -ge "$docker_line" ]; then
    echo "FAIL: $file chmods zap-wrk after the docker run (line $chmod_line >= $docker_line)" >&2; rc=1
  fi
  if ! grep -q -F -- '-v "$PWD/zap-wrk:/zap/wrk:rw"' "$file"; then
    echo "FAIL: $file does not mount the dedicated report directory (-v \"\$PWD/zap-wrk:/zap/wrk:rw\")" >&2; rc=1
  fi
  if grep -q -F -- '-v "$PWD:/zap/wrk' "$file"; then
    echo "FAIL: $file mounts the whole runner workspace at /zap/wrk; the container zap user cannot write it (the 7/7 no-report defect)" >&2; rc=1
  fi
  if ! grep -q -F 'if [ ! -f zap-wrk/zap-report.json ] && [ ! -f zap-wrk/zap-report.html ]; then' "$file"; then
    echo "FAIL: $file lost the no-reports failure branch on zap-wrk/zap-report.json|html" >&2; rc=1
  fi
  if ! grep -q -F 'ERROR: ZAP produced no reports; the scan could not run' "$file"; then
    echo "FAIL: $file lost the no-reports error message" >&2; rc=1
  fi
  # Advisory semantics: findings never fail the job. The scan step
  # must keep its unconditional exit 0 after the no-reports branch,
  # and must not gain a failure path keyed on ZAP's own exit code.
  if ! grep -q -E '^[[:space:]]+exit 0$' "$file"; then
    echo "FAIL: $file lost the advisory exit 0 (findings must never fail the job)" >&2; rc=1
  fi
  if grep -q -E 'exit "\$rc"|exit \$rc' "$file"; then
    echo "FAIL: $file propagates ZAP's exit code; the scan is advisory and findings must never fail the job" >&2; rc=1
  fi
  if ! grep -q -F 'zap-wrk/zap-report.html' "$file" || ! grep -q -F 'zap-wrk/zap-report.json' "$file"; then
    echo "FAIL: $file does not upload zap-wrk/zap-report.html and zap-wrk/zap-report.json" >&2; rc=1
  fi
  return $rc
}

TARGET="${1:-.github/workflows/nightly-dast.yml}"
if check_workflow "$TARGET"; then
  echo "PASS: $TARGET mounts a world-writable zap-wrk report directory and keeps advisory/no-reports semantics"
else
  note_fail "$TARGET breaks the nightly DAST report-directory contract"
fi

# Bite fixtures only make sense against the real workflow; when a
# path is passed explicitly the caller is running a bite themselves.
if [ $# -eq 0 ]; then
  WORK="$(mktemp -d)"
  trap 'rm -rf "$WORK"' EXIT

  bite() {
    local name="$1" file="$2"
    if check_workflow "$file" >/dev/null 2>&1; then
      note_fail "bite '$name' was NOT rejected; the guard has gone soft"
    else
      echo "PASS: bite '$name' rejected"
    fi
  }

  # Bite 1: chmod removed — zap-wrk exists but the zap user cannot write it.
  grep -v -F 'chmod 0777 zap-wrk' "$TARGET" >"$WORK/no-chmod.yml"
  bite "chmod removed" "$WORK/no-chmod.yml"

  # Bite 2: the original defect — whole workspace mounted at /zap/wrk.
  sed 's|-v "$PWD/zap-wrk:/zap/wrk:rw"|-v "$PWD:/zap/wrk:rw"|' "$TARGET" >"$WORK/whole-workspace.yml"
  bite "whole-workspace mount restored" "$WORK/whole-workspace.yml"

  # Bite 3: no-reports branch pointed back at the workspace root,
  # where reports no longer land — the step would fail every night.
  sed 's|zap-wrk/zap-report|zap-report|g' "$TARGET" >"$WORK/old-report-paths.yml"
  bite "no-reports branch on old paths" "$WORK/old-report-paths.yml"

  # Bite 4: advisory semantics weakened — ZAP findings fail the job.
  sed 's|^[[:space:]]*exit 0$|          exit "$rc"|' "$TARGET" >"$WORK/findings-fail.yml"
  bite "advisory exit 0 replaced by ZAP exit code" "$WORK/findings-fail.yml"
fi

if [ "$failures" -ne 0 ]; then
  echo "FAIL: nightly-dast-writable.test.sh: $failures failure(s)" >&2
  exit 1
fi
echo "PASS: nightly-dast-writable.test.sh"

#!/usr/bin/env bash
# Shared setup for the G43 quality gates. SOURCED, never executed:
#
#   SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
#   . "$SELF/quality-common.sh"
#
# It sets ROOT (repo root), cds there, puts $HOME/go/bin on PATH and
# defines quality_tmpdir.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
export PATH="$HOME/go/bin:$PATH"

BASELINE=config/quality/quality-baseline.json

# quality_tmpdir prints a temp directory readable by BOTH bash and native
# tools (go, python). On Windows/MSYS, `mktemp -d` returns an MSYS path
# (/tmp/...) that a native binary resolves against C:\tmp and cannot find;
# cygpath -m rewrites it to the mixed C:/... form that both understand.
# On Linux (CI) no rewriting is needed.
quality_tmpdir() {
  local d
  d="$(mktemp -d)"
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -m "$d"
  else
    printf '%s' "$d"
  fi
}

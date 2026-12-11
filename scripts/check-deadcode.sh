#!/usr/bin/env bash
# G43 dead-code gate.
#
# Counts unused code with staticcheck's U1000 check and fails when the
# count rises above the recorded baseline `deadcode_findings` in
# config/quality/quality-baseline.json.
#
#   staticcheck -checks=U1000 ./...
#
# Dependency: staticcheck is NOT vendored. Install with
#   go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
# IMPORTANT: build staticcheck with a toolchain at least as new as the
# module's (go1.27.4). A prebuilt binary built with an older toolchain
# cannot read go1.27 export data and fails with a spurious
# "export data version ... is greater than maximum supported version"
# error — that is a tool failure, not a dead-code result, and this gate
# refuses to report it as zero findings. Set STATICCHECK_REPORT=<path> to
# reuse a saved report.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
REPORT="${STATICCHECK_REPORT:-}"

if [ -z "$REPORT" ]; then
  if ! command -v staticcheck >/dev/null 2>&1; then
    echo "deadcode: staticcheck not found — install with:" >&2
    echo "  go install honnef.co/go/tools/cmd/staticcheck@v0.8.2" >&2
    echo "deadcode: build it with a toolchain >= the module's (go1.27.4), or it cannot read the export data." >&2
    exit 1
  fi
  REPORT="$WORK/staticcheck.txt"
  echo "deadcode: running staticcheck -checks=U1000 ./..."
  set +e
  staticcheck -checks=U1000 ./... > "$REPORT" 2>&1
  set -e
fi

if grep -qE 'internal error|export data version|panic:|failed to load' "$REPORT"; then
  echo "deadcode: staticcheck could not complete — refusing to report this as 'no dead code':" >&2
  head -10 "$REPORT" >&2
  exit 1
fi

COUNT="$(grep -cE '\(U1000\)' "$REPORT" || true)"
echo "deadcode: staticcheck U1000 findings = $COUNT"

printf '{"metrics":{"deadcode_findings":%s}}\n' "$COUNT" > "$MEASURED"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" deadcode_findings
echo "deadcode: PASS"

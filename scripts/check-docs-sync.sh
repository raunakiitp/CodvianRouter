#!/usr/bin/env bash
# G43 docs-sync gate.
#
# Regenerates the route-derived documents from the guard route table with
# the existing generator (scripts/gen-api-docs.py) and fails when the
# regeneration changes any committed output. The generated-docs freshness
# metric `generated_docs_stale_days` is 0 when the tree is in sync; when a
# regeneration differs it is the age (in days) of the committed
# docs/API_REFERENCE.md — the gate then fails (baseline is 0 days) and
# restores the tree so the gate leaves no side effects.
#
# Generated outputs (single source of truth: internal/server/guard.go's
# guardRouteTable): docs/API_REFERENCE.md, docs/llm.txt,
# tests/fixtures/v1/m8.21/routes.json, web/tryit.html.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"

OUTPUTS=(docs/API_REFERENCE.md docs/llm.txt tests/fixtures/v1/m8.21/routes.json web/tryit.html)

echo "docs-sync: regenerating from the guard route table"
if ! python3 scripts/gen-api-docs.py >"$WORK/gen.log" 2>&1; then
  echo "docs-sync: generator failed:" >&2
  cat "$WORK/gen.log" >&2
  git checkout -- "${OUTPUTS[@]}" 2>/dev/null || true
  exit 1
fi

STALE=0
DRIFT=0
if git diff --quiet -- "${OUTPUTS[@]}"; then
  echo "docs-sync: in sync — the committed generated docs match the guard route table"
else
  echo "docs-sync: FAIL — regenerating changed these generated files (commit the regenerated output):" >&2
  git diff --stat -- "${OUTPUTS[@]}" >&2
  git diff -- "${OUTPUTS[@]}" | head -120 >&2
  LAST="$(git log -1 --format=%ct -- docs/API_REFERENCE.md 2>/dev/null || echo 0)"
  NOW="$(date +%s)"
  if [ "${LAST:-0}" -gt 0 ] 2>/dev/null; then
    STALE=$(( (NOW - LAST) / 86400 ))
  fi
  # Leave the tree exactly as the gate found it.
  git checkout -- "${OUTPUTS[@]}" 2>/dev/null || true
  DRIFT=1
fi

printf '{"metrics":{"generated_docs_stale_days":%s}}\n' "$STALE" > "$MEASURED"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" generated_docs_stale_days
if [ "$DRIFT" -eq 1 ]; then
  exit 1
fi
echo "docs-sync: PASS"

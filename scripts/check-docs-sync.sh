#!/usr/bin/env bash
# G43 docs-sync gate, extended for Lane D11 / G58 docs.
#
# Regenerates every generated document from the code that is its source
# of truth and FAILS when the regeneration changes any committed output,
# so generated docs can never drift from routes, providers or config.
#
#   - routes:      internal/server/guard.go  (guardRouteTable)
#                  -> docs/API_REFERENCE.md, docs/llm.txt,
#                     tests/fixtures/v1/m8.21/routes.json, web/tryit.html
#                  (generator: python3 scripts/gen-api-docs.py)
#   - providers:   internal/catalog (live registry)
#                  -> docs/PROVIDERS.md
#                  (generator: go run scripts/gen-provider-reference.go)
#   - openapi:     internal/server (RouteTable())
#                  -> docs/openapi.yaml
#                  (generator: go run scripts/gen-openapi-yaml.go)
#   - config:      internal/config (Config struct + config types)
#                  -> docs/config/{index.md,fields/*.md,types/*.md}
#                  (generator: go run scripts/gen-config-docs.go)
#
# The tree is restored exactly as the gate found it (tracked outputs
# checked out; docs/config files put back to their pre-gate content;
# any output file created by the regeneration is removed), so a failing
# gate leaves no side effects.
#
# The generated-docs freshness metric `generated_docs_stale_days` is 0
# when the tree is in sync; when the route docs drift it is the age (in
# days) of the committed docs/API_REFERENCE.md — the gate then fails
# (baseline is 0 days).
#
# Usage: bash scripts/check-docs-sync.sh   (from anywhere; cds to repo root)
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"

# All committed generated outputs. docs/config/ is walked separately
# (the config generator rewrites it in full on every run).
ROUTE_OUTPUTS=(docs/API_REFERENCE.md docs/llm.txt tests/fixtures/v1/m8.21/routes.json web/tryit.html)
ALL_OUTPUTS=("${ROUTE_OUTPUTS[@]}" docs/PROVIDERS.md docs/openapi.yaml)

# snapshot <outfile>: "<sha1> <path>" lines for every existing output file, sorted.
snapshot() {
  : > "$1"
  for p in "${ALL_OUTPUTS[@]}"; do
    [ -f "$p" ] && printf '%s %s\n' "$(sha1sum "$p" | sed 's/ .*//')" "$p" >> "$1"
  done
  if [ -d docs/config ]; then
    find docs/config -type f -name '*.md' | sort | while read -r p; do
      printf '%s %s\n' "$(sha1sum "$p" | sed 's/ .*//')" "$p" >> "$1"
    done
  fi
  sort -o "$1" "$1"
}

# content <outfile>: copy every existing output file into <outfile> keeping
# relative paths, so restore_tree can put the pre-gate content back.
content_snapshot() {
  local out="$1" p d
  rm -rf "$out"
  mkdir -p "$out"
  for p in "${ALL_OUTPUTS[@]}"; do
    [ -f "$p" ] || continue
    d="$out/$(dirname "$p")"
    mkdir -p "$d"
    cp "$p" "$d/" 2>/dev/null || true
  done
  if [ -d docs/config ]; then
    mkdir -p "$out/docs/config"
    cp -r docs/config/. "$out/docs/config/" 2>/dev/null || true
  fi
}

BEFORE_SNAP="$WORK/before.snap"
CONTENT_BEFORE="$WORK/content-before"
snapshot "$BEFORE_SNAP"
content_snapshot "$CONTENT_BEFORE"

restore_tree() {
  # Put tracked outputs back exactly as they were.
  git checkout -- "${ALL_OUTPUTS[@]}" 2>/dev/null || true
  # docs/config: restore pre-gate content, drop files regeneration added.
  if [ -d "$CONTENT_BEFORE" ]; then
    find docs/config -type f -name '*.md' -delete 2>/dev/null || true
    [ -d "$CONTENT_BEFORE/docs/config" ] && cp -a "$CONTENT_BEFORE/docs/config/." docs/config/ 2>/dev/null || true
  fi
}

fail_gate() {
  echo "$1" >&2
  restore_tree
  LAST="$(git log -1 --format=%ct -- docs/API_REFERENCE.md 2>/dev/null || echo 0)"
  NOW="$(date +%s)"
  STALE=0
  if [ "${LAST:-0}" -gt 0 ] 2>/dev/null; then
    STALE=$(( (NOW - LAST) / 86400 ))
  fi
  printf '{"metrics":{"generated_docs_stale_days":%s}}\n' "$STALE" > "$MEASURED"
  # Compare against the baseline: any staleness is worse than 0 -> the
  # qualitymetrics compare exits non-zero and this gate fails.
  if ! GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" generated_docs_stale_days >"$WORK/compare.log" 2>&1; then
    cat "$WORK/compare.log" >&2 || true
  fi
  exit 1
}

echo "docs-sync: regenerating all generated docs from code"
if ! {
  python3 scripts/gen-api-docs.py >"$WORK/gen-api-docs.log" 2>&1 &&
  go run scripts/gen-provider-reference.go >"$WORK/gen-provider-reference.log" 2>&1 &&
  go run scripts/gen-openapi-yaml.go >"$WORK/gen-openapi-yaml.log" 2>&1 &&
  go run scripts/gen-config-docs.go >"$WORK/gen-config-docs.log" 2>&1
}; then
  echo "docs-sync: FAIL — a generator failed:" >&2
  for f in "$WORK"/gen-*.log; do
    [ -e "$f" ] || continue
    echo "--- $f" >&2
    cat "$f" >&2
  done
  restore_tree
  exit 1
fi

AFTER_SNAP="$WORK/after.snap"
snapshot "$AFTER_SNAP"
if ! diff -q "$BEFORE_SNAP" "$AFTER_SNAP" >/dev/null; then
  echo "docs-sync: FAIL — regenerating changed these generated files (commit the regenerated output):" >&2
  diff "$BEFORE_SNAP" "$AFTER_SNAP" | head -40 >&2 || true
  git diff -- "${ALL_OUTPUTS[@]}" | head -80 >&2 || true
  fail_gate "docs-sync: drift detected (see above); tree restored."
fi

echo "docs-sync: in sync — the committed generated docs match routes, providers and config"
STALE=0
printf '{"metrics":{"generated_docs_stale_days":%s}}\n' "$STALE" > "$MEASURED"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" generated_docs_stale_days
echo "docs-sync: PASS"

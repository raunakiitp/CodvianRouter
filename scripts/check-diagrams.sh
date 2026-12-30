#!/usr/bin/env bash
# check-diagrams.sh verifies the fifteen animated SVG diagrams that
# scripts/gen-diagrams.go renders into docs/diagrams/. It fails if any
# expected diagram is missing, is not an SVG, is not well-formed XML, or
# contains no animation (no <animate> element and no CSS @keyframes).
#
# Run from anywhere:  bash scripts/check-diagrams.sh
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dir="$root/docs/diagrams"

expected=(
  01-dashboard-home
  02-providers
  03-add-key-flow
  04-routing-flow
  05-failover-flow
  06-strategies
  07-usage
  08-cost
  09-evals
  10-webhooks
  11-guardrails
  12-org
  13-routing-trace
  14-eval-scorecard
  15-strategy-weights
)

fail=0
xml_check() {
  local f="$1"
  # Native Windows tools (python, xmllint) cannot read an MSYS path like
  # /c/Users/...; convert to a Windows path when cygpath is available.
  if command -v cygpath >/dev/null 2>&1; then
    f=$(cygpath -w "$f")
  fi
  if command -v xmllint >/dev/null 2>&1; then
    xmllint --noout "$f"
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c 'import sys, xml.dom.minidom as m; m.parse(sys.argv[1])' "$f"
  elif command -v python >/dev/null 2>&1; then
    python -c 'import sys, xml.dom.minidom as m; m.parse(sys.argv[1])' "$f"
  else
    # No XML tool available: fall back to a structural sanity check.
    grep -q '</svg>' "$f"
  fi
}

for name in "${expected[@]}"; do
  f="$dir/$name.svg"
  if [ ! -f "$f" ]; then
    echo "MISSING: $f" >&2
    fail=1
    continue
  fi
  if ! grep -q '<svg' "$f"; then
    echo "NOT AN SVG: $f" >&2
    fail=1
  fi
  if ! xml_check "$f"; then
    echo "MALFORMED XML: $f" >&2
    fail=1
  fi
  if ! grep -qE '<animate|@keyframes' "$f"; then
    echo "NO ANIMATION: $f" >&2
    fail=1
  fi
done

count=$(ls "$dir"/*.svg 2>/dev/null | wc -l | tr -d ' ')
if [ "$count" -ne 15 ]; then
  echo "EXPECTED 15 SVGs in $dir, found $count" >&2
  fail=1
fi

if [ "$fail" -eq 0 ]; then
  echo "check-diagrams: OK — 15/15 diagrams present, well-formed, animated"
fi
exit "$fail"

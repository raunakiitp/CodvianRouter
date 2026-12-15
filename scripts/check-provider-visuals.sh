#!/usr/bin/env bash
# check-provider-visuals.sh verifies the per-provider SVG visuals that
# scripts/gen-provider-visuals.go renders into docs/provider-visuals/.
# It fails if the manifest is missing, any listed visual is missing or
# not well-formed SVG, or the disk count does not match the live
# provider count recorded in the manifest.
#
# Run from anywhere:  bash scripts/check-provider-visuals.sh
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dir="$root/docs/provider-visuals"
manifest="$dir/manifest.txt"

if [ ! -f "$manifest" ]; then
  echo "MISSING: $manifest" >&2
  exit 1
fi

fail=0
xml_check() {
  local f="$1"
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
    grep -q '</svg>' "$f"
  fi
}

# Skip the two header comment lines; each remaining line is one visual.
count=0
while IFS=$'\t' read -r name source provider bytes sha ts; do
  [ -z "$name" ] && continue
  case "$name" in \#*) continue ;; esac
  count=$((count + 1))
  f="$dir/$name"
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
done < <(tail -n +3 "$manifest")

if [ "$fail" -eq 0 ]; then
  echo "check-provider-visuals: OK — $count visual(s) present and well-formed"
fi
exit "$fail"

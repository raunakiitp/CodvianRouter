#!/usr/bin/env bash
# check-provider-visuals.sh verifies the per-provider SVG visuals that
# scripts/gen-provider-visuals.go renders into docs/provider-visuals/.
#
# It fails if:
#   - the manifest is missing, or lacks the sha256 column;
#   - a listed visual is missing, not well-formed SVG, or its byte
#     count / SHA-256 no longer matches the manifest (tampered or
#     regenerated image without a manifest refresh);
#   - the number of listed visuals does not equal the number of .svg
#     files on disk.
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
err() { echo "check-provider-visuals: FAIL: $*" >&2; fail=1; }

grep -q $'\tsha256\t' "$manifest" || err "manifest lacks the sha256 column"

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    python3 -c 'import hashlib,sys; print(hashlib.sha256(open(sys.argv[1],"rb").read()).hexdigest())' "$1"
  fi
}

bytes_file() { wc -c < "$1" | tr -d ' '; }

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
  if ! printf '%s' "$sha" | grep -qE '^[0-9a-f]{64}$'; then
    echo "BAD SHA256 IN MANIFEST: $name ($sha)" >&2
    fail=1
    continue
  fi
  actual_bytes="$(bytes_file "$f")"
  actual_sha="$(sha256_file "$f")"
  if [ "$actual_bytes" != "$bytes" ]; then
    echo "BYTES MISMATCH: $f (manifest=$bytes actual=$actual_bytes)" >&2
    fail=1
  fi
  if [ "$actual_sha" != "$sha" ]; then
    echo "SHA256 MISMATCH: $f (manifest=$sha actual=$actual_sha)" >&2
    fail=1
  fi
done < <(tail -n +3 "$manifest")

svg_count=$(ls "$dir"/*.svg 2>/dev/null | wc -l | tr -d ' ')
if [ "$count" -ne "$svg_count" ]; then
  echo "COUNT MISMATCH: manifest lists $count visual(s), $svg_count .svg file(s) on disk" >&2
  fail=1
fi

if [ "$fail" -eq 0 ]; then
  echo "check-provider-visuals: OK — $count visual(s) present, well-formed, and SHA-256/byte-verified"
fi
exit "$fail"
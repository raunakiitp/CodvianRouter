#!/usr/bin/env bash
# scripts/check-screenshots-manifest.sh
#
# CI guard for the README screenshot manifest. The manifest is the audit
# trail for every README image: it records the view that was clicked, the
# breadcrumb, the login-overlay state, the feed fetch that completed, the
# feed's row count and the capture-time URL/scroll position, plus the
# byte count and SHA-256 of the PNG.
#
# This script fails (exit 1) when:
#   - the manifest is missing, or its header lacks the view/state/sha256
#     audit columns;
#   - a manifest row has no active view or does not record login=true
#     (login overlay hidden) and a completed feed URL;
#   - a listed PNG is missing, or its byte count / SHA-256 no longer
#     matches the manifest (corrupt or replaced image);
#   - a PNG exists on disk that is not in the manifest (stale or
#     uncommitted capture).
#
# Usage: bash scripts/check-screenshots-manifest.sh   (run from anywhere)
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
manifest="$root/docs/screenshots/manifest.txt"
shots="$root/docs/screenshots"

fail=0
err() { echo "check-screenshots-manifest: FAIL: $*" >&2; fail=1; }

if [ ! -f "$manifest" ]; then
  echo "check-screenshots-manifest: FAIL — missing $manifest" >&2
  exit 1
fi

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

# The manifest header must carry the audit columns (view, state, sha256).
grep -q $'\tview\t' "$manifest" || err "manifest header lacks the view audit column"
grep -q $'\tstate\t' "$manifest" || err "manifest header lacks the state audit column"
grep -q $'\tsha256\t' "$manifest" || err "manifest header lacks the sha256 column"

listed=0
declare -A seen=()

while IFS=$'\t' read -r name source kind view state detail bytes sha captured_at; do
  case "$name" in ''|\#*) continue ;; esac
  listed=$((listed + 1))
  [[ "$name" == *.png ]] || { err "$name: row name is not a .png"; continue; }
  if [ -n "${seen[$name]:-}" ]; then
    err "$name: duplicate manifest row"
    continue
  fi
  seen["$name"]=1

  f="$shots/$name"
  if [ ! -f "$f" ]; then
    err "$name: listed in manifest but missing on disk ($f)"
    continue
  fi

  [ -n "$view" ] || err "$name: empty view audit field"
  case "$state" in
    *"login=true"*) ;;
    *) err "$name: state does not record login=true (login overlay hidden)" ;;
  esac
  case "$state" in
    *"view=view-"*) ;;
    *) err "$name: state does not record an active view" ;;
  esac
  feed="$(printf '%s' "$state" | sed -n 's/.*feed=\([^ ]*\).*/\1/p')"
  [ -n "$feed" ] || err "$name: state does not record a completed feed URL"

  actual_bytes="$(bytes_file "$f")"
  actual_sha="$(sha256_file "$f")"
  if [ "$actual_bytes" != "$bytes" ]; then
    err "$name: byte count mismatch (manifest=$bytes actual=$actual_bytes)"
  fi
  if [ "$actual_sha" != "$sha" ]; then
    err "$name: SHA-256 mismatch (manifest=$sha actual=$actual_sha)"
  fi
  if ! printf '%s' "$sha" | grep -qE '^[0-9a-f]{64}$'; then
    err "$name: sha256 is not a 64-char lowercase hex digest"
  fi
done < "$manifest"

if [ "$listed" -eq 0 ]; then
  err "manifest has no capture rows"
fi

# No orphan PNGs: every file under docs/screenshots must be listed.
shopt -s nullglob
for f in "$shots"/*.png; do
  base="$(basename "$f")"
  if [ -z "${seen[$base]:-}" ]; then
    err "$base: PNG exists on disk but is not in the manifest"
  fi
done
shopt -u nullglob

if [ "$fail" -ne 0 ]; then
  echo "check-screenshots-manifest: FAIL" >&2
  exit 1
fi
echo "check-screenshots-manifest: OK — $listed captures, all SHAs/bytes and view/state audit fields verified"
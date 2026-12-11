#!/usr/bin/env bash
# scripts/check-readme-images.sh
#
# README image gate. Exits non-zero when either:
#   - README.md references an image file (HTML <img src="…"> or Markdown
#     ![…](…) ) that does not exist under docs/, or
#   - a file under docs/screenshots/ exists but is not referenced from
#     README.md.
# Remote URLs (http/https, data:, mailto:) and in-page anchors are ignored.
#
# Usage: bash scripts/check-readme-images.sh   (run from anywhere)
set -euo pipefail
cd "$(dirname "$0")/.."

readme=README.md
if [ ! -f "$readme" ]; then
  echo "check-readme-images: FAIL — $readme not found"
  exit 1
fi

fail=0

# 1. Collect the local image paths README references.
refs="$(
  {
    grep -oE 'src="[^"]+"' "$readme" | sed -E 's/^src="//; s/"$//'
    grep -oE '!\[[^]]*\]\([^)]+\)' "$readme" | sed -E 's/^!\[[^]]*\]\(//; s/\)$//'
  } | sed -E 's/[[:space:]]+$//' \
    | grep -vE '^(https?:|data:|mailto:|#)' \
    | grep -v '^$' \
    | sort -u
)"

# 2. Every referenced local image must exist on disk.
while IFS= read -r p; do
  [ -n "$p" ] || continue
  if [ ! -f "$p" ]; then
    echo "check-readme-images: MISSING — README references '$p' but the file does not exist"
    fail=1
  fi
done <<EOF
$refs
EOF

# 3. Every screenshot file must be referenced from README.md.
sh_count=0
if [ -d docs/screenshots ]; then
  for f in docs/screenshots/*.png; do
    [ -e "$f" ] || continue
    sh_count=$((sh_count + 1))
    if ! grep -qF "$f" "$readme"; then
      echo "check-readme-images: UNREFERENCED — '$f' is not referenced from $readme"
      fail=1
    fi
  done
fi

ref_count="$(printf '%s\n' "$refs" | grep -c . || true)"
if [ "$fail" -ne 0 ]; then
  echo "check-readme-images: FAIL"
  exit 1
fi
echo "check-readme-images: OK ($ref_count local images referenced, $sh_count screenshots all referenced)"

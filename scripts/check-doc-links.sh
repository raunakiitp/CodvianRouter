#!/usr/bin/env bash
# check-doc-links.sh — Codvian Router documentation link gate.
#
# Fails when any RELATIVE link in the given markdown docs does not
# resolve to an existing file (or directory) in the repository.
# Absolute URLs (http/https/mailto) and pure-anchor links (#...) are
# skipped; everything else must exist relative to the document's own
# directory. This keeps user-facing docs (GETTING-STARTED, DEPLOYMENT,
# DASHBOARD, ...) from drifting away from the files they point at.
#
# Usage:
#   bash scripts/check-doc-links.sh docs/GETTING-STARTED.md docs/DEPLOYMENT.md docs/DASHBOARD.md
#   bash scripts/check-doc-links.sh          # defaults to the three user docs

set -u

DOCS=(
  "docs/GETTING-STARTED.md"
  "docs/DEPLOYMENT.md"
  "docs/DASHBOARD.md"
)
if [ "$#" -gt 0 ]; then
  DOCS=("$@")
fi

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
broken=0
checked=0

for doc in "${DOCS[@]}"; do
  path="$repo_root/$doc"
  if [ ! -f "$path" ]; then
    echo "check-doc-links: document not found: $doc"
    broken=$((broken + 1))
    continue
  fi
  doc_dir="$(dirname "$path")"

  # Extract every [text](target) target (markdown links and images),
  # one per line, via grep + strip.
  targets="$(grep -oE '!?\[[^]]*\]\([^)]*\)' "$path" | sed -E 's/^!?\[[^]]*\]\(//; s/\)$//')"

  while IFS= read -r target; do
    case "$target" in
      ''|http://*|https://*|mailto:*|\#*) continue ;;
    esac
    # Strip a trailing #fragment or ?query before resolving.
    clean="${target%%\#*}"
    clean="${clean%%\?*}"
    [ -z "$clean" ] && continue
    # Skip absolute paths (repo-root-relative would be ambiguous in docs).
    case "$clean" in
      /*) continue ;;
    esac
    checked=$((checked + 1))
    resolved="$doc_dir/$clean"
    if [ ! -e "$resolved" ]; then
      echo "check-doc-links: BROKEN in $doc: [$target] -> $resolved"
      broken=$((broken + 1))
    fi
  done <<EOF
$targets
EOF
done

echo "check-doc-links: checked $checked relative link target(s) across ${#DOCS[@]} document(s)"
if [ "$broken" -gt 0 ]; then
  echo "check-doc-links: FAILED — $broken broken/unresolvable reference(s)"
  exit 1
fi
echo "check-doc-links: OK"
exit 0

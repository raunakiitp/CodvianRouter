#!/usr/bin/env bash
# G43 i18n gate.
#
# Extracts the dashboard's user-facing strings (see scripts/i18n_strings.py
# for the deterministic definition) and fails when a string is not present
# in web/i18n/manifest.json. The metric `i18n_untracked_strings` must stay
# at 0 (baseline in config/quality/quality-baseline.json).
#
#   bash scripts/check-i18n.sh            # gate
#   bash scripts/check-i18n.sh --update   # rewrite the manifest (deliberate)
#
# The FIRST run (no manifest) writes the manifest from the current
# dashboard and passes — the recorded set is the first MEASURED set, never
# invented.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

MANIFEST=web/i18n/manifest.json
WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
STRINGS="$WORK/strings.json"

echo "i18n: extracting user-facing strings from web/index.html"
python3 scripts/i18n_strings.py extract web/index.html > "$STRINGS"

UNTRACKED=0
if [ "${1:-}" = "--update" ] || [ ! -f "$MANIFEST" ]; then
  python3 scripts/i18n_strings.py write "$MANIFEST" "$STRINGS"
else
  if python3 scripts/i18n_strings.py check "$MANIFEST" "$STRINGS"; then
    UNTRACKED=0
  else
    UNTRACKED="$(python3 - "$MANIFEST" "$STRINGS" <<'PY'
import json, sys
known = set(json.load(open(sys.argv[1], encoding="utf-8"))["strings"])
now = set(json.load(open(sys.argv[2], encoding="utf-8"))["strings"])
print(len(now - known))
PY
)"
  fi
fi

printf '{"metrics":{"i18n_untracked_strings":%s}}\n' "$UNTRACKED" > "$MEASURED"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" i18n_untracked_strings
echo "i18n: PASS"

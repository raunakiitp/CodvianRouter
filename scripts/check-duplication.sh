#!/usr/bin/env bash
# G43 duplication gate.
#
# Recomputes line-based duplication over cmd/ and internal/ with
# `go run ./scripts/qualitymetrics duplication` (method stated in
# internal/quality) and fails when it rises above the recorded baseline
# `duplication_percent` in config/quality/quality-baseline.json.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
DUP="$WORK/duplication.json"

echo "duplication: measuring line-based clone coverage over cmd/ and internal/"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics duplication cmd internal > "$DUP"

python3 - "$DUP" "$MEASURED" <<'PY'
import json, sys
doc = json.load(open(sys.argv[1], encoding="utf-8"))
pct = doc["duplication_percent"]
print(f"duplication: {pct:.3f}% ({doc['duplicated_lines']}/{doc['lines']} normalized lines; "
      f"window={doc['window_lines']} lines)")
json.dump({"metrics": {"duplication_percent": round(pct, 3)}},
          open(sys.argv[2], "w", encoding="utf-8"))
PY

GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" duplication_percent
echo "duplication: PASS"

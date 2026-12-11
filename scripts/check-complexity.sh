#!/usr/bin/env bash
# G43 complexity gate.
#
# Recomputes max cyclomatic complexity per function over cmd/ and internal/
# with `go run ./scripts/qualitymetrics complexity` (method stated in
# internal/quality) and fails when it rises above the recorded baseline
# `max_function_complexity` in config/quality/quality-baseline.json.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
CX="$WORK/complexity.json"

echo "complexity: measuring max cyclomatic complexity over cmd/ and internal/"
GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics complexity cmd internal > "$CX"

python3 - "$CX" "$MEASURED" <<'PY'
import json, sys
doc = json.load(open(sys.argv[1], encoding="utf-8"))
worst = doc.get("worst") or {}
print(f"complexity: functions={doc['functions']} files={doc['files_scanned']} "
      f"max={doc['max_complexity']} ({worst.get('func','?')} at {worst.get('file','?')}:{worst.get('line','?')})")
json.dump({"metrics": {"max_function_complexity": doc["max_complexity"]}},
          open(sys.argv[2], "w", encoding="utf-8"))
PY

GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" max_function_complexity
echo "complexity: PASS"

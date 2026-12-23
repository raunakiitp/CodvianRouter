#!/usr/bin/env bash
# Bite: make volumeMounts/initContainers/volumes unconditional so
# persistence=false still mounts the volume (neutralises the fix).
# {{- if true }} keeps the template valid (no orphaned {{- end }}).
# Usage: helm-persist-bite.sh <ROOT>
set -euo pipefail
ROOT="$1"
python3 - "$ROOT" <<'PYEOF'
import sys
from pathlib import Path
root = sys.argv[1]
p = Path(root) / 'deploy/helm/codvian-router/templates/deployment.yaml'
t = p.read_text()
t = t.replace('          {{- if .Values.persistence.enabled }}', '          {{- if true }}')
t = t.replace('      {{- if .Values.persistence.enabled }}', '      {{- if true }}')
p.write_text(t)
PYEOF
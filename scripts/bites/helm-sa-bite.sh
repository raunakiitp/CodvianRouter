#!/usr/bin/env bash
# Bite: make serviceAccount.name ignored (use fullname instead).
# Usage: helm-sa-bite.sh <ROOT>
set -euo pipefail
ROOT="$1"
python3 - "$ROOT" <<'PYEOF'
import sys
from pathlib import Path
root = sys.argv[1]
p = Path(root) / 'deploy/helm/codvian-router/templates/deployment.yaml'
t = p.read_text()
t = t.replace('serviceAccountName: {{ include "codvian-router.serviceAccountName" . }}',
              'serviceAccountName: {{ include "codvian-router.fullname" . }}')
p.write_text(t)
PYEOF
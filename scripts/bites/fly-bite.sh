#!/usr/bin/env bash
# Bite: revert fly.toml listen to loopback-only, drop metrics port.
# Usage: fly-bite.sh <ROOT>
set -euo pipefail
ROOT="$1"
python3 -c "from pathlib import Path; p=Path('${ROOT}/fly.toml'); t=p.read_text(); t=t.replace('serve --init --key-file /home/nonroot/.config/codvian-router/gateway-key --listen 0.0.0.0:20128 --metrics-addr 0.0.0.0:20129','serve --listen 127.0.0.1:20128'); p.write_text(t)"
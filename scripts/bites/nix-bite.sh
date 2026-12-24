#!/usr/bin/env bash
# Bite: revert vendorHash to fakeSha256 (neutralises the real hash).
# Usage: nix-bite.sh <ROOT>
set -euo pipefail
ROOT="$1"
python3 -c "import re; from pathlib import Path; p=Path('${ROOT}/flake.nix'); t=p.read_text(); t2=re.sub(r'vendorHash = \"[^\"]+\";', 'vendorHash = pkgs.lib.fakeSha256;', t, count=1); assert t2 != t, 'vendorHash string not found'; p.write_text(t2)"

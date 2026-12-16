#!/usr/bin/env bash
# Bite: revert vendorHash to fakeSha256 (neutralises the real hash).
# Usage: nix-bite.sh <ROOT>
set -euo pipefail
ROOT="$1"
python3 -c "from pathlib import Path; p=Path('${ROOT}/flake.nix'); t=p.read_text(); t=t.replace('vendorHash = \"sha256-Bx+R28hi9659PsxS6F/0nCdCeZro8oT/KMnoS+hHCc4=\";','vendorHash = pkgs.lib.fakeSha256;'); p.write_text(t)"
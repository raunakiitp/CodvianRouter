#!/usr/bin/env python3
# scripts/nix-vendor-hash.py — recompute the Nix vendorHash for this repo.
#
# Nix's buildGoModule vendorHash is the SRI sha256 of the NAR
# serialization of the `go mod vendor` output tree. This script
# recomputes that hash from the current go.mod/go.sum/source tree and
# either prints it or checks it against flake.nix, so the deploy guards
# prove the hash instead of grepping for a string that is already there.
#
# Usage:
#   nix-vendor-hash.py                print the recomputed SRI hash
#   nix-vendor-hash.py --check FILE   exit 0 iff FILE's vendorHash equals
#                                     the recomputed hash (fakeSha256 or
#                                     any other value exits 1)
#
# The vendor tree is produced in a temporary copy of the repo so the
# working tree is never dirtied. Requires `go` on PATH.

import base64
import hashlib
import os
import re
import shutil
import struct
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def nar_string(data: bytes) -> bytes:
    pad = (8 - len(data) % 8) % 8
    return struct.pack("<Q", len(data)) + data + b"\x00" * pad


def nar_node(path: Path) -> bytes:
    out = [nar_string(b"("), nar_string(b"type")]
    if path.is_symlink():
        out.append(nar_string(b"symlink"))
        out.append(nar_string(b"target"))
        out.append(nar_string(os.readlink(path).encode()))
    elif path.is_dir():
        out.append(nar_string(b"directory"))
        for entry in sorted(os.listdir(path)):
            out.append(nar_string(b"entry"))
            out.append(nar_string(b"("))
            out.append(nar_string(b"name"))
            out.append(nar_string(entry.encode()))
            out.append(nar_string(b"node"))
            out.append(nar_node(path / entry))
            out.append(nar_string(b")"))
    else:
        out.append(nar_string(b"regular"))
        if os.access(path, os.X_OK):
            out.append(nar_string(b"executable"))
            out.append(nar_string(b""))
        out.append(nar_string(b"contents"))
        out.append(nar_string(path.read_bytes()))
    out.append(nar_string(b")"))
    return b"".join(out)


def vendor_tree_hash() -> str:
    with tempfile.TemporaryDirectory(prefix="codvian-vendor-") as tmp:
        work = Path(tmp) / "repo"
        shutil.copytree(
            ROOT,
            work,
            ignore=shutil.ignore_patterns(".git", "vendor", "__pycache__"),
        )
        env = dict(os.environ)
        env.setdefault("GOFLAGS", "-mod=mod")
        env.setdefault("GOTOOLCHAIN", "local")
        proc = subprocess.run(
            ["go", "mod", "vendor"],
            cwd=work,
            env=env,
            capture_output=True,
            text=True,
        )
        if proc.returncode != 0:
            sys.stderr.write(proc.stdout)
            sys.stderr.write(proc.stderr)
            raise SystemExit("go mod vendor failed")
        vendor = work / "vendor"
        if not vendor.is_dir():
            raise SystemExit("go mod vendor produced no vendor/ directory")
        digest = hashlib.sha256(nar_node(vendor)).digest()
        return "sha256-" + base64.b64encode(digest).decode()


def main() -> int:
    want = vendor_tree_hash()
    if len(sys.argv) == 1:
        print(want)
        return 0
    if len(sys.argv) == 3 and sys.argv[1] == "--check":
        text = Path(sys.argv[2]).read_text(encoding="utf-8")
        m = re.search(r'vendorHash\s*=\s*"([^"]+)"', text)
        if not m:
            print(f"FAIL: {sys.argv[2]} has no string vendorHash (want {want})")
            return 1
        if m.group(1) != want:
            print(f"FAIL: vendorHash {m.group(1)} != recomputed {want}")
            return 1
        print(f"PASS: vendorHash matches recomputed {want}")
        return 0
    sys.stderr.write(__doc__)
    return 2


if __name__ == "__main__":
    raise SystemExit(main())

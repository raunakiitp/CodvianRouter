#!/usr/bin/env python3
"""Sync check: code's getenv set must exactly match .env.example keys.

Exits non-zero (and prints the diff) when the code reads an environment
variable that .env.example does not list, or when .env.example lists a
variable the code no longer reads. This keeps documentation and code in sync.

Usage:
    python3 scripts/sync-env-check.py
"""

from __future__ import annotations

import importlib.util
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

# Load the generator (gen-env-docs.py, hyphenated script name) by path so both
# sides use identical collection rules.
_GEN_PATH = os.path.join(ROOT, "scripts", "gen-env-docs.py")
_gen_spec = importlib.util.spec_from_file_location("gen_env_docs", _GEN_PATH)
gen_env_docs = importlib.util.module_from_spec(_gen_spec)
_gen_spec.loader.exec_module(gen_env_docs)


def main() -> int:
    code_envs = set(gen_env_docs.collect_code_envs(ROOT).keys())
    example_path = os.path.join(ROOT, ".env.example")
    if not os.path.exists(example_path):
        print("FAIL: .env.example does not exist; run scripts/gen-env-docs.py first")
        return 1
    example_envs = set(gen_env_docs.parse_env_example(example_path))

    missing_from_example = sorted(code_envs - example_envs)
    extra_in_example = sorted(example_envs - code_envs)

    ok = True
    if missing_from_example:
        ok = False
        print("FAIL: code reads env vars not listed in .env.example:")
        for v in missing_from_example:
            print(f"  + {v}")
    if extra_in_example:
        ok = False
        print("FAIL: .env.example lists env vars the code does not read:")
        for v in extra_in_example:
            print(f"  - {v}")
    if ok:
        print(f"OK: {len(code_envs)} environment variables in sync between code and .env.example")
        return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())

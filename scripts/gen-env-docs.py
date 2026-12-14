#!/usr/bin/env python3
"""Generate .env.example from the code's os.Getenv/os.LookupEnv set.

The list is derived *from the code*, not hand-written: this script scans all
non-test .go files for `os.Getenv(...)` / `os.LookupEnv(...)` calls whose
argument is a string literal or a package-level constant resolvable to a
string literal, then emits `.env.example` listing every derived variable with
an empty value or an obvious placeholder (never a real secret).

Usage:
    python3 scripts/gen-env-docs.py            # regenerate .env.example
    python3 scripts/sync-env-check.py          # verify code set == .env.example
"""

from __future__ import annotations

import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

# ---------------------------------------------------------------------------
# Variables that are the Go runtime's own or the operating system's, not the
# router's configuration. Excluded from .env.example and from the sync check.
# Applied identically to generation and checking so both sides stay in sync.
# ---------------------------------------------------------------------------
EXCLUDED = {
    "GOGC",          # Go garbage-collector knob (runtime)
    "GOMEMLIMIT",    # Go memory-limit knob (runtime)
    "PATH",          # OS search path
    "SystemRoot",    # Windows system root
    "LOCALAPPDATA",  # Windows user app data (OS folder)
}

GETENV_RE = re.compile(r"os\.(?:Getenv|LookupEnv)\s*\(\s*([^)]+?)\s*\)")
# A const member line: `Name = "value"` (inside a `const (...)` block).
CONST_MEMBER_RE = re.compile(r"^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*\"([^\"]*)\"\s*$")
# A single-line const declaration: `const Name = "value"`.
CONST_LINE_RE = re.compile(r"^\s*const\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*\"([^\"]*)\"\s*$")


def scan_file_constants(path: str) -> dict[str, str]:
    """Return {const_name: string_value} for one file, statefully tracking
    `const (...)` blocks so random assignments inside functions are ignored."""
    consts: dict[str, str] = {}
    in_block = False
    with open(path, "r", encoding="utf-8", errors="replace") as f:
        for line in f:
            stripped = line.strip()
            if stripped == "const" or stripped.startswith("const ("):
                in_block = True
                continue
            if in_block and stripped == "}":
                in_block = False
                continue
            if in_block:
                m = CONST_MEMBER_RE.match(line)
                if m:
                    consts[m.group(1)] = m.group(2)
                    continue
            m = CONST_LINE_RE.match(line)
            if m:
                consts[m.group(1)] = m.group(2)
    return consts


def collect_constants(root: str) -> dict[str, str]:
    """Global {const_name: string_value} across all non-test .go files."""
    global_consts: dict[str, str] = {}
    for dirpath, _dirs, files in os.walk(root):
        if ".git" in dirpath.split(os.sep):
            continue
        for fn in files:
            if not fn.endswith(".go") or fn.endswith("_test.go"):
                continue
            for name, val in scan_file_constants(os.path.join(dirpath, fn)).items():
                global_consts.setdefault(name, val)
    return global_consts


def resolve_arg(arg: str, consts: dict[str, str]) -> str | None:
    """Resolve a getenv argument to a literal string, or None if not static."""
    arg = arg.strip()
    # Direct string literal: "VAR"
    m = re.match(r'^"([^"]*)"$', arg)
    if m:
        return m.group(1)
    # Package-qualified: tray.SupervisedEnv -> resolve 'SupervisedEnv'
    m = re.match(r"^[A-Za-z_][A-Za-z0-9_]*\.([A-Za-z_][A-Za-z0-9_]*)$", arg)
    if m:
        return consts.get(m.group(1))
    # Bare constant name
    m = re.match(r"^([A-Za-z_][A-Za-z0-9_]*)$", arg)
    if m:
        return consts.get(m.group(1))
    return None  # dynamic (variable / parameter / concat) -> cannot derive


def collect_code_envs(root: str) -> dict[str, list[str]]:
    """Scan non-test .go files; return {env_var: [evidence file:line]}."""
    consts = collect_constants(root)
    found: dict[str, list[str]] = {}
    for dirpath, _dirs, files in os.walk(root):
        if ".git" in dirpath.split(os.sep):
            continue
        for fn in files:
            if not fn.endswith(".go") or fn.endswith("_test.go"):
                continue
            path = os.path.join(dirpath, fn)
            rel = os.path.relpath(path, ROOT)
            with open(path, "r", encoding="utf-8", errors="replace") as f:
                for lineno, line in enumerate(f, 1):
                    for m in GETENV_RE.finditer(line):
                        resolved = resolve_arg(m.group(1), consts)
                        if resolved is None:
                            continue
                        if resolved in EXCLUDED:
                            continue
                        found.setdefault(resolved, []).append(f"{rel}:{lineno}")
    return found


def value_for(var: str) -> str:
    """Return the .env.example value: empty or an obvious placeholder."""
    low = var.lower()
    if any(k in low for k in ("_key", "_token", "_secret", "_password", "api_key")):
        return f"your-{low}-here"
    if any(k in low for k in ("_url", "_base", "_addr", "_endpoint", "_path", "_dir", "_file")):
        return ""
    return ""


def write_env_example(envs: dict[str, list[str]], out_path: str) -> None:
    lines = [
        "# Codvian Router environment variables.",
        "#",
        "# This file is GENERATED from the code's os.Getenv/os.LookupEnv set by",
        "# scripts/gen-env-docs.py. Do not edit by hand; re-run the generator",
        "# whenever the code reads a new environment variable.",
        "#",
        "# Every value is intentionally empty or an obvious placeholder. No real",
        "# credentials or secrets appear here.",
        "",
    ]
    for var in sorted(envs):
        val = value_for(var)
        if val:
            lines.append(f'{var}="{val}"')
        else:
            lines.append(f"{var}=")
    lines.append("")
    with open(out_path, "w", encoding="utf-8", newline="") as f:
        f.write("\n".join(lines))


def parse_env_example(path: str) -> list[str]:
    vars_: list[str] = []
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            if "=" in line:
                vars_.append(line.split("=", 1)[0].strip())
    return vars_


def main() -> int:
    envs = collect_code_envs(ROOT)
    out_path = os.path.join(ROOT, ".env.example")
    write_env_example(envs, out_path)

    print(f"Derived {len(envs)} environment variables from production code.")
    for var in sorted(envs):
        print(f"  {var}")
    print(f"\nWrote {out_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())

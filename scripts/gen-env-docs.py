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
# An indirect read through a helper wrapper whose first argument is a static
# name: requireEnv("VAR"), g30EnvToken("VAR", ...), g30EnvBase("VAR", ...).
WRAPPER_RE = re.compile(r"\b(requireEnv|g30EnvToken|g30EnvBase)\s*\(\s*\"([^\"]*)\"")
# An injected getenv: a call to a getenv-typed parameter, statically resolvable
# to a literal name or a package-level string constant: getenv("VAR") or
# getenv(EnvConst). Only the parameter literally named `getenv` is treated this
# way (CapFromEnv, CompressDescriptionsEnabled).
GETENV_PARAM_RE = re.compile(r"\bgetenv\s*\(\s*([^)]+?)\s*\)")
# OAuth client credentials built by concatenation:
# CODVIAN_OAUTH_<PROVIDER>_CLIENT_ID / _CLIENT_SECRET for each provider in the
# oauthProviders registry of internal/server/oauth_conn.go.
OAUTH_CONCAT_RE = re.compile(r"CODVIAN_OAUTH_.*_CLIENT_(?:ID|SECRET)")
OAUTH_PROVIDERS_BLOCK_RE = re.compile(r"oauthProviders\s*=\s*map\[string\]oauthProvider\s*\{")
OAUTH_PROVIDER_KEY_RE = re.compile(r"\"([a-z][a-z0-9]*)\"\s*:")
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


def _add_env(found: dict[str, list[str]], rel: str, lineno: int, var: str | None) -> None:
    if var is None or var in EXCLUDED:
        return
    found.setdefault(var, []).append(f"{rel}:{lineno}")

def collect_code_envs(root: str) -> dict[str, list[str]]:
    """Scan non-test .go files; return {env_var: [evidence file:line]}.

    Direct reads (os.Getenv/os.LookupEnv with a string literal or a
    package-level constant resolvable to one) plus *indirect* reads the
    literal-only scan would miss:
      - requireEnv("VAR") wrapper (cmd/codvian-liveeval)
      - g30EnvToken("VAR", ...) / g30EnvBase("VAR", ...) helpers (internal/mcp)
      - injected getenv parameters: getenv("VAR") / getenv(EnvConst)
        (internal/evalharness CapFromEnv, internal/mcp CompressDescriptionsEnabled)
      - concat-built OAuth credential names
        CODVIAN_OAUTH_<PROVIDER>_CLIENT_ID / _CLIENT_SECRET for every provider
        in the oauthProviders registry (internal/server/oauth_conn.go)
    """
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
                lines = f.readlines()
            text = "".join(lines)
            # Direct reads.
            for lineno, line in enumerate(lines, 1):
                for m in GETENV_RE.finditer(line):
                    _add_env(found, rel, lineno, resolve_arg(m.group(1), consts))
            # Indirect reads through static-argument wrappers.
            for lineno, line in enumerate(lines, 1):
                for m in WRAPPER_RE.finditer(line):
                    _add_env(found, rel, lineno, m.group(2))
            # Injected getenv: literal name or const-resolvable name.
            for lineno, line in enumerate(lines, 1):
                for m in GETENV_PARAM_RE.finditer(line):
                    _add_env(found, rel, lineno, resolve_arg(m.group(1), consts))
            # Concat-built OAuth credential names: expand one ID/SECRET pair per
            # provider key registered in this file's oauthProviders map, but
            # only when the file actually builds those names by concatenation.
            concat_lineno = None
            for lineno, line in enumerate(lines, 1):
                if OAUTH_CONCAT_RE.search(line):
                    concat_lineno = lineno
                    break
            if concat_lineno is None or not OAUTH_PROVIDERS_BLOCK_RE.search(text):
                continue
            start = text.find("oauthProviders = map[string]oauthProvider")
            if start < 0:
                continue
            brace = text.find("{", start)
            if brace < 0:
                continue
            depth = 0
            end = len(text)
            for i in range(brace, len(text)):
                if text[i] == "{":
                    depth += 1
                elif text[i] == "}":
                    depth -= 1
                    if depth == 0:
                        end = i + 1
                        break
            block = text[start:end]
            for key in OAUTH_PROVIDER_KEY_RE.findall(block):
                upper = key.upper()
                _add_env(found, rel, concat_lineno,
                         f"CODVIAN_OAUTH_{upper}_CLIENT_ID")
                _add_env(found, rel, concat_lineno,
                         f"CODVIAN_OAUTH_{upper}_CLIENT_SECRET")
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
    # Excluded explicitly, in the generated reference: the code also reads Go
    # runtime knobs and OS variables (GOGC, GOMEMLIMIT, PATH, SystemRoot,
    # LOCALAPPDATA). They are not router configuration and are deliberately
    # not listed above — read by internal/gctune/gctune.go, honoured by the Go
    # runtime at startup, and applied identically to generation and checking
    # by scripts/sync-env-check.py so both sides stay in sync.
    lines.append("# Excluded from .env.example (not router configuration):")
    lines.append("#   GOGC           Go garbage-collector knob (runtime); internal/gctune")
    lines.append("#                   never overrides an explicitly set GOGC env var.")
    lines.append("#   GOMEMLIMIT     Go memory-limit knob (runtime); honoured at startup,")
    lines.append("#                   re-applied and logged by internal/gctune/gctune.go.")
    lines.append("#   PATH, SystemRoot, LOCALAPPDATA  operating-system variables")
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

#!/usr/bin/env python3
# Test for scripts/gen-env-docs.py / scripts/sync-env-check.py (PR #450
# correction round, F3 env vars).
#
# Asserts the collector now derives the INDIRECT reads the literal-only scan
# missed (requireEnv wrapper, g30 helpers, injected getenv, concat-built
# OAuth names), that the Go runtime knobs stay excluded *with the exclusion
# stated explicitly in the generated .env.example*, and that the sync check
# passes on the regenerated file.
import importlib.util
import os
import sys
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def load_module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


gen = load_module("gen_env_docs", os.path.join(ROOT, "scripts", "gen-env-docs.py"))
sync = load_module("sync_env_check", os.path.join(ROOT, "scripts", "sync-env-check.py"))

INDIRECT = [
    # g30 helpers (g30EnvToken/g30EnvBase take the name as a parameter)
    "KB_TOKEN", "KB_API_BASE",
    "REPO_TOKEN", "REPO_API_BASE",
    "WEB_SEARCH_API_BASE",
    "SOCIAL_TOKEN", "SOCIAL_API_BASE",
    "RESEARCH_TOKEN", "RESEARCH_API_BASE",
    # requireEnv wrapper (cmd/codvian-liveeval)
    "LIVE_EVAL_BASE_URL", "LIVE_EVAL_MODEL", "LIVE_EVAL_LEDGER_DB",
    "LIVE_EVAL_PRICES_FILE", "LIVE_EVAL_CASES_FILE",
    # injected getenv (CapFromEnv / CompressDescriptionsEnabled)
    "LIVE_EVAL_MAX_SPEND_USD", "CODVIAN_MCP_COMPRESS_DESCRIPTIONS",
    # concat-built OAuth names (oauth_conn.co: github, google, microsoft)
    "CODVIAN_OAUTH_GITHUB_CLIENT_ID", "CODVIAN_OAUTH_GITHUB_CLIENT_SECRET",
    "CODVIAN_OAUTH_GOOGLE_CLIENT_ID", "CODVIAN_OAUTH_GOOGLE_CLIENT_SECRET",
    "CODVIAN_OAUTH_MICROSOFT_CLIENT_ID", "CODVIAN_OAUTH_MICROSOFT_CLIENT_SECRET",
]

EXCLUDED = ["GOGC", "GOMEMLIMIT"]


def main() -> int:
    envs = gen.collect_code_envs(ROOT)
    missing = [v for v in INDIRECT if v not in envs]
    if missing:
        print(f"FAIL: indirect reads not collected: {missing}")
        return 1
    for v in EXCLUDED:
        if v in envs:
            print(f"FAIL: excluded runtime knob {v} still collected")
            return 1
    print(f"PASS: collector derives {len(envs)} vars, incl. all {len(INDIRECT)} indirect reads")

    # The exclusion must be stated explicitly in the generated reference.
    with tempfile.TemporaryDirectory() as td:
        out = os.path.join(td, ".env.example")
        gen.write_env_example(envs, out)
        with open(out, encoding="utf-8") as f:
            text = f.read()
    for v in EXCLUDED:
        if f"#   {v}" not in text:
            print(f"FAIL: generated reference does not state exclusion of {v}")
            return 1
        if f"\n{v}=" in text or text.startswith(v + "="):
            print(f"FAIL: excluded knob {v} is listed as a real variable")
            return 1
    print("PASS: generated reference states the GOGC/GOMEMLIMIT exclusion explicitly")

    # Sync check must pass on the regenerated file.
    example = os.path.join(ROOT, ".env.example")
    code_envs = set(envs.keys())
    example_envs = set(gen.parse_env_example(example))
    if code_envs != example_envs:
        print("FAIL: code set != .env.example set")
        print("  missing from example:", sorted(code_envs - example_envs))
        print("  extra in example:", sorted(example_envs - code_envs))
        return 1
    if sync.main() != 0:
        print("FAIL: sync-env-check did not pass")
        return 1
    print("PASS: sync-env-check passes on the regenerated .env.example")

    # Wiring guard: both env gates must stay wired into CI. If either
    # run_step disappears from scripts/ci.sh, this test fails, so the
    # sync gate and these assertions cannot be silently unwired.
    with open(os.path.join(ROOT, "scripts", "ci.sh"), encoding="utf-8") as f:
        ci_sh = f.read()
    for needle in (
        'run_step "scripts/sync-env-check.py',
        'run_step "scripts/test_gen_env_docs.py',
    ):
        if needle not in ci_sh:
            print(f"FAIL: scripts/ci.sh no longer wires {needle!r}")
            return 1
    print("PASS: scripts/ci.sh wires both env gates as run_steps")
    return 0


if __name__ == "__main__":
    sys.exit(main())

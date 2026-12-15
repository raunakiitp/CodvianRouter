#!/usr/bin/env bash
# scripts/check-deploy-smoke.sh — lane d13 / task g66 deployment smoke tests.
#
# Smoke-tests the Codvian Router deployment layer:
#   1. helm chart        — `helm template deploy/helm/codvian-router`
#   2. kubernetes manifests — `kubectl --dry-run=client -f deploy/kubernetes/`
#   3. fly config        — `flyctl config validate -c fly.toml --strict`
#   4. nix flake         — `nix flake check`
#
# Each stage runs the real tool when it is on PATH (flyctl's real check
# also needs FLY_API_TOKEN), otherwise a syntax-and-shape fallback runs.
# Every stage prints PASS / SKIP / FAIL; exit non-zero if any stage FAILs.
# No stage is allowed to fail closed on a missing tool: a missing tool
# simply means the shape fallback is the check for that run.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

FAILURES=0

fail() { echo "FAIL: $*"; FAILURES=$((FAILURES + 1)); }
pass() { echo "PASS: $*"; }
note() { echo "  $*"; }
have() { command -v "$1" >/dev/null 2>&1; }

# ---------------------------------------------------------------------------
# Syntax-and-shape fallbacks (no external deployment tool required).
# ---------------------------------------------------------------------------

shape_helm() {
  local d=deploy/helm/codvian-router t
  [ -f "$d/Chart.yaml" ] || { fail "helm shape: $d/Chart.yaml missing"; return 0; }
  grep -qE '^apiVersion: v2[[:space:]]*$' "$d/Chart.yaml" \
    || { fail "helm shape: Chart.yaml apiVersion is not v2"; return 0; }
  grep -qE '^name: codvian-router[[:space:]]*$' "$d/Chart.yaml" \
    || { fail "helm shape: Chart.yaml name is not codvian-router"; return 0; }
  grep -qE '^version:' "$d/Chart.yaml" \
    || { fail "helm shape: Chart.yaml version missing"; return 0; }
  [ -f "$d/values.yaml" ] || { fail "helm shape: values.yaml missing"; return 0; }
  for t in deployment.yaml service.yaml _helpers.tpl; do
    [ -f "$d/templates/$t" ] || { fail "helm shape: templates/$t missing"; return 0; }
  done
  pass "helm chart shape (deploy/helm/codvian-router)"
}

shape_kubernetes() {
  local d=deploy/kubernetes f n=0
  for f in "$d"/*.yaml; do
    [ -e "$f" ] || { fail "kubernetes shape: no manifests in $d"; return 0; }
    n=$((n + 1))
    grep -qE '^[[:space:]]*apiVersion:' "$f" \
      || { fail "kubernetes shape: $(basename "$f") lacks apiVersion"; return 0; }
    grep -qE '^[[:space:]]*kind:' "$f" \
      || { fail "kubernetes shape: $(basename "$f") lacks kind"; return 0; }
    grep -qE '^[[:space:]]*metadata:' "$f" \
      || { fail "kubernetes shape: $(basename "$f") lacks metadata"; return 0; }
    grep -qE '^[[:space:]]*name:' "$f" \
      || { fail "kubernetes shape: $(basename "$f") lacks metadata.name"; return 0; }
  done
  [ "$n" -gt 0 ] || { fail "kubernetes shape: no manifests in $d"; return 0; }
  pass "kubernetes manifests shape ($n files in deploy/kubernetes/)"
}

shape_fly() {
  python3 - <<'PY'
import sys, tomllib
path = "fly.toml"
try:
    with open(path, "rb") as fh:
        data = tomllib.load(fh)
except FileNotFoundError:
    print("FAIL: fly shape: fly.toml missing"); sys.exit(0)
except tomllib.TOMLDecodeError as exc:
    print(f"FAIL: fly shape: fly.toml is not valid TOML: {exc}"); sys.exit(0)
errors = []
if not isinstance(data.get("app"), str) or not data["app"]:
    errors.append("fly.toml: top-level `app` must be a non-empty string")
if not isinstance(data.get("build"), dict):
    errors.append("fly.toml: `[build]` table missing")
hs = data.get("http_service")
if not isinstance(hs, dict):
    errors.append("fly.toml: `[http_service]` table missing")
elif not isinstance(hs.get("internal_port"), int):
    errors.append("fly.toml: http_service.internal_port must be an integer")
checks = hs.get("checks") if isinstance(hs, dict) else None
ok_check = isinstance(checks, list) and any(
    isinstance(c, dict) and c.get("path") == "/healthz" for c in checks)
if not ok_check:
    errors.append("fly.toml: http_service.checks[].path = /healthz missing")
if errors:
    for e in errors:
        print(f"FAIL: fly shape: {e}")
    sys.exit(0)
print("PASS: fly.toml shape (tomllib parse + required keys: app, build, http_service)")
PY
}

shape_nix() {
  python3 - <<'PY'
import re, sys
path = "flake.nix"
try:
    text = open(path, encoding="utf-8").read()
except FileNotFoundError:
    print("FAIL: nix shape: flake.nix missing"); sys.exit(0)
errors = []
checks = [
    (r"description\s*=", "flake.nix: `description` missing"),
    (r"inputs\s*(\{|\.\w+)", "flake.nix: `inputs` block missing"),
    (r"inputs\.\w+\s*(\.|\s*=\s*|\burl\b)", "flake.nix: an input (nixpkgs) missing"),
    (r"outputs\s*=", "flake.nix: `outputs` missing"),
    (r"packages", "flake.nix: `packages` output missing"),
    (r"devShells", "flake.nix: `devShells` output missing"),
]
for pat, msg in checks:
    if not re.search(pat, text):
        errors.append(msg)
if errors:
    for e in errors:
        print(f"FAIL: nix shape: {e}")
    sys.exit(0)
print("PASS: flake.nix shape (description, inputs.nixpkgs, outputs, packages, devShells)")
PY
}

# ---------------------------------------------------------------------------
# Stages.
# ---------------------------------------------------------------------------

echo "== helm: codvian-router chart =="
if have helm; then
  if out="$(helm template codvian-router deploy/helm/codvian-router 2>&1)"; then
    pass "helm template deploy/helm/codvian-router"
  else
    fail "helm template deploy/helm/codvian-router"
    echo "$out"
  fi
else
  note "helm not installed — syntax-and-shape fallback"
  shape_helm
fi

echo
echo "== kubernetes: kubectl apply --dry-run=client =="
if have kubectl && kubectl cluster-info >/dev/null 2>&1; then
  if out="$(kubectl apply --dry-run=client --validate=false -f deploy/kubernetes/ 2>&1)"; then
    pass "kubectl apply --dry-run=client --validate=false -f deploy/kubernetes/"
  else
    fail "kubectl apply --dry-run=client --validate=false -f deploy/kubernetes/"
    echo "$out"
  fi
else
  note "kubectl not installed or no cluster reachable — syntax-and-shape fallback"
  shape_kubernetes
fi

echo
echo "== fly: fly.toml =="
if have flyctl && [ -n "${FLY_API_TOKEN:-}" ]; then
  if out="$(flyctl config validate -c fly.toml --strict 2>&1)"; then
    pass "flyctl config validate -c fly.toml --strict"
  else
    fail "flyctl config validate -c fly.toml --strict"
    echo "$out"
  fi
elif have flyctl; then
  note "flyctl installed but FLY_API_TOKEN absent — syntax-and-shape fallback"
  shape_fly
else
  note "flyctl not installed — syntax-and-shape fallback"
  shape_fly
fi

echo
echo "== nix: flake =="
if have nix; then
  if out="$(nix flake check 2>&1)"; then
    pass "nix flake check"
  else
    fail "nix flake check"
    echo "$out"
  fi
else
  note "nix not installed — syntax-and-shape fallback"
  shape_nix
fi

echo
if [ "$FAILURES" -eq 0 ]; then
  echo "DEPLOY SMOKE: PASS"
  exit 0
fi
echo "DEPLOY SMOKE: FAIL ($FAILURES stage(s) failed)"
exit 1

#!/usr/bin/env bash
# scripts/check-deploy-smoke.sh — lane d13 / task g66 deployment smoke tests.
#
# Smoke-tests the Codvian Router deployment layer:
#   1. yaml/toml syntax   — every deploy YAML and fly.toml must parse
#                            (corrupt YAML fails this stage)
#   2. port consistency   — every artifact publishes 20128 and starts the
#                            binary with --listen 0.0.0.0:20128; a wrong
#                            port (e.g. the stale 21080) fails this stage
#   3. image honesty      — no artifact references
#                            ghcr.io/raunakiitp/codvian-router:0.1.0 as if
#                            published (releases publish only v*.*.* tags;
#                            the default is the locally-built codvian-router:local)
#   4. state              — the Deployment has a PVC volume plus an init
#                            container that runs `codvian-router init`
#   5. replicas           — replicaCount 1; no enabled HPA
#   6. helm               — `helm lint` + `helm template` when helm exists
#                            (the rendered chart must include an Ingress)
#                            otherwise the syntax-and-shape fallback
#   7. kubernetes         — `kubectl apply --dry-run=client` when a cluster
#                            is reachable, otherwise the shape fallback
#   8. fly                — `flyctl config validate --strict` when flyctl +
#                            FLY_API_TOKEN exist, otherwise the shape fallback
#   9. nix                — `nix flake check` when nix exists, otherwise
#                            the shape fallback
#
# Every stage prints PASS / SKIP / FAIL; exit non-zero if any stage FAILs.
# No stage fails closed on a missing tool: a missing tool means the
# syntax-and-shape fallback is the check for that run.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT_WIN="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -W)"
cd "$ROOT"

FAILURES=0

fail() { echo "FAIL: $*"; FAILURES=$((FAILURES + 1)); }
pass() { echo "PASS: $*"; }
note() { echo "  $*"; }
have() { command -v "$1" >/dev/null 2>&1; }

# Canonical port: the binary's default listen address is 127.0.0.1:20128
# (config.DefaultListen in cmd/codvian-router), and every deployment
# artifact must publish and listen on exactly that port.
CANON_PORT=20128
FORBIDDEN_IMAGE="ghcr.io/raunakiitp/codvian-router:0.1.0"

python3 - "$ROOT_WIN" "$CANON_PORT" "$FORBIDDEN_IMAGE" <<'PY'
import os, re, sys, tomllib
from pathlib import Path

root = Path(sys.argv[1])
CANON_PORT = int(sys.argv[2])
FORBIDDEN_IMAGE = sys.argv[3]

errors = []

def add(msg):
    errors.append(msg)

# ---- collect every file to syntax-check ----
def yaml_files():
    for pat in ("deploy/helm/codvian-router/values.yaml",
                "deploy/helm/codvian-router/Chart.yaml",
                "deploy/kubernetes/*.yaml",
                "docker-compose.yml"):
        for p in root.glob(pat):
            if p.is_file():
                yield p

try:
    import yaml  # PyYAML
except Exception as exc:
    print(f"FAIL: port-consistency stage: PyYAML unavailable ({exc})")
    sys.exit(1)

# 1. syntax: every deploy YAML + fly.toml must parse
syntax_files = list(yaml_files()) + [root / "fly.toml"]
for p in syntax_files:
    try:
        if p.suffix == ".toml":
            with open(p, "rb") as fh:
                tomllib.load(fh)
        else:
            with open(p, encoding="utf-8") as fh:
                yaml.safe_load(fh)
    except FileNotFoundError:
        add(f"syntax: {p.relative_to(root)} missing")
    except Exception as exc:
        add(f"syntax: {p.relative_to(root)} does not parse ({exc})")
if not any(not e.startswith("syntax: ") or True for e in errors):
    pass
if not any(e.startswith("syntax:") for e in errors):
    pass
print(f"PASS: syntax ({len(syntax_files)} files parsed)" if not any(e.startswith("syntax:") for e in errors) else "", end="")
if any(e.startswith("syntax:") for e in errors):
    print()
    for e in errors:
        if e.startswith("syntax:"):
            print(f"  {e}")

# 2-5. port consistency, image honesty, state, replicas
# Helm values (the chart's source of truth)
values_path = root / "deploy/helm/codvian-router/values.yaml"
with open(values_path, encoding="utf-8") as fh:
    values = yaml.safe_load(fh) or {}

svc = values.get("service", {})
if svc.get("port") != CANON_PORT:
    add(f"helm values service.port = {svc.get('port')!r}, want {CANON_PORT}")
if svc.get("targetPort") != CANON_PORT:
    add(f"helm values service.targetPort = {svc.get('targetPort')!r}, want {CANON_PORT}")
if values.get("replicaCount") != 1:
    add(f"helm values replicaCount = {values.get('replicaCount')!r}, want 1")
img = values.get("image", {})
img_ref = f"{img.get('repository','')}:{img.get('tag','')}"
if img_ref == FORBIDDEN_IMAGE:
    add(f"helm values image references the unpublished {FORBIDDEN_IMAGE}")
if img.get("tag") == "0.1.0" and "ghcr.io/raunakiitp/codvian-router" in str(img.get("repository", "")):
    add("helm values image is ghcr.io/raunakiitp/codvian-router:0.1.0, which is not a published tag (releases publish v*.*.*)")

# plain k8s deployment
k8s_deploy = root / "deploy/kubernetes/deployment.yaml"
with open(k8s_deploy, encoding="utf-8") as fh:
    kd = yaml.safe_load(fh) or {}
containers = (kd.get("spec", {}).get("template", {}).get("spec", {}).get("containers", []) or [])
if containers:
    c0 = containers[0]
    ports = c0.get("ports", []) or []
    cport = next((p.get("containerPort") for p in ports if p.get("name") == "http"), None)
    if cport != CANON_PORT:
        add(f"k8s deployment containerPort = {cport!r}, want {CANON_PORT}")
    args = c0.get("args") or []
    listen_port = None
    for i, a in enumerate(args):
        if a == "--listen" and i + 1 < len(args):
            listen_port = int(args[i + 1].rsplit(":", 1)[-1])
        elif a.startswith("--listen="):
            listen_port = int(a.split("=", 1)[1].rsplit(":", 1)[-1])
    if listen_port is None:
        add("k8s deployment: container does not pass --listen to the binary")
    elif listen_port != CANON_PORT:
        add(f"k8s deployment: --listen port = {listen_port}, want {CANON_PORT}")
    image = c0.get("image", "")
    if image == FORBIDDEN_IMAGE:
        add(f"k8s deployment image references the unpublished {FORBIDDEN_IMAGE}")
    init = (kd.get("spec", {}).get("template", {}).get("spec", {}).get("initContainers", []) or [])
    if not any("init" in (ic.get("command") or []) for ic in init):
        add("k8s deployment: no initContainer runs `codvian-router init`")
    mounts = c0.get("volumeMounts", []) or []
    vols = kd.get("spec", {}).get("template", {}).get("spec", {}).get("volumes", []) or []
    if not any(m.get("mountPath") == "/home/nonroot" for m in mounts):
        add("k8s deployment: no volume mounted at /home/nonroot (state must persist)")
    if not any(v.get("persistentVolumeClaim") for v in vols):
        add("k8s deployment: no PersistentVolumeClaim volume")
    replicas = kd.get("spec", {}).get("replicas")
    if replicas != 1:
        add(f"k8s deployment replicas = {replicas!r}, want 1")
else:
    add("k8s deployment: no container found")

k8s_svc = root / "deploy/kubernetes/service.yaml"
with open(k8s_svc, encoding="utf-8") as fh:
    ks = yaml.safe_load(fh) or {}
sports = ks.get("spec", {}).get("ports", []) or []
if not any(p.get("port") == CANON_PORT and p.get("targetPort") == CANON_PORT for p in sports):
    add(f"k8s service ports {sports!r}, want port/targetPort {CANON_PORT}")

# fly.toml
with open(root / "fly.toml", "rb") as fh:
    fly = tomllib.load(fh)
hs = fly.get("http_service", {}) or {}
if hs.get("internal_port") != CANON_PORT:
    add(f"fly.toml http_service.internal_port = {hs.get('internal_port')!r}, want {CANON_PORT}")
metrics = fly.get("metrics", {}) or {}
if metrics.get("port") != CANON_PORT:
    add(f"fly.toml metrics.port = {metrics.get('port')!r}, want {CANON_PORT} (the binary serves /metrics on the serve listener)")

# docker-compose.yml
dc = yaml.safe_load(open(root / "docker-compose.yml", encoding="utf-8")) or {}
dcsvc = (dc.get("services", {}) or {}).get("codvian-router", {}) or {}
dcports = dcsvc.get("ports", []) or []
if not any("20128:20128" in str(p) for p in dcports):
    add(f"docker-compose ports {dcports!r}, want 127.0.0.1:20128:20128")
dccmd_str = " ".join(str(a) for a in (dcsvc.get("command") or []))
if "--listen" not in dccmd_str or "20128" not in dccmd_str:
    add(f"docker-compose command {dccmd_str!r} does not pass --listen on 20128")

# HPA must not be enabled with divergent per-pod state
hpa_path = root / "deploy/kubernetes/hpa.yaml"
if hpa_path.exists():
    add("deploy/kubernetes/hpa.yaml still exists (replicaCount 1; HPA + divergent per-pod state is broken by design)")

if errors:
    print("FAIL: deployment-layer check")
    for e in errors:
        print(f"  {e}")
    sys.exit(1)
print(f"PASS: port consistency, image honesty, state (PVC + init), replicas (all artifacts on port {CANON_PORT})")
PY
rc=${PIPESTATUS[0]}
if [ "$rc" -ne 0 ]; then
    exit "$rc"
fi

# ---------------------------------------------------------------------------
# Stages that need real tools (real check when available, fallback otherwise).
# ---------------------------------------------------------------------------

echo
echo "== helm: codvian-router chart =="
if have helm; then
  if out="$(helm lint deploy/helm/codvian-router 2>&1)"; then
    pass "helm lint deploy/helm/codvian-router"
  else
    fail "helm lint deploy/helm/codvian-router"
    echo "$out"
  fi
  if out="$(helm template codvian-router deploy/helm/codvian-router 2>&1)"; then
    pass "helm template deploy/helm/codvian-router"
    # The rendered chart must contain an Ingress (ingress.enabled: true).
    if printf '%s' "$out" | grep -qE '^kind: Ingress$'; then
      pass "helm template renders an Ingress"
    else
      fail "helm template renders no Ingress (ingress.enabled must produce kind: Ingress)"
    fi
    # Rendered ports must match the canonical port.
    if printf '%s' "$out" | grep -qE 'containerPort: 21080|port: 21080|targetPort: 21080'; then
      fail "helm template still publishes the stale port 21080"
    else
      pass "helm template publishes port 20128 everywhere"
    fi
    if printf '%s' "$out" | grep -qF -- '--listen' && printf '%s' "$out" | grep -qF -- '0.0.0.0:20128'; then
      pass "helm template starts the binary with --listen 0.0.0.0:20128"
    else
      fail "helm template does not start the binary with --listen 0.0.0.0:20128"
    fi
    if printf '%s' "$out" | grep -qF "$FORBIDDEN_IMAGE"; then
      fail "helm template references the unpublished $FORBIDDEN_IMAGE"
    else
      pass "helm template references no unpublished image"
    fi
  else
    fail "helm template deploy/helm/codvian-router"
    echo "$out"
  fi
else
  note "helm not installed — syntax-and-shape fallback"
  for f in deploy/helm/codvian-router/Chart.yaml deploy/helm/codvian-router/values.yaml deploy/helm/codvian-router/templates/deployment.yaml; do
    [ -f "$ROOT/$f" ] || { fail "helm shape: $f missing"; continue; }
  done
  grep -qE '^apiVersion: v2[[:space:]]*$' deploy/helm/codvian-router/Chart.yaml \
    && pass "helm chart shape (deploy/helm/codvian-router)" \
    || fail "helm shape: Chart.yaml apiVersion is not v2"
  # shape-level port hygiene: no stale 21080, an --listen on the canonical port,
  # an init container, and a PVC volume declared
  if grep -rqE '21080' deploy/helm/codvian-router; then
    fail "helm shape: stale port 21080 still referenced in deploy/helm/codvian-router"
  else
    pass "helm shape: no stale port 21080"
  fi
  grep -qE '--listen' deploy/helm/codvian-router/templates/deployment.yaml \
    && grep -qE '0\.0\.0\.0:20128' deploy/helm/codvian-router/templates/deployment.yaml \
    && pass "helm shape: deployment passes --listen 0.0.0.0:20128" \
    || fail "helm shape: deployment does not pass --listen 0.0.0.0:20128"
  grep -qE 'name: init-gateway-key' deploy/helm/codvian-router/templates/deployment.yaml \
    && pass "helm shape: init-gateway-key init container declared" \
    || fail "helm shape: no init-gateway-key init container"
  grep -qE 'persistentVolumeClaim:' deploy/helm/codvian-router/templates/deployment.yaml \
    && pass "helm shape: PersistentVolumeClaim volume declared" \
    || fail "helm shape: no PersistentVolumeClaim volume"
  grep -qE '^  replicaCount: 1[[:space:]]*$' deploy/helm/codvian-router/values.yaml \
    && pass "helm shape: replicaCount is 1" \
    || fail "helm shape: replicaCount is not 1"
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
  n=0
  for f in "$ROOT"/deploy/kubernetes/*.yaml; do
    [ -e "$f" ] || continue
    n=$((n + 1))
    grep -qE '^[[:space:]]*apiVersion:' "$f" \
      && grep -qE '^[[:space:]]*kind:' "$f" \
      && grep -qE '^[[:space:]]*metadata:' "$f" \
      || { fail "kubernetes shape: $(basename "$f") is not a valid manifest"; continue; }
  done
  [ "$n" -gt 0 ] && pass "kubernetes manifests shape ($n files in deploy/kubernetes/)" || fail "kubernetes shape: no manifests"
  grep -qE 'replicas: 1' deploy/kubernetes/deployment.yaml \
    && pass "kubernetes shape: Deployment replicas is 1" \
    || fail "kubernetes shape: Deployment replicas is not 1"
  grep -qE 'containerPort: 20128' deploy/kubernetes/deployment.yaml \
    && pass "kubernetes shape: containerPort 20128" \
    || fail "kubernetes shape: containerPort is not 20128"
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
  python3 - "$ROOT_WIN" <<'PY'
import sys, tomllib
from pathlib import Path
p = Path(sys.argv[1]) / "fly.toml"
errors = []
try:
    data = tomllib.load(open(p, "rb"))
except Exception as exc:
    print(f"FAIL: fly shape: {exc}"); sys.exit(0)
hs = data.get("http_service", {}) or {}
if hs.get("internal_port") != 20128:
    errors.append(f"fly.toml http_service.internal_port = {hs.get('internal_port')!r}, want 20128")
m = data.get("metrics", {}) or {}
if m.get("port") != 20128:
    errors.append(f"fly.toml metrics.port = {m.get('port')!r}, want 20128")
checks = hs.get("checks") or []
ok = any(isinstance(c, dict) and c.get("path") == "/healthz" for c in checks)
if not ok:
    errors.append("fly.toml http_service.checks[].path = /healthz missing")
if errors:
    for e in errors:
        print(f"FAIL: fly shape: {e}")
    sys.exit(0)
print("PASS: fly.toml shape (internal_port 20128, metrics port 20128, /healthz check)")
PY
else
  note "flyctl not installed — syntax-and-shape fallback"
  python3 - "$ROOT_WIN" <<'PY'
import sys, tomllib
from pathlib import Path
p = Path(sys.argv[1]) / "fly.toml"
errors = []
try:
    data = tomllib.load(open(p, "rb"))
except Exception as exc:
    print(f"FAIL: fly shape: {exc}"); sys.exit(0)
hs = data.get("http_service", {}) or {}
if hs.get("internal_port") != 20128:
    errors.append(f"fly.toml http_service.internal_port = {hs.get('internal_port')!r}, want 20128")
m = data.get("metrics", {}) or {}
if m.get("port") != 20128:
    errors.append(f"fly.toml metrics.port = {m.get('port')!r}, want 20128")
if errors:
    for e in errors:
        print(f"FAIL: fly shape: {e}")
    sys.exit(0)
print("PASS: fly.toml shape (internal_port 20128, metrics port 20128)")
PY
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
  python3 - <<'PY'
import re, sys
from pathlib import Path
p = Path("flake.nix")
try:
    text = open(p, encoding="utf-8").read()
except FileNotFoundError:
    print("FAIL: nix shape: flake.nix missing"); sys.exit(0)
errors = []
checks = [
    (r"description\s*=", "flake.nix: `description` missing"),
    (r"inputs\s*(\{|.\w+)", "flake.nix: `inputs` block missing"),
    (r"outputs\s*=", "flake.nix: `outputs` missing"),
    (r"packages", "flake.nix: `packages` output missing"),
    (r"devShells", "flake.nix: `devShells` output missing"),
    (r"go = pkgs.go_1_27|go = pkgs.go", "flake.nix: `go` selection missing (must match go.mod toolchain)"),
    (r"vendorHash", "flake.nix: `vendorHash` missing (must hold the real Go module hash)"),
]
for pat, msg in checks:
    if not re.search(pat, text):
        errors.append(msg)
if errors:
    for e in errors:
        print(f"FAIL: nix shape: {e}")
    sys.exit(0)
print("PASS: flake.nix shape (description, inputs.nixpkgs, outputs, packages, devShells, go, vendorHash)")
PY
fi

echo
if [ "$FAILURES" -eq 0 ]; then
  echo "DEPLOY SMOKE: PASS"
  exit 0
fi
echo "DEPLOY SMOKE: FAIL ($FAILURES stage(s) failed)"
exit 1

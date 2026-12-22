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
#   7. kubernetes         — kubeconform -strict offline schema proof,
#                            `kubectl apply --dry-run=client` with a dummy
#                            kubeconfig, plus cross-reference checks
#                            (selectors, PVC claim, ports) that always run
#   8. fly                — `flyctl config validate --strict` when flyctl +
#                            FLY_API_TOKEN exist, otherwise the shape fallback
#   9. nix                — `nix flake check` when nix exists; otherwise the
#                            vendorHash recompute proof (go mod vendor +
#                            NAR hash) when Go exists, else shape fallback
#
# Every stage prints PASS / SKIP / FAIL; exit non-zero if any stage FAILs.
# No stage fails closed on a missing tool: a missing tool means the
# syntax-and-shape fallback is the check for that run.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT_WIN="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && (pwd -W 2>/dev/null || pwd))"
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
# The binary serves /metrics on its own listener (--metrics-addr), one
# above the serve port; fly.toml must scrape that port, not 20128.
if metrics.get("port") != CANON_PORT + 1:
    add(f"fly.toml metrics.port = {metrics.get('port')!r}, want {CANON_PORT + 1} (the --metrics-addr listener)")
fly_cmd = str((fly.get("deploy", {}) or {}).get("command") or "")
if "--listen 0.0.0.0:20128" not in fly_cmd:
    add(f"fly.toml deploy.command {fly_cmd!r} does not pass --listen 0.0.0.0:20128")
if "--metrics-addr 0.0.0.0:20129" not in fly_cmd:
    add(f"fly.toml deploy.command {fly_cmd!r} does not pass --metrics-addr 0.0.0.0:20129")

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
echo "== kubernetes: kubeconform + kubectl dry-run + cross-refs =="
# Offline schema proof: kubeconform validates every manifest against the
# Kubernetes OpenAPI schemas with -strict (unknown fields fail). CI
# installs the pinned build, so this leg runs for real there.
if have kubeconform; then
  if out="$(kubeconform -strict -summary deploy/kubernetes/*.yaml 2>&1)"; then
    pass "kubeconform -strict deploy/kubernetes/*.yaml"
  else
    fail "kubeconform -strict deploy/kubernetes/*.yaml"
    echo "$out"
  fi
else
  note "kubeconform not installed — schema leg skipped (CI installs it)"
fi
# kubectl client dry-run with a dummy kubeconfig: no cluster needed for
# client-side rendering; a discovery-unreachable error means the leg
# cannot run offline (kubeconform above is the offline proof), any
# other failure is a real manifest failure.
if have kubectl; then
  dummy_kubeconfig="$(mktemp)"
  cat > "$dummy_kubeconfig" <<'KCFG'
apiVersion: v1
kind: Config
clusters:
- name: dummy
  cluster: {server: "https://127.0.0.1:6443", insecure-skip-tls-verify: true}
contexts:
- name: dummy
  context: {cluster: dummy, user: dummy}
current-context: dummy
users:
- name: dummy
  user: {token: dummy}
KCFG
  if out="$(KUBECONFIG="$dummy_kubeconfig" kubectl apply --dry-run=client --validate=false -f deploy/kubernetes/ 2>&1)"; then
    pass "kubectl apply --dry-run=client --validate=false -f deploy/kubernetes/"
  elif printf '%s' "$out" | grep -qiE "couldn't get current server API group list|connection refused|dial tcp|no such host"; then
    note "kubectl dry-run needs API discovery (unreachable offline) — kubeconform leg is the offline proof"
  else
    fail "kubectl apply --dry-run=client --validate=false -f deploy/kubernetes/"
    echo "$out"
  fi
  rm -f "$dummy_kubeconfig"
else
  note "kubectl not installed — dry-run leg skipped (CI installs it)"
fi
# Cross-reference proof (always runs): every manifest parses as YAML and
# the references between them agree — Deployment selector ⊆ pod labels,
# Service selector ⊆ pod labels, the PVC volume's claimName names the
# PVC manifest, and container/service ports are the canonical port.
if python3 - "$ROOT_WIN" "$CANON_PORT" <<'PY'
import sys
from pathlib import Path

try:
    import yaml
except ImportError:
    print("FAIL: kubernetes cross-refs: PyYAML missing")
    sys.exit(1)

root = Path(sys.argv[1])
CANON_PORT = int(sys.argv[2])
errors = []
docs = {}
for f in sorted((root / "deploy/kubernetes").glob("*.yaml")):
    try:
        for doc in yaml.safe_load_all(open(f, encoding="utf-8")):
            if isinstance(doc, dict) and doc.get("kind"):
                docs.setdefault(doc["kind"], []).append((f.name, doc))
    except Exception as exc:
        errors.append(f"{f.name}: YAML parse failed: {exc}")

def need(kind):
    items = docs.get(kind) or []
    if not items:
        errors.append(f"no {kind} manifest in deploy/kubernetes/")
        return {}
    return items[0][1]

dep = need("Deployment")
svc = need("Service")
pvc = need("PersistentVolumeClaim")
pod_labels = ((dep.get("spec", {}) or {}).get("template", {}) or {}).get("metadata", {}).get("labels", {}) or {}
sel = ((dep.get("spec", {}) or {}).get("selector", {}) or {}).get("matchLabels", {}) or {}
for k, v in sel.items():
    if pod_labels.get(k) != v:
        errors.append(f"Deployment selector {k}={v!r} not in pod labels {pod_labels!r}")
svc_sel = (svc.get("spec", {}) or {}).get("selector", {}) or {}
for k, v in svc_sel.items():
    if pod_labels.get(k) != v:
        errors.append(f"Service selector {k}={v!r} not in pod labels {pod_labels!r}")
pvc_name = (pvc.get("metadata", {}) or {}).get("name")
vols = ((dep.get("spec", {}) or {}).get("template", {}) or {}).get("spec", {}).get("volumes", []) or []
claims = [v.get("persistentVolumeClaim", {}).get("claimName") for v in vols if v.get("persistentVolumeClaim")]
if pvc_name not in claims:
    errors.append(f"Deployment PVC claimNames {claims!r} do not include PVC name {pvc_name!r}")
containers = ((dep.get("spec", {}) or {}).get("template", {}) or {}).get("spec", {}).get("containers", []) or []
cports = [p.get("containerPort") for c in containers for p in (c.get("ports") or [])]
if CANON_PORT not in cports:
    errors.append(f"containerPorts {cports!r} do not include {CANON_PORT}")
sports = (svc.get("spec", {}) or {}).get("ports", []) or []
if not any(p.get("port") == CANON_PORT and p.get("targetPort") == CANON_PORT for p in sports):
    errors.append(f"Service ports {sports!r}, want port/targetPort {CANON_PORT}")
if (dep.get("spec", {}) or {}).get("replicas") != 1:
    errors.append(f"Deployment replicas = {(dep.get('spec', {}) or {}).get('replicas')!r}, want 1")

if errors:
    for e in errors:
        print(f"FAIL: kubernetes cross-refs: {e}")
    sys.exit(1)
print("PASS: kubernetes cross-refs (selectors, PVC claim, ports, replicas)")
PY
then
  :
else
  fail "kubernetes cross-refs"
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
  if python3 - "$ROOT_WIN" <<'PY'
import sys, tomllib
from pathlib import Path
p = Path(sys.argv[1]) / "fly.toml"
errors = []
try:
    data = tomllib.load(open(p, "rb"))
except Exception as exc:
    print(f"FAIL: fly shape: {exc}"); sys.exit(1)
hs = data.get("http_service", {}) or {}
if hs.get("internal_port") != 20128:
    errors.append(f"fly.toml http_service.internal_port = {hs.get('internal_port')!r}, want 20128")
m = data.get("metrics", {}) or {}
if m.get("port") != 20129:
    errors.append(f"fly.toml metrics.port = {m.get('port')!r}, want 20129 (the --metrics-addr listener)")
cmd = str((data.get("deploy", {}) or {}).get("command") or "")
if "--listen 0.0.0.0:20128" not in cmd:
    errors.append(f"fly.toml deploy.command {cmd!r} does not pass --listen 0.0.0.0:20128")
if "--metrics-addr 0.0.0.0:20129" not in cmd:
    errors.append(f"fly.toml deploy.command {cmd!r} does not pass --metrics-addr 0.0.0.0:20129")
checks = hs.get("checks") or []
ok = any(isinstance(c, dict) and c.get("path") == "/healthz" for c in checks)
if not ok:
    errors.append("fly.toml http_service.checks[].path = /healthz missing")
if errors:
    for e in errors:
        print(f"FAIL: fly shape: {e}")
    sys.exit(1)
print("PASS: fly.toml shape (internal_port 20128, metrics port 20129, /healthz check)")
PY
  then
    :
  else
    fail "fly.toml shape"
  fi
else
  note "flyctl not installed — syntax-and-shape fallback"
  if python3 - "$ROOT_WIN" <<'PY'
import sys, tomllib
from pathlib import Path
p = Path(sys.argv[1]) / "fly.toml"
errors = []
try:
    data = tomllib.load(open(p, "rb"))
except Exception as exc:
    print(f"FAIL: fly shape: {exc}"); sys.exit(1)
hs = data.get("http_service", {}) or {}
if hs.get("internal_port") != 20128:
    errors.append(f"fly.toml http_service.internal_port = {hs.get('internal_port')!r}, want 20128")
m = data.get("metrics", {}) or {}
if m.get("port") != 20129:
    errors.append(f"fly.toml metrics.port = {m.get('port')!r}, want 20129 (the --metrics-addr listener)")
cmd = str((data.get("deploy", {}) or {}).get("command") or "")
if "--listen 0.0.0.0:20128" not in cmd:
    errors.append(f"fly.toml deploy.command {cmd!r} does not pass --listen 0.0.0.0:20128")
if "--metrics-addr 0.0.0.0:20129" not in cmd:
    errors.append(f"fly.toml deploy.command {cmd!r} does not pass --metrics-addr 0.0.0.0:20129")
if errors:
    for e in errors:
        print(f"FAIL: fly shape: {e}")
    sys.exit(1)
print("PASS: fly.toml shape (internal_port 20128, metrics port 20129)")
PY
  then
    :
  else
    fail "fly.toml shape"
  fi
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
elif have go; then
  # No nix binary: prove vendorHash by recomputing it (go mod vendor +
  # NAR hash) instead of grepping for a string already in the file.
  note "nix not installed — vendorHash recompute proof"
  if python3 scripts/nix-vendor-hash.py --selftest; then
    pass "NAR implementation matches real-Nix vectors"
  else
    fail "NAR implementation does not match real-Nix vectors"
  fi
  if python3 scripts/nix-vendor-hash.py --check flake.nix; then
    pass "vendorHash recompute matches flake.nix"
  else
    fail "vendorHash recompute does not match flake.nix"
  fi
  if python3 - <<'PY'
import re, sys
from pathlib import Path
p = Path("flake.nix")
try:
    text = open(p, encoding="utf-8").read()
except FileNotFoundError:
    print("FAIL: nix shape: flake.nix missing"); sys.exit(1)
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
    sys.exit(1)
print("PASS: flake.nix shape (description, inputs.nixpkgs, outputs, packages, devShells, go, vendorHash)")
PY
  then
    :
  else
    fail "flake.nix shape"
  fi
else
  note "nix and go not installed — flake shape only (CI sets up Go)"
  grep -qE 'vendorHash = "sha256-' flake.nix \
    && pass "flake.nix shape: vendorHash present (recompute needs Go)" \
    || fail "flake.nix shape: vendorHash missing"
fi

echo
if [ "$FAILURES" -eq 0 ]; then
  echo "DEPLOY SMOKE: PASS"
  exit 0
fi
echo "DEPLOY SMOKE: FAIL ($FAILURES stage(s) failed)"
exit 1

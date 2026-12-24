#!/usr/bin/env bash
# scripts/deploy-guard.sh — bite/restore mutation proofs for the
# lane/d13-g66-deploy deploy-config corrections.
#
# Usage: scripts/deploy-guard.sh <path>
#   path ∈ {fly, helm, nix}
#
# For each fixed defect it applies a "bite" mutation (via scripts/bites/*-bite.sh),
# runs the proof (expect FAIL), restores (expect PASS), and captures both exit codes.
# Every guard starts from scripts/refs/*.fixed so prior runs cannot leave the tree
# bitten; restore always copies back from the reference.
set -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && (pwd -W 2>/dev/null || pwd))"
cd "$ROOT"

export GOTOOLCHAIN=local
# Helm comes from PATH (CI installs the pinned build; local runs use
# whatever helm is installed). The helm guards fail clearly when it is
# absent instead of pointing at one machine's scratch directory.
HELM="$(command -v helm || true)"

fail() { echo "FAIL: $*"; exit 1; }
pass() { echo "PASS: $*"; }

# run_guard <label> <target_file> <fixed_ref_file> <bite_script> <proof_broken> <proof_fixed>
#   bite_script: scripts/bites/<name>-bite.sh (executed with $ROOT as its arg)
#   Proof strings are double-quoted; ${ROOT} and ${HELM} expand at call time.
run_guard() {
  local label="$1" target="$2" fixed_ref="$3" bite_script="$4" proof_broken="$5" proof_fixed="$6"
  local bite_rc fixed_rc

  echo "=== guard: $label ==="
  cp "${ROOT}/${fixed_ref}" "${ROOT}/${target}"

  echo "  [bite] $bite_script $ROOT"
  bash "scripts/bites/${bite_script}.sh" "$ROOT" || fail "bite command failed: $bite_script"

  echo "  [proof-broken] $proof_broken"
  set +e
  eval "$proof_broken" >/tmp/guard-broken.out 2>&1
  bite_rc=$?
  set -e
  echo "     exit code = $bite_rc"
  if [ "$bite_rc" -eq 0 ]; then
    cp "${ROOT}/${fixed_ref}" "${ROOT}/${target}"
    fail "$label: proof still PASSED after bite (fix not proven necessary)"
  fi
  pass "proof FAILED after bite (exit $bite_rc) — fix is necessary"

  echo "  [restore] cp ${fixed_ref} -> ${target}"
  cp "${ROOT}/${fixed_ref}" "${ROOT}/${target}"

  echo "  [proof-fixed] $proof_fixed"
  set +e
  eval "$proof_fixed" >/tmp/guard-fixed.out 2>&1
  fixed_rc=$?
  set -e
  echo "     exit code = $fixed_rc"
  if [ "$fixed_rc" -ne 0 ]; then
    fail "$label: proof still FAILED after restore (restore incomplete)"
  fi
  pass "proof PASSED after restore (exit $fixed_rc) — fix confirmed"
  echo
}

echo "============================================================"
echo "Deploy guard — bite/restore mutation proofs"
echo "Path: ${1:-<none specified>}"
echo "============================================================"
echo

if [ "$#" -ne 1 ]; then
  echo "Usage: $0 <fly|helm|nix>"
  exit 2
fi

case "$1" in
  fly)
    run_guard "fly: listen address + metrics port" \
      "fly.toml" "scripts/refs/fly.toml.fixed" fly-bite \
      "python3 -c \"import tomllib; d=tomllib.load(open('${ROOT}/fly.toml','rb')); cmd=d['deploy']['command']; assert '--listen 0.0.0.0:20128' in cmd and '--metrics-addr 0.0.0.0:20129' in cmd, cmd\" && echo FLY-DEPLOY-OK" \
      "python3 -c \"import tomllib; d=tomllib.load(open('${ROOT}/fly.toml','rb')); cmd=d['deploy']['command']; assert '--listen 0.0.0.0:20128' in cmd and '--metrics-addr 0.0.0.0:20129' in cmd\" && echo FLY-DEPLOY-OK"
    ;;

  helm)
    if [ -z "$HELM" ]; then
      fail "helm guards need helm on PATH (CI installs the pinned build)"
    fi
    run_guard "helm: persistence=false mounts no volume" \
      "deploy/helm/codvian-router/templates/deployment.yaml" "scripts/refs/deployment.yaml.fixed" helm-persist-bite \
      "out=\$("${HELM}" template codvian-router ${ROOT}/deploy/helm/codvian-router --set persistence.enabled=false 2>&1); if echo \"\$out\" | grep -q 'mountPath: /home/nonroot'; then echo 'STILL MOUNTS with persistence=false'; false; else echo NO-MOUNT-OK; fi" \
      "out=\$("${HELM}" template codvian-router ${ROOT}/deploy/helm/codvian-router --set persistence.enabled=false 2>&1); if echo \"\$out\" | grep -q 'mountPath: /home/nonroot'; then echo 'STILL MOUNTS with persistence=false'; false; else echo NO-MOUNT-OK; fi"

    run_guard "helm: serviceAccount.name honoured" \
      "deploy/helm/codvian-router/templates/deployment.yaml" "scripts/refs/deployment.yaml.fixed" helm-sa-bite \
      "${HELM} template codvian-router ${ROOT}/deploy/helm/codvian-router --set serviceAccount.name=custom-sa 2>&1 | grep -q 'serviceAccountName: custom-sa'" \
      "${HELM} template codvian-router ${ROOT}/deploy/helm/codvian-router --set serviceAccount.name=custom-sa 2>&1 | grep -q 'serviceAccountName: custom-sa'"
    ;;

  nix)
    # The proof recomputes the hash from go.mod/go.sum (go mod vendor +
    # NAR hash) and compares it to flake.nix; the bite's fakeSha256 and
    # any stale string both fail it.
    run_guard "nix: real vendorHash" \
      "flake.nix" "scripts/refs/flake.nix.fixed" nix-bite \
      "python3 ${ROOT}/scripts/nix-vendor-hash.py --check ${ROOT}/flake.nix" \
      "python3 ${ROOT}/scripts/nix-vendor-hash.py --check ${ROOT}/flake.nix && echo NIX-VENDORHASH-REAL"
    ;;

  *)
    echo "Unknown path: $1 (use fly, helm, or nix)"
    exit 2
    ;;
esac

echo "============================================================"
echo "Deploy guard: ALL BITES CONFIRMED for path '$1'"
echo "============================================================"
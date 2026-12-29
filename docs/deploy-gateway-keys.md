# Gateway Key Retrieval for Every Deploy Path

This document explains how to retrieve the gateway key (the raw `codvian-...` secret printed **once** at initialisation) for each supported deployment method.

> **Security note:** The gateway key is the sole authentication credential for the router. Treat it like a password. Never commit it to git, never paste it into a ConfigMap, never log it except in the controlled retrieval steps below.

---

## 1. Fly.io

The Fly config runs `serve --init` on every start (the command is idempotent). The raw key is written **once** to a file on the persistent volume.

**Retrieve:**
```bash
fly ssh console -C "cat /home/nonroot/.config/codvian-router/gateway-key"
```

**What happens:** The volume `codvian-router_data` is mounted at `/home/nonroot`. The init step writes the key to `/home/nonroot/.config/codvian-router/gateway-key` (mode 0600). On subsequent deploys/restarts the file already exists, so the same key is reused.

**If the key file is missing but config exists** (e.g. volume corruption): delete `config.json` on the volume and let the next deploy re-initialise. The new key will be written to the file again.

---

## 2. Docker Compose (local)

The compose file includes an `init` service that runs `init --key-file ...` on the config volume before the main service starts.

**Retrieve:**
```bash
docker compose exec codvian-router cat /home/nonroot/.config/codvian-router/gateway-key
```

**What happens:** The `init` service runs once (`restart: "no"`, `condition: service_completed_successfully`) and writes the key to the `codvian-router-config` volume. The main service reuses it.

---

## 3. Helm (Kubernetes)

Two modes:

### 3a. `persistence.enabled=true` (default, production)

The init container runs `init --key-file ...` on the PVC, writing the key to the volume.

**Retrieve:**
```bash
# Get the release name (default: codvian-router)
RELEASE=$(kubectl get deploy -n codvian-router -l app.kubernetes.io/instance=codvian-router -o jsonpath='{.items[0].metadata.name}')
kubectl exec -n codvian-router deploy/$RELEASE -c codvian-router -- cat /home/nonroot/.config/codvian-router/gateway-key
```

**What happens:** The PVC is mounted at `/home/nonroot` in both the init container and the main container. The init container writes the key file (0600). The main container reads the same config. On pod restart the init container is idempotent (reuses existing keys) and the key file persists.

### 3b. `persistence.enabled=false` (ephemeral review stacks)

No volume is mounted. The main container runs `serve --init` which creates the config and key **in the container's ephemeral filesystem** and prints the raw key **once to stdout** (pod log).

**Retrieve (while pod is alive):**
```bash
kubectl logs -n <namespace> deploy/<release> --tail=200 | grep -A1 'Gateway key'
```

> ⚠️ **Ephemeral warning:** Every pod restart generates a **new** gateway key. The old key is lost. Do not use this mode for production workloads that require a stable key.

---

## 4. Plain Kubernetes manifests (`deploy/kubernetes/`)

Equivalent to Helm with `persistence.enabled=true`. The init container writes the key to the PVC.

**Retrieve:**
```bash
kubectl exec -n codvian-router deploy/codvian-router -c router -- cat /home/nonroot/.config/codvian-router/gateway-key
```

---

## 5. Nix (development / ad-hoc)

The flake provides a package `codvian-router`. There is no managed service; you run the binary yourself with a state directory.

**First run (creates config + key):**
```bash
# Choose a persistent directory for state
STATE_DIR=/var/lib/codvian-router
mkdir -p "$STATE_DIR"
nix run .#codvian-router -- --config "$STATE_DIR/config.json" init --key-file "$STATE_DIR/gateway-key"
```

**Serve:**
```bash
nix run .#codvian-router -- --config "$STATE_DIR/config.json" serve --listen 0.0.0.0:20128
```

**Retrieve:**
```bash
cat "$STATE_DIR/gateway-key"
```

> The flake does not manage the state directory; you are responsible for backing it up.

---

## Summary Table

| Deploy Path | Key Written To | Retrieval Command | Survives Restart |
|-------------|----------------|-------------------|------------------|
| Fly.io | `/home/nonroot/.config/codvian-router/gateway-key` (volume) | `fly ssh console -C "cat ..."` | ✅ |
| Docker Compose | `/home/nonroot/.config/codvian-router/gateway-key` (volume) | `docker compose exec ... cat ...` | ✅ |
| Helm (persistence=true) | PVC at `/home/nonroot/.config/.../gateway-key` | `kubectl exec ... cat ...` | ✅ |
| Helm (persistence=false) | Stdout (pod log) | `kubectl logs ... \| grep -A1 'Gateway key'` | ❌ (new key each restart) |
| Plain K8s | PVC at `/home/nonroot/.config/.../gateway-key` | `kubectl exec ... cat ...` | ✅ |
| Nix (ad-hoc) | `--key-file` path you choose | `cat <your-path>` | ✅ (if you persist the dir) |

---

## Rotation / Revocation

If a key is compromised or you want to rotate:

* **Fly / Docker / Helm / K8s:** Delete the key file on the volume, then restart the pod/machine. A fresh key will be generated and written to the file. Or use the CLI: `codvian-router keys rotate <id>` (requires a valid admin key).
* **Nix:** Delete the key file and re-run `init --key-file`.

The old key is immediately invalidated; the new key is printed/retrieved via the same method above.
# Codvian Router — Kubernetes manifests

Plain YAML rendering of the Codvian Router deployment, equivalent to what
`deploy/helm/codvian-router` renders with its default values.

Files:

- `namespace.yaml` — `codvian-router` namespace
- `serviceaccount.yaml` — service account for the router pods
- `configmap.yaml` — runtime configuration (CODVIAN_WEBEXEC_NO_SANDBOX)
- `pvc.yaml` — PersistentVolumeClaim (1Gi) holding the data dir
  (ledger + vault master secret) and the config dir (gateway key)
- `deployment.yaml` — 1-replica Deployment (replicaCount 1: a router with
  divergent per-pod state cannot be autoscaled safely), started with
  `serve --listen 0.0.0.0:20128` and an init container that runs
  `codvian-router init` to create the gateway key
- `service.yaml` — ClusterIP service on port 20128
- `pdb.yaml` — PodDisruptionBudget (minAvailable: 1)

There is no HorizontalPodAutoscaler: the router's state (vault, ledger,
gateway key) lives on the PVC and is not safe to diverge across replicas,
so the deployment is pinned to 1 replica.

## Smoke test

```console
kubectl --dry-run=client --validate=false -f deploy/kubernetes/
```

Applies nothing; validates that every manifest parses. Requires `kubectl`
(bundled with Docker Desktop, or installed separately).

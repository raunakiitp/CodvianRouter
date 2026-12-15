# Codvian Router — Kubernetes manifests

Plain YAML rendering of the Codvian Router deployment, equivalent to what
`deploy/helm/codvian-router` renders with its default values.

Files:

- `namespace.yaml` — `codvian-router` namespace
- `serviceaccount.yaml` — service account for the router pods
- `configmap.yaml` — runtime configuration (CODVIAN_WEBEXEC_NO_SANDBOX)
- `deployment.yaml` — 2-replica Deployment with liveness/readiness/startup probes
- `service.yaml` — ClusterIP service on port 21080
- `hpa.yaml` — HorizontalPodAutoscaler (CPU/memory, 1-10 replicas)
- `pdb.yaml` — PodDisruptionBudget (minAvailable: 1)

## Smoke test

```console
kubectl --dry-run=client -f deploy/kubernetes/
```

Applies nothing; validates that every manifest parses and conforms to the
cluster schema. Requires `kubectl` (bundled with Docker Desktop, or
installed separately).

# codvian-router Helm chart

Deploys the Codvian Router (LLM request router: model catalog, failover,
budget guards and semantic cache) on Kubernetes.

## Install

```console
helm install codvian-router deploy/helm/codvian-router -n codvian-router --create-namespace
```

## Smoke test

```console
helm template codvian-router deploy/helm/codvian-router | kubectl --dry-run=client -f -
```

Values are documented in `values.yaml`. The chart renders a ServiceAccount,
ConfigMap, Deployment, Service, PodDisruptionBudget and an optional
HorizontalPodAutoscaler (disabled by default).

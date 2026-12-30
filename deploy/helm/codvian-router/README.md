# codvian-router Helm chart

Deploys the Codvian Router (LLM request router: model catalog, failover,
budget guards and semantic cache) on Kubernetes.

## Image

No container image is pre-published to `ghcr.io/raunakiitp/codvian-router`.
Releases publish images only on `v*.*.*` git tags — there is no
`ghcr.io/raunakiitp/codvian-router:0.1.0`. The chart defaults to the
locally-built image `codvian-router:local`:

```console
docker build -t codvian-router:local .
```

To deploy a release tag, confirm it was published by the release workflow,
then:

```console
helm install codvian-router deploy/helm/codvian-router -n codvian-router --create-namespace   --set image.repository=ghcr.io/raunakiitp/codvian-router   --set image.tag=v0.1.0   --set image.pullPolicy=IfNotPresent
```

## Install

```console
helm install codvian-router deploy/helm/codvian-router -n codvian-router --create-namespace
```

The chart renders a ServiceAccount, ConfigMap, Deployment (1 replica),
Service, PodDisruptionBudget, PersistentVolumeClaim and an Ingress
(enabled by default), and starts the container with an init step that runs
`codvian-router init` to create the gateway key on the persisted volume.

The router is started with `serve --listen 0.0.0.0:20128` and the Service
publishes port 20128.

## Smoke test

```console
helm template codvian-router deploy/helm/codvian-router | kubectl --dry-run=client -f -
helm lint deploy/helm/codvian-router
```

Values are documented in `values.yaml`.

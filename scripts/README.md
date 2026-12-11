# Developer tooling (scripts/)

Each script is a one-purpose entry point. Local workflows mirror CI; exit
codes are 0 = success, non-zero = failure. Supported platform notes are
given per script. Run anything from the repo root.

## CI gate (the authoritative test gate)
- `scripts/ci.sh` - gofmt, `go build ./...`, `go vet ./...`,
  `go test ./... -race -count=1`, Docker go-version match. Runs in
  `.github/workflows/ci.yml`. Optional bench smoke: `CI_BENCH_SMOKE=1`.
- `scripts/check-route-guard.sh` - CI bonus: spawn-capable routes must be
  LOCAL_ONLY (mirrors `TestRouteTableSpawnCapableAreLocalOnly`).
- `scripts/audit-fake.sh` - static "UI without backend" audit of the
  dashboard (slow; run on demand, not in the default CI gate).

## Quality gates (G43)
Every gate recomputes ONE metric and fails when it is worse than the FIRST
MEASURED value recorded in `config/quality/quality-baseline.json` (the
comparison logic lives in `internal/quality` and is unit-tested). Each has a
blocking job in `.github/workflows/ci.yml`. Reuse knobs when an artifact
already exists: `COVER_PROFILE`, `MUTATION_REPORT`, `STATICCHECK_REPORT`,
`VULN_REPORT`.
- `scripts/check-baseline.sh` - umbrella: runs every tree-metric gate below
  and fails if any metric is worse than the baseline.
- `scripts/check-coverage.sh` - total statement coverage
  (`go test -coverprofile ./...` + `go tool cover -func`).
- `scripts/check-mutation.sh` - gremlins killed rate (identical command to the
  G39 nightly mutation lane; installs from the pinned `gremlins@v0.8.0`).
- `scripts/check-deadcode.sh` - staticcheck `U1000` finding count (pinned
  `staticcheck`, built by the job's Go toolchain).
- `scripts/check-complexity.sh` - max cyclomatic complexity over `cmd/` and
  `internal/`.
- `scripts/check-duplication.sh` - line-based clone coverage over `cmd/` and
  `internal/`.
- `scripts/check-docs-sync.sh` - regenerates the route docs with
  `gen-api-docs.py` and fails on any diff.
- `scripts/check-i18n.sh` - a new user-facing dashboard string must be in
  `web/i18n/manifest.json`; `--update` rewrites the manifest deliberately.
- `scripts/check-vuln-ratchet.sh` - `govulncheck` advisory/reachable counts
  must not increase.
- `scripts/check-pr-policy.sh <body-file>` - a pull-request body must carry
  the sections declared by `.github/pull_request_template.md`.
- Shared pieces: `scripts/quality-common.sh` (sourced setup),
  `scripts/qualitymetrics/` (Go CLI: complexity / duplication / compare),
  `scripts/i18n_strings.py` (dashboard string extractor + manifest tool).

## Benchmarks (Linux authoritative; see docs/BENCHMARK.md)
- `scripts/bench.sh` - the reproducible latency/RPS/memory rig
  (Geekflare-derived). Requires Linux (`flock`, `/proc/loadavg`) and a
  quiet machine; refuses to publish while the host is busy. Do not run on
  Windows (no `flock`). `.github/workflows/bench-infra-smoke.yml` runs a
  one-iteration compile/execute smoke on Linux CI.
- `scripts/bench-geekflare.sh`, `scripts/bench-loadgen.py`,
  `scripts/bench-mock-upstream.py` - underlying rig pieces used by bench.sh.

## Supply chain (G-06)
- `scripts/sbom.sh` / `scripts/sbom.py` - CycloneDX-1.4 SBOM of the Go
  module graph. `--self-check` validates generation for CI. Vulnerabilities
  are scanned by `govulncheck` in `.github/workflows/supply-chain.yml`.

## Smoke scripts (smoke-*.py) and status
- `scripts/status.sh`, `scripts/gate.sh`, `scripts/wip.sh`,
  `scripts/pkgtest.sh` - developer conveniences.
- `scripts/smoke-one-click-deploy.sh` - end-to-end smoke for the DigitalOcean
  1-click deploy (`deploy/digitalocean/`): renders and parses the Caddyfile /
  systemd unit / compose, builds the marketplace image, boots it to a live
  `/healthz` 200, runs the update script and proves the rollback path. Needs a
  running Docker engine; Caddy is optional (the certificate stage skips).
- `scripts/smoke-*.py` - end-to-end smoke scripts (client, failover,
  budgets, responses, security cluster, ...). They exercise the real
  binary; see each file's header for its provider/credential needs.
- `scripts/run-client-smokes.sh` - runs the five M8.1 client-protocol
  drivers (`smoke-client-{claude-code,codex,cursor,cline,aider}.py`)
  sequentially against a router each driver boots itself; every upstream
  is a localhost mock (no network, no credential). Runs in
  `.github/workflows/client-smoke.yml`.

## Notes / maintenance
- Never `rm` a script another workflow or doc references without grepping
  for it first. `scripts/bench-*.sh` share the `.bench-lock`.
- When adding a route, run `python scripts/gen-api-docs.py` to regenerate
  `docs/API_REFERENCE.md`, `docs/llm.txt`, `web/tryit.html` and
  `tests/fixtures/v1/m8.21/routes.json` together.

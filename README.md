<p align="center">
  <img src="docs/hero.png" alt="Codvian Router — local-first LLM router dashboard, live Overview" width="100%">
</p>

<div align="center">

# Codvian Router

**One API key. Every provider. Your machine.**

[![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Local-first](https://img.shields.io/badge/local--first-no%20cloud%20needed-brightgreen)](docs/ARCHITECTURE.md)

A local-first, open-source LLM router. Point your app at one
OpenAI-compatible base URL, plug in your providers once with your own
keys, and stop thinking about which model is up, which is cheapest, or
what to do when one goes down.

</div>

> **Status: pre-release, local-first AI gateway.** It builds, its test
> suite passes, and it routes real OpenAI-compatible traffic to providers
> you add with your own API keys. It is not a published release yet, and
> settings that were never honoured answer an honest
> `501 feature_unavailable` instead of pretending (see
> [Feature status](#feature-status)).

**Contents** ·
[What's new](#whats-new) ·
[What this is](#what-this-is) ·
[Why people use it](#why-people-use-it) ·
[Features](#feature-overview) ·
[Architecture](#architecture) ·
[Routing](#routing-engine) ·
[Providers](#provider-catalog) ·
[Auth](#authentication-and-oauth) ·
[API](#api-compatibility) ·
[Multimodal](#multimodal) ·
[Compression](#compression-and-context) ·
[MCP & A2A](#mcp-and-a2a) ·
[Security](#security-and-guardrails) ·
[Billing](#billing-budgets-and-quotas) ·
[Cache](#cache-and-performance) ·
[Observability](#observability) ·
[Dashboard](#dashboard) ·
[Screenshots](#screenshots) ·
[Install](#installation) ·
[Quick start](#quick-start) ·
[Configuration](#configuration) ·
[Provider setup](#provider-setup-examples) ·
[CLI](#cli-commands) ·
[Docker](#docker-and-deployment) ·
[Testing](#testing-and-ci) ·
[Feature status](#feature-status) ·
[Limitations](#known-limitations) ·
[Next steps](#next-steps) ·
[Contributing](#contributing) ·
[License](#license-and-links)

## What's new

No releases yet — each entry is dated by when its work merged and cites
the PR or state file that records it. Newest first.

- **2026-12-11 — MCP tool surface grows to 110.** The MCP server now
  advertises 110 tools (3 built-in + 107 registered), every new family
  backed by a real engine, over stdio, SSE and Streamable HTTP.
  ([#365](https://github.com/raunakiitp/CodvianRouter/pull/365))
- **2026-12-11 — Ten new dashboard views.** Real dashboard sections
  wired to live feeds, all registered in the guarded route table.
  ([#363](https://github.com/raunakiitp/CodvianRouter/pull/363))
- **2026-12-11 — Inbound Telegram chat bot.** `POST /api/telegram/update`
  accepts webhook updates and routes them through the normal chat path.
  ([#362](https://github.com/raunakiitp/CodvianRouter/pull/362))
- **2026-12-11 — CLI breadth.** Shell completion for bash/zsh/fish, a
  REPL, a TUI, API wrappers and expanded `setup` coverage.
  ([#364](https://github.com/raunakiitp/CodvianRouter/pull/364))
- **2026-12-11 — Five more eval suites, replay and A/B compare.**
  Reasoning/logic, multilingual, safety-guardrails and
  instruction-following suites join the built-ins.
  ([#359](https://github.com/raunakiitp/CodvianRouter/pull/359))
- **2026-12-11 — A2A Conductor fleet delegation.** A `conductor` skill
  accepts a coding task and delegates it to a fleet member over A2A.
  ([#360](https://github.com/raunakiitp/CodvianRouter/pull/360))
- **2026-12-11 — Gated, cost-capped live-provider eval.** Scheduled
  live-provider evaluation with a hard spend cap (default $5) and a
  20-case maximum; every real run is recorded in
  [docs/live-eval-runs.md](docs/live-eval-runs.md), empty by design until
  the operator opens the gate.
  ([#358](https://github.com/raunakiitp/CodvianRouter/pull/358))
- **2026-12-15 — Auto-router rule-based variants (`auto/rules`, `auto/score`).**
  `auto/rules` selects the cheapest-priced model via the `cost-saver`
  strategy; `auto/score` runs the explicit 16-factor ranker with the
  `balanced` strategy and attaches the winning model's `Score16` and top
  factor. Both are selectable as virtual models and appear in
  `GET /v1/models` and the dashboard auto-router picker.
  ([#437](https://github.com/raunakiitp/CodvianRouter/pull/437))
- **2026-12-10 — Toolchain security bump.** Go 1.27.5 and
  golang.org/x/net 0.64.0 clear GO-2026-7052.
  ([#371](https://github.com/raunakiitp/CodvianRouter/pull/371))
- **2026-12-10 — Opt-in passkey dashboard sign-in.**
  ([#354](https://github.com/raunakiitp/CodvianRouter/pull/354))
- **2026-12-10 — Full video bridge.** Frame extraction, contact sheet,
  frame drilldown, audio-track transcription and a promotion allowlist.
  ([#348](https://github.com/raunakiitp/CodvianRouter/pull/348))
- **2026-12-04 — Org & RBAC area completed.** Operator accounts,
  orgs/teams and role bindings enforced on every mutation; full record in
  [A11-STATE.md](A11-STATE.md).
  ([#250](https://github.com/raunakiitp/CodvianRouter/pull/250))

## What this is

Codvian Router is a single Go binary that sits between your applications
and the model providers you already pay for. It speaks the OpenAI API on
the front (`/v1/chat/completions`, `/v1/responses`, `/v1/models`, …), the
Anthropic and Gemini surfaces on the back, and it owns the parts of an AI
gateway that are easy to get wrong: failover, budgets, cost accounting,
caching, guardrails, and the ability to explain why a request went where
it went.

Everything runs on your machine. There is no account, no cloud relay and
no telemetry: the router sends a request only to the provider you chose,
for the request you made. State lives in a local SQLite ledger.

- Repository: `raunakiitp/CodvianRouter`
- Baseline `main`: `a45b4ff` (P1 closure); active branch `p2-implementation`
- Toolchain: Go 1.27.5 (`go` directive `1.26.0`) — builds on Linux, macOS and Windows

## Why people use it

- **One key, one URL.** Your apps talk to the router; the router talks to
  every provider. Swap models without touching your code.
- **Your keys stay yours.** Bring your own provider keys. Nothing leaves
  your machine except the request you made to the provider you chose.
- **Failures don't reach you.** When a provider errors, rate-limits or
  stalls, the router moves to the next one before the error reaches your
  app.
- **Spend what you decide.** Per-key budgets and rolling quotas stop
  requests at the limit, with reservations so parallel requests cannot
  jointly overshoot.
- **Honest by construction.** A route that cannot do what its settings
  imply answers `501`, and a static audit (`scripts/audit-fake.sh`) fails
  the build if a known fake comes back.

## The Promise

Concrete commitments, each already true in the code today, each beside
the file that proves it:

- **Local-first, one binary, no runtime dependency.** Codvian Router is
  a single Go binary with nothing else to install beside it: the build
  sets `CGO_ENABLED=0` and the local ledger uses a pure-Go SQLite
  driver, so there is no separate database, sidecar or service to run.
  Proof: `Makefile` (the `CGO_ENABLED=0` build target), `Dockerfile`
  ("Static binary: CGO_ENABLED=0 ... a pure-Go SQLite driver").
- **No provider key is ever bundled.** You pick a provider, add your own
  key, and the router live-tests that key against the provider before it
  will route; the catalog stores only documented key *prefixes*, never a
  key. Proof: `internal/server/providers_add.go` (the add path runs a
  live key test whose `/v1/models` probe is the source of truth for the
  model list), `internal/provider/registry.go` ("key test failed for ..."),
  `internal/catalog/catalog.go` (`KeyPrefix` documents the shape only).
- **Honest empty states, never fake data.** A setting that was never
  honoured answers `501 feature_unavailable` instead of pretending, the
  dashboard renders honest empty states rather than invented numbers,
  and a static audit fails the build if a known fake is reintroduced.
  Proof: `internal/server/unavailable_routes.go`, `web/index.html`
  ("Honest empty states - never invented numbers"),
  `scripts/audit-fake.sh`.
- **The zero-spend guarantee fails closed.** In `zero-spend` mode a
  candidate is dialled only when a live quota check verifies it is free
  right now; anything unverified is excluded, and a request with no
  verified candidate is refused instead of spending - it never silently
  falls back to a paid provider. The fail-closed exclusion is built into
  the mode with no new flag and no config field to weaken it, so the
  refusal cannot be switched off. Proof: `internal/router/zerospend.go`,
  `internal/router/a15_phase4_test.go`.

## Feature overview

| Area | What you get |
|---|---|
| Protocol front door | OpenAI Chat Completions, Responses, Models, Embeddings, Rerank, Images, Audio (speech + transcription/translation), Video, Music, Search, plus batch and files surfaces |
| Back-end wires | Anthropic Messages, Gemini, Vertex, Bedrock, Cohere, and any custom OpenAI-compatible provider |
|| Routing | 41 strategies (cost, latency, priority, weighted, P2C, quota-aware, LKGP, SLA-aware, …), nested combos and auto-router variants — all selectable via config |
| Resilience | Failover chains, hedging, health checks, cooldowns, circuit breaking, per-key/per-IP rate limits, fault injection for tests |
| Money | Local ledger with cost per request, reservations + settlement, per-key calendar budgets, rolling 5-hour budgets, quota pools |
| Cache | Exact-match and semantic caching with tenant-scoped keys |
| Context | Prompt compression (lite → ultra) and tool-output compression with fidelity checks |
| Guardrails | PII detection/redaction, prompt-injection checks, secret redaction, SSRF-safe fetch |
| Agents | MCP server (110 tools; stdio + SSE + Streamable HTTP), A2A tasks with streaming and owner scoping |
| Ops | Local dashboard, `/healthz` + `/readyz`, digest-pinned Docker images, SBOM and vulnerability scanning in CI |

## Architecture

```mermaid
flowchart LR
    A[Your app / CLI / agent] -->|OpenAI-compatible| B[Codvian Router :20128]
    B --> R[Routing engine]
    R --> P1[Provider A]
    R --> P2[Provider B]
    R --> P3[Provider C / 607 catalog entries]
    B --> L[(Local SQLite ledger)]
    B --> D[Local dashboard]
    B --> M[MCP / A2A for agents]
```

One process, one binary. A request is authenticated, matched against the
guard table, normalized into an internal request, routed by the selected
strategy over the candidate chain, executed against a provider, and
streamed back in the client's wire format. Every attempt — success,
error, retry, cooldown, cache hit, compression saving, cost — is written
to the ledger, which is what the dashboard and the cost APIs read.

More detail: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Tech stack

Every row below is derived from this repository and cites the file that
proves it, so the table can be re-checked against the source at any time.

| Layer | Technology | Notes |
|---|---|---|
| Language & runtime | Go — `go 1.26.0`, `toolchain go1.27.5`, module `github.com/raunakiitp/codvian-router` | `go.mod` |
| Dashboard | Single-file HTML with inline vanilla JavaScript (no JS framework), served by the Go binary | `web/index.html` (one inline `<script>`, zero framework imports); embedded via `//go:embed` in `web/web.go`, served at `GET /dashboard` |
| Realtime streaming | `net/http` + `github.com/gorilla/websocket` | WebSocket chat streaming at `GET /v1/ws` — `internal/server/server.go` |
| Token counting | `github.com/pkoukk/tiktoken-go` | `internal/tokencount/tokencount.go` |
| Storage | SQLite via `modernc.org/sqlite` (pure-Go, CGO-free) | `go.mod`; ledger, cache and A2A stores — `internal/ledger/ledger.go`, `internal/cache/persist.go`, `internal/a2a/store.go` |
| State files | JSON state files with atomic tmp+rename writes | e.g. breaker state — `internal/router/breaker_store.go`, health journal — `internal/health/history.go` |
| Cache persistence (optional) | Redis via `github.com/redis/go-redis/v9` | Redis arm of semantic-cache persistence — `internal/cache/semantic_redis.go` |
| Browser automation | `github.com/chromedp/chromedp` | Headless driver for web-cookie sessions — `internal/webexec/browser.go` |
| CI | GitHub Actions running `scripts/ci.sh`: gofmt, `go build ./...`, `go vet ./...`, `go test ./... -race -count=1`; plus windows, redis and fuzz jobs | `.github/workflows/ci.yml` |
| Container packaging | Multi-stage Docker build — `CGO_ENABLED=0` static binary on `gcr.io/distroless/static-debian12:nonroot` | `Dockerfile` |
| Release packaging | GoReleaser — linux/darwin/windows × amd64/arm64 builds (`CGO_ENABLED=0`) with checksum and SBOM artifacts; release images via `dockers_v2` | `.goreleaser.yml`; `Dockerfile.release` |

## Routing engine

**41 routing strategies**, all registered in `internal/strategy` and all
selectable through config (`routing.global_strategy`):

| Group | Strategies |
|---|---|
| Cost | `cheapest`, `cost-optimized`, `budget-aware`, `quota-weighted`, `zero-spend` |
| Speed | `fastest`, `latency-aware`, `sla-aware`, `headroom` |
| Reliability | `most-reliable`, `priority`, `weighted`, `round-robin`, `p2c`, `least-used`, `lkgp` |
| Shape / state | `context-optimized`, `cache-optimized`, `reset-aware`, `reset-window`, `expiry-first`, `sticky`, `random`, `strict-random` |
| Composite | `auto`, `combo`, `fusion`, `pipeline`, `jev`, `nadir` |

> **Note:** `auto/rules` and `auto/score` are **virtual models** (auto-router variants), not `routing.global_strategy` values. They appear in `GET /v1/models` and the dashboard auto-router picker. `auto/rules` maps to the `cost-saver` strategy; `auto/score` maps to the `balanced` strategy. Setting them in `routing.global_strategy` is rejected by `strategy.Parse` and logs a warning naming the unknown strategy before falling back to `priority`.

- **Combos** chain strategies (e.g. cheapest first, then fastest on
  failure) and are validated as a graph, not a list.
- **Auto-router** picks the model from cost, context and capability
  signals instead of taking the model id literally.
- **The auto path routes cheapest-first by default**: a request the
  auto-router resolved (`auto`) is served by the cheapest provider that
  serves the resolved model. `balanced` stays an explicit choice, an
  explicit model request still does exactly what the user asked, and
  the operator's declared chain (or a configured `priority` strategy)
  is never overridden by the default.
- **Decision telemetry**: every attempt records which candidates were
  considered and why the others were excluded (cooldown, capability,
  budget, quota), so a routing decision can be explained after the fact.
- **`auto/rules` (rule-based, cost-saver)**: selects the cheapest-priced
  model from the full catalog pool using the `cost-saver` strategy.
  Use when you want a deterministic, hard rule — the cheapest model
  wins regardless of latency, quality or other signals. The decision
  note states the rule and the winning price.
- **`auto/score` (explicit 16-factor scored ranking)**: runs the
  explicit 16-factor ranker (`Score16` under `DefaultWeights16`) over
  the full catalog pool with the `balanced` strategy. The winning
  model's `Score16` and top contributing factor are included in the
  decision note. Use when you want the full scored ranking with
  visibility into why that model won.

Routing behaviour is pinned by tests across `internal/router`,
`internal/autorouter` and `internal/strategy` (see
[Testing and CI](#testing-and-ci)).

## Provider catalog

The catalog is data, and it is explicit about what each entry can do:

| Metric | Count (audit 2026-11-21; A1 base-URL batches 1-17, 2026-11-27) |
|---|---|
| Active catalog entries | **607** (7 retired — the retired inference service by owner decision plus the Item-6 anyscale/kluster shutdown retirements, 2026-11-27) |
| With a base URL the router can call | **487** (473 routable + 14 template-only) |
| Metadata-only (no base URL) | **120** |
| Docs-verified | 177 (catalog.All() entries with Verification==VerificationDocs, per internal/catalog/verified.go; standalone verifiedProviders list = 150) |
| By category | api-key 473 · oauth 31 · web-cookie 37 · search 21 · local 18 · audio 12 · no-auth 10 · cloud-agent 3 · upstream-proxy 2 |

The ten no-auth entries carry their connection mechanisms in
`internal/noauth` — keyless endpoints with the provider's own
documented per-IP limits enforced locally (AI Horde's anonymous key
`0000000000` with its documented 5/second and 300/minute chat-submit
limits; uncloseai's key-free endpoints under its ToS IP throttling),
and CLI-owned auth bridges (`auggie`, `codex app-server`, `devin acp`,
`mcode`, `zcode`) that spawn the provider CLI and never see its
credentials. Three web-only surfaces (DuckDuckGo AI Chat, Cloudflare's
LLM Playground, veoaifree-web) have no documented anonymous endpoint
and stay metadata-only.

A catalog entry is a starting point, **not a promise**: nothing routes
until you add the provider with your own key, and the router tests that
key against the provider when you add it.

Key-creation links are labelled honestly. Of the 514 api-key catalog
entries, 512 record a key-creation URL (closeai-proxy and ospreyai
publish no provider-owned documentation and record none). 63 of those
URLs are specific key-management, console or signup pages; the other
449 are the provider's website/docs root, flagged per entry
(`KeyCreationFallback`) and shown in the dashboard as provider-site
links with the exact key page marked unverified — never as key pages.
A specific URL is a recorded page, not a claim it was re-verified
against the provider's docs; each entry's verification status says
how its facts were established. The 63/449 split is pinned by
`TestKeyCreationURLs`. Web-session-cookie providers
are catalogued and connectable only through the ToS risk-acknowledgement
gate ([ToS-grey providers](#tos-grey-providers-and-the-risk-acknowledgement-gate)).
The OAuth-category entries
are classified honestly (see
[Authentication and OAuth](#authentication-and-oauth)), and the numbers
above are pinned by tests (`TestCatalogExecutableMatrixCounts`,
`TestCategoryOAuthInventoryPinsTheTruth`).

### ToS-grey providers and the risk-acknowledgement gate

Some catalog entries are marked ToS-grey: connecting one means handing
over your own web-session cookie or subscription login for that
provider. The provider's terms of service may forbid this kind of use.
Because of that, the router does not connect a ToS-grey provider
silently. Adding the provider, loading it from config and sending it a
request all go through a gate that refuses until you have explicitly
acknowledged the risk for that provider — in the dashboard
(Providers — risk acknowledgement) or by
`POST /api/providers/{id}/risk-acknowledgement`. The acknowledgement is
stored locally with your other config; it is not sent anywhere.

What the acknowledgement does **not** do: it is not permission from the
provider, and it does not make the connection safe. The provider may
still suspend or ban the connected account at any time, and you — the
operator — remain fully responsible for how that account is used. The
gate exists so this kind of connection can only happen knowingly: none
of these paths run until you have said, explicitly and for that
provider, that you accept the risk.

Evidence: [docs/catalog-audit-2026-11-21.md](docs/catalog-audit-2026-11-21.md),
[docs/PROVIDER_AUTH_MATRIX.md](docs/PROVIDER_AUTH_MATRIX.md).

### Web-cookie execution: captured sessions, the headless driver, and the endpoint gate

The 37 `web-cookie` catalog entries have a real executor path
(`internal/webexec`). Each catalog entry has a surface descriptor pinning
its web origin and, where the provider publishes one, its chat endpoint;
the executor replays your captured session state (cookies + per-origin
localStorage) — encrypted at rest with the data-dir Vault, 30-day staleness
refused as a stale session (upstream 401 semantics) — and executes the
prompt through the provider's web UI.

**Session capture uses a real headless browser.** The harness seam
(`BrowserSessionFactory` / `RegisterBrowserFactory`) ships a real driver:
chromedp drives headless Chrome over the Chrome DevTools Protocol
(`internal/webexec/browser.go`). It is **capture only** — the operator
logs in by hand in the browser (or on the loopback mock surfaces in
tests), and `ImportStorageState` reads back exactly what the browser holds
for the origin as a `SessionState`. No MITM proxy, no root-CA
installation, no stealth/anti-detection tricks: the driver reads the
operator's own browser state and execution never goes through the browser.

**The endpoint risk gate is not bypassed.** An execution against a live
provider origin is refused with `ErrEndpointUndocumented` unless the
provider officially documents a cookie-session chat endpoint — the 4
community-observed endpoints in the registry stay refused for live wiring
too, because community observations are facts, not provider docs. Tests
exercise every one of the 37 surfaces live against mock web surfaces
(`TestWebCookieSurfacesAllLive`: all 37 execute, zero `ErrEndpointUndocumented`
with the driver registered), and the browser driver is proven to
launch/load/capture/close cleanly (`TestBrowserDriverLaunchLoadClose`).
Self-hosted mock surfaces use the fixed mock-surface contract
(`POST /api/chat`); production wiring drives documented endpoints only.

## Authentication and OAuth

Two identities, kept strictly apart: **your clients** authenticate to the
gateway, and **the router** authenticates to providers.

- **Gateway auth** — gateway keys (with scopes, IP allowlists, expiry),
  plus OAuth/JWT clients for the gateway itself. One canonical
  `principalFor` resolver extracts the credential once with documented
  precedence (Bearer → `X-Api-Key` → `X-Goog-Api-Key` → `?key=` on
  `/v1beta/` only), so conflicting headers can never mix identities, and
  scope checks fail closed.
- **Provider credentials** — stored locally and encrypted at rest; the
  router mints and re-mints short-lived tokens where the provider
  requires it.

Provider account login, classified honestly:

| Provider | Mechanism | Status |
|---|---|---|
| OpenRouter | OAuth PKCE, in-router (`codvian-router provider login openrouter`, `POST /admin/provider/login`); the exchanged key is live-tested and stored encrypted; further logins join the provider's key pool | Implemented |
| Azure OpenAI | Microsoft Entra ID client credentials (`{tenant_id, client_id, client_secret}`); the router mints the Bearer token and re-mints it on expiry | Implemented |
| Claude | Docs-verified endpoint with an `oauth-pkce` exchange description: you obtain the subscription token (`claude setup-token` or a PKCE client) and the router dials with it — **the router does not perform the login** | Supported with external login |
| GitHub Copilot, ClinePass | Base URL known; no auth surface declared | Partially documented |
| 13 `CategoryOAuth` entries (codex, kimi-coding, kilocode, cline, openference, qoder, devin-cli, amazon-q, kiro, cursor, ghe-copilot, gitlab-duo, renderhour) | Docs-verified base URL from the provider's own docs; the login itself is not performed in-router | Partially documented |
| Remaining 15 `CategoryOAuth` entries | Metadata stubs (no base URL, no endpoints) | Metadata only |

Interactive subscription sign-in (device code / browser cookie) is **not
built**; those entries are not usable through a login. Details:
[docs/PROVIDER_LOGIN.md](docs/PROVIDER_LOGIN.md).

Provider-side flows implemented in-router: OpenRouter PKCE (above),
Azure Entra ID client credentials, Vertex service-account JWT and Bedrock
SigV4. All are deterministic-mock-tested; only the flows you configure
with real keys touch the network.

## API compatibility

**442 registered routes** (228 GET · 153 POST · 28 DELETE · 27 PATCH ·
6 PUT), tiered as 12 local-only, 85 always-protected and 345 management.
The full list with request/response shapes is generated into
[docs/API_REFERENCE.md](docs/API_REFERENCE.md) (regeneration is
reproducible and checked).

| Surface | Status |
|---|---|
| OpenAI Chat Completions (streaming, tools, JSON schema) | Implemented, tested |
| OpenAI Responses | Implemented, tested |
| OpenAI Models / Embeddings / Rerank | Implemented, tested |
| Images (generations/edits), Audio (speech, transcription, translation) | Implemented; upstream tested against mocks |
| Video, Music, Search, OCR passthrough | Implemented; upstream tested against mocks |
| Anthropic Messages, Gemini `generateContent` | Implemented, tested (including streamed tool-call reassembly) |
| Structured output | Tool schemas (`parametersJsonSchema`) mapped and tested; response-side `responseSchema`/`responseMimeType` is **rejected with the field named** rather than silently dropped |
| Usage accounting, cancellation, retry semantics, error mapping | Implemented and tested per surface |

**58 routes answer `501 feature_unavailable` on purpose** — settings that
were stored but never applied (budget templates, management tokens, key
pools, global IP filters, feature flags, CORS, stickiness, log
destinations, and others). Each answer names the route to use instead
when one exists. The list is `internal/server/unavailable_routes.go`.

## Multimodal

A modality is only listed as supported where the request layer, the
router's endpoint projection and a provider wire exist together:

| Modality / operation | State |
|---|---|
| Text in/out (chat, responses, tools, structured tool schemas) | Implemented, tested |
| Embeddings, rerank | Implemented, tested |
| Image generation/edit | Implemented, mock-tested upstream |
| Audio in (transcription, translation), audio out (speech) | Implemented, mock-tested upstream |
| Video, music, OCR, search | Implemented, mock-tested upstream |
| Mixed-modality requests | Passed through per provider wire; per-provider capability is what the catalog declares |

The endpoint→surface projection matrix (chat/messages/responses/gemini →
chat; embeddings; rerank; images; audio ×3; search; ocr; video → videos;
music) is pinned by tests, and an unknown endpoint kind fails loudly
instead of degrading to chat.

## Compression and context

- Prompt compression from **lite to ultra**, plus **tool-output
  compression**, with fidelity verification and a lossless fallback.
- A worker pool exists for compression workloads with a deliberate
  contract: it serves **background/evaluation work only** — request-path
  parking is forbidden by design, so hot-path compression latency is
  measured serially and honestly.
- Token counting and budget estimation feed the budget and cost paths.
- Compression savings are recorded per request in the ledger and
  surfaced in the dashboard.
- Compression factors are ratcheted by CI: `TestCompressionBudgetGate`
  measures all seven modes over the fixed 13-case real-BPE corpus with
  exact BPE counts and fails if any factor drifts more than 2% from
  `internal/compress/evalharness/compression_budget.json`. A
  legitimate factor change refreshes the pin in the same PR with a
  reason (`COMPRESSION_BUDGET_UPDATE=1
  COMPRESSION_BUDGET_REASON="..."`).

## MCP and A2A

**MCP: 110 tools** (3 built-in + 107 registered) over three transports:

| Transport | Endpoint | Notes |
|---|---|---|
| stdio | MCP mode | for local agents |
| SSE | `GET /api/mcp/sse` + `POST` | session-bound |
| Streamable HTTP | `POST/GET/DELETE /api/mcp/stream` | full session lifecycle |

Surfaces, counted from code: **10 registered wire formats** (8 with translators), **9 directional translation pairs**, and **12 A2A skills**. The MCP tool count above is the same list the stdio server and GET /dashboard/mcp serve.

Security model: gateway-key auth in a **disjoint `mcp:` scope namespace**
(an `admin`, `chat` or `*` scope key is refused — no privilege
escalation), per-key and per-IP rate limits that answer `429` with
`Retry-After`, bounded crypto-random sessions (64 per transport, 16 per
key, 5-minute idle eviction), session isolation, and fail-closed
transport toggles that default to **off** (`503` until enabled). Covered
by 27 dedicated transport tests plus the A2A suite.

**A2A**: agent card discovery, task creation and persistence, status
transitions, cancellation, streaming, owner-scoped task visibility, and
background panic containment — a panicking worker is counted in
`codvian_router_panics_total` and logged redacted, never silently
swallowed.

Agent setup is one command: `codvian-router setup <agent>`, and **43 agents
are supported** — every alias the registry answers to: the 13 built-ins
(`codvian` (the default), `claude`, `continue`, `codex`, `opencode`, `cursor`,
`cline`, `aider`, `gemini`, `qwen`, `goose`, `roo`, `kilo`) plus 30 registered
aliases (`zcode`, `forge`/`forgecode`, `jcode`, `codewhale`/`deepseek-tui`,
`droid`, `smelt`, `grok-build`, `crush`, `openclaude`, `zed`, `whycodes`, `pi`,
`hermes`/`hermes-agent`, `openclaw`, `interpreter`, `omp`, `prime-agent`,
`copilot`/`github-copilot`/`copilot-cli`, `letta`, `5dive`/`fivedive`,
`antigravity`/`agy`, `warp`/`warp-terminal`). An unknown agent exits non-zero
and prints the full list; [docs/CLI.md](docs/CLI.md) documents every command.

## Security and guardrails

- **Identity** — single canonical principal resolution, documented
  precedence, conflicting credentials resolved safely, scope checks
  fail-closed, per-key IP allowlists.
- **Tenant isolation** — owner-scoped ledger reads; batch, file and
  webhook ownership checks; IDOR tests on task and resource paths.
- **SSRF** — the fetch surface resolves and validates targets (including
  DNS-rebinding protection) before any request leaves the machine.
- **Redaction** — secrets are redacted from logs and error paths, with
  fuzz targets (`FuzzRedactPEMWholeBlock`, `FuzzStreamRedactorChunkSplits`)
  running in CI.
- **Prompt/PII guardrails** — prompt-injection checks, PII detection and
  redaction, content filtering.
- **Limits** — request body size limits, per-key and per-IP rate limits,
  and disk quotas for the files API.
- **Supply chain** — dependency vulnerability scanning (`govulncheck`),
  SBOM generation, gitleaks secret scanning and a repository secret
  scanner in CI; no competitor references in tracked content — the
  whole-tree naming gate (`scripts/check-naming.py`) runs as a CI step and
  is mirrored by a Go test, see `docs/naming-gate.md`.

## Billing, budgets and quotas

- Every request is costed and written to a local SQLite ledger (prompt,
  completion, cached, reasoning and cache-write tokens; provider/model/key
  attribution; errors; latency).
- **Reserve before send, settle after**: a request reserves its estimated
  spend, and the reservation is released exactly once per request —
  idempotent by construction, so retries and re-opened streams cannot
  double-charge.
- **Per-key budgets** (calendar daily/weekly/monthly) and **rolling
  5-hour budgets**, with strict/cheapest over-budget behaviour, plus
  **quota pools** for keys that share a cap.
- Unpriced models fail closed rather than being billed as free.
- **Live quota checks** (`internal/quota`): the router can read a
  provider's own remaining quota from its usage / billing endpoint.
  A fetcher is enabled **only** where the provider's own documentation
  states that endpoint — 33 provider ids today, from OpenRouter's
  current-key endpoint and DeepSeek's / SiliconFlow's / Chutes'
  account endpoints to the subscription platforms (Kimi Code), the
  Chinese platforms (Moonshot/Kimi, BigModel/GLM, MiniMax, StepFun,
  Z.AI, Novita, DeepInfra) and the metered-credit platforms (xKiro,
  KIE.AI, Featherless AI, Hyperbolic, Atlas Cloud, AIHubMix,
  Requesty, Cohere, Synthetic, Pollinations, Lyceum, Ollama Cloud,
  Kilo, OpenCode Go). 16 of the 33 specs carry the documentation
  URL they are enabled on (`Spec.DocURL`); the other 17 predate the
  field and are pinned by name in the quota tests until their
  providers' endpoint documentation is cited. Every catalog OAuth
  provider id is accounted for by name in `internal/quota`: fetched
  where its provider documents a remaining-allowance endpoint the
  stored credential can read (Kimi Code, Kilo), scoped out with the
  reason recorded where it does not — including Cursor, whose
  documented rate-limit route needs an Origin credential kind this
  router does not store. A reading is
  cached for a stated
  TTL, served stale-while-revalidate, and deduplicated across
  concurrent readers; a quota window that rolls over banks the
  remainder and redeems it into the new window instead of losing it.
  A provider with no live endpoint, a failed check, an unknown limit
  or a spent allowance is **unknown** — never read as "full".
- **Zero-spend guarantee mode** (the `zero-spend` strategy): a
  candidate is dialled only when a curated hard-stop fact says it
  cannot bill (e.g. a provider's documented free model variant) AND a
  live quota check confirms the free allowance still has capacity.
  Anything unverified is excluded, and a request with no verified
  candidate is **refused** instead of spending.
- **Per-request budget cap**: the strict refusal is unchanged (the
  priced prompt estimate alone over the cap is a 402 before any dial),
  but when the mid-chain gate would stop the chain the request now
  **degrades to the globally cheapest candidate** whose priced prompt
  estimate fits the remaining budget, instead of failing. When nothing
  fits, the typed 402 refusal stands.
- Async spend writers batch writes with bounded retry and honest
  drop-after-retry accounting.
- A forecast endpoint projects exhaustion from real 1h/24h spend and
  request windows, kept consistent at exact-millisecond boundaries by a
  dedicated regression test.

## Cache and performance

- **Exact-match cache** and **semantic cache** with tenant-scoped keys.
  Both layers are consulted **inside the routing engine itself** (not only
  by the serve-mode assembly), so any caller that builds an engine gets
  caching: a hit is served without dialling a provider, and both chat and
  streaming responses are stored under the same gates.
- Streamed relay responses are assembled as they pass through and stored
  like buffered ones, so streamed traffic teaches the cache too.
- Request deduplication for identical concurrent work.
- Connection pooling and bounded concurrency, with backpressure rather
  than unbounded queues.

Measured 2026-12-07 on this project's development host (Windows 11,
13th Gen Intel i5-13450HX, 16 logical cores, 16 GiB, go1.27.4) with
`bash scripts/bench-geekflare.sh` — limiter on, loopback mocks, two passes;
method and history in [docs/BENCHMARK.md](docs/BENCHMARK.md). Baseline is
main `356eb22` measured back-to-back on the same host during the same
program of work; the current column is a fresh quiet-host 2-pass run on
merged main `7ba67f55` (the A15 final rig run of 2026-12-08). The ok-rate
moves between passes because the adaptive limiter sheds the excess it
cannot serve, and p99 plus time-to-first-token are recorded alongside p50
because the tail and the first byte are what a gateway is judged on:

| Metric | Baseline 356eb22 | Current (7ba67f55) | Target | Verdict |
|---|---|---|---|---|
| Added latency (p50, pass 1 / 2) | 3.165 / 2.997 ms | **1.668 / 1.639 ms** | 0.5-1.0 ms | Not yet met |
| Added latency (p99) | not measured | not measured | - | not measured |
| Time to first token (p50 / p99) | not measured | not measured | - | not measured |
| Throughput (32 concurrent, ok) | 456 / 442 req/s | **905.703 / 758.962 req/s** | > 3,000 req/s | Not yet met |
| Completed throughput (20 s) | 16,012 / 15,327 | **35,589 / 29,622** | no regression | Met |
| Idle memory | 53 MiB | **52.0 / 52.6 MiB** | < 70 MiB | Met |
| Ready to serve (healthz) | 414.3 ms | **276.0 ms** | < 10 s | Met |
| Limiter-off ceiling (2 passes) | not measured | not measured | - | not measured |

The ok-rate is limiter-shed: the error column is http-502 (adaptive limiter
shedding), not router failures - the same mock serves the bench client
directly at ~18.9k req/s in the same passes. A limiter-off diagnostic was not
run in this run. The current column is the quiet-host run on `7ba67f55`; the
earlier 2026-12-08 numbers (2.285 / 3.126 ms, 587.247 / 271.368 req/s) were
taken while four lanes were building and testing on the same host and are
superseded. The same numbers are in A15-STATE.md. The remaining costs and the precise next
structural changes are recorded in [A15-STATE.md](A15-STATE.md).

**A15 Phase 3 (Quality Loop v2)** — per-(provider, model) outcome stats with hierarchical fallback, real quality signal from eval/user feedback, observed cost with cached-token discounts, prompt-cache warmth, cold-start epsilon exploration, degradation drill, and ranking-cost benchmark. See [A15-STATE.md](A15-STATE.md#a15-phase-3--quality-loop-v2-2026-12-07) for details.

An automatic regression gate (`cmd/bench-compare`) compares a fresh run
against the committed baseline (`docs/benchmark-baseline.json`, from main
`356eb22` on this host) and reports an honest `SKIP` when no comparable
baseline exists.

## Observability

- **Structured logs** (text or JSON) with request ids; provider, model,
  key, outcome and latency on every request line.
- **Metrics** covering requests, tokens, cost, cache hits, compression
  savings, cooldowns, quota events, panics and rate-limit decisions.
- **Tracing is honest about itself**: the default build compiles tracing
  as a zero-cost no-op (pinned by tests — spans never record and no
  fabricated `traceparent` is emitted); the recording tracer is behind an
  explicit `-tags otel` build with its own tests.
- **Decision visibility**: candidate selection and exclusion reasons are
  recorded so a failed or surprising routing decision can be explained.
- Everything is local; no external collector is required or contacted.

## Dashboard

A local dashboard at `http://127.0.0.1:20128/dashboard` covers providers,
models, keys, usage and forecasts, budgets, logs, health, resilience
state, webhooks, verifications, MCP/A2A controls and routing
configuration. Every view is reachable from the navigation and reads only
live endpoints — the page ships no mock feeds and no hard-coded stats;
empty feeds render honest empty states. The static audit
(`scripts/audit-fake.sh`) fails the build when any of the following is
reintroduced: a UI path the router does not serve (or one that only
answers 501 feature_unavailable), a toast-only control that persists
nothing, a settings switch or input with no handler, a `.view` section
that no navigation can open (no `go()` dispatch case and no nav button
targeting it), an element id in the HTML that nothing references (no
script lookup, no dynamic or composed script literal, no inline handler,
no form-scoped read, no label/`aria`/`href` target, and no referenced
descendant — dead markup), or a removed Phase 0 backend fake in
production code. The UI uses native interactive elements with
`:focus-visible` focus styling, modal focus trapping and
Escape-to-close.

> The latest UI has **not** been manually reviewed by the owner; treat the
> dashboard as functionally wired and test-covered, not visually
> acceptance-tested. Every view is documented in
> [docs/DASHBOARD.md](docs/DASHBOARD.md).

## Demo

An animated visual walkthrough of the dashboard is generated end to end
from a **live** gateway — nothing is staged. `scripts/gen-diagrams.go`
reads the real dashboard endpoints and the live route table and renders
twelve animated SVGs into [docs/diagrams/](docs/diagrams); each diagram
carries real `<animate>`/CSS-keyframe motion, and empty stores render
honest empty states rather than invented rows. `scripts/check-diagrams.sh`
fails if any diagram is missing, not well-formed XML, or not animated.

![Dashboard home — live KPI feed](docs/diagrams/01-dashboard-home.svg)

| Diagram | Live source |
|---|---|
| [Dashboard home](docs/diagrams/01-dashboard-home.svg) | `GET /dashboard/overview` |
| [Providers](docs/diagrams/02-providers.svg) | `GET /dashboard/providers` |
| [Add-key flow](docs/diagrams/03-add-key-flow.svg) | `POST /api/providers` (201 body) |
| [Routing flow](docs/diagrams/04-routing-flow.svg) | `GET /dashboard/trace` + live models |
| [Failover flow](docs/diagrams/05-failover-flow.svg) | `GET /dashboard/trace` + `/dashboard/cooldown` |
| [Strategies](docs/diagrams/06-strategies.svg) | `GET /dashboard/strategies` |
| [Usage](docs/diagrams/07-usage.svg) | `GET /dashboard/usage` |
| [Cost](docs/diagrams/08-cost.svg) | `GET /api/analytics/costs` |
| [Evals](docs/diagrams/09-evals.svg) | `GET /api/eval/suites` |
| [Webhooks](docs/diagrams/10-webhooks.svg) | `GET /api/webhooks` |
| [Guardrails](docs/diagrams/11-guardrails.svg) | `GET /dashboard/guardrails` |
| [Org](docs/diagrams/12-org.svg) | `GET /api/org/selected` |

GitHub renders the SVGs as static images; open any file directly, or the
[demo doc](docs/DEMO.md), to see the animation. The full end-to-end
walkthrough — adding a provider key live, sending a test request, and
forcing a failover — is in [docs/DEMO.md](docs/DEMO.md).

## Screenshots

Every image below is a live capture of the local dashboard on a fresh
instance — real feeds only, no mock data and no seeded rows; a section
without data shows its honest empty state.

**Home / Overview** — live Overview: providers connected, models live, requests today and the current routing status.

<img src="docs/screenshots/home.png" alt="Codvian Router dashboard — Home / Overview" width="100%">

**Providers catalog** — the compiled-in provider catalog, searchable and addable, with the connected, custom and unsupported groups.

<img src="docs/screenshots/providers-catalog.png" alt="Codvian Router dashboard — Providers catalog" width="100%">

**Provider detail** — pick a catalog provider and configure its endpoint, variant and key; the key is tested live before it is stored.

<img src="docs/screenshots/provider-detail.png" alt="Codvian Router dashboard — Provider detail" width="100%">

**Models** — local capability state, routing groups, the catalog audit and per-model routing.

<img src="docs/screenshots/models.png" alt="Codvian Router dashboard — Models" width="100%">

**Usage** — where tokens and money go, per provider and per model.

<img src="docs/screenshots/usage.png" alt="Codvian Router dashboard — Usage" width="100%">

**Health** — process uptime, heap and the last measured readiness values.

<img src="docs/screenshots/health.png" alt="Codvian Router dashboard — Health" width="100%">

**Strategies** — the global routing strategy, per-chain overrides and strategy trees.

<img src="docs/screenshots/strategies.png" alt="Codvian Router dashboard — Strategies" width="100%">

**Routing trace** — run a routing decision for a virtual model and read why it resolved the way it did.

<img src="docs/screenshots/routing-trace.png" alt="Codvian Router dashboard — Routing trace" width="100%">

**Evals** — recurring evaluation schedules with live run history, trends and regression detection.

<img src="docs/screenshots/evals.png" alt="Codvian Router dashboard — Evals" width="100%">

**Eval scorecard** — latest pass rate, trend versus baseline and regression flags for the selected schedule.

<img src="docs/screenshots/eval-scorecard.png" alt="Codvian Router dashboard — Eval scorecard" width="100%">

**Webhooks** — outbound quota-exceeded and budget-warning alerts delivered to your URL.

<img src="docs/screenshots/webhooks.png" alt="Codvian Router dashboard — Webhooks" width="100%">

**MCP** — live MCP server state, remote transports, tool scopes and the audit log.

<img src="docs/screenshots/mcp.png" alt="Codvian Router dashboard — MCP &amp; CLI" width="100%">

**A2A** — Agent-to-Agent task counts by state, exposed skills and the agent card.

<img src="docs/screenshots/a2a.png" alt="Codvian Router dashboard — A2A" width="100%">

**Organizations & Teams** — orgs, teams, RBAC roles and team-key isolation.

<img src="docs/screenshots/org-teams.png" alt="Codvian Router dashboard — Organizations &amp; Teams" width="100%">

**Operators** — named dashboard identities, each with its own password and role.

<img src="docs/screenshots/operators.png" alt="Codvian Router dashboard — Operators" width="100%">

**Key budgets** — router keys with their scopes, per-key budgets and traffic limits.

<img src="docs/screenshots/key-budgets.png" alt="Codvian Router dashboard — Key budgets" width="100%">

**Cost estimation** — projected spend derived from live prices and recorded traffic.

<img src="docs/screenshots/cost-estimation.png" alt="Codvian Router dashboard — Cost estimation" width="100%">

**Translators** — dialect translation across the OpenAI, Anthropic and Responses surfaces.

<img src="docs/screenshots/translators.png" alt="Codvian Router dashboard — Translators" width="100%">

**Compression** — prompt and context compression analytics.

<img src="docs/screenshots/compression.png" alt="Codvian Router dashboard — Compression" width="100%">

**Guardrails** — the built-in PII, secret and injection guardrails and their live state.

<img src="docs/screenshots/guardrails.png" alt="Codvian Router dashboard — Guardrails" width="100%">

**Vault** — the sealed, local credential store for OAuth provider connections; tokens never leave the machine.

<img src="docs/screenshots/vault.png" alt="Codvian Router dashboard — Vault (sealed OAuth connection store)" width="100%">

**Settings** — runtime configuration as read from the config file.

<img src="docs/screenshots/settings.png" alt="Codvian Router dashboard — Settings" width="100%">

## Installation

```bash
# From source (Go 1.27.4 toolchain)
git clone https://github.com/raunakiitp/CodvianRouter.git
cd CodvianRouter
go build -o codvian-router ./cmd/codvian-router
```

Docker images build from the repository's Dockerfiles, with every base
image pinned by registry digest. Published binaries and an npm package do
not exist yet. Full guide: [docs/INSTALL.md](docs/INSTALL.md).

Desktop app: the same single binary as a supervised gateway that opens
`http://127.0.0.1:20128/dashboard` in your default browser (`desktop`
command; `-tags tray` builds add a Windows system-tray menu). Install
and troubleshooting guide: [docs/DESKTOP.md](docs/DESKTOP.md).

## Quick start

```bash
./codvian-router init          # creates config + a gateway key (shown once — save it)
./codvian-router serve         # http://127.0.0.1:20128
```

Then list models through the router:

```bash
curl http://127.0.0.1:20128/v1/models \
  -H "Authorization: Bearer ***"
```

Prefer a guided first run? `./codvian-router init --wizard` walks through
provider → key → model → a real test call, every step skippable. Verify a
running gateway with `./codvian-router doctor`. The full walkthrough —
install, first run, adding a provider key (live-tested), the first routed
request, the dashboard — is [docs/GETTING-STARTED.md](docs/GETTING-STARTED.md).

## Configuration

Config is a single JSON file (default under your user profile; override
with `--config`). The pieces you will actually touch:

```jsonc
{
  "routing": {
    "global_strategy": "cheapest",   // any of the 41 strategies
    "combos": { /* named strategy chains */ }
  },
  "gateway_keys": [ /* keys with scopes, IP allowlists, budgets */ ],
  "providers": [ /* each entry: provider id, base URL, your key */ ]
}
```

Settings that exist but are not honoured answer `501` instead of silently
doing nothing. Route-by-route reference:
[docs/API_REFERENCE.md](docs/API_REFERENCE.md).

## Provider setup examples

```bash
# OpenAI-compatible provider with your own key: base URL + key
./codvian-router provider add https://api.openai.com/v1 "$OPENAI_API_KEY" --name openai

# Or add a catalog entry by id — the router fills the base URL and tests the key
./codvian-router provider add-catalog openai "$OPENAI_API_KEY"

# OpenRouter account login (OAuth PKCE) — key live-tested, stored encrypted
./codvian-router provider login openrouter
#   The login callback answers 401 when the one-time PKCE state is
#   missing, unknown or expired — the state is the flow's credential.
#   Both failure pages stay local and log no code, state or key.

# Azure OpenAI via Microsoft Entra ID client credentials
#   store {"tenant_id": "...", "client_id": "...", "client_secret": "..."} as the key

# Claude: obtain the subscription token yourself, then let the router dial with it
claude setup-token
```

Browse what the catalog offers with `./codvian-router catalog list` (offline, no
network); `./codvian-router catalog audit` re-checks that catalog against the
live models.dev catalog and reports only.

`--remote HOST[:PORT]` (alias `--host`) points the lifecycle commands
(`status`, `stop`, `restart`, `logs`, `health`) and the `mcp` control
commands at another gateway; `stop`/`restart`/`logs` and
`mcp enable|disable|restart` take the gateway key from `--key` or
`CODVIAN_ROUTER_GATEWAY_KEY`, while `status`/`health` probe the
auth-exempt `/healthz` unauthenticated.

## CLI commands

**81 leaf commands** — every fully-qualified command the binary answers, counted
by a test straight from `usage()`/`--help` and kept in lockstep with the
generated [docs/CLI.md](docs/CLI.md). They sit under 36 top-level first words:
`serve`, `init`, `run`, `wizard`, `keygen`, `eval`, `eval-feedback`,
`validate`, `tray`, `doctor`, `configure`, `setup`, `service`, `mcp`,
`provider`, `catalog`, `verify-release`, `release`, `db`, `keys`, `orgs`,
`guardrails`, `webhooks`, `strategies`, `budgets`, `models`, `cache`, `status`,
`stop`, `restart`, `logs`, `health`, `update`, `clients`, `help`, `version`.
There is **no** `providers` (plural) and **no** `key` (singular) subcommand:
the provider surface is `provider`, the key surface is `keys`.

The §A10.5 gateway-management verbs (`keys`, `budgets`, `models`, `cache`,
`db export`) call the running gateway's own HTTP API, so the CLI never
re-implements a rule: `keys` lists/mints/rotates/revokes gateway keys,
`budgets` sets a key's calendar budget or rolling 5h cap, `models` lists
models and their health, `cache stats|flush` reads and flushes the cache, and
`db export` writes the usage-history export `db import` consumes. Those verbs
(plus `orgs`, `guardrails`, `webhooks`, `strategies`, `provider login` and the
`mcp` control commands) need a running gateway and a gateway key (`--key` or
`CODVIAN_ROUTER_GATEWAY_KEY`); [docs/CLI.md](docs/CLI.md) marks every such
command and lists the offline ones.

`./codvian-router --help` lists them all with usage; the guided wizard and
`doctor` are the two commands worth knowing first.

## Docker and deployment

- `Dockerfile` and `Dockerfile.release` pin every base image by `@sha256`
  digest (enforced by `scripts/ci.sh`).
- The container healthcheck hits `GET /healthz` (unauthenticated, 2s
  timeout); `/readyz` performs a dependency check so orchestration can
  tell "process up" from "ready to serve".
- Graceful shutdown drains in-flight work; `restart`/`tray` manage a
  supervised child process.
- System-service installation is available from the CLI —
  `codvian-router service install|uninstall|status` writes a systemd user
  unit (Linux, `WantedBy=default.target`) or a launchd agent (macOS,
  `RunAtLoad` + `KeepAlive`) that starts the tray supervisor; `uninstall`
  removes the unit and refuses when it is not installed; Windows is not
  implemented and fails with an explicit error. The gateway's in-process
  `POST /admin/service/install` endpoint remains unbuilt and answers `501`.
  Service, Docker, reverse-proxy and environment-variable detail:
  [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md).

## Evaluations (A12)

- **Scheduled evals** are honest about cost: a default schedule runs the local mock engine and spends nothing; real-engine runs are an explicit per-schedule opt-in. `POST /api/eval/schedules/{id}/run` runs one immediately (202 + run id, 409 while one is in flight). A disabled `default-regression` suite is seeded on a fresh store.
- **Named suites** (general-quality, coding, + operator CRUD), **per-case scoring** (contains / exact / regex, named in each run), **model comparison + scorecards**, and **per-model + cost-over-time trends** — all built from real runs; a scorecard with no runs is empty, never zeros.
- **Eval spend** lands in the ledger as `Kind = eval` under the sentinel `eval` key, priced from the same price book every request uses, and shows in `/api/analytics/costs`, by-model, by-key and the forecast. **Budget templates** (`/admin/budget-templates`) apply real, enforced per-key budgets (a request over the cap is refused 402 before any provider is dialled).
- Eval results feed a **per-model quality signal** the router/scoring path reads where one exists and reports honestly unknown where it does not. A CI job runs the permanent regression suite on every PR (mock engine only); a nightly job publishes the scorecard as a workflow artifact. The pre-call budget gate reserves the completion leg so a fail-closed budget cannot be overspent by completion tokens.

## Measured cost (1,000-request benchmark)

`internal/costbench` runs a fixed 1,000-request mix through the real
router (real strategy ranker, real ledger receipts) with one model's
billed token counts (1,000 prompt + 500 completion tokens, as reported
by the upstream) priced from the models.dev feed read on 2026-12-07.
Measured on this machine:

| Arm | Strategy | Cost per 1,000 requests | Served by |
|---|---|---|---|
| Operator's declared chain order | `priority` | **$0.450000** | `deepseek` ($0.15/$0.60 per 1M) |
|| Default (auto path, cheapest-first) | `cheapest` | **$0.281355** | `opencode` ($0.14/$0.28 per 1M) |

Same providers, same model, same billed tokens — only the ordering
differs, so the **$0.17 per 1,000 requests (−37.8%)** is attributable
to the routing default alone. The numbers are read back from the
ledger's own usage rows, not estimated twice. Re-run with
`go test -v -run TestCostPer1000Requests ./internal/costbench/`.

## Growth by release

Codvian Router's growth is published one row per release. Every number
is re-measured from the live tree at write time — by
`scripts/gen-growth-table.go`, which reads the live catalog registry,
the strategies registered in `internal/strategy`, and the guard route
table in `internal/server/guard.go` — never copied from prose, docs or
an earlier row, and never back-filled with a guess.

| Release | Providers | Models | Strategies | Routes |
|---|---|---|---|---|
| main (2026-12-12) | 648 | 3704 | 41 | 442 |

- **Providers** — entries in the live catalog registry (`internal/catalog.All()`).
- **Models** — distinct model ids in the catalog's model data (the same
  models.dev-sourced lists the 1,000-request cost benchmark prices from).
  The cell is an em dash when the tree carries no model data: an absent
  measurement is unknown, never a zero dressed up as one.
- **Strategies** — strategies registered in `internal/strategy`.
- **Routes** — route entries (the `Method:` rows) in the guard route
  table, `internal/server/guard.go`, the single source the server's
  guard classification reads.
- `TestGrowthTableMatchesCatalog` re-measures the live tree and fails if
  the newest row disagrees, so the table cannot rot.
- Rows are added one per release, at release time, with that release's
  measured counts; historical rows are never rewritten with guessed
  numbers. The first row is labelled **main**, not a release, because
  the repository carries no release tags yet (`git tag | wc -l` is `0`);
  a release row appears only once a real tag exists.

## Testing and CI

- **79 packages with tests** (of **79** packages), **6,808 test functions** (6808 standard-signature `func TestX(t *testing.T)` functions + 1 `TestMain` test driver; TestMain is not a standard-signature test),
  **2 fuzz targets**; `go test ./...` is green on Windows and Linux.
- `cmd/codvian-router`'s `TestMain` opts its CLI tests into local loopback endpoints
  (`CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1`) because the SSRF guard rejects
  private endpoints by default — that secure default is production behaviour and
  the opt-in is test-only. The tests therefore run under plain
  `go test ./cmd/codvian-router/` (or `go test ./...`; CI runs
  `go test ./... -race -count=1` via `scripts/ci.sh`) with no extra flags.
- Real-provider tests are separated from mock upstreams: provider wires
  (Anthropic, Gemini, Vertex, Bedrock, Cohere, audio, images, video,
  music) are tested against deterministic mock upstreams, and this README
  says so rather than implying live verification.
- GitHub Actions runs on every push: `ci` (build, vet, test, gofmt, route
  guards, secrets), `compression-budget` (compression-factor ratchet,
  2% tolerance), `windows`, `secret-scan` (gitleaks), `fuzz` (30 s per
  target), `redis` (live-Redis cache test), `playwright` and
  `client-smoke` (browser/CLI smoke), `bench-smoke`, `sbom-and-vuln`,
  `supply-chain`.
- Local gates: `scripts/ci.sh` runs the same battery on your machine.

## Feature status

| Status | What it covers |
|---|---|
| Implemented and verified (tests + local run) | OpenAI-compatible chat, models, embeddings, rerank, Responses; the 41 routing strategies and combos; failover, hedging, health checks, cooldowns; exact and semantic cache; compression; ledger, cost tracking, reservations, per-key budgets and quota pools; guardrails; gateway keys and OAuth/JWT clients; `/admin/restart` (real relaunch); `/admin/update` (release check only); SSRF-safe `/v1/web/fetch`; OpenRouter OAuth PKCE and Azure Entra ID login (deterministic mock auth-host tests — see the auth matrix for evidence tiers) |
| Implemented, mock-tested upstream | Provider-specific wires (Anthropic, Gemini, Vertex, Bedrock, Cohere), audio, images, video, music, OCR and search passthroughs |
| Supported with external login | Claude — you obtain the subscription token; the router dials with it and does not perform the login |
| Metadata only | 120 catalog entries without a base URL and subscription-OAuth entries that would need an unbuilt sign-in flow; the 37 `web-cookie` entries have the web-cookie executor path above, but only execute live once their provider documents a cookie-session chat endpoint (otherwise the mock-surface contract is used by tests/self-hosted mocks and live origins are refused by the endpoint gate) |
| Unsupported or deferred (`501 feature_unavailable`) | System service install, dynamic plugin loading, and 58 dashboard-era routes whose settings were never applied |

`scripts/audit-fake.sh` enforces this contract statically: a canned
success, a fixed metric or an undocumented `501` fails the audit.

## Known limitations

- **WS3 batch re-queue is intentionally not implemented.** Interrupted
  batches are marked failed on recovery and deliberately not re-run; safe
  automatic re-queue needs durable per-row served/failed accounting to
  avoid duplicate provider charges. Recovery is client-side: read
  `output_file_id` (succeeded) + `error_file_id` (failed), correct the
  input, submit a new batch.
- Added latency and throughput targets are **not met** (see
  [Cache and performance](#cache-and-performance)).
- 120 catalog entries are metadata only (down from 231 across the A1 base-URL batches
  A1 base-URL batch); interactive subscription sign-in
  (device code / built-in login) is not built — the router never performs
  the login; web-cookie sessions are captured by the operator in a real
  headless browser via the web-cookie executor path (see above).
- Dynamic (loadable) plugins are not supported; built-in capabilities are
  compiled in.
- The latest dashboard UI has not had a manual owner review.
- No published release, binary or npm package yet.

## Next steps

Proposed, pending owner approval — not commitments:

1. Close the latency/throughput gap on a dedicated benchmark rig rather
   than a shared VM.
2. Design durable per-row batch accounting, the prerequisite for any safe
   re-queue.
3. Owner review of the dashboard UI.

## Video Guides

None published yet. No video walkthroughs exist for the router, and none
were supplied with this release, so this section lists no entries. It is
structured to receive them: when a video is produced, it gets one line
here — title, duration, and where to watch — added in that order, top to
bottom. Until then, the written end-to-end walkthrough is `docs/DEMO.md`
(no hosted demo exists; it runs the real binary against local mock
upstreams and demonstrates failover, hedging and the usage ledger).

<!-- One video per line, added when supplied:
- Title — duration — link
-->

## Contributing

Issues and pull requests are welcome. The bar is high on purpose: every
change needs a test that fails without it, and the full gate must stay
green. Check [Known limitations](#known-limitations) before adding a
feature — if it is listed there, that is the queue.

## Join the community

No community channels are published yet. The links for this section
(Discord, Telegram, WhatsApp, website, GitHub follows) must come from the
maintainer - none were supplied for this lane, so this section intentionally
ships with zero links rather than guessed ones. No URL, handle or badge
below is invented.

Each channel gets one line here once the maintainer supplies it:

- Discord: _waiting on maintainer-supplied invite link_
- Telegram: _waiting on maintainer-supplied invite link_
- WhatsApp: _waiting on maintainer-supplied invite link_
- Website: _waiting on maintainer-supplied URL_
- GitHub (follow / star): _waiting on maintainer-supplied repo or profile link_

## Sponsors & support

**No sponsors yet.** Codvian Router has no sponsors, backers, or funding
arrangements as of this writing, so this section lists no sponsor names,
logos, or links — there are none to list, and none will be invented as
placeholders.

### How to become a sponsor

No donation platform or payment channel has been set up yet, so there is
no payment link here on purpose. If you are interested in sponsoring,
open a GitHub issue on
[github.com/raunakiitp/CodvianRouter](https://github.com/raunakiitp/CodvianRouter)
describing what you would like to support; the maintainer will stand up
an official channel and list it here — and only here — once one exists.

Non-financial support is welcome today and needs no money: try the router
on your own stack, report bugs with a reproduction, review open pull
requests, or improve the docs (see [Contributing](#contributing)).

When real sponsors exist, each will be listed in this section with its
actual name and a real link, added by the maintainer.

## License and links

MIT — © Codvian. See [LICENSE](LICENSE).

| Doc | What it is |
|---|---|
| [docs/INSTALL.md](docs/INSTALL.md) | Install, verify, troubleshoot |
| [docs/GETTING-STARTED.md](docs/GETTING-STARTED.md) | First run walkthrough: init, provider key, first request, dashboard |
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | Services, Docker, reverse proxy, environment variables, backups, upgrades |
| [docs/DASHBOARD.md](docs/DASHBOARD.md) | Every dashboard view, login and sessions, operators and roles |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | How the router is put together |
| [docs/CLI.md](docs/CLI.md) | Every CLI command, flag and example (drift-tested against `--help`) |
| [docs/API_REFERENCE.md](docs/API_REFERENCE.md) | Every route, generated from the guard table |
| [docs/PROVIDER_LOGIN.md](docs/PROVIDER_LOGIN.md) | Provider account login flows |
| [docs/PROVIDER_AUTH_MATRIX.md](docs/PROVIDER_AUTH_MATRIX.md) | Per-provider auth evidence tiers |
| [docs/BENCHMARK.md](docs/BENCHMARK.md) | How speed is measured, and every result |
| [docs/RELEASE-CHECKLIST.md](docs/RELEASE-CHECKLIST.md) | What "ready to release" means here |
| [CHANGELOG.md](CHANGELOG.md) | What changed, release by release |

---

[Back to top](#codvian-router)

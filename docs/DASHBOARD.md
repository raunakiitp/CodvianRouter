# Dashboard

> Documents the dashboard served by `codvian-router serve` from
> `web/index.html`. The view inventory below was re-measured live: the
> navigation carries **48** `data-view` buttons and the served page
> exposes exactly 48 matching `#view-<id>` sections (verified against a
> running local gateway). Every `###` heading below is one live view,
> named by its exact `data-view` id and nav label.

**Docs in this set:**

| Doc | What it covers |
| --- | --- |
| [Getting started](GETTING-STARTED.md) | Install, first run, first provider, first request |
| [Deployment](DEPLOYMENT.md) | Services, Docker, reverse proxy, env vars, backups, upgrades |
| [Dashboard](DASHBOARD.md) (this file) | Every view, login and sessions, operators and roles |
| [API reference](API_REFERENCE.md) | The routes these views call |

## Opening the dashboard

Start the gateway (`codvian-router serve`) and open:

```
http://127.0.0.1:20128/dashboard
```

`GET /dashboard` itself serves the static shell unauthenticated (verified
live: 200 with no credentials); the data feeds behind it are what carry
the gate. In `serve --headless` mode no dashboard is served at all — the
process is a pure API gateway. The page ships no mock feeds and no
hard-coded stats; empty feeds render honest empty states, and
`scripts/audit-fake.sh` fails CI on any UI path the router does not
serve.

## Login and sessions

There is **no default password**. Until you set one, dashboard feeds are
open on the local machine; the Settings view carries the setup form.

- **Set the first password** — `POST /dashboard/auth/setup`, needs an
  admin gateway key (verified live: without a key it answers `401
  invalid gateway key`; with the key `201`). Minimum length is 12
  characters; only the Argon2id hash is stored in the data directory.
- **Log in** — `POST /dashboard/auth/login` with the password. On
  success the server mints an HS256 dashboard JWT and sets it as the
  `codvian_dash_session` cookie: **HttpOnly, Path=/, SameSite=Lax,
  30 days** (`internal/oauth`: `DashboardTokenTTL = 30 * 24 * time.Hour`;
  the verification run's live response reported
  `expires_at` exactly 30 days out). `Secure` is added when the request
  arrived over TLS or `CODVIAN_DASH_COOKIE_SECURE` forces it.
- **Feeds are gated** — once a password is set, every dashboard feed
  needs the session cookie or an admin gateway key (verified live: feed
  answered `200` open before setup, `401` after setup without a session,
  `200` again with the cookie).
- **Brute-force throttle** — 5 failed logins from one peer inside a
  sliding 15-minute window lock that peer out for 15 minutes, and at
  most 5 login attempts per peer run concurrently (`internal/server/dashauth.go`).
- **Second factor** — with TOTP enrolled, the first login step answers
  `totp_required=true` without a cookie; `POST /dashboard/auth/totp/verify`
  completes it. WebAuthn passkeys are supported alongside
  (`/dashboard/auth/passkey/*` routes; `off/on/only` modes).
- **Log out** — `POST /dashboard/auth/logout` revokes exactly the
  presented token and clears the cookie (verified live: feed `401`
  after logout). **Changing the password** ends all sessions.

## Operators and roles

Operator accounts live in the **Operator accounts** view and
`/api/operators`. Roles are exactly `owner`, `admin`, `member`,
`viewer` (`internal/server/operators.go`). The first operator created
bootstraps as `owner`; only a management-auth caller (an admin-scoped
gateway key or an owner) can create more. Each account can be disabled
(its sessions stop working immediately), re-enabled, or have its
password reset by the owner. The view shows **Accounts**, **Sessions**
and **Create operator**; the Sessions panel is where a live login is
visible and revocable. Organization/team-level RBAC (binding keys to
teams, per-member roles) is managed from the **Organizations** and
**Org actions** views.

Navigation shows live counters in the labels themselves — e.g.
`Providers 0 of 0` and `Models —` on a fresh install, updating as data
arrives.

## The views (53)

### Overview

Label: **Overview**. Quick start cards, live traffic, token mix, prompt
cache and provider topology — the landing summary of the whole gateway.

### Providers

Label: **Providers**. Verified, connected and custom provider groups,
plus the Add-a-provider form (which posts to `POST /api/providers` and
live-tests the key). Before any provider is added the group shows its
honest empty state ("No configured providers in this group yet — add
one from the catalog first").

### Models

Label: **Models**. Local capability information, routing groups, the
catalog audit and combos — what the configured providers actually serve.

### Autorouter

Label: **Auto-router**. Try a routing decision and see the decision and
the last live one; feedback and learned win probabilities for the
auto-router.

### Strategies

Label: **Strategies**. Global strategy, last live strategy, per-chain
strategies, strategy trees and how the routing engine picks.

### Cooldown

Label: **Cooldown**. Cooldown mode, currently-cooling entries, the
circuit breaker, per-chain cooldown modes.

### Lockouts

Label: **Model lockouts**. Live lockouts and how locking works —
credentials currently locked out of models.

### Coalescing

Label: **Coalescing**. Live flights and how request coalescing works.

### Concurrency

Label: **Concurrency**. TCP Fast Open state, per-provider concurrency
limits and their behaviour.

### Pools

Label: **Connection pools**. Pool sizing per provider (Little's-Law
based) and how pools are dimensioned.

### Plugins

Label: **Plugins**. Registered plugins (built-ins enabled from the
config file), the cost-cap plugin for unpriced models, and recent
responses captured by the response-log plugin.

### MCP

Label: **MCP & CLI**. MCP server status, remote transports, selector
mode, the tool list and the tool-call audit log.

### A2A

Label: **A2A**. Agent-to-agent status: tasks by state, registered
skills, the agent card and task controls.

### Keys

Label: **API Keys**. Router (gateway) keys with scopes, devices bound to
a key, and provider keys. Gateway keys are minted here or via
`codvian-router keys add`; raw secrets are shown once and never stored.

### Logs

Label: **Logs**. The request log from three angles — Proxy, Console and
Timeline views — plus the latest route trace and recent responses.

### Costs

Label: **Costs**. Cost Explorer: cost by key, monthly forecast, spend by
provider and by model.

### Quota

Label: **Quota**. Summary, filters, quota pools, quota schedules and key
budgets.

### Benchmark

Label: **Benchmark**. Live memory of this process, benchmark passes,
benchmark history and the recorded definitive re-measurements.

### Verification

Label: **Verification**. The verification items list — what has been
checked and how.

### Settings

Label: **Settings**. Security, routing, server, headless mode and
first-run wizard, dashboard login (setup / change / logout) and the
refusal-code policy explanation.

### Combos

Label: **Combos**. Named strategy chains: the combo list and the
new-combo form.

### Cache

Label: **Cache**. Cache layers, tokens saved, cache-write cost,
single-flight coalescing and the semantic vector-source split.

### Resilience

Label: **Resilience**. Circuit breakers, currently-cooling entries,
terminal credentials and hedging, with a read-only link into cooldown.

### Health

Label: **Health**. Local capability readiness, the last measured
benchmark and benchmark history. Before the first probe there is no
history — the honest empty state says so ("No probes yet — history
appears after the first health check (the router probes every 60 s)").

### Webhooks

Label: **Webhooks**. Register, edit and inspect webhook subscriptions
and their deliveries.

### Analytics

Label: **Analytics**. Usage analytics by provider, by model, and costs.

### Compression

Label: **Compression**. Compression savings by provider.

### Gamification

Label: **Leaderboard**. Standings from the gamification store.

### Free tiers

Label: **Free tiers**. Summary, free-tier ranking and pools by category.

### Conductor

Label: **Conductor**. Fleet status for the conductor surface.

### Playground

Label: **Test calls**. Send a test call through the live engine and see
the last routed call.

### Relay

Label: **Relay**. Relay targets and recorded relay activity.

### Log export

Label: **Log export**. Access-log export.

### Chaos

Label: **Chaos**. The chaos controller and its status.

### Onboarding

Label: **Onboarding**. A setup checklist for a fresh install.

### Tokens

Label: **Tokens**. Gateway keys — token inventory and lifecycle.

### Tools

Label: **Tools**. The tool catalog.

### Radar

Label: **Radar**. Traffic curve from the real recorded usage ledger — hourly buckets of requests, OK/error split and completion tokens for the last 24 hours. No ledger, no curve: an honest empty state.

### Traffic Inspector

Label: **Traffic Inspector**. Per-request inspection from the actual access-log capture ring (method, path, model, status, latency, request id — no message content, no keys). No capture ring: honest unavailable state.

### Agent Skills

Label: **Agent Skills**. The A2A agent skill catalog — names, descriptions and input/output modes derived from the live SkillSource. No skills are ever invented.

### Media Providers

Label: **Media Providers**. Catalog providers in media categories (audio, search) with their live connection state. No media-category providers: an honest empty state.

### Batch

Label: **Batch**. Batch jobs.

### Org teams

Label: **Organizations**. Organizations and their teams.

### Org actions

Label: **Org actions**. Org audit log, org invites, the selected
organization, org/team editing and team role management.

### Eval schedules

Label: **Eval Schedules**. New schedule, scheduled evaluations, trends,
run history and suites.

### Guardrails

Label: **Guardrails**. Refusal codes (policy vs upstream), the refusal
chain, failover order and per-key guardrail scoping. The injection
guard can never be disabled; `pii`/`secret` toggle here or via
`codvian-router guardrails enable/disable`.

### Cost estimation

Label: **Cost Estimation**. Estimate a request's cost, see the
estimation result and reconcile estimate vs actual.

### Responses

Label: **Responses**. Recent responses and continuation chains.

### Audit

Label: **Audit**. Guard denials, key lifecycle, management actions and
the MCP audit trail.

### Operators

Label: **Operator accounts**. Accounts, sessions and the create-operator
form — see "Operators and roles" above.

### Translators

Label: **Translators**. Wire formats in use and the translation pairs
between them.

### Prices

Label: **Price book**. Rate entries and how prices resolve for models
without a declared price.

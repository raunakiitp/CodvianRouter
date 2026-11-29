# A5-R7 - every remaining C8 tool family: built or explicitly refused

Status: decided 2026-11-30. Scope item A5-R7 (finish the C8 tool-family
list honestly). Branch `area/a5-r7-families`, based on main `731c1e5`.

This record exists so the next agent does not have to rediscover which
families are backed by real code and which are not. Every family in the
C8 master list is named below. Each is either BUILT against a live
in-repo source with a fail-when-removed test, or REFUSED with the exact
missing capability and what would have to exist first. No family is left
unmentioned, and no family is stubbed with a plausible-looking payload.

## Tool count

Derived from code, not from a doc: `Tools()` is the registry in
`internal/mcp/mcp.go` (3 built-ins in `toolRegistry`) plus every
`RegisterTool` call in `internal/mcp/tools_*.go`. The per-file split -
`tools_routing.go` 9, `tools_cost.go` 3, `tools_ops.go` 7,
`tools_search.go` 2, `tools_p1_2.go` 8, `tools_rtk.go` 3 = 32 registered
+ 3 built-in = **35**, which matches the `len(tools) != 35` pin in
`mcp_test.go`.

No tool was added by this slice. The 110-by-family target is not
reachable honestly from the code in this repo today, and this record
says so per family rather than padding the manifest with tools that
would return canned or zero data.

## Already built and verified present on main

### pick_fastest_model - exists, nothing rebuilt

Registered in `internal/mcp/tools_routing.go` as one of the 9 routing
tools. It ranks ONLY on measured mean latency from recent ledger events;
with no measured latency it errors honestly, and when the latency backend
itself is unavailable the error says so. Verified by grep on the source
and by the fixtures under `tests/fixtures/mcp/`.

### compression RTK (3 tools) - shipped in PR #187, verified still registered

`rtk_packs`, `rtk_detect`, `rtk_filter` at `internal/mcp/tools_rtk.go`,
backed by the real filter in `internal/compress/rtk.go` (18 packs,
3 levels, `DetectRTKPack`, `IsToolOutput`, `FilterRTKText`). The C8 list
says "RTK (2 tools)"; the shipped family is 3 because discover is
packs + detect + filter, and there is no honest third thing called
"learn" (see the RTK learn refusal below).

## Families REFUSED - the named missing capability

### pool (6 tools) - refused, partial backing exists

Backing that DOES exist: `internal/ledger/pool.go` implements fair-share
quota pools (`QuotaPool`, `QuotaDimension`, `PoolDimensionStatus`,
`PoolKeyDimensionUsage`, `PoolsForKey`, `decideFairShare`);
`internal/ledger/schedule.go` implements `QuotaSchedule`,
`ListQuotaSchedules` and `checkSchedules`. The HTTP surface exists
(`/dashboard/quota-pools`, `/dashboard/quota-schedules` in
`internal/server/quotapools.go` and `quotaschedules.go`), and
`quotaIntelligence` already emits `kind=pool` and `kind=schedule` rows.

Missing capability: `mcp.Source` has NO pool or schedule accessor. The
only path is the aggregated `QuotaIntelligence(filter)`, whose rows carry
only `mcp.QuotaIntelEntry` fields (kind, id, name, budget_usd, consumed,
used_pct, state, filters). The real pool also carries
`Dimensions[].Unit/Window/Limit` and `Allocations[].KeyID/Weight/Policy`;
the real schedule carries `Days`, `StartMinute`, `EndMinute`,
`Timezone`, `Mode`, `BudgetValue`, `BudgetUnit`, `Priority`, `Enabled`
and a live verdict from `checkSchedules` that `quotaIntelligence` never
calls - it hardcodes `State: "unknown"` for every schedule row.

What would have to exist first: `mcp.Source` methods returning the full
`ledger.QuotaPool` and `ledger.QuotaSchedule`, plus `PoolKeyDimensionUsage`
and `PoolSaturationByWindow`, plus a real `checkSchedules` verdict call -
implemented in BOTH `serverMCPSource` (`internal/server/mcp_http.go`,
which holds `srv.ledger`) and `registryMCPSource`
(`cmd/codvian-router/doctor_configure_mcp.go`, which opens its own
ledger). A tool built on `QuotaIntelligence` today would return pools
with empty dimensions and schedules whose verdict is a hardcoded
"unknown": canned data, which the brief forbids.

### gamification (8 tools) - refused

Missing capability: no gamification system exists. `grep -rni
gamification internal/` returns zero results; there is no module, no
table, no config key, and no API. There are no points, badges,
leaderboards, streaks or achievements anywhere in the tree.

What would have to exist first: a scoring backend (event ingestion off
request completion, cost saved, latency beat; scoring rules;
persistence; a query API). That is a new subsystem, not a tool family.

### plugins (8 tools) - refused for install/activate; the registry is not on the Source

Backing that DOES exist: `internal/plugins/plugins.go` is a real
in-process registry - plugins are Go interfaces compiled into the tree
and selected from config (`plugins.enabled`). `Registry.Snapshot()`
returns live per-plugin identity, hooks, per-hook counts (calls, errors,
denials, panics) and, for plugins implementing `RecentResponder`, recent
response events. `internal/plugins/builtins.go` and `costcap.go` provide
`header-add`, `response-log` and `cost-cap`.

The design rule, stated in the package doc and enforced by
`internal/server`: there is NO dynamic loading, and
`POST /admin/plugin/load` stays **501 by design**. So install, activate
and uninstall can never be real tools here - loading third-party code
from config would be arbitrary code execution for anyone who can write
the config file, and the threat model treats config as operator input,
not a code-signing boundary. That half of the family is permanently out
of scope, not merely unimplemented.

Missing capability for the read half: `mcp.Source` has no plugin
accessor. The registry is created in `main.go` and handed to the HTTP
server via the `WithPlugins` option (`internal/server/server.go`), so it
is reachable from `serverMCPSource` but NOT from `registryMCPSource`
(stdio), which is constructed with only a provider registry and a config.

What would have to exist first: a `PluginStats()` method on
`mcp.Source`, implemented by both Sources, with the stdio Source
reporting an honest empty set (it genuinely has no registry) rather than
a fabricated list. Until then, plugin tools would either be
transport-dependent in a way the single manifest cannot express, or
would report zeros.

### Notion (6 tools) - refused

Missing capability: no Notion API client. `internal/notion/` does not
exist. The only occurrence of the word in code is the `notion-web`
entry in `internal/webexec/surface.go`, which is a cookie-session
WebCookie surface driving the Notion web UI behind the loopback
mock-surface contract - it speaks `POST {origin}/api/chat` against a
mock, not the Notion REST API, and it cannot read pages, databases or
blocks.

What would have to exist first: a Notion REST client (token or OAuth), a
configured-integration registry entry, and the tool definitions over it.

### Obsidian (22 tools) - refused

Missing capability: no Obsidian support. `internal/obsidian/` does not
exist and `grep -rni obsidian internal/` returns zero results. The
`internal/guardrails/vault.go` file is a reversible PII token vault
(B3-19) and has nothing to do with Obsidian vaults - they share only the
word.

What would have to exist first: a vault reader (filesystem walk +
Markdown parse + link graph + a query/index layer for dataview-style
queries), plus a configured vault root. This is the single largest
missing subsystem in the C8 list and the reason a 110-tool count is not
honest from today's code.

### GitHub skills (3 tools) - refused

Missing capability: no GitHub client. `internal/github/` does not exist.
GitHub appears only in catalog provider metadata and OAuth connect
surfaces; there is no repo, file, issue, PR or code-search call anywhere.

What would have to exist first: a GitHub REST/GraphQL client with token
handling, then the three skill wrappers over it.

### local corpus (3 tools) - refused

Missing capability: there is no local document corpus feature.
`internal/compress/evalharness/corpus.go` is an eval-harness fixture -
13 fixed literal test cases (Go/Python code, JSON, prose, tool output,
system-heavy, mixed, history) with lossy budgets, used to measure
compression savings deterministically. It has no persistence, no
ingestion, no index, no search, and no MCP surface. Treating it as the
"local corpus" family would be a category error.

What would have to exist first: corpus ingestion (files/dirs), an index
(keyword and/or embedding), a search API, and then tools over it.

### web tools (3 tools) - refused

Missing capability: no web fetch/search/browse subsystem.
`internal/webexec` is a provider *execution* path: 37 WebCookie catalog
entries driven against a mock loopback surface, with live origins
refusing via `ErrEndpointUndocumented`, and no headless browser shipped
(`BrowserSessionFactory` is a seam; capture returns `ErrNoBrowser`). It
cannot fetch an arbitrary URL and cannot search the web.

What would have to exist first: an HTTP fetcher with content
extraction, optionally JS rendering, and a search backend - then the
three tools over them.

### perplexity_research - refused

Missing capability: no Perplexity client. `internal/catalog` carries a
perplexity provider entry and `internal/webexec/surface.go` carries a
`perplexity-web` cookie surface, but neither exposes a research API:
there is no call to a citations-bearing search endpoint and no citation
extraction or source verification code.

What would have to exist first: a Perplexity research client plus
citation parsing, presented with provenance (which sources, fetched
when) - a tool that returned an answer without its citations would be
the canned-data failure this task exists to prevent.

### radar_catalog - refused

Missing capability: no catalog-intelligence feature. `internal/catalog`
is the curated provider registry, and `docs/catalog-audit-*.json|md` are
static audit artifacts (point-in-time verification reports), not a live
query surface. There is no comparison matrix, no gap analysis, no price
tracking, and no MCP tool over any of it.

What would have to exist first: a catalog read model exposing only the
safe facts (id, name, alias, category, wire formats, tool-calling
status, verification, free-tier flag) - `catalog.Provider` also carries
`BaseURLs`, `Endpoints[].AuthKind`, `KeyCreationURL` and `KeyPrefix`, and
`internal/mcp`'s stated rule is that a provider entry never carries a
base URL because a base URL can embed credentials. So this needs a
curated projection plus a `Source` method, not a struct dump.

### skills tools (4 tools) - refused

Missing capability: the A2A surface is not 4 tools and is not MCP.
`internal/a2a/skills.go` implements 12 A2A skills (smart-routing,
quota-management, provider-discovery, cost-analysis, health-report,
list-capabilities, budget-forecasting, cost-estimation, route-preview,
compression-analytics, eval-management, org-reporting), invoked through
A2A `skills/invoke` with caller-scoped semantics. MCP tools are global
and scope-gated by `mcp:*`; there is no bridging layer, and inventing
one would duplicate an existing surface under different semantics.

What would have to exist first: a decision (and a design) about whether
A2A skills should be re-exposed as MCP tools at all, then a mapping
layer. That is a design question, not a build step this slice can settle
unilaterally.

### 1proxy (3 tools) - refused

Missing capability: no proxy-management feature. `grep -rni
"oneproxy|1proxy" internal/` returns zero results. There is no proxy
pool, no health check, no rotation, no geo-targeting, and no entry by
that name among the 37 webexec WebCookie surfaces.

What would have to exist first: a proxy subsystem with a pool, health
probing, rotation policy and egress integration - then the three tools.

### compression CCR (6 tools) - refused, store exists but is not reachable

Backing that DOES exist: `internal/compress/compress.go` implements the
CCR B4-24 engine - a SQLite marker store (`CCRStore` with
`OpenCCRStore`, `Put`, `Get`, `Prune`, `GetByPrefix`, `Close`), the
`[ccr:ref sha=...]` marker render/parse helpers, and `ApplyCCR` /
`ExpandCCR`. The server opens it lazily from `<data-dir>/ccr.db` via
`getCCRStore`.

Missing capability: `mcp.Source` has no CCR accessor. The store is owned
by the HTTP server process field `server.ccrStore`
(`internal/server/server.go`), opened lazily and closed on shutdown. The
stdio `registryMCPSource` never opens one. There is also no `Count()`
method on `CCRStore`, so even "how many entries" is not currently
answerable without adding one.

What would have to exist first: a `Source` method returning a read-only
store view (path, availability, entry count), `Count()` on `CCRStore`,
and implementations in both Sources - with the stdio Source reporting
the honest "no store in this process" rather than zero. Six tools whose
every reply would be "unavailable" on stdio are worse than none.

### RTK learn - refused

Missing capability: no learned or historical state in the RTK
implementation at all. `internal/compress/rtk.go` holds one static
`rtkPacks` table and pure functions over it: no per-pack counters, no
hit/miss statistics, no persisted observations, no adaptation between
calls.

What would have to exist first: a recording surface (per-pack and
per-level applied/dropped counters incremented where the filter runs), a
persisted store so the numbers survive a restart, and an aggregation
query. `internal/learned` is NOT this - it is the auto-router's
per-tier win-probability model trained from
`feedback_decisions.tier_scores_json`, unrelated to tool-output
compression and with no MCP statistics surface of its own.

## Summary table

| family | C8 count | outcome | reason |
|---|---|---|---|
| pool | 6 | refused | no pool/schedule accessor on mcp.Source; QuotaIntelligence rows lack dimensions and hardcode schedule verdict "unknown" |
| gamification | 8 | refused | no gamification subsystem exists (grep: zero hits) |
| plugins | 8 | refused | install/activate 501 by design; registry not on mcp.Source, unreachable from stdio |
| Notion | 6 | refused | no Notion API client; notion-web is a cookie mock-surface only |
| Obsidian | 22 | refused | no Obsidian support; guardrails vault is a PII token vault |
| GitHub skills | 3 | refused | no GitHub client |
| local corpus | 3 | refused | evalharness corpus is a test fixture, not a corpus feature |
| web tools | 3 | refused | webexec is a provider execution path, not fetch/search |
| perplexity_research | 1 | refused | no research client, no citation extraction |
| radar_catalog | 1 | refused | catalog audit artifacts are static, not a query surface |
| pick_fastest_model | 1 | already built | registered in tools_routing.go, verified |
| skills tools | 4 | refused | A2A has 12 skills with different semantics; no MCP bridge |
| 1proxy | 3 | refused | no proxy subsystem (grep: zero hits) |
| compression CCR | 6 | refused | store exists but no mcp.Source accessor and no Count() |
| compression RTK | 2 | built (PR #187) | 3 real tools over internal/compress/rtk.go |

## Verification for this slice

- `go build -buildvcs=false ./...` clean
- `go test -buildvcs=false ./internal/mcp/ -count=1` green
- `go test -buildvcs=false ./internal/apitest/ -count=1` green
- `gofmt -l` clean (no Go file touched)
- Tool count unchanged at 35, still matching the `mcp_test.go` pin

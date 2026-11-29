# A5-C8 — MCP tool families: what was built and what is refused

Status: decided 2026-11-29. Scope item A5-C8 ("additional MCP tools by
family"). Branch `area/a5-c8-tool-families`, based on main `7340627`.

This record exists so the next agent does not have to rediscover which
families are backed by real code and which are not. Every refusal names
the exact missing capability and what would have to exist first. No
family was stubbed with a plausible-looking payload.

## Tool count before and after

| | count | composition |
|---|---|---|
| prior | **32** | 3 built-in + 9 routing + 3 cost + 7 ops + 2 search + 8 P1.2 |
| new | **35** | 32 + 3 RTK family tools |

Derived from code, not from a doc: `Tools()` is the registry in
`internal/mcp/mcp.go` (3 built-ins in `toolRegistry`) plus every
`RegisterTool` call in `internal/mcp/tools_*.go`. The prior split was
checked against the registration sites: `tools_routing.go` 9,
`tools_cost.go` 3, `tools_ops.go` 7, `tools_search.go` 2,
`tools_p1_2.go` 8 — 29 registered + 3 built-in = 32, which matched the
pre-existing `len(tools) != 32` pin in `mcp_test.go`.

## Families that WERE built

### RTK discover — built (`rtk_packs`, `rtk_detect`, `rtk_filter`)

The backing capability already exists and works: `internal/compress/rtk.go`
implements the RTK tool-output filter — 18 packs (`RTKPackCount`), three
levels (`ParseRTKLevel`), the detector (`DetectRTKPack`), the
tool-output classifier (`IsToolOutput`), and the filter itself
(`FilterRTKText`, returning a real `RTKResult` with line counts).
`grep -rn learn internal/compress/` returns nothing, so "learn" is
absent — but "discover" is entirely real, and that is what these three
tools expose:

- `rtk_packs` — the real implemented pack catalog, in detection-priority
  order, plus the levels `ParseRTKLevel` accepts.
- `rtk_detect` — `DetectRTKPack` + `IsToolOutput` on caller-supplied text.
- `rtk_filter` — `FilterRTKText` and its real `RTKResult` counters.

Every reply is computed by calling `internal/compress` at request time.
No savings percentage is reported anywhere (`savings_pct` is an explicit
null): the filter measures line counts, not tokens, and `rtk.go` itself
refuses to claim a headline number. `internal/mcp` previously did not
import `internal/compress`; that import is safe and acyclic — `compress`
depends on `provider` and `tokencount`, neither of which reaches `mcp`.

Scopes: all three take the existing `mcp:read:compression` (the same
scope `compression_analytics` already requires). No new scope was added,
so the scope set is still 21 and the pin in `scopes_test.go` is
unchanged. All three are read-only: filtering mutates nothing, calls no
provider, and spends no quota.

## Families that CANNOT be built honestly (refused)

### 1. RTK learn — refused

**Missing capability:** there is no learned or historical state in the
RTK implementation at all. `internal/compress/rtk.go` holds one static
`rtkPacks` table and pure functions over it; there are no per-pack
counters, no hit/miss statistics, no persisted observations, and no
adaptation between calls. `grep -rniE "learn|counter|stats" internal/compress/rtk.go`
finds only the pack-catalog comments and an unrelated local `hit`
variable inside the collapse loop.

**What would have to exist first:** a real recording surface — per-pack
and per-level applied/dropped counters incremented where `Apply` runs
the filter, a persisted store for them (they must survive a restart to
be worth reporting), and an aggregation query. None of that exists, and
inventing a tool that returns zeros would be a fake tool.

Note: `internal/learned` is NOT this. It is the auto-router's per-tier
win-probability model trained from `feedback_decisions.tier_scores_json`
— unrelated to tool-output compression, and it has no MCP-facing
statistics surface either.

### 2. Cache / embedding stats tools — refused (the existing surface cannot report them)

**Already covered:** `cache_stats` exists (`tools_ops.go`) and reports
the three layers as `present` / `entries` / `bytes`.

**Missing capability:** the `mcp.Source` interface exposes `CacheStats()`
returning only `CacheLayerStats{Present, Entries, Bytes}`. It has no
hit/miss counters and no embedding counters — `grep -n "Hits\|Misses\|EmbeddingStats" internal/mcp/tools_ops.go internal/mcp/mcp.go`
is empty. The live data does exist deeper in the tree
(`cache.LocalSemanticCache.EmbeddingStats()` returns neural /
bag-of-words / fallback counters, and `internal/server/cache_stats.go`
exposes them over `GET /api/cache/stats`), but that path is inside
`internal/server`, reached there through a structural
`cache.EmbeddingStatsReporter` type assertion on the serve process's own
semantic cache. The MCP server has no equivalent handle: the stdio
Source cannot even see the in-memory layers (`tools_ops.go` documents
that it reports only the persistent tier).

**What would have to exist first:** new methods on `mcp.Source`
(e.g. `CacheHitMiss()`, `EmbeddingStats()`), implemented by *both*
production Sources (`registryMCPSource` in
`cmd/codvian-router/doctor_configure_mcp.go` and `serverMCPSource` in
`internal/server/mcp_http.go`) plus every test Source, with an honest
"not visible to this process" representation for the stdio case. That is
a Source-interface change shared across transports, not a tool addition,
so it belongs to its own slice.

### 3. Provider / model catalog lookup — refused

**Already covered in the only sense that is honest here:**
`provider_discovery` and `provider_list` return the *configured*
providers with `catalog_id` and `verification`; `model_list` returns the
configured models; `capability_discovery` returns catalog-derived
capability facts.

**Missing capability:** the package cannot reach the curated provider
catalog. `internal/catalog` is not in `internal/mcp`'s import graph
(`go list -json ./internal/mcp` yields only `internal/compress` and
`internal/guardrails`), and `mcp.Source` has no catalog accessor — every
Source method is about *configured* state. A catalog-browse tool would
therefore need a new dependency plus a new Source method. There is also a
redaction reason to refuse it as a thin passthrough: `catalog.Provider`
carries `BaseURLs`, `Endpoints[].AuthKind`, `KeyCreationURL` and
`KeyPrefix`, and the package's stated rule (`mcp.go`) is that a provider
entry never carries a base URL *because a base URL can embed
credentials*. A catalog tool must be a curated projection, not a struct
dump, or it breaks that property.

**What would have to exist first:** a dedicated read model that exposes
only the safe catalog facts (id, name, alias, category, wire formats,
tool-calling status, verification, free-tier flag), a `mcp.Source`
method returning it, and implementations in both production Sources.

### 4. Routing decision explanation — already delivered, nothing new built

Not a refusal: the family exists. `explain_route` (strategy, rule,
attempt order), `simulate_route` (fallback tree + priced first-attempt
cost), `route_preview` (dry-run candidates + cost) and
`pick_fastest_model` already cover it, all dry-run and all reading the
real registry/price book. A "why did the router decide X" *post-hoc*
tool is a different thing and is refused under #5.

### 5. Recent-activity / route-trace history — refused

**Missing capability:** the router keeps exactly one trace — the last
finished request (`Engine.LastTrace()`, `Server.requestTrace`, served at
`GET /dashboard/trace`). There is no ring buffer, no store, and no
per-request timeline: `grep -rn "recentTraces\|traceRing\|traceStore" internal/server`
is empty, and `GET /api/logs/timeline/{id}` is registered in
`unavailable_routes.go` with the reason "per-request step timelines are
not recorded".

**What would have to exist first:** a bounded, retained trace store
(ring or table) written where traces are produced, plus a query path and
a retention/eviction policy. An MCP tool over `LastTrace()` alone would
be a duplicate of `explain_route` with a misleading name.

### 6. Eval run history — refused

**Missing capability:** the MCP Source exposes schedules only
(`EvalSchedules()` → id, suite, interval, enabled, timezone, last run,
use-real-engine). `internal/eval/schedule.go` does have
`Store.History(scheduleID, limit)` and `PassRateTrend`, but nothing
exposes them to MCP, and the stdio Source has no eval store at all — its
`EvalSchedules()` returns an empty slice with the comment "No eval store
in stdio mode".

**What would have to exist first:** an `EvalHistory(scheduleID, limit)`
method on `mcp.Source` plus a real store in the stdio process. Adding
the method without the store would put an always-empty tool in the
manifest.

### 7. Quota / budget inspection — already delivered, nothing new built

Not a refusal: `quota_intelligence` already aggregates key budgets,
internal budgets, quota pools, pool schedules and catalog free tiers with
per-row provenance, `check_quota` reports the rolling and calendar
windows, `budget_forecasting` gives burn rate and projected exhaustion,
and `set_budget_guard` writes the guard. The ledger's
`ListKeyBudgets` / `ListInternalBudgets` are already consumed by
`quota_intelligence` (`cmd/codvian-router/doctor_configure_mcp.go`), so a
separate "list budgets" tool would be a second name for the same rows.

## Method note: how the fixtures were updated

Adding tools changes three pinned surfaces: `tools/list`, `tool_search`
count and `heartbeat` `tool_count` (all three transports). The repo's own
recorder is **already broken at baseline**: `CODVIAN_RECORD_MCP_FIXTURES=1
go test ./internal/apitest/ -run TestRecordMCPFixtures` aborts with
`record error-check-quota-missing-key: assertions do not match the
captured response: id: got 24, want 32` after rewriting 21 files with
wrong ids, because its spec list carries stale request ids. Re-running it
corrupts the suite, so it was not used.

Instead the fixtures were regenerated from the live manifest: a
throwaway test dumped `Tools()` + `RequiredScopes()` from the real
server, and a throwaway script merged those names/counts into the
count-bearing assertions only, leaving descriptions, schema pins and
notes untouched. Both throwaways were deleted before commit; the
recorded tool arrays were rebuilt from the previously recorded entries
plus the three new live entries, so no payload was hand-written.

## Verification for this slice

- `go build ./...`
- `go vet ./internal/mcp/`
- `go test ./internal/mcp/ -count=1`
- `go test ./internal/apitest/ -count=1` (fixtures replayed against the
  live servers over stdio, Streamable HTTP and SSE)
- `gofmt -l` clean on the touched files
- Toggle proof: dropping the `rtk_packs` registration makes the
  `TestToolsList` count pin fail with `34, want 35`.

# A5-R6 — A2A leftovers: cost-estimation pricing + TransportSource

Branch: `area/a5-r6-a2a`, based on `main` @ `731c1e5`.

Two A2A items were previously marked "not verified". This slice either
wires the live source honestly (with a fail-when-removed test) or records
the exact missing capability. Neither invents data.

## 1. Cost-estimation pricing — WIRED (live ledger price book)

**Was:** `skillCostEstimation` (internal/a2a/skills.go) only called
`src.PriceKnown(provider, model)` to set a boolean `cost_known`, emitted a
placeholder `warning` ("price book integration is a P1.7 follow-up"), and
never produced a cost figure. That is a strategy-only state: it tells
the caller a price *exists* but never what the request would cost.

**Now:** the skill reads the actual per-1M-token prices from the live
source and computes the estimate:

```
estimated_cost_usd = prompt_tokens * prompt_per_1M / 1e6
                   + est_completion_tokens * completion_per_1M / 1e6
```

- `cost_known` is `true` only when the live source returns a real
  (prompt, completion) price pair — never a flat invented rate.
- When the price is unknown, `estimated_cost_usd` is `null` and a
  `warning` says so explicitly. It is never $0 and never guessed.
- If only one leg of the pair is configured (half-known price), the pair is
  treated as unknown: the blend cannot be computed honestly.

**How the price reaches the skill:** a new optional method
`ModelPrices(provider, model) (promptPer1M, completionPer1M *float64, known bool)`
on the `SkillSource` interface (internal/a2a/skills.go) and on `mcp.Source`
(internal/mcp/mcp.go). Both real sources implement it from their live price
book:

- `serverMCPSource.ModelPrices` (internal/server/mcp_http.go) reads the
  serve process's live `priceBook` (`priceBook.Lookup`).
- `registryMCPSource.ModelPrices` (cmd/codvian-router/doctor_configure_mcp.go)
  reads the stdio process's live `ledgerPrices()` (the same real per-token
  price map the ledger charges with, converted to per-1M via `Prices.Cost`).

**Fail-when-removed test:**
`TestCostEstimationPricesFromLiveSource` (internal/a2a/skills_test.go)
wires a real `$3.00/1M prompt, $15.00/1M completion` price into the source and
asserts the skill returns `cost_known=true`, `price_source="price_book"`, and
an `estimated_cost_usd` **exactly equal to the computed value** (tolerance
1e-12). It also asserts the token counts driving the estimate are the real
tiktoken counts. Reverting the skill to `PriceKnown`-only (or short-circuiting
`known=false`) makes it fail with
`cost_known = false, want true with a priced provider-model pair`.

## 2. TransportSource — IMPLEMENTED on the HTTP serve source; stdio source by design does not

`TransportSource` (internal/a2a/skills.go) backs the `transports` field of
`list-capabilities`. A2A skills are served **only** over the HTTP `/a2a`
transport: `Server.a2aSkillSource` returns `*serverMCPSource`
(internal/server/a2a.go). There is **no stdio A2A transport** — the stdio
`codvian-router mcp` command serves MCP tools over stdio, not A2A skills, so
`registryMCPSource` never reaches `InvokeSkill`/`list-capabilities`.

**Implemented where it is real:** `serverMCPSource.Transports`
(internal/server/mcp_http.go) reads live state, never a hardcoded list:

| Transport | Reported when |
|---|---|
| `http-gateway` | always — the caller is answering over HTTP |
| `a2a` | `config.A2AEnabled` is true |
| `mcp-sse` | the M9.7 SSE toggle (`mcpSSEEnabled`) is on |
| `mcp-streamable-http` | the M9.7 streamable toggle (`mcpStreamEnabled`) is on |

`mcp-stdio` is deliberately **not** listed: this Source is the serve
process, and the stdio transport is a different process it cannot observe.

**Stdio source — recorded limitation (not built):** `registryMCPSource`
(`cmd/codvian-router`) intentionally does **not** implement `Transports()`.
The missing capability is that the stdio process can only ever speak
`mcp-stdio`, while A2A `list-capabilities` is delivered exclusively over
HTTP; the two are different OS processes, so a stdio process cannot observe
the HTTP process's config/toggles. Implementing `Transports()` there would
return a list that describes neither the process running the skill nor the
gateway, i.e. it would be fabricated. Recording "not exposing transport state"
(the skill's `note` fallback) is the honest answer, and this decision records
it in-repo. It is not a strategy-only stub — the capability is real and built
on the source that actually serves the skill.

**Fail-when-removed test:**
`TestA2ASkillsListCapabilitiesReportsLiveTransports`
(internal/server/a2a_skills_test.go) invokes `list-capabilities` over the real
`/a2a` HTTP path and asserts `result.transports` is present, contains
`http-gateway`, and contains `a2a` (A2A enabled on the rig). Removing
`serverMCPSource.Transports` makes the skill fall back to the
`transports: not reported` note, and the test fails with
`transports = <nil> (absent or wrong type) — the live source does not implement TransportSource`.

## smart-routing — recommendation-only, recorded divergence

`smart-routing` stays a **recommendation over measured ledger metrics** (the
same ranking `best_combo_for_task uses). It does **not** execute a chat
completion and does **not** self-loop through `/v1/chat/completions`. The
sector-typical baseline executes a self-loop carrying the caller's API key on
the loopback call (its #19119 fix existed because a restricted key could reach
models outside its allowlist that way); that design is deliberately **not
copied**. There is no key to leak and no allowlist to escape because no HTTP
call is made. This divergence is pre-existing and documented in the
internal/a2a/skills.go file header; this slice does not change it.

## Verified

- `go build ./...` — exit 0 (`-buildvcs=false` on this Windows host).
- `go vet ./...` — clean.
- `go test ./internal/a2a/ ./internal/mcp/ ./internal/apitest/ ./internal/server/` — green.
- Both new tests proven to fail when the wiring they guard is removed, then
  pass again on restore.

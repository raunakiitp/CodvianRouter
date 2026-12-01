# A5 + A6 remainder - state, corrected against code

Written 2026-11-30 after the remainder run. Every number here is derived
from source on main, not from a prior summary. Base at run start: 731c1e5.

## Current main

2e9e64a - Merge PR #203 (state and README correction). Last code merge: 328ee85, PR #201, A5-R3 mcp:connect transport gate.
Remainder-run PRs #188 through #203 merged (state/doc PRs included); #199 closed unmerged, superseded by #203.
Required CI checks all green: ci, client-smoke, bench-smoke, sbom-and-vuln, playwright (plus fuzz, windows, redis, secret-scan, real-bench) — CI 6/6 on the run head.

## What shipped, and where

Shipped surface: 35 MCP tools (3 built-in + 32 RegisterTool), 10 wire
formats, 9 directional translation pairs, 12 A2A skills, all merge commits
in Raunak name.

## A5 remainder

| Item | PR | Evidence |
|---|---|---|
| R1 heartbeat wired into the real stdio serve | #188 | NewHeartbeatWriter had no caller; now started by internal/mcp/mcp.go Serve. Test observes the artifact updating across two intervals through the serve path. False header comment corrected. |
| R2 _meta echo proven on stdio and HTTP/SSE | #191 | Tests drive the real handler/HTTP path and assert the echoed _meta. Removing the echo fails them. |
| R3 mcp:connect route scope enforced at the transport gate | #201 | ScopeConnect in internal/mcp/scopes.go; required by mcpTransportGate in internal/server/mcp_http.go before the rate-limit bucket. Wildcard-aware; read family does not imply it. Tests TestMCPConnectScopeGatesTransport and TestMCPHTTPEmptyScopeKey fail if the check is removed. Decision record docs/decisions/a5-r3-connect-scope.md. |
| R4 live restart test | #190 | TestMCPHTTPRestartTearsDownSSESession opens a live SSE stream, POSTs /api/mcp/restart, asserts the stream ends, the session POST is 404 and status reports 0 sessions. |
| R5 stale six-skills text removed | #202 | a2a_skills_test.go, T07-m9-a2a.md, a2a.go, a2a_card_test.go, dashboard_m10_13_test.go, guard.go route descriptions, m8.21 routes fixture, API_REFERENCE.md, skills.go comment now say twelve. Genuine history kept. grep clean. |
| R6 cost-estimation prices and TransportSource | #195 | ModelPrices on SkillSource and mcp.Source, implemented by serverMCPSource (live priceBook.Lookup) and registryMCPSource (ledgerPrices + Prices.Cost). skillCostEstimation returns a real estimated_cost_usd, null when unknown, never a flat rate. serverMCPSource.Transports reads config A2AEnabled, mcpSSEEnabled and mcpStreamEnabled; the stdio source is recorded as not implementing it because A2A has no stdio transport. Tests TestCostEstimationPricesFromLiveSource and TestA2ASkillsListCapabilitiesReportsLiveTransports. |
| R7 every remaining C8 family built or refused | #192 | docs/decisions/a5-r7-families.md names pool, gamification, plugins, Notion, Obsidian, GitHub skills, local corpus, web tools, perplexity_research, radar_catalog, pick_fastest_model, skills, 1proxy, compression CCR and RTK. pick_fastest_model and RTK are built; the rest are refused with the exact missing capability. Zero canned tools added; count stayed 35. |

## A6 remainder

| Item | PR | Evidence |
|---|---|---|
| R1 all six depth functions on the live path | #198 | depth_wiring.go applyRequestDepth is called from translateRequest (hub.go:80) for every canonical OpenAI request: HoistDeferredTools, CoerceSchema per target dialect, NormalizeToolCalls, StrictSystemHoist ordering, ReasoningReplayForFormat guard, and MarshalToolsXML for the text-only Cursor target. Eight fail-when-removed tests in depth_wiring_test.go; stubbing the pipeline fails 7 of 8. |
| R2 web-tool shim on the live path | #198 (with R1) | Cursor is text-only: client tools are serialized into the leading system prompt by webtool.SerializeTools (via MarshalToolsXML) and a tool-call emission in the reply is parsed back by webtool.ParseToolCalls (via ParseXMLToolCalls) into canonical tool_calls with finish_reason tool_calls, tested through translateRequest and translateResponse. R1 and R2 share hub.go and translateRequest, so they shipped as one PR to avoid a guaranteed conflict; this is the one deviation from one-PR-per-piece. |
| R3 request-path error mapping plus antigravity pair | #189 | translateRequest routes pair Request and final StripTarget errors through mapRequestError; refusals keep their classification. Antigravity now registers MapAntigravityToOpenAI (9 of 9 pairs). request_error_test.go drives every pair. |
| R4 thread gate reads the real target format | #194 | server.GateThreadWire resolves the target wire from relayResolver.ResolveRelayTarget and is the single implementation; the hardcoded FormatOpenAI check is gone. 400 thread_unsupported_request on an unsupported target; unthreaded passes. Tests TestThreadGateReadsTargetFormatNotHardcodedOpenAI and TestThreadGateUsesOneGateImplementation. |

## Verification on 2e9e64a (fresh clone)

- go build -buildvcs=false ./... : clean.
- go vet -buildvcs=false ./... : clean.
- go test -buildvcs=false -count=1 ./... : 61 packages ok, 0 FAIL.
- scripts/check-naming.py over git ls-files : PASS, 1941 tracked files, exit 0.
- git log authors over the run: every commit Raunak yadav <yadavraunak2004@gmail.com>.
- Live binary smoke: --version ok; serve --headless: GET /healthz 200 status ok; GET /api/mcp/tools returns 35 tools; codvian-router mcp status returns both transport toggles and session counts; the mcp stdio server answered initialize and wrote the heartbeat artifact, which advanced sequence 1 to 3 across two 5 second intervals (uptime 10.0s).

## Honest limitations

- A live cross-wire model call needs a real provider credential or a sealed local key. A loopback fake upstream is refused by the SSRF policy unless CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1, and an empty api_key_encrypted cannot be vault-sealed. Translation correctness is proven by the package e2e tests (openai to claude, gemini, clova, kiro, cursor, antigravity, responses; claude and gemini both directions; request, response and streaming), all green in the 61 package suite above. No paid credits were used.


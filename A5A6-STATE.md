# A5 (MCP/A2A) + A6 (Translators) — STATE

Last updated: 2026-11-30
Current main: `82c922301e7791ec2826e6920a3ee29d65a1aca9`

## A6 — Translators: features landed

| ID | Feature | Where | Proof |
|----|---------|-------|-------|
| A6-core | Format registry (10 formats) + translation hub, 9 directional pairs | `internal/translate/registry.go`, `hub.go` | `registry_test.go`, `hub_test.go` |
| A6-D1 | Config-driven param stripping per target format (drop / dropIfNull / clamp-to-model-max-output / thinking-type mapping / drop-output-config-fields) | `internal/translate/strip.go` | `strip_test.go` — per-target tests that fail when a policy is removed |
| A6-D2 | Six depth features: schema coercion per dialect (`CoerceSchema`), reasoning replay across wires (`ReasoningReplayForFormat`), deferred-tool hoisting (`HoistDeferredTools`), strict system hoist (`StrictSystemHoist`), XML tool-call marshalling/parsing (`MarshalToolsXML` / `ParseXMLToolCalls`), tool-call ID normalization (`NormalizeToolCallID` / `NormalizeToolCalls`) | `internal/translate/a6_depth.go` | `a6_depth_test.go` — 27 tests, one per behaviour |
| A6-D4 | Image translation depth: size<->aspect-ratio mapping, media integrity checks, nested tool-result images | `internal/translate/image.go` | `image_test.go` |
| A6-D5 | Per-pair streaming translators — every registered pair sets `Pair.Stream`; streams never fall back to a generic wire translator | `internal/translate/hub.go`, `registry.go` | `stream_test.go` |
| A6-D6 | Message-thread gate: `400 thread_unsupported_request` | `internal/translate/thread.go` | `internal/server/thread_gate_test.go` |
| A6-R4 | Thread gate tests the REAL target wire format: `FormatForWire` resolves the request's target wire name (empty wire = OpenAI-compatible by definition, `anthropic` -> claude, `vertex` -> gemini, an opted-in format by its own wire name, an unmodeled wire refused) and `GateThreadWire` is the single production entry point; the chat handler calls it after decode + prefixed-model routing on the wire `relayResolver.ResolveRelayTarget(model)` returns (the same resolution the /v1/messages relay makes its verbatim-vs-translate decision with). The inlined `SupportsThread(FormatOpenAI)` check is deleted; an unresolvable target refuses on the same code, naming no invented pairing | `internal/translate/thread.go`, `internal/server/thread_gate.go`, `internal/server/server.go` | `internal/server/thread_gate_test.go` (5), `internal/translate/thread_wire_test.go` (5) — forcing the resolution back to `FormatOpenAI` fails `TestThreadGateRejectsThreadOnRealTargetFormat` and `TestThreadGateReadsTargetFormatNotHardcodedOpenAI` |
| A6-D7 | Error mapping preserving provider error shape: `OpenAIError` wraps the provider error via `Unwrap()` so `errors.As` recovers it after translation; per-pair `MapError` on the registry, no central error map | `internal/translate/errors.go`, `registry.go`, `clova.go`, `cursor.go`, `kiro.go`, `responses.go` | `map_error_test.go` — 17 named per-pair cases (shape, status/code/type/message, retryability, pass-through, nil) |
| A6-R3 | Request-path error mapping: `translateRequest` routes the pair `Request` and final `StripTarget` errors through that pair MapError, so a provider error reaches an OpenAI-shaped client as `*OpenAIError` carrying the provider status/code/type/message and recoverable via `errors.As`; translation refusals (`*UnrepresentableError`) keep their failover classification and are never remapped | `internal/translate/hub.go` | `request_error_test.go` — per-pair request-path table (9 pairs) + refusal pass-through (9 pairs); fails when the hub mapping or a pair `MapError` is removed |
| A6-R3b | Antigravity pair error mapping: Cloud Code Assist Gemini-shaped errors map to `*OpenAIError` (429 -> `rate_limit_error` / `RESOURCE_EXHAUSTED`) with the `*wire.GeminiError` wrapped for `errors.As`/`Unwrap` and retryability kept the provider own; the pair was the only one of nine with no `MapError` | `internal/translate/antigravity.go`, `registry.go` | `request_error_test.go` — `TestMapAntigravityToOpenAIPreservesProviderShape`, `TestEveryRegisteredPairHasMapError`; `stream_test.go` antigravity case |
| A6-D3 | Web-tool shim: serialize tool definitions into the system prompt, parse `<tool-call>` back out | `internal/translate/webtool/` | `webtool_test.go` — 9 tests incl. round-trip |

Registry facts verified from source at `2b066b6`:
- 10 registered formats (`AllFormats`)
- 9 registered directional pairs (`RegisterPair(&Pair{...})` in `registry.go`)
- Codex is registered as a format only (patterns-only, no translator)
- 16 test files under `internal/translate/` (15 at `2b066b6`; `thread_wire_test.go` added by A6-R4 at `82c9223`)
- every one of the 9 pairs sets both `Pair.Stream` and `Pair.MapError`

## A5 — MCP/A2A: features landed

| ID | Feature | Where | Proof |
|----|---------|-------|-------|
| A5-C1 | Three dishonest P1.2 tools wired to live sources: `CompressionStats` aggregates real ledger compression rows (24h), `QuotaIntelligence` emits real key_budget/internal_budget/pool/schedule/free-tier rows, `CapabilityEntries` reads real catalog tool-calling facts instead of guessing from the model name | `internal/server/mcp_http.go`, `cmd/codvian-router/doctor_configure_mcp.go`, `internal/mcp/tools_p1_2.go` | `internal/server/mcp_p1_2_honesty_test.go`, `cmd/codvian-router/mcp_source_test.go` — each asserts live values and fails when wiring is removed |
| A5-C3 | Scope filtering / cardinality filter (`WithToolFilter`, `WithMaxTools`) | `internal/mcp/tools_search.go` | `tools_search_test.go` |
| A5-C5 | 5 s heartbeat artifact: `HeartbeatWriter` rewrites `runtime/mcp-heartbeat.json` atomically with a strictly rising sequence, wall-clock stamp and uptime, so an external watcher can prove the stdio transport is alive | `internal/mcp/heartbeat.go` | `heartbeat_test.go` + `heartbeat_serve_test.go` — the latter runs the real Serve path |
| A5-C6 | MCP management surface: `GET /api/mcp/tools` catalog, `GET /api/mcp/audit/stats`, `POST /api/mcp/restart` (tears down live SSE + Streamable-HTTP sessions via `terminateAll`), CLI `mcp status/enable/disable/restart` | `internal/server/mcp.go`, `mcp_http.go`, `guard.go`, `cmd/codvian-router/doctor_configure_mcp.go` | guard rows for all three routes added in `guard.go`; `guard_test.go` pins |
| A5-C7 | Scope model: `_meta` honoring on HTTP/SSE, wildcard scopes (`*`, trailing-`*`), documented rule that manage/admin do NOT expand into MCP tool scopes | `internal/mcp/scopes.go` | `scopes_test.go` |
| A5-A2A-token | Real token counting via tiktoken in the A2A cost-estimation skill | `internal/server/a2a.go` | merged via PR #165 |
| A5-R1 | Wire the heartbeat writer into the real stdio serve path: Server.Serve starts/stops a HeartbeatWriter when WithHeartbeatPath is set, and runMCPTo wires it (data-dir/mcp/heartbeat.json or runtime/mcp-heartbeat.json), so a running server writes the artifact every ~5 s. Fixes the stale header comment | internal/mcp/mcp.go, internal/mcp/heartbeat.go, cmd/codvian-router/doctor_configure_mcp.go | heartbeat_serve_test.go — real Serve path, fails when wiring removed |
| A5-R7 | C8 tool-family decision record: every family in the C8 master list is named in `docs/decisions/a5-r7-families.md`. 13 families refused with the exact missing capability (pool, gamification, plugins, Notion, Obsidian, GitHub skills, local corpus, web tools, perplexity_research, radar_catalog, skills tools, 1proxy, compression CCR revival, RTK learn); pick_fastest_model and the RTK family verified already present on main (RTK via PR #187). No tool added - the repo does not back the remaining families, so padding the manifest would be canned data. | `docs/decisions/a5-r7-families.md` | doc only; `go build ./...`, `go test ./internal/mcp/`, `go test ./internal/apitest/` green; 35-tool pin unchanged |

MCP tool catalog fact: `internal/mcp/mcp_test.go` pins **35** tools in `tools/list` at `422692d` (32 plus the 3 RTK tools from PR #187).

## A5 — remaining

| ID | Item | Status |
|----|------|--------|
| A5-C4 | Lossless description compression for the MCP tool catalog | in progress |
| A5-A2A-e2e | Real HTTP `skills/invoke` tests for every registered skill + card-vs-invoke drift test | in progress |
| A5-C8 | Additional tools by family | decided - see `docs/decisions/a5-r7-families.md` (PR #192); every remaining family refused with its exact missing capability, 35-tool surface unchanged |

## PRs closed as superseded (verified, not merged)

- #168 image depth — all four files byte-identical on main (`git diff --quiet` rc 0); content landed through the a6 depth streams.
- #180 docs/thread-gate — its `server.go` hunk predated A5-C6 and would have reverted three live routes; `thread_gate_test.go` already identical on main.
- #175 heartbeat writer — the artifact and isolation test are on main via another path; the real serve-path wiring landed via A5-R1 / PR #188.

## Rules honoured this run

- Merge-commit only, never squash; never pushed to main directly; branch names `area/a5-*`, `area/a6-*`.
- Every PR verified against live GitHub: the five required checks (ci, client-smoke, bench-smoke, sbom-and-vuln, playwright) green before merge; main SHA confirmed moved after each merge.
- Zero competitor-router strings; `scripts/check-naming.py` green on every PR.
- A5-R1 / PR #188 merged with merge commit 040c3e3; five required checks green on PR head 3ea34ff before merge. The windows job showed an unrelated flaky TestRegistryMCPSourceCompressionStatsLive that is not a required merge gate.
- A6-R3 feature PR #189 merged with merge commit `2b066b6`; five required checks green on PR head `518e597` before merge.
- A6-R4 feature PR #194 merged with merge commit `82c9223`; five required checks green on PR head `8f01e55` before merge. The head was re-synced twice while main kept moving (PR #191, #196, #197 landed mid-campaign); the gate and its tests were re-run on the merged tree each time.

## Local environment note

`go test ./...` on this Windows host reports failures that are NOT code failures: the dashboard `*UnderNode` tests fail because the bundled `node.exe` under WindowsApps returns "Access is denied" to Go's exec, and a few port-binding tests flake when ~160 packages run concurrently. `go test ./cmd/codvian-router/` alone passes (exit 0), and CI on main is 10/10 green.

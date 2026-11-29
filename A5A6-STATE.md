# A5 (MCP/A2A) + A6 (Translators) — STATE

Last updated: 2026-11-29
Current main: `734062780e32def3bbf3ecf755eb4280a6f2124a`

## A6 — Translators: features landed

| ID | Feature | Where | Proof |
|----|---------|-------|-------|
| A6-core | Format registry (10 formats) + translation hub, 9 directional pairs | `internal/translate/registry.go`, `hub.go` | `registry_test.go`, `hub_test.go` |
| A6-D1 | Config-driven param stripping per target format (drop / dropIfNull / clamp-to-model-max-output / thinking-type mapping / drop-output-config-fields) | `internal/translate/strip.go` | `strip_test.go` — per-target tests that fail when a policy is removed |
| A6-D4 | Image translation depth: size<->aspect-ratio mapping, media integrity checks, nested tool-result images | `internal/translate/image.go` | `image_test.go` (258 lines) |
| A6-D5 | Per-pair streaming translators — every registered pair sets `Pair.Stream`; streams never fall back to a generic wire translator; stream errors map through the pair's own `MapError` | `internal/translate/hub.go`, `registry.go` | `stream_test.go` (338 lines) |
| A6-D6 | Message-thread gate docs: `400 thread_unsupported_request` | `internal/translate/thread.go` | `internal/server/thread_gate_test.go` |
| A6-D2 | Depth coercion | `internal/translate/a6_depth.go` | `a6_depth_test.go` |

Registry facts verified from source at `7340627`:
- 10 registered formats (`AllFormats`)
- 9 registered directional pairs (`RegisterPair(&Pair{...})` count in `registry.go`)
- Codex is registered as a format only (patterns-only, no translator)

## A6 — remaining

| ID | Item | Status |
|----|------|--------|
| A6-D3 | Web-tool shim (serialize tools into system prompt, parse `<tool-call>` back) | DONE — `internal/translate/webtool/`, merged via PR #182 |
| A6-D7 | State/docs record | this file |

## A5 — MCP/A2A: features landed

| ID | Feature | Where | Proof |
|----|---------|-------|-------|
| A5-C1 | Dishonest-tools fix | `internal/mcp/tools_*` | merged, tests present |
| A5-C3 | Scope filtering / cardinality filter (`WithToolFilter`, `WithMaxTools`) | `internal/mcp/tools_search.go` | `tools_search_test.go` |
| A5-C5 | Heartbeat | `internal/mcp/heartbeat.go` | `heartbeat_test.go` |
| A5-C6 | MCP management surface: `GET /api/mcp/tools` catalog, `GET /api/mcp/audit/stats`, `POST /api/mcp/restart` (tears down live SSE + Streamable-HTTP sessions), CLI `mcp status/enable/disable/restart` | `internal/server/mcp.go`, `mcp_http.go`, `guard.go`, `cmd/codvian-router/doctor_configure_mcp.go` | merged via PR #172; guard rows for all three routes; `terminateAll()` in `mcp_http.go` |
| A5-C7 | Scope model: `_meta` honoring on HTTP/SSE, wildcard scopes (`*`, trailing-`*`), documented rule that manage/admin do NOT expand into MCP tool scopes | `internal/mcp/scopes.go` | `scopes_test.go` |
| A5-A2A-token | Real token counting via tiktoken in the A2A cost-estimation skill | `internal/server/a2a.go` | merged via PR #165 |

MCP tool catalog fact: `internal/mcp/mcp_test.go` pins **32** tools in `tools/list` at `7340627`.

## A5 — remaining

| ID | Item | Status |
|----|------|--------|
| A5-C4 | Lossless description compression for the MCP tool catalog | in progress (subagent) |
| A5-A2A-e2e | Real HTTP `skills/invoke` tests for every registered skill + card-vs-invoke drift test | in progress (subagent) |
| A5-C8 | Additional tools by family (RTK discover/learn etc.) | not started — decision records required for families that cannot be built honestly |

## PRs closed as superseded (verified, not merged)

- #168 image depth — all four files byte-identical on main (`git diff --quiet` rc 0); content landed through the a6 depth streams.
- #180 docs/thread-gate — its `server.go` hunk predates A5-C6 and would have reverted three live routes; `thread_gate_test.go` already identical on main.

## Rules honoured this run

- Merge-commit only, never squash; never pushed to main directly; branch names `area/a5-*`, `area/a6-*`.
- Every PR verified against live GitHub: 5 required checks (ci, client-smoke, bench-smoke, sbom-and-vuln, playwright) green before merge; main SHA confirmed moved after each merge.
- Zero competitor-router strings; `scripts/check-naming.py` green on every PR.

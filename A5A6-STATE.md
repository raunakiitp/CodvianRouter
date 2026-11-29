# A5/A6 Area State

## A6-D1: Config-driven param stripping for CodvianRouter — COMPLETE

Output schema:
- branch: area/a6-param-stripping
- pr_number: 174
- main_sha_after_merge: b5f203977865885f1165f4718b941e51734347b3
- ci_green: true
- merged: true

## Summary
Implemented config-driven param stripping per target format for the
CodvianRouter translation hub (`internal/translate`), closing the gap
recorded in docs/test-verdicts/T03-ct1-ct4-catalog.md
("No param-stripping on any request path").

## What changed
- New `internal/translate/strip.go`: declared per-target-format
  `StripConfig` policies applied by `translateRequest`:
  - Canonical-request stripping before conversion: drop /
    dropIfNull / clamp-to-model-max-output.
  - Target-value stripping after conversion: field drops,
    dropIfNull cleanup, thinking-type mapping,
    drop-output-config-fields.
  - Limits are never invented: clamp-to-model-max-output is a no-op
    without a plugged `MaxOutputLookup`.
- Declared policies: Kiro + Cursor drop temperature/top_p/max_tokens/
  stop (their surfaces carry none); OpenAI Responses drops stop;
  Claude, Gemini, Clova, Antigravity declare pass-through.
- Removed the ad-hoc stop refusal in the Responses converter and the
  inline drop comments in the Kiro/Cursor pair files — keep/drop now
  lives in the declared config only.
- `internal/translate/strip_test.go`: per-target-format tests that fail
  when any stripping behavior is removed (drop, dropIfNull, clamp,
  thinking map, output-config drop, pass-through, end-to-end via
  `translateRequest`).

## Verification
- `gofmt -w` clean on all touched files.
- `go build ./internal/translate/` and `go vet` clean.
- `go test ./internal/translate/` passes, including the new strip tests.
- CI green on PR #174 (all 5 required checks: ci, client-smoke,
  bench-smoke, sbom-and-vuln, playwright); PR squash-merged into main.

## Notes
- Baseline main: 6843955eca88f695877eea605ec3db0a9640ff0b (PR #164
  format registry + translation hub was the done prerequisite).
- Branch rebased onto origin/main (5b6df92) before merge because branch
  protection requires the branch to be up-to-date with base (`strict`).
  My changes touch only `internal/translate/*`, so no conflict with the
  a5 MCP commit that advanced main.
- Pre-existing, unrelated breakage left untouched:
  `internal/translate/a6_depth_test.go` (A6-D2 depth, type error at
  baseline) and untracked `internal/translate/webtool/`.
- The 3 pre-existing dirty files (`internal/server/guard.go`,
  `mcp.go`, `server.go`) were stashed, not committed.

## A5-C1: Fix the three dishonest P1.2 tools — COMPLETE

Output schema:
- branch: area/a5-dishonest-tools
- pr_number: 169
- main_sha_after_merge: fc72c76beae0a227a6eddae1e20840b679c4db36
- ci_green: true
- merged: true

Summary:
Fixed three MCP P1.2 tools that reported fabricated/empty values: CompressionStats
returned hardcoded zeros (now aggregates live ledger compression rows via
ledger.CompressionByProvider); QuotaIntelligence emitted key_budget rows only
(now also emits internal_budget, pool, schedule and catalog_free_tier rows from
the live ledger + catalog); CapabilityEntries returned Supported=nil,
Native=false, Confidence=0.0 for every row (now reports real catalog
tool-calling facts keyed via the registry provider's CatalogID, unknown
reported explicitly). Both live sources wired: internal/server/mcp_http.go and
cmd/codvian-router/doctor_configure_mcp.go.

## Verification
- `gofmt -w` clean on all touched files.
- `go build ./...`, `go vet` clean.
- New tests assert real live values and fail when wiring is removed:
  internal/server/mcp_p1_2_honesty_test.go and additions to
  cmd/codvian-router/mcp_source_test.go (CompressionStats,
  CapabilityEntries, QuotaIntelligence for both serve-mode and stdio sources).
- CI green on PR #169 (all 5 required checks: ci, client-smoke, bench-smoke,
  sbom-and-vuln, playwright); PR merge-committed into main. The windows
  release-verify job fails environmentally (missing release artifacts/cosign
  fixtures), pre-existing, not a required check, unrelated to this change.

## Notes
- Baseline main: 6843955eca88f695877eea605ec3db0a9640ff0b.
- Branch rebased/merged onto origin/main (b5f2039) before merge because branch
  protection requires the branch to be up-to-date with base (`strict`).
- Zero fake data/tests; all commits authored raunakiitp; no name stain.


## A5-C1: Fix the three dishonest P1.2 tools — COMPLETE

Output schema:
- branch: area/a5-dishonest-tools
- pr_number: 169
- main_sha_after_merge: fc72c76beae0a227a6eddae1e20840b679c4db36
- ci_green: true
- merged: true

Summary:
Fixed three MCP P1.2 tools that reported fabricated/empty values: CompressionStats
returned hardcoded zeros (now aggregates live ledger compression rows via
ledger.CompressionByProvider); QuotaIntelligence emitted key_budget rows only
(now also emits internal_budget, pool, schedule and catalog_free_tier rows from
the live ledger + catalog); CapabilityEntries returned Supported=nil,
Native=false, Confidence=0.0 for every row (now reports real catalog
tool-calling facts keyed via the registry provider's CatalogID, unknown
reported explicitly). Both live sources wired: internal/server/mcp_http.go and
cmd/codvian-router/doctor_configure_mcp.go.

## Verification
- `gofmt -w` clean on all touched files.
- `go build ./...`, `go vet` clean.
- New tests assert real live values and fail when wiring is removed:
  internal/server/mcp_p1_2_honesty_test.go and additions to
  cmd/codvian-router/mcp_source_test.go (CompressionStats,
  CapabilityEntries, QuotaIntelligence for both serve-mode and stdio sources).
- CI green on PR #169 (all 5 required checks: ci, client-smoke, bench-smoke,
  sbom-and-vuln, playwright); PR merge-committed into main. The windows
  release-verify job fails environmentally (missing release artifacts/cosign
  fixtures), pre-existing, not a required check, unrelated to this change.

## Notes
- Baseline main: 6843955eca88f695877eea605ec3db0a9640ff0b.
- Branch rebased/merged onto origin/main (b5f2039) before merge because branch
  protection requires the branch to be up-to-date with base (`strict`).
- Zero fake data/tests; all commits authored raunakiitp; no name stain.

## A6-D7: Error mapping preserving provider error shape through translation — COMPLETE

Output schema:
- branch: area/a6-error-mapping
- pr_number: 178
- main_sha_after_merge: 287f2c57c7a55dcccde1c1296514c5728eb3b15c
- ci_green: true
- merged: true

## Summary
Implemented per-pair MapError in `internal/translate` so provider errors
coming through the translation hub keep their shape (HTTP status,
code/type, message) intact on the client side, wrapped so `errors.As`
recovers the original provider error after translation. No central
error map — each pair declares its own MapError; antigravity and
unknown pairs pass errors through unchanged.

## What changed
- `internal/translate/errors.go`: new `OpenAIError` (the OpenAPI error
  shape returned to OpenAI clients, wrapping the provider error via
  `Unwrap`) plus status/code/type mapping helpers and per-direction
  mappers (Anthropic<->OpenAI, Gemini<->OpenAI, Gemini<->Anthropic).
- `internal/translate/clova.go`, `cursor.go`, `kiro.go`,
  `responses.go`: `MapClovaToOpenAI`, `MapCursorToOpenAI`,
  `MapKiroToOpenAI`, `MapResponsesToOpenAI` mapping each provider's
  error type (`ClovaError`, `CursorError`, `KiroError`,
  `ResponsesError`) into `OpenAIError` with the provider wrapped.
- `internal/translate/registry.go`: `Pair.MapError` field, hub-level
  `MapError(from, to, err)` dispatching per pair (undeclared pairs and
  nil errors pass through unchanged), and per-pair wiring for the
  eight pairs with declared mappers.
- `internal/translate/map_error_test.go`: per-pair tests covering all
  nine pairs (clova, kiro, cursor, responses, claude x2, gemini x2,
  openai x2 provider directions), provider recovery via `errors.As`,
  retryability carry-over, pass-through, and nil cases.

## Verification
- `gofmt -w` clean on touched files.
- `go build ./internal/translate/` and `go vet` clean.
- `go test ./internal/translate/` passes, including the MapError tests.
- CI green on PR #178 (all 9 check runs: ci, secret-scan, windows,
  redis, fuzz, client-smoke, bench-smoke, sbom-and-vuln, playwright);
  PR merge-committed into main.

## Notes
- Baseline main: 6843955eca88f695877eea605ec3db0a9640ff0b (PR #164
  format registry + translation hub was the done prerequisite).
- Branch rebased onto origin/main (5d5e687) before merge because branch
  protection requires the branch to be up-to-date with base (`strict`).
  Changes touch only `internal/translate/*`.

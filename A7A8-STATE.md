# A7 + A8 Completion Run — State

Date: 2026-12-02. Baseline: main `5aa7be2`. Run scope: finish the
independent-checker gaps listed in the A7+A8 COMPLETION master prompt.
This file records what was genuinely built, what was proven by removal, and
what is honestly not built — never a fake claim.

## Merge status (as of this state file)

- **Merged to main:** S1 (#220), S2 (#221), S3 (#222), S4 (#223), S5 (#224),
  S6 (#225), S7 (#226), S8 (#227). Zero open a78 feature PRs.
- S7 (#226) and S8 (#227) conflicted on `cmd/codvian-router/main.go` (both
  added an option to the server.New block); resolved by keeping both
  `server.WithVideoBridge` and `server.WithAgentGuard`. S8 also needed a
  follow-up commit (926f609) to make the shipped guardrails settings store
  compile against the real templates API, and a main merge (d2b6c21).
- S6 (#225) failed the CI gate under `-race`: TestVaultClearConcurrentWithMint
  shared ONE RequestScope across goroutines, racing the scope's own
  bookkeeping. Fixed by giving each goroutine its own scope (f58e3b2), then a
  main merge (5e34cdf) after S7/S8 moved config.go.

## What this run built (genuine work, each with fail-when-removed proof)

### S1 — Phase-0 doc fixes (#220, merged)
Corrected `A5A6-STATE.md` ("Nine fail-when-removed" → "Eight", "7 of 8";
stub of `applyRequestDepth` fails 7 of 8, restored 8 pass), README package
counts (62 with tests / 63 total, 1 no-test `web`), naming-gate.md exclusion
count (2 → 32). Every number recomputed from live code.

### S2 — A7.1 prove the wiring (#221, merged)
- Worker-pool wiring bug fixed: `opts.Pool` was overwritten before the
  prefixFreeze branch, so the engine's `CompressionPool` never reached the
  HTTP path. Moved the pool assignment after the branch.
  `TestChatCompletionsWorkerPoolProven` fails when stubbed.
- Aggressive mode gained a real extractive summarizer (`summarizer.go`,
  `[COMPRESSED:]` marker). `TestSummarizeMessageExtractive` fails when stubbed.
- All 7 modes (off/lite/standard/aggressive/ultra/rtk/stacked) return 200 on
  the HTTP chat path. `TestChatCompletionsEveryModeRunnable`.
- Ultra re-gated heuristic-only (decision `docs/decisions/a7-3-ultra-slm.md`).

### S3 — A7.2 measure ratios per mode (#222, merged)
Measured compression factors on the committed corpus, pinned by
`TestMeasureModeTotalsPinned` (evalharness): lite 0.902, standard 0.631,
aggressive 0.599, ultra 0.690, rtk 0.680, stacked 0.677. These replaced the
old published-planning ratios. Decision `docs/decisions/a7-2-measured-factors.md`.

### S4 — A7.3 build-or-decide missing engines (#223, merged)
Recorded honest decisions for engines not built (vision-image compressor,
small-model ONNX tier, stale-read collapse, adaptive-plan, risk gate,
quantum lock, combo-override, media-language-detect, repeat-packs). Decision
docs in `docs/decisions/a7-3-*.md`.

### S5 — A8.1 bridge disables honoured (#224, merged)
Caller disable channels now skip the named bridges (vision/audio/video) on
the chat path; async scope merges caller disables. Both removal-proven.

### S6 — A8.2 vault pruning + Clear() race (#225, merged)
- Vault pruning built: `Vault.Prune(ttl)` evicts entries older than the
  retention and persists the shrink; `StartPruning` runs a scheduled pass
  (24h TTL / 1h interval defaults); config gains
  `VaultPruneTTLSeconds`/`VaultPruneIntervalSeconds`; production wires the
  loop in `reversiblePIIVault`. `TestVaultPruneEvictsOldEntries` +
  `TestVaultPrunePersistsToDisk`, removal-proven.
- Clear() race fixed: `saveLocked` now runs while holding `v.mu` (it
  requires the caller to hold the lock; the old code released it first, a
  data race). `TestVaultClearConcurrentWithMint` is the -race guard.
- Stale header + dead `byValue` field removed.

### S7 — A8.3 honest bridging + drilldown wiring (#226, merged)
- Chat-path audio/video bridging REFUSES honestly: the wire `ContentPart`
  carries no audio/video payload (image_url alone has a URL), so a
  transcribe/describe would send an instruction with no media and stamp the
  reply as a fake transcript. `maybeBridgeModality` now returns a clear
  error directing the caller to the dedicated endpoints.
  `TestEngineChatAudioVideoRefuseHonestly`, removal-proven.
- Vision describe genuinely executes on the chat path (image parts carry a
  real URL). `TestEngineChatDescribeVision`, removal-proven.
- Drilldown store wired into production (`WithVideoBridge` in main.go) so
  handles survive across requests and per-principal caps hold over time.
  `TestWiredVideoBridgeDrilldownResolves`, removal-proven.
- Fixed a real handler bug: `handleVideoExtract` called `r.FormValue` which
  drained the multipart body (every request answered "malformed"); now reads
  interval+file from the streaming reader.
- Removed dead `DescribeCandidate`. Honest decisions in
  `docs/decisions/a8-4-*.md` (video extract duration-only, chat bridge
  honest refusal, dashboard modality tabs not built).

### S8 — A8.4 agent-guard wiring + GDPR preset + settings store (#227, merged)
- Agent guard wired into production: `main.go` calls
  `server.WithAgentGuard(agentGuard(st.cfg))` from the config
  `guardrails.agent_guard` block (off/monitor/block + operator patterns).
  Config mode validated at load. `TestAgentGuardProductionWiring` (source
  scan) + `TestConfigAgentGuardValidation`, both removal-proven. No default
  patterns ship (a default set would bake in product names the naming gate
  forbids — operator-supplied only).
- GDPR preset: the personal-data preset was renamed from `"credit GDPR"` to
  exactly `"GDPR"`. Double removal-proof: `ApplyTemplate("GDPR")` succeeds
  (`TestSettingsApplyTemplatePersistsAndLoads`) and `ApplyTemplate("credit GDPR")`
  fails (`TestSettingsRejectsUnknownPresetAndCategory`); `TestTemplateNamesStable`
  pins the 8-preset registry.
- The guardrails settings store (internal/guardrails/settings.go) persists a
  selected preset / custom category set to JSON, rejects unknown
  presets/categories/corrupt files. A first push shipped a version that did not
  compile against the real templates API (`IsKnownCategory`/`Template.Categories`/
  `_writeFile` did not exist); corrected (commit 926f609) to validate via
  `IsKnownTemplate` + `knownBuiltinType` and copy `Pattern`.
- The PII settings HTTP API is BUILT (not built by this run): routes at
  internal/server/server.go:1962-1964 (GET/PUT `/api/settings/pii`,
  POST `/api/settings/pii/preview`), handlers `handlePIISettings` (:7122) and
  `handlePIISettingsPreview` (:7192), five tests in
  internal/server/pii_settings_test.go. This run only corrected the audit-doc
  section-8 line refs to those verified locations.

## Honest not-built (recorded, not hidden)

- **Chat-path audio transcribe**: not built. The wire `ContentPart` carries no
  audio payload, so the chat path refuses honestly with dedicated-endpoint
  guidance (`TestEngineChatAudioVideoRefuseHonestly`). The standalone
  `POST /v1/audio/transcriptions` endpoint genuinely transcribes.
- **Video frame extraction**: not built. The ffmpeg extractor probes duration
  only (no pixels/frames); drilldown handles are minted but carry no extracted
  frames. Honest decision (decision doc `docs/decisions/a8-4-video-extract-duration-only.md`).
- **Dashboard Vision/Audio/Video tabs**: not built (501). The settings surface
  for those tabs is unimplemented.
- **Default agent-guard patterns**: none shipped (a default set would bake in
  product names the naming gate forbids). Patterns are operator-supplied only.
- **Vault production caps test**: the caps are unit-tested
  (`TestVaultCapsRefuseHonestly` etc.), but there is no production-binary smoke
  test that drives a real sealed vault under the configured caps.
- **A7/A8 binary smoke**: a live-binary smoke (health 200, MCP tools count,
  heartbeat advancing) against the merged A7/A8 main was not run; the local
  gate was the full Go test suite.

## Verification notes

- Naming gate PASS on every PR (whole-tree, `git ls-files` | check-naming.py).
- Local full suite: node-dashboard tests (`TestDashboardM10_*`/`TestDashboardT5*`)
  fail with `node.exe Access denied` (known Windows-host infra issue, green
  in CI); run with `-skip TestDashboardM10_|TestDashboardT5`.
- Every commit authored by `raunakiitp`; merge method only (never squash).
# A8.4 — Guardrail enforcement audit

Every guardrail enforcement point in Codvian Router, the call site (file:line),
(re-verified 2026-12-02; the PII-settings section was corrected from drifted line refs)
what it enforces, and the test that covers it. No coverage claim is made
without an audit entry; gaps found during this audit were filled with tests.

## 1. Request guardrail (Phase request)

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| `applyGuardrails` entry | internal/server/server.go:5677 | Runs the built-in + scoped guardrail stage on every inbound chat request before any provider is dialled; a block refuses the request (403 policy_refusal, -32001) and excludes it from fallback. | guardrails package tests; `TestChatCompletionsResponseSanitization*` (server) |
| `CheckScoped` (PhaseRequest) | internal/server/server.go:6538 | PII / secret / injection detection on the request text, honoring per-key guardrail scoping (`keyGuardrailScope`) and per-type toggles. | `internal/guardrails/guardrails_test.go`, `TestScopeEnforcedTableDriven` |
| External sync classifiers | internal/server/server.go:6561 | `CheckExternalSyncScoped` runs configured sync external classifiers before any provider is dialled; a BLOCK refuses outright, a classifier error fails open. | `internal/guardrails/async_test.go` (external guardrail async/sync) |

## 2. Response guardrail (Phase response, non-streaming)

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| `applyResponseGuardrails` entry | internal/server/server.go:5931 | Runs the response guardrail on each completed non-streaming provider response before delivery; redact/warn/block per the store's mode. | `TestChatCompletionsResponseSanitizationNonStreaming` (internal/server/response_sanitization_test.go) |
| `CheckScoped` (PhaseResponse) | internal/server/server.go:6735 | PII / secret / injection detection on the response text, honoring per-type toggles. | `TestChatCompletionsResponseSanitizationNonStreaming` |

## 3. Response guardrail (streaming, SSE)

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| Stream redactor (chat) | internal/server/server.go:8355 | `vaultRestorer.WriteChunk` THEN `redactor.WriteChunk` — restore-then-redact per chunk; PEM blocks withheld; PII/secrets redacted line-by-line; block mode cuts at first finding. | `TestStreamRestoreThenRedactOrdering` (NEW, internal/server/vault_stream_test.go); `TestChatCompletionsResponseSanitizationStreaming` |
| Stream redactor (Gemini native) | internal/server/gemini_native.go:1356, 1377 | Same restore-then-redact ordering for the Gemini native stream path. | `TestStreamRestoreThenRedactOrdering` (same ordering); `TestChatCompletionsResponseSanitizationStreaming` shape |
| Stream redactor (Anthropic relay) | internal/server/relay.go:1634, 1686, 1728, 1758, 2067, 2092, 2161, 2211 | Same restore-then-redact ordering across the four Anthropic relay stream sites; tool-call argument fragments accumulated and checked once complete via `CheckResponse`. | `TestMessagesRelayResponseSanitizationStreaming` (response_sanitization_test.go) |
| Stream redactor (Responses API) | internal/server/responses.go:1709 | Same restore-then-redact ordering for the Responses API stream path. | `TestStreamRestoreThenRedactOrdering` ordering; Responses streaming tests |
| Stream tool-call args | internal/server/server.go:8276 | `CheckResponse` on each accumulated tool-call argument block, once complete, in the store's mode, recorded under Phase "response". | guardrails stream tool-call tests; `TestChatCompletionsResponseSanitizationStreaming` |
| PEM stream redactor | internal/guardrails/pem_stream.go (WriteChunk/Flush) | Withholds PEM private-key blocks split across chunks; replaced by one placeholder; unclosed blocks redacted at Flush. | `TestW1ChatStreamRedactsSplitPEM`, `TestW1MessagesStreamRedactsSplitPEM` (w1_stream_redactor_test.go) |

## 4. Stream vault restore-then-redact ordering (A8.4 gap filled)

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| Vault restore before redaction | internal/server/server.go:8355-8356; gemini_native.go:1356,1377; relay.go:1634,1728,2067,2092; responses.go:1708-1709 | `vaultRestorer.WriteChunk` (restore `[VAULT:...]` → original PII) runs BEFORE `redactor.WriteChunk` (redaction) per streamed field, so a restored PII value is caught by the final redaction pass and never reaches the client in plaintext. `emitTail` likewise restores then re-redacts (`guardrails.Redact`) the final held tail. | `TestStreamRestoreThenRedactOrdering` (NEW, internal/server/vault_stream_test.go): streams a chunk containing a `[VAULT:email:...]` token and asserts the raw email never appears, the token is gone, and `[REDACTED:EMAIL]` is present — i.e. restore-then-redact, never redact-then-restore. |

Previously (redact-then-restore) the `[VAULT:...]` token — not itself a PII match — survived redaction and was then restored to the raw value, leaking PII. All six stream call sites were swapped to restore-then-redact and the emitTail tails re-redacted after restore.

## 5. Moderations (local-only)

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| `handleModerations` | internal/server/moderations.go:257 | `store.CheckScoped(text, PhaseRequest, allowed)` — the ONLY moderation backend; no upstream moderation API, no provider dialled, no input stored or echoed. Reports `local_only: true`. | `TestModerationsPIIFixture`, `TestModerationsInjectionFixture`, `TestModerationsSecretInput`, `TestModerationsNoInputEcho`, `TestModerationsLocalOnlyAssertion` (NEW, moderations_test.go:391) |
| `TestModerationsLocalOnlyAssertion` | internal/server/moderations_test.go:391 | Asserts `local_only == true`, the model is the local engine id (`local-guardrails`), and no remote host (`http://`/`https://`/remote host) appears in the response — the moderations path cannot reach a remote host. | — (this test) |

## 6. Prompt-injection severity scoring

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| `ScoreInjection` | internal/guardrails/injection.go:136 | Pure, store-free, local-only injection scorer (16 KB scan bound). Block: max severity >= 8 or total >= 12. | `TestRedTeamInjectionCorpus` (NEW, internal/guardrails/redteam/redteam_test.go) runs the committed adversarial corpus (`internal/guardrails/redteam/corpus.txt`) and asserts every payload scores `block`; `TestRedTeamCleanPayloadDoesNotBlock` asserts a benign prompt does not block. |

## 7. Agent guard (request identity)

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| `requireAgentGuard` middleware (the client-guardrail family) | internal/guardrails/agentguard.go (`AgentGuard`); internal/server/server.go (`requireAgentGuard`, `WithAgentGuard`, `WithAgentGuardModeSource`, `WithAgentGuardModeOverride`) | Wraps every registered route inside scope as a gate before routing, including the chat path. Classifies the calling client from `User-Agent` product tokens + SDK headers (`X-Codvian-App`, `X-Sdk-Name`, `X-Client-Name`, `X-Api-Client`, `X-App-Name`, `X-Application`) by EXACT case-insensitive token equality against a checked-in official allowlist and a checked-in known-third-party list; an unlisted client is `unidentified`. Four modes read from the live config on every request (no restart): off (no classification, no header read), monitor (classify + record, never refuse), block (refuse known third-party 403; pass official + unidentified), strict (refuse third-party AND unidentified 403; official only). Every refusal is a 403 with the policy-refusal code (-32001) and a typed reason (`agent_guard_third_party_client` / `agent_guard_unidentified_client` / `agent_guard_pattern_match`), recorded in the audit log with classification + mode. Client headers are FORGEABLE — observation/deterrence, not access control (see docs/security/agent-guard.md). Off/nil guard is a no-op; empty user-agent is never blocked in block mode. No default patterns ship. | `TestAgentGuard*` (internal/guardrails/agentguard_client_test.go, agentguard_test.go); `TestAgentGuardHTTP*` (internal/server/agentguard_client_http_test.go, agentguard_http_test.go); `TestAgentGuardConfigStrictModeAndClientLists` (internal/config/config_test.go); `TestAgentGuardProductionWiring` (cmd/codvian-router) |

## 8. PII settings API (BUILT — M10 Wave 3)

The personal-data settings surface is live on the server mux. Routes at
internal/server/server.go:1962-1964; handlers `handlePIISettings` at :7122 (GET/PUT)
and `handlePIISettingsPreview` at :7192 (POST). Five tests pass in
internal/server/pii_settings_test.go.

| Call site | file:line | What it serves | Covering test |
|---|---|---|---|
| `GET /api/settings/pii` | internal/server/server.go:1962 | Enabled/disabled state of every built-in PII type + the active personal-data template name. Admin scope. | `TestPIISettingsGetPutRoundTrip`, `TestPIISettingsAuthDenial` |
| `PUT /api/settings/pii` | internal/server/server.go:1963 | Replaces the type selection and/or activates a personal-data template (`Store.ApplyTemplate`). Unknown type or template -> loud 400. | `TestPIISettingsGetPutRoundTrip`, `TestPIISettingsPutUnknownTypeAndTemplate` |
| `POST /api/settings/pii/preview` | internal/server/server.go:1964 | For a sample text reports findings as labels + counts only (never the raw matched value), on a throwaway store honouring the active type selection without mutating live counters. | `TestPIISettingsPreview`, `TestPIISettingsPreviewUnknownTemplate` |
## 9. Personal-data templates

| Call site | file:line | Enforces | Covering test |
|---|---|---|---|
| Template registry + `ApplyTemplate` | internal/guardrails/templates.go | Eight named presets (Minimal, Standard, Financial, Brazilian, USA, GDPR, POPIA, Full) over REAL built-in PII labels only; `Full` = every PII type; unknown preset → error. | `TestTemplatesAreRealTypes`, `TestFullEqualsEveryType`, `TestApplyTemplateChangesState`, `TestTemplateNamesStable` (internal/guardrails/templates_test.go) |

## Verified

- `go build ./...` — exit 0.
- `go vet ./...` — clean.
- `go test ./internal/guardrails/... ./internal/server/...` — green.
- `git ls-files | python3 scripts/check-naming.py PASS` — no prohibited brand references (templates and tests use synthetic values only).

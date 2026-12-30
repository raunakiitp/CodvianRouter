# Codvian Router — configuration reference

Generated from `internal/config` (and the aliased/external types it
references) by `scripts/gen-config-docs.go` — do not hand-edit;
regenerate after any config change:

```sh
go run scripts/gen-config-docs.go
```

The router's configuration is a single `config.Config` value loaded from the
JSON config file (`internal/config/config.go`, `Load`/`Validate`). Every page
below is derived straight from the code — field names, JSON tags, types,
defaults and doc comments are parsed from the source, and the default
column comes from the runtime `DefaultConfig` values, so the reference
cannot drift from the implementation.

`json:"-"` fields are implementation detail and are intentionally not
pages or rows: every row here is a real JSON field. Top-level keys that
round-trip through `Config.Extensions` behind typed accessors are real
config-file keys and are documented under "Extension-backed top-level
keys" below; only wholly unknown keys pass through undocumented.

## Top-level fields of `config.Config`

| Field | JSON | Type | Default | Declared in |
| --- | --- | --- | --- | --- |
| [`Version`](fields/Version.md) | `version` | `int` | 1 | internal/config/config.go:69 |
| [`Listen`](fields/Listen.md) | `listen` | `string` | "127.0.0.1:20128" | internal/config/config.go:70 |
| [`DataDir`](fields/DataDir.md) | `data_dir` | `string` | platform default (see DefaultDataDir) | internal/config/config.go:71 |
| [`GatewayKeys`](fields/GatewayKeys.md) | `gateway_keys` | `[]GatewayKey` | nil (zero value) | internal/config/config.go:72 |
| [`Providers`](fields/Providers.md) | `providers` | `[]ProviderConfig` | nil (zero value) | internal/config/config.go:73 |
| [`BudgetUSD`](fields/BudgetUSD.md) | `budget_usd` | `float64` | 0 | internal/config/config.go:74 |
| [`FailClosed`](fields/FailClosed.md) | `fail_closed` | `bool` | true | internal/config/config.go:75 |
| [`AllowClientVertexOverride`](fields/AllowClientVertexOverride.md) | `allow_client_vertex_override` | `bool` | zero value (omitted from the default JSON) | internal/config/config.go:87 |
| [`TelemetryEnabled`](fields/TelemetryEnabled.md) | `telemetry_enabled` | `bool` | false | internal/config/config.go:88 |
| [`TracingOTLPEndpoint`](fields/TracingOTLPEndpoint.md) | `tracing_otlp_endpoint` | `string` | zero value (omitted from the default JSON) | internal/config/config.go:99 |
| [`TracingOTLPHeaders`](fields/TracingOTLPHeaders.md) | `tracing_otlp_headers` | `map[string]string` | zero value (omitted from the default JSON) | internal/config/config.go:100 |
| [`TracingOTLPTimeoutMs`](fields/TracingOTLPTimeoutMs.md) | `tracing_otlp_timeout_ms` | `int` | zero value (omitted from the default JSON) | internal/config/config.go:101 |
| [`A2AEnabled`](fields/A2AEnabled.md) | `a2a_enabled` | `bool` | zero value (omitted from the default JSON) | internal/config/config.go:109 |
| [`A2A`](fields/A2A.md) | `a2a` | [`*A2AConfig](types/A2AConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:116 |
| [`AutoRouter`](fields/AutoRouter.md) | `auto_router` | [`AutoRouterConfig](types/AutoRouterConfig.md) | {"default_tier": "reasoning", "threshold": 0.5} | internal/config/config.go:122 |
| [`Reasoning`](fields/Reasoning.md) | `reasoning` | [`*ReasoningConfig](types/ReasoningConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:130 |
| [`Guardrails`](fields/Guardrails.md) | `guardrails` | [`*GuardrailsConfig](types/GuardrailsConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:138 |
| [`Responses`](fields/Responses.md) | `responses` | [`*ResponsesConfig](types/ResponsesConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:144 |
| [`Cache`](fields/Cache.md) | `cache` | [`*CacheConfig](types/CacheConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:156 |
| [`Plugins`](fields/Plugins.md) | `plugins` | [`*PluginsConfig](types/PluginsConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:168 |
| [`Routing`](fields/Routing.md) | `routing` | [`*RoutingConfig](types/RoutingConfig.md) | {"deadline_budget_ms": 300000} | internal/config/config.go:183 |
| [`Prices`](fields/Prices.md) | `prices` | `map[string]ModelPrice` | zero value (omitted from the default JSON) | internal/config/config.go:274 |
| [`ProviderPrices`](fields/ProviderPrices.md) | `provider_prices` | `map[string]map[string]ModelPrice` | zero value (omitted from the default JSON) | internal/config/config.go:285 |
| [`PriceFile`](fields/PriceFile.md) | `price_file` | `string` | zero value (omitted from the default JSON) | internal/config/config.go:295 |
| [`ModelsDev`](fields/ModelsDev.md) | `models_dev` | [`*ModelsDevConfig](types/ModelsDevConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:309 |
| [`LiteLLM`](fields/LiteLLM.md) | `litellm` | [`*LiteLLMConfig](types/LiteLLMConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:323 |
| [`ArenaElo`](fields/ArenaElo.md) | `arena_elo` | [`*ArenaEloConfig](types/ArenaEloConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:331 |
| [`Ledger`](fields/Ledger.md) | `ledger` | [`*LedgerConfig](types/LedgerConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:336 |
| [`MCP`](fields/MCP.md) | `mcp` | [`*MCPConfig](types/MCPConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:344 |
| [`Compression`](fields/Compression.md) | `compression` | [`*CompressionConfig](types/CompressionConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:359 |
| [`Pools`](fields/Pools.md) | `pools` | [`*provider.PoolConfig](types/PoolConfig.md) | {"expected_latency_ms": 1000, "expected_rps": 20, "max_conns": 200, "min_conns": 2} | internal/config/config.go:370 |
| [`KeyBudgets`](fields/KeyBudgets.md) | `key_budgets` | `map[string]KeyBudgetConfig` | zero value (omitted from the default JSON) | internal/config/config.go:380 |
| [`QuotaPools`](fields/QuotaPools.md) | `quota_pools` | `[]QuotaPoolConfig` | zero value (omitted from the default JSON) | internal/config/config.go:388 |
| [`QuotaSchedules`](fields/QuotaSchedules.md) | `quota_schedules` | `[]QuotaScheduleConfig` | zero value (omitted from the default JSON) | internal/config/config.go:397 |
| [`WebhooksDurableQueue`](fields/WebhooksDurableQueue.md) | `webhooks_durable_queue` | `bool` | zero value (omitted from the default JSON) | internal/config/config.go:403 |
| [`Webhooks`](fields/Webhooks.md) | `webhooks` | `[]WebhookConfig` | zero value (omitted from the default JSON) | internal/config/config.go:409 |
| [`TelegramBot`](fields/TelegramBot.md) | `telegram_bot` | [`*TelegramBotConfig](types/TelegramBotConfig.md) | zero value (omitted from the default JSON) | internal/config/config.go:417 |
| [`Teams`](fields/Teams.md) | `teams` | `[]TeamConfig` | zero value (omitted from the default JSON) | internal/config/config.go:425 |
| [`InternalBudgets`](fields/InternalBudgets.md) | `internal_budgets` | `[]InternalBudgetConfig` | zero value (omitted from the default JSON) | internal/config/config.go:434 |
| [`Shortlist`](fields/Shortlist.md) | `shortlist` | `[]string` | zero value (omitted from the default JSON) | internal/config/config.go:449 |
| [`Bridges`](fields/Bridges.md) | `bridges` | [`*BridgesConfig](types/BridgesConfig.md) | {"video_allowlist": ["gemini/gemini-2.5-flash-lite", "gemini/gemini-flash-latest", "nvidia/nemotron-3.5-super-vl-120b-a12b", "bedrock/amazon.nova-pro-v1:0", "stepfun/step-5"]} | internal/config/config.go:455 |

## Extension-backed top-level keys

Some top-level JSON keys are not `config.Config` fields: they round-trip
through `Config.Extensions` and are read through typed accessors. They
are real config-file keys and are documented here like any other.

| JSON key | Type | Typed accessors | Declared in |
| --- | --- | --- | --- |
| `key_groups` | [`[]KeyGroup`](types/KeyGroup.md) | `Config.KeyGroups()`, `Config.SetKeyGroups()` | internal/config/keygroups.go:59 |

## Config types

| Type | Fields | Kind | Declared in |
| --- | --- | --- | --- |
| [`Config`](types/Config.md) | 41 | config struct | internal/config/config.go:68 |
| [`A2AConfig`](types/A2AConfig.md) | 3 | config struct | internal/config/config.go:1055 |
| [`AccessScheduleConfig`](types/AccessScheduleConfig.md) | 5 | config struct | internal/config/gatewaykey.go:217 |
| [`AgentGuardConfig`](types/AgentGuardConfig.md) | 4 | config struct | internal/config/config.go:1182 |
| [`ArenaEloConfig`](types/ArenaEloConfig.md) | 4 | config struct | internal/config/config.go:580 |
| [`AutoRouterConfig`](types/AutoRouterConfig.md) | 12 | config struct | internal/config/config.go:882 |
| [`BridgeModel`](types/BridgeModel.md) | 3 | config struct | internal/config/config.go:497 |
| [`BridgesConfig`](types/BridgesConfig.md) | 6 | config struct | internal/config/config.go:464 |
| [`CacheConfig`](types/CacheConfig.md) | 7 | config struct | internal/config/config.go:999 |
| [`CompressionConfig`](types/CompressionConfig.md) | 2 | config struct | internal/config/config.go:790 |
| [`CompressionTierConfig`](types/CompressionTierConfig.md) | 5 | config struct | internal/config/config.go:805 |
| [`CustomPatternConfig`](types/CustomPatternConfig.md) | 5 | config struct | internal/config/config.go:1210 |
| [`DeciderConfig`](types/DeciderConfig.md) | 2 | config struct | internal/config/config.go:1434 |
| [`EffortBudgetTable`](types/EffortBudgetTable.md) | 3 | config struct | internal/config/effort_budgets.go:67 |
| [`ExternalGuardrailConfig`](types/ExternalGuardrailConfig.md) | 5 | config struct | internal/config/config.go:1224 |
| [`ForcedEffortPolicy`](types/ForcedEffortPolicy.md) | 3 | config struct | internal/config/forced_effort.go:49 |
| [`GatewayKey`](types/GatewayKey.md) | 28 | config struct | internal/config/gatewaykey.go:67 |
| [`GroupModelRule`](types/GroupModelRule.md) | 3 | config struct | internal/config/keygroups.go:67 |
| [`GuardrailsConfig`](types/GuardrailsConfig.md) | 13 | config struct | internal/config/config.go:1126 |
| [`IntentTierConfig`](types/IntentTierConfig.md) | 2 | config struct | internal/config/config.go:954 |
| [`InternalBudgetConfig`](types/InternalBudgetConfig.md) | 10 | config struct | internal/config/internalbudget.go:16 |
| [`KeyBudgetConfig`](types/KeyBudgetConfig.md) | 8 | config struct | internal/config/config.go:517 |
| [`KeyGroup`](types/KeyGroup.md) | 5 | config struct | internal/config/keygroups.go:78 |
| [`LedgerConfig`](types/LedgerConfig.md) | 1 | config struct | internal/config/config.go:606 |
| [`LiteLLMConfig`](types/LiteLLMConfig.md) | 4 | config struct | internal/config/config.go:594 |
| [`MCPConfig`](types/MCPConfig.md) | 5 | config struct | internal/config/config.go:661 |
| [`MCPServerConfig`](types/MCPServerConfig.md) | 3 | config struct | internal/config/config.go:615 |
| [`ModelLockoutConfig`](types/ModelLockoutConfig.md) | 5 | config struct | internal/config/config.go:1317 |
| [`ModelPrice`](types/ModelPrice.md) | 6 | config struct | internal/config/prices.go:74 |
| [`ModelsDevConfig`](types/ModelsDevConfig.md) | 4 | config struct | internal/config/config.go:541 |
| [`NadirConfig`](types/NadirConfig.md) | 3 | config struct | internal/config/config.go:1402 |
| [`PluginsConfig`](types/PluginsConfig.md) | 2 | config struct | internal/config/config.go:971 |
| [`QuotaPoolAllocationConfig`](types/QuotaPoolAllocationConfig.md) | 5 | config struct | internal/config/quotapool.go:23 |
| [`QuotaPoolConfig`](types/QuotaPoolConfig.md) | 6 | config struct | internal/config/quotapool.go:37 |
| [`QuotaPoolDimensionConfig`](types/QuotaPoolDimensionConfig.md) | 3 | config struct | internal/config/quotapool.go:13 |
| [`QuotaScheduleConfig`](types/QuotaScheduleConfig.md) | 14 | config struct | internal/config/quotaschedule.go:16 |
| [`RateLimitRule`](types/RateLimitRule.md) | 2 | config struct | internal/config/gatewaykey.go:41 |
| [`ReasoningConfig`](types/ReasoningConfig.md) | 2 | config struct | internal/config/effort_budgets.go:44 |
| [`ResponseValidationFileConfig`](types/ResponseValidationFileConfig.md) | 4 | config struct | internal/config/config.go:1759 |
| [`ResponsesConfig`](types/ResponsesConfig.md) | 1 | config struct | internal/config/config.go:987 |
| [`RoutingConfig`](types/RoutingConfig.md) | 52 | config struct | internal/config/config.go:1449 |
| [`RoutingWeights`](types/RoutingWeights.md) | 5 | config struct | internal/config/config.go:1778 |
| [`SLAConfig`](types/SLAConfig.md) | 4 | config struct | internal/config/config.go:1356 |
| [`ScheduleReserve`](types/ScheduleReserve.md) | 2 | config struct | internal/config/quotaschedule.go:36 |
| [`TeamConfig`](types/TeamConfig.md) | 7 | config struct | internal/config/team.go:8 |
| [`TelegramBotConfig`](types/TelegramBotConfig.md) | 6 | config struct | internal/config/telegrambot.go:38 |
| [`TokenLimit`](types/TokenLimit.md) | 6 | config struct | internal/config/gatewaykey.go:55 |
| [`WaitBudgetFileConfig`](types/WaitBudgetFileConfig.md) | 4 | config struct | internal/config/config.go:1329 |
| [`WebhookConfig`](types/WebhookConfig.md) | 6 | config struct | internal/config/quotaschedule.go:46 |
| [`Controls`](types/Controls.md) | 4 | mcptools type | internal/mcptools/controls.go:83 |
| [`Model`](types/Model.md) | 16 | provider type | internal/provider/provider.go:106 |
| [`ModelFixedParams`](types/ModelFixedParams.md) | 3 | provider type | internal/provider/provider.go:210 |
| [`PoolConfig`](types/PoolConfig.md) | 5 | provider type | internal/provider/pool.go:87 |
| [`ProviderConfig`](types/ProviderConfig.md) | 17 | provider type | internal/provider/provider.go:334 |
| [`ProviderKey`](types/ProviderKey.md) | 5 | provider type | internal/provider/keys.go:61 |
| [`Node`](types/Node.md) | 4 | strategytree type | internal/strategytree/tree.go:71 |

## Validation rules

`Config.Validate` and the `Validate()` methods of the config types enforce
the constraints documented in [VALIDATION.md](VALIDATION.md). A config that
violates them fails at `Load` with the field named.

## Regeneration and drift

`go run scripts/gen-config-docs.go` rewrites `fields/` and `types/` in full.
`bash scripts/check-docs-sync.sh` regenerates every generated doc and fails on
drift; `go run scripts/check-config-docs.go` additionally checks the census
(every real JSON field has exactly one row, no phantom rows), the defaults
against the runtime values, and every relative link.

---
*All pages generated. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*

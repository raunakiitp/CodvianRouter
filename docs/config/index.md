# Codvian Router — configuration reference

Generated from `internal/config` by `scripts/gen-config-docs.go` — do not
hand-edit; regenerate after any config change:

```sh
go run scripts/gen-config-docs.go
```

The router's configuration is a single `config.Config` value loaded from the
JSON config file (`internal/config/config.go`, `Load`/`Validate`). Every page
below is derived straight from the code — field names, JSON tags, types,
defaults and doc comments are parsed from the source, so the reference
cannot drift from the implementation.

## Top-level fields of `config.Config`

| Field | JSON | Type | Declared in |
| --- | --- | --- | --- |
| [`Version`](fields/Version.md) | `"version"` | `int` | internal/config/config.go:69 |
| [`Listen`](fields/Listen.md) | `"listen"` | `string` | internal/config/config.go:70 |
| [`DataDir`](fields/DataDir.md) | `"data_dir"` | `string` | internal/config/config.go:71 |
| [`GatewayKeys`](fields/GatewayKeys.md) | `"gateway_keys"` | `[]GatewayKey` | internal/config/config.go:72 |
| [`Providers`](fields/Providers.md) | `"providers"` | `[]ProviderConfig` | internal/config/config.go:73 |
| [`BudgetUSD`](fields/BudgetUSD.md) | `"budget_usd"` | `float64` | internal/config/config.go:74 |
| [`FailClosed`](fields/FailClosed.md) | `"fail_closed"` | `bool` | internal/config/config.go:75 |
| [`AllowClientVertexOverride`](fields/AllowClientVertexOverride.md) | `"allow_client_vertex_override"` | `bool` | internal/config/config.go:87 |
| [`TelemetryEnabled`](fields/TelemetryEnabled.md) | `"telemetry_enabled"` | `bool` | internal/config/config.go:88 |
| [`TracingOTLPEndpoint`](fields/TracingOTLPEndpoint.md) | `"tracing_otlp_endpoint"` | `string` | internal/config/config.go:99 |
| [`TracingOTLPHeaders`](fields/TracingOTLPHeaders.md) | `"tracing_otlp_headers"` | `*ast.MapType` | internal/config/config.go:100 |
| [`TracingOTLPTimeoutMs`](fields/TracingOTLPTimeoutMs.md) | `"tracing_otlp_timeout_ms"` | `int` | internal/config/config.go:101 |
| [`A2AEnabled`](fields/A2AEnabled.md) | `"a2a_enabled"` | `bool` | internal/config/config.go:109 |
| [`A2A`](fields/A2A.md) | `"a2a"` | `*A2AConfig` | internal/config/config.go:116 |
| [`AutoRouter`](fields/AutoRouter.md) | `"auto_router"` | `AutoRouterConfig` | internal/config/config.go:122 |
| [`Reasoning`](fields/Reasoning.md) | `"reasoning"` | `*ReasoningConfig` | internal/config/config.go:130 |
| [`Guardrails`](fields/Guardrails.md) | `"guardrails"` | `*GuardrailsConfig` | internal/config/config.go:138 |
| [`Responses`](fields/Responses.md) | `"responses"` | `*ResponsesConfig` | internal/config/config.go:144 |
| [`Cache`](fields/Cache.md) | `"cache"` | `*CacheConfig` | internal/config/config.go:156 |
| [`Plugins`](fields/Plugins.md) | `"plugins"` | `*PluginsConfig` | internal/config/config.go:168 |
| [`Routing`](fields/Routing.md) | `"routing"` | `*RoutingConfig` | internal/config/config.go:183 |
| [`Prices`](fields/Prices.md) | `"prices"` | `*ast.MapType` | internal/config/config.go:274 |
| [`ProviderPrices`](fields/ProviderPrices.md) | `"provider_prices"` | `*ast.MapType` | internal/config/config.go:285 |
| [`PriceFile`](fields/PriceFile.md) | `"price_file"` | `string` | internal/config/config.go:295 |
| [`ModelsDev`](fields/ModelsDev.md) | `"models_dev"` | `*ModelsDevConfig` | internal/config/config.go:309 |
| [`LiteLLM`](fields/LiteLLM.md) | `"litellm"` | `*LiteLLMConfig` | internal/config/config.go:323 |
| [`ArenaElo`](fields/ArenaElo.md) | `"arena_elo"` | `*ArenaEloConfig` | internal/config/config.go:331 |
| [`Ledger`](fields/Ledger.md) | `"ledger"` | `*LedgerConfig` | internal/config/config.go:336 |
| [`MCP`](fields/MCP.md) | `"mcp"` | `*MCPConfig` | internal/config/config.go:344 |
| [`Compression`](fields/Compression.md) | `"compression"` | `*CompressionConfig` | internal/config/config.go:359 |
| [`Pools`](fields/Pools.md) | `"pools"` | `*provider.PoolConfig` | internal/config/config.go:370 |
| [`KeyBudgets`](fields/KeyBudgets.md) | `"key_budgets"` | `*ast.MapType` | internal/config/config.go:380 |
| [`QuotaPools`](fields/QuotaPools.md) | `"quota_pools"` | `[]QuotaPoolConfig` | internal/config/config.go:388 |
| [`QuotaSchedules`](fields/QuotaSchedules.md) | `"quota_schedules"` | `[]QuotaScheduleConfig` | internal/config/config.go:397 |
| [`WebhooksDurableQueue`](fields/WebhooksDurableQueue.md) | `"webhooks_durable_queue"` | `bool` | internal/config/config.go:403 |
| [`Webhooks`](fields/Webhooks.md) | `"webhooks"` | `[]WebhookConfig` | internal/config/config.go:409 |
| [`TelegramBot`](fields/TelegramBot.md) | `"telegram_bot"` | `*TelegramBotConfig` | internal/config/config.go:417 |
| [`Teams`](fields/Teams.md) | `"teams"` | `[]TeamConfig` | internal/config/config.go:425 |
| [`InternalBudgets`](fields/InternalBudgets.md) | `"internal_budgets"` | `[]InternalBudgetConfig` | internal/config/config.go:434 |
| [`Shortlist`](fields/Shortlist.md) | `"shortlist"` | `[]string` | internal/config/config.go:449 |
| [`Bridges`](fields/Bridges.md) | `"bridges"` | `*BridgesConfig` | internal/config/config.go:455 |
| [`Extensions`](fields/Extensions.md) | `"-"` | `*ast.MapType` | internal/config/config.go:457 |

## Config types

| Type | Fields | Declared in |
| --- | --- | --- |
| [`A2AConfig`](types/A2AConfig.md) | 3 | internal/config/config.go:1044 |
| [`AccessScheduleConfig`](types/AccessScheduleConfig.md) | 5 | internal/config/gatewaykey.go:191 |
| [`AgentGuardConfig`](types/AgentGuardConfig.md) | 4 | internal/config/config.go:1171 |
| [`ArenaEloConfig`](types/ArenaEloConfig.md) | 4 | internal/config/config.go:569 |
| [`AutoRouterConfig`](types/AutoRouterConfig.md) | 12 | internal/config/config.go:871 |
| [`BridgeModel`](types/BridgeModel.md) | 3 | internal/config/config.go:486 |
| [`BridgesConfig`](types/BridgesConfig.md) | 5 | internal/config/config.go:464 |
| [`CacheConfig`](types/CacheConfig.md) | 7 | internal/config/config.go:988 |
| [`CompressionConfig`](types/CompressionConfig.md) | 2 | internal/config/config.go:779 |
| [`CompressionTierConfig`](types/CompressionTierConfig.md) | 5 | internal/config/config.go:794 |
| [`Config`](types/Config.md) | 42 | internal/config/config.go:68 |
| [`CustomPatternConfig`](types/CustomPatternConfig.md) | 5 | internal/config/config.go:1199 |
| [`DeciderConfig`](types/DeciderConfig.md) | 2 | internal/config/config.go:1423 |
| [`EffortBudgetTable`](types/EffortBudgetTable.md) | 3 | internal/config/effort_budgets.go:67 |
| [`ExternalGuardrailConfig`](types/ExternalGuardrailConfig.md) | 5 | internal/config/config.go:1213 |
| [`ForcedEffortPolicy`](types/ForcedEffortPolicy.md) | 3 | internal/config/forced_effort.go:49 |
| [`GatewayKey`](types/GatewayKey.md) | 26 | internal/config/gatewaykey.go:67 |
| [`GroupDecision`](types/GroupDecision.md) | 0 | internal/config/keygroups.go:252 |
| [`GroupModelRule`](types/GroupModelRule.md) | 3 | internal/config/keygroups.go:67 |
| [`GuardrailsConfig`](types/GuardrailsConfig.md) | 13 | internal/config/config.go:1115 |
| [`IntentTierConfig`](types/IntentTierConfig.md) | 2 | internal/config/config.go:943 |
| [`InternalBudgetConfig`](types/InternalBudgetConfig.md) | 10 | internal/config/internalbudget.go:16 |
| [`KeyBudgetConfig`](types/KeyBudgetConfig.md) | 8 | internal/config/config.go:506 |
| [`KeyGroup`](types/KeyGroup.md) | 5 | internal/config/keygroups.go:78 |
| [`KeyPolicy`](types/KeyPolicy.md) | 8 | internal/config/gatewaykey.go:308 |
| [`LedgerConfig`](types/LedgerConfig.md) | 1 | internal/config/config.go:595 |
| [`LiteLLMConfig`](types/LiteLLMConfig.md) | 4 | internal/config/config.go:583 |
| [`MCPConfig`](types/MCPConfig.md) | 5 | internal/config/config.go:650 |
| [`MCPServerConfig`](types/MCPServerConfig.md) | 3 | internal/config/config.go:604 |
| [`ModelLockoutConfig`](types/ModelLockoutConfig.md) | 5 | internal/config/config.go:1306 |
| [`ModelPrice`](types/ModelPrice.md) | 6 | internal/config/prices.go:74 |
| [`ModelsDevConfig`](types/ModelsDevConfig.md) | 4 | internal/config/config.go:530 |
| [`NadirConfig`](types/NadirConfig.md) | 3 | internal/config/config.go:1391 |
| [`PluginsConfig`](types/PluginsConfig.md) | 2 | internal/config/config.go:960 |
| [`PriceBook`](types/PriceBook.md) | 0 | internal/config/prices.go:256 |
| [`PriceKey`](types/PriceKey.md) | 0 | internal/config/prices.go:192 |
| [`QuotaPoolAllocationConfig`](types/QuotaPoolAllocationConfig.md) | 5 | internal/config/quotapool.go:23 |
| [`QuotaPoolConfig`](types/QuotaPoolConfig.md) | 6 | internal/config/quotapool.go:37 |
| [`QuotaPoolDimensionConfig`](types/QuotaPoolDimensionConfig.md) | 3 | internal/config/quotapool.go:13 |
| [`QuotaScheduleConfig`](types/QuotaScheduleConfig.md) | 14 | internal/config/quotaschedule.go:16 |
| [`RateLimitRule`](types/RateLimitRule.md) | 2 | internal/config/gatewaykey.go:41 |
| [`ReasoningConfig`](types/ReasoningConfig.md) | 2 | internal/config/effort_budgets.go:44 |
| [`ResponseValidationFileConfig`](types/ResponseValidationFileConfig.md) | 4 | internal/config/config.go:1748 |
| [`ResponsesConfig`](types/ResponsesConfig.md) | 1 | internal/config/config.go:976 |
| [`RoutingConfig`](types/RoutingConfig.md) | 52 | internal/config/config.go:1438 |
| [`RoutingWeights`](types/RoutingWeights.md) | 5 | internal/config/config.go:1767 |
| [`SLAConfig`](types/SLAConfig.md) | 4 | internal/config/config.go:1345 |
| [`ScheduleReserve`](types/ScheduleReserve.md) | 2 | internal/config/quotaschedule.go:36 |
| [`SyncedPrice`](types/SyncedPrice.md) | 0 | internal/config/prices.go:229 |
| [`TeamConfig`](types/TeamConfig.md) | 7 | internal/config/team.go:8 |
| [`TelegramBotConfig`](types/TelegramBotConfig.md) | 5 | internal/config/telegrambot.go:38 |
| [`TokenLimit`](types/TokenLimit.md) | 6 | internal/config/gatewaykey.go:55 |
| [`WaitBudgetFileConfig`](types/WaitBudgetFileConfig.md) | 4 | internal/config/config.go:1318 |
| [`WebhookConfig`](types/WebhookConfig.md) | 6 | internal/config/quotaschedule.go:46 |
| [`mcpControlsJSON`](types/mcpControlsJSON.md) | 4 | internal/config/config.go:672 |
| [`syncedLayer`](types/syncedLayer.md) | 0 | internal/config/prices.go:240 |

---
*All pages generated. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*

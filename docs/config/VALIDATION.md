# Config validation rules

`config.Load` decodes the config file and then calls `Config.Validate` before
returning. Every rule below fails the load with an error that names the field
(`config: <field> ...`) — nothing is silently clamped or ignored. The same
`Validate` methods run on save/import paths where a value can be written
(gateway-key policies, key groups).

This page is hand-written because it documents behaviour, not the struct
surface; the field lists and defaults are generated in the sibling pages.

## `Config.Validate`

Top-level rules:

| Field | Rule |
| --- | --- |
| `version` | Must equal `CurrentVersion` (currently `1`). |
| `listen` | Must be `host:port`; the host must be a loopback address (`127.0.0.1` or `::1`) — the router is local-only. |
| `data_dir` | Must not be empty. |
| `budget_usd` | Must not be negative (`0` = no global budget). |
| `responses.session_token_cap` | Must not be negative (`0` = counting only). |
| `a2a.retention_days`, `a2a.max_tasks_per_key` | Must not be negative (`0` = defaults: 7 days / 1,000 tasks). |

Cache:

| Field | Rule |
| --- | --- |
| `cache.semantic_threshold` | `0` means the default (0.85); any other value must be in `[0.85, 1.0]`. |
| `cache.redis_addr` | When set, must be `host:port`. |
| `cache.redis_db` | Must not be negative. |

Auto-router (`auto_router`):

| Field | Rule |
| --- | --- |
| `threshold` | Must be in `[0, 1]` (`0` = default 0.5). |
| `thresholds` | Each key must be a known virtual model (`auto`, `auto/fast`, `auto/cheap`, `auto/coding`, `auto/code`, `auto/reasoning`, `auto/rules`, `auto/score`, `auto/decide`); each value must be in `(0, 1]`. |
| `default_tier` | When set, must be a known tier (`coding`, `chat`, `reasoning`, `quick-qa`). |

Reasoning (`reasoning`):

| Field | Rule |
| --- | --- |
| `effort_budgets` | See [`EffortBudgetTable.Validate`](#effortbudgettablevalidate). |
| forced-effort policy | Validated by `ReasoningConfig.ValidateForcedEffort`: a bad rule fails at load, never at request time. |

Routing (`routing`) — a nil block means defaults and is always valid:

| Field | Rule |
| --- | --- |
| `global_strategy` | Empty (inherit / balanced) or a known strategy name. |
| `cooldown_mode` | `""` (default = hard), `hard` or `soft-demote`. |
| `require_capabilities` | Each name must be a capability the registry can record, and one that is actually configurable (`capability.Configurable`). |
| `chain_cooldown_modes` | No empty model keys; each value a known cooldown mode (`hard`, `soft-demote`). |
| `account_fallback_strategy` | `""` or one of `priority`, `fill-first`, `round-robin`, `p2c`, `random`, `least-used`, `cost-optimized`, `strict-random`, `weighted` (`expiry-first` is rejected: no per-key quota-expiry source exists). |
| `account_fallback_strategies` | No empty provider keys; each value a known account fallback strategy. |
| `sla` | `target_p95_ms > 0`; `max_error_rate` in `[0, 1]` (0 = zero-tolerance); `max_cost_per_1m_tokens >= 0` (0 = no cap); values must be finite. |
| `nadir.endpoint` | Empty or an absolute `http(s)` URL (after the engine's trim / trailing-`/v1` normalisation). |
| `nadir.timeout_ms` | `[0, 30000]` (0 = engine default). |
| `nadir.cooldown_ms` | Must not be negative (0 = 30,000 ms default). |
| `decider.backend` | `""` / `in-process`, `decider-url`, `decider-service`; the network backends require an absolute `http(s)` `decider.url`. |
| `deadline_budget_ms` | Must not be negative. |
| `max_attempts` | `0..200` (0 = engine default). |
| `max_providers_per_request`, `max_retries`, `retry_delay_ms`, `max_set_retries` | Must not be negative (0 = engine default). |
| `relay_handoff_threshold`, `relay_exhaustion_threshold` | Each in `[0, 1]`; the effective exhaustion threshold (default 0.95) must be above the effective handoff threshold (default 0.85). |
| `relay_ttl_ms`, `relay_max_messages` | Must not be negative. |
| `response_validation.min_content_length` | Must not be negative. |
| `quota_shares` | No empty provider/model keys; each share must be positive. |
| `pipeline_task_detection` | `""` or `auto`. |
| `pipeline_fallback` | `""` or `single-provider`. |
| `pipeline_max_reflection_loops`, `pipeline_skip_for_tokens_under` | Must not be negative. |
| `per_target_timeout_ms` | `-1` (disabled) or `>= 0`. |
| `media_timeouts_ms` | Keys must be `search`, `ocr`, `video` or `music`; each value in `[0, 1 h]`. |
| `predictive_ttft_ms`, `preferred_failover_after_ms` | Must not be negative. |
| `model_lockout` | `base_cooldown_ms`, `max_cooldown_ms`, `max_steps` must not be negative; every `error_codes` entry must be an HTTP status in `[100, 599]`. |
| `wait_budgets` | `max_wait_per_retry_ms`, `max_retries`, `total_budget_ms` must not be negative. |
| `context_reserve_tokens` | Must not be negative. |
| `context_fallback_models` | No empty entries. |
| `refusal_chains` | No empty model keys or empty provider ids; ids must be unique per model; a `group:` id must name a configured routing group. |
| `model_equivalents` | No empty model keys; equivalents must be non-empty, unique, and not list the model itself. |

Other top-level blocks:

| Block | Rule |
| --- | --- |
| `guardrails` | When any guardrail knob is set, `guardrails.Config.Validate` runs (external guardrails, disabled types, custom patterns); `response_guard_mode` is `""`, `redact`, `warn` or `block`; `agent_guard.mode` is `""`, `off`, `monitor`, `block` or `strict`. |
| `shortlist` | No empty or duplicate model ids. |
| `prices`, `provider_prices` | No empty model/provider keys; each price passes [`ModelPrice.Validate`](#modelpricevalidate). |
| `models_dev` | `url` (when set) must be an absolute `http(s)` URL with a host; `interval_minutes >= 0`; `timeout_seconds` in `[0, 120]` (0 = 15 s default). |
| `pools` | See [`PoolConfig.Validate`](#poolconfigvalidate). |
| gateway keys | Per-key traffic limits must not be negative (0 = unlimited on that axis); expiry may be in the past (an expired key is a valid state). Key policy fields follow [`KeyPolicy.Validate`](#keypolicyvalidate). |
| `webhooks` | Each kind must be known; each subscribed event must be a known webhook event. |
| `telegram_bot` | See [`TelegramBotConfig.Validate`](#telegrambotconfigvalidate). |
| `internal_budgets` | Ids must be unique; the scope must name its kind; provider/model/pool scopes require the matching entity id (a pool must exist); period is `daily`/`weekly`/`monthly`; limit type is `currency`/`tokens`/`requests`; the limit must be positive. |
| `teams` | `id`/`name` must be non-empty; `status` is `active` or `archived`; `max_budget_usd` (when set) must be positive, requires a `budget_duration`, and vice versa; duration is `1d`, `7d` or `30d`; every member must be an existing gateway key and may belong to only one team. |
| `arena_elo` | `interval_minutes` and `timeout_seconds` must not be negative. |

## `EffortBudgetTable.Validate`

A nil table is valid. For every wire format (`anthropic`, `gemini`, `vertex`):

- Each effort key must be a known, normalised effort level (`low`, `medium`,
  `high`, `minimal`, `xhigh`).
- `none` is rejected: it means "no reasoning", so it cannot carry a budget.
- Each budget must be `> 0`.

## `ModelPrice.Validate`

- Every configured price field (`input_usd_per_1m`, `output_usd_per_1m`,
  `cached_input_usd_per_1m`, `cache_write_5m_usd_per_1m`,
  `cache_write_1h_usd_per_1m`) must be finite and not negative.
- A zero price is valid: it means genuinely free.
- Every endpoint price must itself pass `Validate`.

## `TelegramBotConfig.Validate`

Only an enabled block is validated (a disabled block is exactly "off"):

- `webhook_secret` must not be empty.
- `bot_token` must be a well-formed Telegram Bot API token.
- `model` must not be empty.
- `bot_api_base_url`, when overridden, must be an absolute `http(s)` URL.

## `PoolConfig.Validate`

- `expected_rps`, `expected_latency_ms` must not be negative.
- `max_idle_per_host` must be in `[0, 1000]` (0 = derive).
- `min_conns`, `max_conns` must not be negative.
- When both are set, `max_conns` must not be below `min_conns`.

## `KeyPolicy.Validate`

`KeyPolicy` is the enforceable per-key policy bundle (`GatewayKey.PolicyOf` /
`ApplyPolicy`), validated at write time (create / update / import), never at
request time:

- Every `ip_allowlist` / `ip_blocklist` entry must be an IP or CIDR.
- `model_access_mode` must be `""`, `all` or `restricted`.
- No policy list may contain an empty entry.
- A `forced_model` must not be blocklisted, and under `restricted` it must be
  in `allowed_models`.

## `KeyGroup.Validate`

`KeyGroup` records are the derived `key_groups` view (`KeyGroups()` /
`SetKeyGroups()`), validated when the set is written:

- `id` and `name` must not be empty.
- Every rule's `effect` must be `allow` or `deny`.
- Every rule's `pattern` must not be empty.
- Id uniqueness is the set's job (`SetKeyGroups`), not the record's.
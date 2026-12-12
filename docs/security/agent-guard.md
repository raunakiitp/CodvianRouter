# Agent guard — client classification (the client-guardrail family)

The agent guard classifies the **calling client** from its request
headers and applies one of four operator-selected modes. It extends the
original pattern-based agent guard in `internal/guardrails/agentguard.go`;
there is one guard, not two.

## What it reads

| Source | Detail |
|---|---|
| `User-Agent` | split into product tokens (each `product/version` → `product`) |
| `X-Codvian-App` | the app identity header — the strongest signal |
| `X-Sdk-Name`, `X-Client-Name`, `X-Api-Client`, `X-App-Name`, `X-Application` | SDK/client identity headers |

Matching is **exact, case-insensitive token equality** against two
checked-in lists — never a substring or regex pattern — so an ordinary
client is never misclassified. A client that matches neither list is
**unidentified**; it is never silently treated as official.

## The four modes

Configured under `guardrails.agent_guard.mode`. Default is **off**.

| Mode | Official | Known third-party | Unidentified |
|---|---|---|---|
| `off` | pass (no classification at all — no header is read) | pass | pass |
| `monitor` | pass, logged | pass, **logged/recorded** | pass |
| `block` | pass | **refused 403** | pass |
| `strict` | pass | **refused 403** | **refused 403** |

A refusal is HTTP 403 with the stable policy-refusal code (`-32001`) and
a **typed reason** the client can branch on:

- `agent_guard_third_party_client` — a known third-party agent client.
- `agent_guard_unidentified_client` — an unidentified client (strict).
- `agent_guard_pattern_match` — an operator substring pattern matched.

An empty `User-Agent` is never refused in `block` mode (the original
guard's rule). Every refusal is recorded in the guardrail audit log with
its classification and mode (surfaced by `GET /dashboard/audit` as a
`SecurityRefusals` label, e.g. `agent-guard/third_party/block`); the raw
header value is never recorded.

## The official-client list

`internal/guardrails/agentguard.go` ships an **explicit** allowlist of
this product's own client identifiers (`defaultOfficialClients`):

```
codvian, codvian-router, codvian-cli, codvian-tray,
codvian-desktop, codvian-vscode, codvian-sdk, codvian-agent
```

The list is explicit and reviewable on purpose: it is an allowlist, so
the classifier can only call a client "official" when a header token
exactly equals one of these. There is no fuzzy rule that could promote an
unrelated client. Operators may replace it via
`guardrails.agent_guard.official_clients`.

The known third-party list (`defaultThirdPartyClients`) is the same
client families the setup/launch surfaces already name (for example
`cursor`, `claude`, `aider`, `cline`, `codex`, `goose`, `continue`). It is
also exact-match and operator-overridable via
`guardrails.agent_guard.third_party_clients`.

## Configuration

```jsonc
{
  "guardrails": {
    "agent_guard": {
      "mode": "block",                       // off | monitor | block | strict
      "patterns": ["some-operator-substring"], // optional legacy substring list
      "official_clients": ["codvian-cli"],     // optional; defaults to the checked-in list
      "third_party_clients": ["cursor"]        // optional; defaults to the checked-in list
    }
  }
}
```

The mode is read from the **live config on every request** (no restart
needed), and a trusted server-side hook
(`server.WithAgentGuardModeOverride`) may pin the mode for a single
request. A client's own headers can never change the mode — a request
that sends an `off`-looking mode header is still classified and refused
as usual.

## Honesty: this is observation, not access control

**Every header this guard reads is supplied by the caller and is
therefore forgeable.** A determined client can present an
official-looking `User-Agent` or `X-Codvian-App` and be classified
official. The agent guard is therefore **observation and deterrence, not
access control**:

- It is a policy signal for an **honest client population** — it lets an
  operator see which clients are calling and discourage known
  third-party agents from pointing at their gateway.
- Client identity is **not authentication**. It never grants access, and
  it must never be used as the only thing standing between a caller and a
  protected resource. Gateway-key auth (and the route-guard tiers) remain
  the actual access control.
- The `monitor` mode exists precisely so an operator can measure the real
  client mix before turning on `block`/`strict`, and the counts are
  honest: zero until a match actually happens.

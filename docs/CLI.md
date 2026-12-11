# Codvian Router CLI

`codvian-router` is one binary: a local-first LLM gateway plus the CLI that
manages it. This page documents every command, every flag and a worked
example for each — generated from the binary's own `--help`/`usage()` output.

A test (`TestCLIDocsUsageDrift` in `cmd/codvian-router/a10_l6c_cli_docs_test.go`)
parses the command list from **both** `usage()`/`--help` and this file and
**fails the build when they disagree**, so this page cannot silently drift
from the binary.

```
codvian-router [GLOBAL FLAGS] <command> [ARGS] [FLAGS]
```

Run `codvian-router --help` for the same list at the terminal, and
`codvian-router help` to print it and exit 0.

## Global flags

These are accepted before or after the subcommand. A flag a subcommand does
not use is still parsed globally (the parser refuses any unknown `--flag`
with exit code 2).

| Flag | Meaning |
|---|---|
| `--config PATH` | config file (default `~/.config/codvian-router/config.json`) |
| `--port PORT` | listen port for `serve` (binds `127.0.0.1` only) |
| `--listen ADDR` | explicit `host:port` for `serve` (`127.0.0.1`, `::1`, or `0.0.0.0`); a runtime override, never written to the config |
| `--model MODEL` | model for `eval` |
| `--key-file PATH` | write `init`'s once-only gateway key to `PATH` (0600) instead of stdout |
| `--endpoint E` | catalog surface for `provider add-catalog` |
| `--variant V` | catalog surface variant for `provider add-catalog` (e.g. `alt-header`, `api-key`) |
| `--base-url URL` | base-URL override for `provider add-catalog` |
| `--name NAME` | display name for `provider add` |
| `--provider ID` | catalog provider id for `configure` |
| `--api-key KEY` | provider key for `configure` (prefer `--api-key-env`) |
| `--api-key-env VAR` | read the `configure` provider key from environment variable `VAR` |
| `--confirm PHRASE` | typed-confirmation phrase for a destructive action (`db import` takes `IMPORT`) |
| `--remote HOST[:PORT]` / `--host` | target a remote gateway for `status`/`stop`/`restart`/`logs`/`health` and the `mcp` control commands |
| `--key KEY` | gateway key for remote lifecycle actions and the gateway-facing verbs — prefer `CODVIAN_ROUTER_GATEWAY_KEY` |
| `--json` | machine-readable output for the commands that support it (`clients`) |
| `--low-end` | low-end GC profile for `serve` |
| `--headless` | `serve` as a pure API process (no dashboard) |
| `--wizard` | `init --wizard` first-run walkthrough |
| `--pprof [ADDR]` | `serve`: net/http/pprof listener (default `127.0.0.1:6060`) |
| `--lines N` / `--follow` | `logs`: last N lines (`0` = whole file) / keep printing |
| `--tag TAG` / `--check` / `--yes` | `update`: install TAG / only report / skip the prompt |
| `--dir` / `--repo` / `--key` / `--image` / `--skip-image` / `--skip-attestation` / `--require-attestation` / `--download-base-url` | `release verify` inputs |
| `--dry-run` / `--revert` / `--rollback` | `setup`: print planned changes / undo the last change |
| `--scopes LIST` | `keys add`: comma-separated scopes (default `chat,models`) |
| `--budget USD` | `keys add`: the new key's own spend cap |
| `--limit` / `--daily` / `--weekly` / `--monthly` / `--warning` / `--reset-interval` / `--reset-time` / `--unpriced-policy` | `budgets` limits |
| `--out PATH` | `db export` output path |
| `--out-dir` / `--web-json` / `--models-dev-url` / `--skip-reachability` / `--concurrency` / `--probe-timeout` / `--triage-summary` | `catalog audit` inputs |
| `--feedback-db` / `--cutoff` | `eval-feedback` inputs |
| `--mcp-tool-allow` / `--mcp-tool-deny` / `--mcp-max-tools` / `--mcp-compress-descriptions` / `--mcp-scope-filter-list` | MCP cardinality and compression controls |

## Gateway-facing verbs

Several verbs do **not** run offline: they call the running gateway's own HTTP
API, so they need a gateway on the configured port (or `--remote HOST[:PORT]`)
**and** a gateway key from `--key` or `CODVIAN_ROUTER_GATEWAY_KEY`. With no
gateway reachable they exit non-zero naming `codvian-router serve`; a bad key
is refused by the gateway (exit 1). These are: `keys` (`entrypoint: list`, `add`,
`rotate`, `revoke`), `budgets` (`show`, `set-calendar`, `set-rolling`), `models`
(and `models health`), `cache` (`stats`, `flush`), `db export`, `orgs`,
`guardrails`, `webhooks`, `strategies`, `provider login`, and the `mcp` control
commands (`mcp status`, `mcp enable`, `mcp disable`, `mcp restart`).

`cache stats` and `keys list` are auth-exempt reads; every mutating verb needs
the key.

Everything else (below) runs locally.

## Server and lifecycle

### serve

```
codvian-router [--config PATH] [--port PORT] serve [--headless] [--listen ADDR] [--low-end] [--pprof [ADDR]]
```

Start the router (the default command: a bare `codvian-router` runs it). It binds
`127.0.0.1` only and auth is always on — clients send a gateway key as
`Authorization: Bearer <key>`. `--headless` runs it as a pure API process (no
dashboard server) and refuses to start without a gateway key.

```bash
./codvian-router serve
./codvian-router --port 20129 --headless serve
```

### init

```
codvian-router [--config PATH] init [--key-file PATH]
```

Create the config file plus a first gateway key, printed **once**. `--key-file
PATH` writes the once-only key to a `0600` file instead of stdout, so it never
lands in shell history.

```bash
./codvian-router init --key-file ./gateway.key
```

### wizard

```
codvian-router [--config PATH] wizard
```

Same as `init --wizard`: a guided first run (provider → key → model → a real
test call), every step skippable.

### run

```
codvian-router [--config PATH] run <cli> --model MODEL [-- args...]
```

Launch a local CLI (e.g. `codex`) with the router as its base URL and a fresh
gateway key. It starts a headless gateway when none is running. `run` reads the
gateway key from `CODVIAN_ROUTER_API_KEY` only when a gateway is already
running; otherwise it starts its own headless gateway with a fresh ephemeral
key and revokes it on exit.

```bash
./codvian-router run codex --model gpt-4o-mini
```

### keygen

```
codvian-router keygen
```

Print a fresh gateway key that is **not stored anywhere** (raw key on stdout,
note on stderr). Useful to mint a key to paste into another tool.

```bash
./codvian-router keygen
```

### eval

```
codvian-router [--config PATH] [--model MODEL] eval
```

Smoke-eval the live engine against a model.

```bash
./codvian-router --model gpt-4o-mini eval
```

### eval replay

```
codvian-router [--config PATH] [--eval-store PATH] eval replay --suite SUITE [--out PATH]
```

Replay a named eval suite over the **recorded run history** — the same store
the per-model scorecard reads — without dialling any provider. Prints one row
per recorded run (model, status, pass rate) and checks the replay contract:
every replayed row must reproduce its run's recorded score exactly; a
mismatch names the run and exits 1. `--out PATH` writes the scorecard
artifact in the same JSON shape as the nightly eval scorecard (plus per-run
provenance).

```bash
./codvian-router eval replay --suite coding --out scorecard-coding.json
```

### eval compare

```
codvian-router [--config PATH] [--eval-store PATH] eval compare --a CONFIG_A --b CONFIG_B --suite SUITE
```

A/B compare, reusing the scorecard: for one suite over the **same recorded
set**, print the per-suite, per-model and per-case pass rates for
configuration A and configuration B (the labels recorded runs are tagged
with — a schedule tags its runs via its `config` field) plus the A-minus-B
delta. A side with no recorded runs is printed as `no data` (and its delta
as `unknown`), never as 0%.

```bash
./codvian-router eval compare --a config-a --b config-b --suite reasoning-logic
```

### eval-feedback

```
codvian-router [--config PATH] eval-feedback [--feedback-db PATH] [--cutoff RFC3339]
```

A/B the calibrated feedback heuristic against a no-feedback baseline on recorded
local traffic. `--feedback-db` points at the feedback store (default
`<data-dir>/feedback.db`); `--cutoff` sets the train/test split time (default
the 70/30 split by count).

```bash
./codvian-router eval-feedback --cutoff 2026-12-01T00:00:00Z
```

### validate

```
codvian-router [--config PATH] validate
```

Validate the config file's schema without starting anything. Exit 0 (naming the
file) on success, non-zero with a clear error on a missing/invalid config.

```bash
./codvian-router validate
```

### tray

```
codvian-router [--config PATH] [--port PORT] tray
```

Run the gateway as a supervised child process. `tray` is a **bare supervisor
with no tray icon**: it does not draw a system-tray/GUI menu and never prints a
secret. It restarts the child once if it exits unexpectedly, then reports
honestly and exits non-zero; it runs in the foreground until `Ctrl-C`
(SIGINT/SIGTERM), which stops the child. The name is historical.

```bash
./codvian-router tray
```

### desktop

```
codvian-router [--config PATH] [--port PORT] desktop
```

The desktop app: a thin wrapper around this single binary. It starts the
gateway as a supervised child (the same supervisor `tray` uses — restart-once
on an unexpected exit, PID file, `stop`-command compatible), waits for
`GET /healthz` to answer 200, then opens `http://127.0.0.1:PORT/dashboard`
in the default browser and stays in the foreground until `Ctrl-C`. It never
handles a secret. Builds with `-tags tray` additionally draw a system-tray
menu (Status / Auto-restart / Health, then Start / Stop / Open Dashboard /
Quit) on Windows; see [docs/DESKTOP.md](DESKTOP.md).

```bash
./codvian-router desktop
```

### doctor

```
codvian-router [--config PATH] doctor
```

Check config, keys, providers, ports and the dashboard, and report what is
wrong. The second command worth knowing after the wizard.

```bash
./codvian-router doctor
```

### configure

```
codvian-router [--config PATH] configure [--provider ID --api-key KEY | --provider ID --api-key-env VAR]
```

First-run setup, interactive or non-interactive. Prefer `--api-key-env` over
`--api-key`: a key on the command line lands in shell history.

```bash
./codvian-router configure --provider openai --api-key-env OPENAI_API_KEY
```

### setup

```
codvian-router [--config PATH] setup [agent] [--model M] [--endpoint E] [--dry-run] [--revert|--rollback]
```

One-command guided setup for an AI coding agent (default `codvian`). 43 agent
aliases are supported — the 13 built-ins (`codvian`, `claude`, `continue`,
`codex`, `opencode`, `cursor`, `cline`, `aider`, `gemini`, `qwen`, `goose`,
`roo`, `kilo`) plus 30 registered aliases (`zcode`, `forge`/`forgecode`,
`jcode`, `codewhale`/`deepseek-tui`, `droid`, `smelt`, `grok-build`, `crush`,
`openclaude`, `zed`, `whycodes`, `pi`, `hermes`/`hermes-agent`, `openclaw`,
`interpreter`, `omp`, `prime-agent`, `copilot`/`github-copilot`/`copilot-cli`,
`letta`, `5dive`/`fivedive`, `antigravity`/`agy`, `warp`/`warp-terminal`). An
unknown agent exits non-zero and prints the full list. `--dry-run` only prints
the planned changes; `--revert` / `--rollback` undoes the last change.

```bash
./codvian-router setup claude
./codvian-router setup zed --dry-run
```

Dedicated per-client commands also exist: `codvian setup-<client>`
for 17 supported external clients (`setup-claude`, `setup-continue`,
`setup-codex`, `setup-opencode`, `setup-cursor`, `setup-cline`,
`setup-aider`, `setup-gemini`, `setup-qwen`, `setup-goose`,
`setup-roo`, `setup-kilo`, `setup-zcode`, `setup-forge`,
`setup-jcode`, `setup-codewhale`, `setup-droid`). Each writes that
client's real router configuration (base URL and key) through the same
config manager, accepts `--model`, `--endpoint`, `--api-key`,
`--api-key-env`, `--client-config PATH` and `--dry-run`, and prints
the exact verification command. `codvian setup --help` lists them.
Clients whose manager keeps the key outside its config file say so
instead of implying the file carries it.

### completion bash

```
codvian-router [--config PATH] completion bash
```

Emit a working bash completion script for the real current verb list.
Source it (`source <(codvian completion bash)`) or install it into your
bash completion directory. `completion zsh` and `completion fish` emit
the same surface for those shells; an unknown shell exits 2 naming the
supported shells.

### completion zsh

```
codvian-router [--config PATH] completion zsh
```

Emit a working zsh completion script (`#compdef codvian` plus a
`compdef` registration so sourcing it works without installing into
fpath). Completes the real verb list the bash script does.

### completion fish

```
codvian-router [--config PATH] completion fish
```

Emit a working fish completion script (`complete -c codvian …`, one
line per real verb). Install it into
`~/.config/fish/completions/codvian.fish`.

### repl

```
codvian-router [--config PATH] repl
```

Interactive prompt that accepts exactly the same commands as the CLI —
every line is dispatched through the same entry the command line uses,
so `provider list` in the repl behaves identically to `provider list`
in a shell. `help` lists the top-level verbs, `exit`/`quit`/EOF
leaves the repl, and the repl prints each command's exit code.

### tui

```
codvian-router [--config PATH] tui
```

Terminal UI rendering LIVE data from the running gateway: the provider
feed (GET /api/providers), the liveness probe (GET /healthz), the
recent redacted server log lines (GET /api/logs — admin scope, supply
the operator key via CODVIAN_ROUTER_GATEWAY_KEY or
CODVIAN_ROUTER_API_KEY) and the route trace of the most recent request
(GET /dashboard/trace). With a terminal it refreshes every 2 seconds
until Ctrl-C; without one (piped/redirected stdin) it renders a single
snapshot and exits. `tui --help` works without a terminal.

### api list

```
codvian-router [--config PATH] api list
```

List the generated per-endpoint gateway wrappers: one wrapper per live
route, generated from the single route table in
`internal/server/guard.go` (regenerate with
`go run ./internal/cli/gen_api_wrappers`). The gate test
`TestApiWrappersCoverRoutes` asserts every live route has a wrapper
and no wrapper exists for a route that does not exist.

### api call

```
codvian-router [--config PATH] api list|call <WRAPPER> [--arg NAME=VALUE]... [--data JSON]
```

Call one generated wrapper against the running gateway. Accept the
wrapper method name (see `api list`) or its `METHOD PATH` route key;
`--arg NAME=VALUE` fills a path parameter, `--data JSON` sends a JSON
body. The HTTP status and body print as the gateway answered.

### launch

```
codvian-router [--config PATH] launch TOOLNAME [--model MODEL] [--ttl DURATION] [-- args...]
```

Start one of the 19 coding tools wired through the router gateway.
launch resolves the tool's binary on PATH, mints a SHORT-LIVED
SESSION TOKEN per launch (a real gateway key with an explicit expiry
the gateway enforces — default 1h, `--ttl` overrides), starts a
headless gateway when none is running, and runs the tool with the
router as its base URL under the OpenAI, Anthropic, Gemini-native and
CODVIAN variable names. When the tool exits, the session token is
revoked (and a gateway launch started is stopped). Reusing an already
running gateway mints the token on the live process via
POST /admin/keys, which needs an admin key in
CODVIAN_ROUTER_GATEWAY_KEY. Tool families: `anthropic` (claude),
`gemini` (gemini), `openai` (the other 17); the launch-smoke tests
prove one tool per family starts through the gateway and receives a
routed session.

### gateway status

```
codvian-router gateway status|keep|stop
```

Report whether the gateway is running: the supervisor PID file
(`<config-dir>/router.pid`) plus GET /healthz. Exit 0 when running.

### gateway keep

```
codvian-router gateway status|keep|stop
```

Keep the gateway running in the foreground: the same tray supervisor
`codvian tray` uses (restart on an unexpected child exit), without any
GUI. Ctrl-C stops the child and exits.

### gateway stop

```
codvian-router gateway status|keep|stop
```

Stop the running gateway: signal the supervisor recorded in the PID
file, or fall back to POST /admin/shutdown with the operator key.
Without either it refuses honestly.

### service install

```
codvian-router [--config PATH] service install
```

Install the gateway as a boot-start service: a systemd user unit on Linux
(`WantedBy=default.target`; enable lingering for a boot start without login) or
a launchd agent on macOS (`RunAtLoad` + `KeepAlive`). The service starts the
`tray` supervisor. **Not implemented on Windows** — it fails with an explicit
error.

```bash
./codvian-router service install
```

### service uninstall

```
codvian-router [--config PATH] service uninstall
```

Remove the unit/agent. It refuses when the service is not installed.

```bash
./codvian-router service uninstall
```

### service status

```
codvian-router [--config PATH] service status
```

Report whether the service is installed and running.

```bash
./codvian-router service status
```

## Process control

### status

```
codvian-router [--config PATH] [--port PORT] [--remote HOST[:PORT]] status
```

Show the gateway. Locally: the supervised pid from `<config-dir>/router.pid`
plus `GET /healthz` (exit 0 when running). With `--remote`: `GET /healthz` on
that gateway (an unauthenticated probe).

```bash
./codvian-router status
./codvian-router --remote 10.0.0.5:20128 status
```

### stop

```
codvian-router [--config PATH] [--port PORT] [--remote HOST[:PORT]] stop
```

Stop the gateway. Locally: signals the `tray` supervisor first so the child
stops gracefully. Remotely: `POST /admin/shutdown` with the gateway key.

```bash
./codvian-router stop
```

### restart

```
codvian-router [--config PATH] [--port PORT] [--remote HOST[:PORT]] restart
```

Restart the gateway. Locally: stop, then start a detached supervised gateway
(output to `<config-dir>/router.log`). Remotely: `POST /admin/restart` with the
gateway key.

```bash
./codvian-router restart
```

### logs

```
codvian-router [--config PATH] [--remote HOST[:PORT]] logs [--lines N] [--follow]
```

Show the gateway log. Locally `<config-dir>/router.log` (written only when the
gateway was started by `restart`/`update`; a gateway started by hand logs to its
terminal); `--lines N` shows the last N lines (`0` = whole file). Remotely
`GET /api/logs` with the gateway key (`--follow` is local-only).

```bash
./codvian-router logs --lines 100 --follow
```

### health

```
codvian-router [--config PATH] [--port PORT] [--remote HOST[:PORT]] health
```

Probe `GET /healthz` (exit 0 on 200; with `--remote`, on that gateway).

```bash
./codvian-router health
```

### update

```
codvian-router [--config PATH] update [--tag TAG] [--check] [--yes]
```

Self-update from the latest GitHub release: cosign signature (when cosign is
installed) + SHA-256 against `checksums.txt`, then an atomic binary swap; stops
and restarts the supervised gateway when it is running. `--check` only reports,
`--yes` skips the prompt.

```bash
./codvian-router update --check
```

## Catalog

### catalog list

```
codvian-router catalog list
```

Print the compiled-in provider catalog (id, name, category, whether a base URL
is known, verification tier) — **offline, no network, no config needed**. The
entries are starting points, not promises: nothing routes until you add the
provider with your own key.

```bash
./codvian-router catalog list
```

### catalog audit

```
codvian-router catalog audit [--out-dir DIR] [--web-json PATH] [--models-dev-url URL] [--skip-reachability] [--concurrency N] [--probe-timeout SEC] [--triage-summary PATH]
```

Audit the catalog against the live models.dev catalog and the network
reachability of each base URL and website. It only reports — it never edits the
catalog — writing `docs/catalog-audit-<date>.json`/`.md` plus the dashboard JSON
(`web/catalog-audit.json`). `--skip-reachability` runs it offline.

```bash
./codvian-router catalog audit --skip-reachability --out-dir /tmp/catalog
```

## Providers

### provider list

```
codvian-router [--config PATH] provider list
```

List configured providers.

```bash
./codvian-router provider list
```

### provider add

```
codvian-router [--config PATH] provider add <base-url> <api-key> [--name NAME]
```

Add an OpenAI-compatible provider with your own key and an explicit base URL.
The router tests the key against the provider when you add it.

```bash
./codvian-router provider add https://api.openai.com/v1 "$OPENAI_API_KEY" --name openai
```

### provider add-catalog

```
codvian-router [--config PATH] provider add-catalog <catalog-id> <api-key> [--endpoint E] [--variant V] [--base-url URL]
```

Add a provider by catalog id: the router fills the base URL and auth from the
catalog entry and live-tests the key. `--endpoint`/`--variant` pick a catalog
surface; `--base-url` overrides the URL (proxy, mirror, mock).

```bash
./codvian-router provider add-catalog openai "$OPENAI_API_KEY"
```

### provider login

```
codvian-router [--config PATH] [--port PORT] provider login <catalog-id> [redirect-uri]
```

Account login through the running gateway (gateway-facing): `openrouter` (OAuth
PKCE, key live-tested and stored encrypted) plus every catalog OAuth provider
with an interactive flow (code or device). A provider with no login flow is
refused honestly, naming it.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" provider login openrouter
```

### provider remove

```
codvian-router [--config PATH] provider remove <provider-id>
```

Delete a configured provider (persisted to the config file).

```bash
./codvian-router provider remove openai
```

## Gateway keys (gateway-facing)

### keys list

```
codvian-router [--config PATH] [--port PORT] [--remote HOST[:PORT]] keys list
```

List gateway keys: id, name, scopes, created, budget and a masked fingerprint —
never the secret. Auth-exempt read (`GET /dashboard/keys`).

```bash
./codvian-router keys list
```

### keys add

```
codvian-router [--config PATH] [--remote HOST[:PORT]] keys add <name> [--scopes LIST] [--budget USD] [--key-file PATH]
```

Mint one gateway key (`POST /admin/keys`). The raw key is shown **once** — on
stdout, or written to `--key-file` at 0600.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" keys add ci --scopes chat,models --key-file ./ci.key
```


```
codvian-router [--config PATH] [--remote HOST[:PORT]] keys rotate <id> [--key-file PATH]
```

Regenerate one gateway key (`POST /admin/keys/{id}/rotate`). The old key stops
working; the new one is shown once.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" keys rotate gk_1 --key-file ./new.key
```

### keys rotate

```
codvian-router [--config PATH] [--remote HOST[:PORT]] keys rotate <id> [--key-file PATH]
```

Regenerate one gateway key (`POST /admin/keys/{id}/rotate`). The old key stops
working; the new one is shown once.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" keys rotate gk_1 --key-file ./new.key
```

### keys revoke

```
codvian-router [--config PATH] [--remote HOST[:PORT]] keys revoke <id>
```

Permanently revoke one gateway key (`DELETE /admin/keys/{id}`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" keys revoke gk_1
```

## Budgets (gateway-facing)

### budgets show

```
codvian-router [--config PATH] [--remote HOST[:PORT]] budgets show <key-id>
```

A key's budget state and spend vs budget (`GET /api/usage/budget`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" budgets show gk_1
```

### budgets set-calendar

```
codvian-router [--config PATH] [--remote HOST[:PORT]] budgets set-calendar <key-id> [--limit USD] [--daily USD] [--weekly USD] [--monthly USD] [--warning F] [--reset-interval RI] [--reset-time HH:MM]
```

Set a key's calendar budget (`POST /api/usage/budget`) — the same enforcement
path the API uses.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" budgets set-calendar gk_1 --daily 5 --monthly 50 --warning 0.8
```

### budgets set-rolling

```
codvian-router [--config PATH] [--remote HOST[:PORT]] budgets set-rolling <key-id> --limit USD [--unpriced-policy P]
```

Set a key's rolling 5-hour USD cap (`POST /dashboard/key-budgets`). `--limit` is
required; `--unpriced-policy` is `fail_closed` or `count_as_zero`.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" budgets set-rolling gk_1 --limit 3 --unpriced-policy count_as_zero
```

## Models and cache (gateway-facing)

### models

```
codvian-router [--config PATH] [--remote HOST[:PORT]] models
```

List the gateway's models (`GET /v1/models`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" models
```

### models health

```
codvian-router [--config PATH] [--remote HOST[:PORT]] models health
```

Per-model health (`GET /v1/models/health`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" models health
```

### cache stats

```
codvian-router [--config PATH] [--remote HOST[:PORT]] cache stats
```

Cache analytics (`GET /api/cache/stats`, auth-exempt).

```bash
./codvian-router cache stats
```

### cache flush

```
codvian-router [--config PATH] [--remote HOST[:PORT]] cache flush
```

Flush every cache layer (`DELETE /api/cache`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" cache flush
```

## Database

### db export

```
codvian-router [--config PATH] [--remote HOST[:PORT]] db export [--out PATH]
```

Export the config + usage history (`POST /admin/db/export`, gateway-facing) to a
file — the inverse of `db import`. Default output is
`codvian-router-db-export-<timestamp>.json` in the current directory.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" db export --out ./usage.json
```

### db import

```
codvian-router [--config PATH] db import <export-file> [--confirm IMPORT]
```

**Local** (no gateway): merge an export file's usage history into the ledger. It
never resets the ledger. Without `--confirm IMPORT` it prompts for the phrase.

```bash
./codvian-router db import ./usage.json --confirm IMPORT
```

## Orgs and teams (gateway-facing)

### orgs list

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs list
```

List orgs, teams and key bindings (`GET /api/org`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs list
```

### orgs create

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs create <org-id> <name> [--budget USD]
```

Create an org (`POST /api/org`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs create acme Acme --budget 100
```

### orgs team-create

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs team-create <team-id> <org-id> <name> [--budget USD]
```

Create a team under an org (`POST /api/org/teams`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs team-create core acme Core
```

### orgs bind

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs bind <team-id> <key-id>
```

Bind a gateway key to a team (`POST /api/org/teams/{id}/bind`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs bind core gk_1
```

### orgs unbind

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs unbind <team-id> <key-id>
```

Unbind a key from a team (`POST /api/org/teams/{id}/unbind`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs unbind core gk_1
```

### orgs role-set

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs role-set <team-id> <member> <role>
```

Set a member's role on a team (`POST /api/org/teams/{id}/roles`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs role-set core alice admin
```

### orgs role-list

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs role-list <team-id>
```

List a team's roles (`GET /api/org/teams/{id}/roles`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs role-list core
```

### orgs audit

```
codvian-router [--config PATH] [--remote HOST[:PORT]] orgs audit [limit]
```

Show the org audit-log tail (`GET /api/org/audit`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" orgs audit 50
```

## Guardrails (gateway-facing)

### guardrails status

```
codvian-router [--config PATH] [--remote HOST[:PORT]] guardrails status
```

Show the guardrail status (`GET /dashboard/guardrails`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" guardrails status
```

### guardrails enable

```
codvian-router [--config PATH] [--remote HOST[:PORT]] guardrails enable <name>
```

Enable a built-in guardrail: `pii`, `secret` or `injection`
(`POST /dashboard/guardrails`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" guardrails enable pii
```

### guardrails disable

```
codvian-router [--config PATH] [--remote HOST[:PORT]] guardrails disable <name>
```

Disable a built-in guardrail (`pii`/`secret`); the `injection` guard can never
be disabled.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" guardrails disable secret
```

## Webhooks (gateway-facing)

### webhooks list

```
codvian-router [--config PATH] [--remote HOST[:PORT]] webhooks list
```

List webhook subscriptions (`GET /api/webhooks`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" webhooks list
```

### webhooks add

```
codvian-router [--config PATH] [--remote HOST[:PORT]] webhooks add <url> <events> [secret] [kind]
```

Add a webhook subscription (`POST /api/webhooks`). `events` is a comma-separated
event list.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" webhooks add https://hooks.example/x quota.exceeded
```

### webhooks remove

```
codvian-router [--config PATH] [--remote HOST[:PORT]] webhooks remove <id>
```

Remove a webhook subscription (`DELETE /api/webhooks/{id}`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" webhooks remove wh_1
```

## Strategies (gateway-facing)

### strategies list

```
codvian-router [--config PATH] [--remote HOST[:PORT]] strategies list
```

List routing strategies plus the live routing feed (`GET /dashboard/strategies`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" strategies list
```

### strategies set

```
codvian-router [--config PATH] [--remote HOST[:PORT]] strategies set <name>
```

Set the global routing strategy (`POST /dashboard/strategies`).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" strategies set cheapest
```

## MCP

### mcp

```
codvian-router [--config PATH] mcp
```

Run the MCP server on stdio (tools: `router_status`, `provider_list`,
`model_list`). **Local** — no gateway needed. Note that `codvian-router mcp
<action>` (below) is the *gateway-facing* control surface, a different thing.

```bash
./codvian-router mcp
```

### mcp status

```
codvian-router [--config PATH] [--remote HOST[:PORT]] mcp status
```

Show MCP remote-transport toggles and live session counts
(`GET /api/mcp/status`, gateway-facing).

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" mcp status
```

### mcp enable

```
codvian-router [--config PATH] [--remote HOST[:PORT]] mcp enable <transport>
```

Enable one MCP remote transport (`sse` or `streamable`). Gateway-facing: needs
`--key` or `CODVIAN_ROUTER_GATEWAY_KEY`.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" mcp enable sse
```

### mcp disable

```
codvian-router [--config PATH] [--remote HOST[:PORT]] mcp disable <transport>
```

Disable one MCP remote transport (`sse` or `streamable`). Gateway-facing.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" mcp disable sse
```

### mcp restart

```
codvian-router [--config PATH] [--remote HOST[:PORT]] mcp restart
```

Tear down all live MCP SSE/Streamable-HTTP sessions (`POST /api/mcp/restart`).
Gateway-facing.

```bash
./codvian-router --key "$CODVIAN_ROUTER_GATEWAY_KEY" mcp restart
```

## Release and integrity

### verify-release

```
codvian-router verify-release [DIR]
```

Verify the files in `DIR` against its `checksums.txt` (integrity only — the
cosign signature is checked by `scripts/verify-release.sh`, see
`docs/RELEASE-SIGNING.md`). Local; no config needed.

```bash
./codvian-router verify-release ./dist
```

### release verify

```
codvian-router release verify <tag> [--dir DIR] [--key PUBKEY] [--skip-image] [--skip-attestation] [--require-attestation] [--download-base-url URL]
```

Verify a published release: download + cosign signature over `checksums.txt` and
SBOMs + SHA-256 + SBOM shape + provenance attestation + Docker image signature.
Exits non-zero naming the artifact on any failure (see
`docs/RELEASE-CHECKLIST.md`). Local; no config needed.

```bash
./codvian-router release verify v1.0.0 --skip-image
```

## Clients and meta

### clients

```
codvian-router clients [--json]
```

Print the client compatibility matrix (dialect, endpoint, credential, evidence).
`--json` gives machine-readable output.

```bash
./codvian-router clients --json
```

### help

```
codvian-router help
```

Print the usage text and exit 0 (`-h`/`--help` do the same).

```bash
./codvian-router help
```

### version

```
codvian-router version
```

Print the version and exit 0 (`-v`/`--version` do the same).

```bash
./codvian-router version
```

## Exit codes

- `0` — success.
- `1` — a command ran and failed (bad config, gateway unreachable, gateway
  refused the key, unexpected child exit, …).
- `2` — a usage error: unknown flag, unknown/absent subcommand or action, or a
  malformed argument.

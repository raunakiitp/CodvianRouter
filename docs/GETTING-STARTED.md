# Getting started

> Everything in this guide was verified against a real local build of the
> single binary: `init`, `validate`, `serve`, `provider add`,
> `provider add-catalog`, `catalog list`, `doctor`, `health`, `status`,
> the first routed `/v1/chat/completions` request, and the dashboard login
> flow. Commands are shown exactly as run.

**Docs in this set:**

| Doc | What it covers |
| --- | --- |
| [Getting started](GETTING-STARTED.md) (this file) | Install, first run, first provider, first request, dashboard |
| [Deployment](DEPLOYMENT.md) | Services, Docker, reverse proxy, environment variables, data and backups, upgrades |
| [Dashboard](DASHBOARD.md) | Every dashboard view, login and sessions, operators and roles |
| [Install](INSTALL.md) | Deeper install/verify/troubleshoot detail |
| [CLI](CLI.md) | Every command, flag and example (drift-tested against `--help`) |
| [API reference](API_REFERENCE.md) | Every route, generated from the guard table |

## What you need

- A machine you control. The gateway is local-first: it runs on your
  machine or your own server, and nothing is required in the cloud.
- Go 1.26+ (the `go.mod` module line is `go 1.26.0`, the pinned toolchain
  is `go1.27.5`) — only for building from source.
- One API key from any provider you want to route to.

## 1. Install: one single binary

There are no published binaries or packages yet (`update --check` reports
"no published release yet"), so install is one `go build` from a clone:

```bash
git clone https://github.com/raunakiitp/CodvianRouter.git
cd CodvianRouter
go build -o codvian-router ./cmd/codvian-router
```

That produces the whole product: gateway, dashboard, CLI, MCP server.
Docker images build from the repository's `Dockerfile` — see
[Deployment](DEPLOYMENT.md).

## 2. First run: `init` creates config + your first key

```bash
./codvian-router init
```

Real output from the verification run:

```
codvian-router v0.1.0 initialised
config: <config-dir>/config.json
data dir: <home>/.local/share/codvian-router
listening on 127.0.0.1:20128 (auth ON)

Gateway key written ONCE to <path>/gateway.key (0600) — save it now, it cannot be recovered.

Use it as:  Authorization: Bearer $(cat <path>/gateway.key)
```

Two things to know:

- **The gateway key is shown once.** It is stored hashed in the config;
  the raw value cannot be recovered. Write it to a 0600 file instead of
  the terminal with `--key-file PATH`.
- **Paths.** The config lives at `~/.config/codvian-router/config.json`
  (`%APPDATA%\codvian-router\config.json` on Windows), the data directory
  at `~/.local/share/codvian-router`. Override both: `--config PATH` for
  the config file, `data_dir` in that file for the data directory.

## 3. Check the config before starting

```bash
./codvian-router validate --config PATH          # -> "config OK: ..."
./codvian-router doctor --config PATH            # config, keys, providers, ports, dashboard
```

`doctor` probes each configured provider key live (the verification run
reported `provider reachability — key test ok`), checks the dashboard URL
and exits 0 when nothing failed.

## 4. Start the gateway

```bash
./codvian-router serve
```

The default listen address is `127.0.0.1:20128` (from
`internal/config`: `DefaultListen`), auth always ON. Startup prints what
is live, including `dashboard: http://127.0.0.1:20128/dashboard`. Two
probes, both unauthenticated:

```bash
curl http://127.0.0.1:20128/healthz    # {"status":"ok"} — process is up
curl http://127.0.0.1:20128/readyz     # 200 — ready to serve
```

For a pure API process without the dashboard, use `serve --headless` (it
refuses to start without a configured gateway key). `--listen` overrides
the address; only `127.0.0.1`, `::1` and `0.0.0.0` are accepted, and
`0.0.0.0` prints an explicit warning while auth stays ON.

## 5. Add a provider key (it is live-tested)

Every add path **tests the key against the upstream before anything is
stored** — a bad or unreachable key is refused, naming the cause.

```bash
# by catalog id — the router fills the base URL, tests the key, fetches models
./codvian-router catalog list                    # 607 entries, offline
./codvian-router provider add-catalog <id> "$PROVIDER_API_KEY"

# or a fully custom OpenAI-compatible base URL
./codvian-router provider add https://your-provider.example.com/v1 "$PROVIDER_API_KEY" --name mine
```

Verified refusal behaviour from the verification run:

- an unreachable base URL is refused (`key test failed for ...`);
- a real provider + deliberately wrong key is refused with the upstream's
  own 401;
- a loopback/private base URL (a local Ollama, LM Studio, or self-hosted
  gateway) is refused by default: `127.0.0.1 is not a permitted public
  destination`. Running such a provider is explicitly opt-in:
  `CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1` for the gateway process.
  With it set, `provider add http://127.0.0.1:<port>/v1 ...` succeeded and
  reported `wire: openai`, `models: 2` (the live model fetch).

While the gateway is running you can also add a provider without a
restart — the dashboard's **Providers → Add a provider** form posts to
`POST /api/providers`, which tests the key live and adds the provider to
the running registry:

```bash
curl -X POST http://127.0.0.1:20128/api/providers \
  -H "Authorization: Bearer $GATEWAY_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"catalog_id":"<id>","api_key":"..."}'
```

An add that tests fine but cannot be wired into the running engine still
persists and answers `201` with `routing_live: false` and a note saying a
restart is needed — the dashboard shows that honestly rather than
pretending the provider routes.

Provider account logins (OAuth, e.g. OpenRouter PKCE) are a separate
flow: [docs/PROVIDER_LOGIN.md](PROVIDER_LOGIN.md).

## 6. Send your first routed request

The gateway speaks the OpenAI wire format from one stable base URL, and
your gateway key (`crk_…`) is the credential:

```bash
GATEWAY_KEY=$(cat gateway.key)   # or wherever you saved it
curl -X POST http://127.0.0.1:20128/v1/chat/completions \
  -H "Authorization: Bearer $GATEWAY_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"<model-id>","messages":[{"role":"user","content":"Hello"}]}'
```

`GET /v1/models` (same bearer header) lists everything the configured
providers serve, plus the `auto/*` and `intent/*` routing families.
Example response from the verification run (against a locally configured
provider):

```json
{
  "id": "chatcmpl-98e480aa4610bd0b2add8281",
  "object": "chat.completion",
  "created": 1796962565,
  "model": "fake-mini",
  "choices": [{"index": 0, "message": {"role": "assistant",
    "content": "Hello from the local fake upstream."}, "finish_reason": "stop"}],
  "usage": {"prompt_tokens": 5, "completion_tokens": 8, "total_tokens": 13}
}
```

Requests without a key answer `401`; the `fake-…` name above is the local
smoke provider, any model id your provider serves works the same way.

## 7. Open the dashboard

Point a browser at:

```
http://127.0.0.1:20128/dashboard
```

First stop: **Settings → Dashboard login → Set password (first time)**.
There is no default password; until you set one, dashboard feeds are
open locally. Once set, every feed needs a login (or an admin gateway
key) and sessions are 30-day HttpOnly JWT cookies — the full login
lifecycle, all 48 views, operators and roles are documented in
[Dashboard](DASHBOARD.md).

## Where things live after step 2

| Path | Contents |
| --- | --- |
| config JSON (`--config`) | providers, gateway keys (hashed), listen address |
| data dir | usage ledger (`ledger.db`), audit (`audit.db`), vault secrets (`master.key`, `kdf.salt`), dashboard password + JWT state, caches |
| `<config-dir>/router.log` | gateway log written by `restart`/`update`-launched gateways |

Back up the data directory as a whole — details in
[Deployment](DEPLOYMENT.md).

## Next steps

- [Deployment](DEPLOYMENT.md) — run it as a service, in Docker, behind a
  proxy; every environment variable.
- [Dashboard](DASHBOARD.md) — what each of the 48 views shows.
- [CLI](CLI.md) — the full command surface (80 leaf commands).
- [API reference](API_REFERENCE.md) — every route with its auth tier.

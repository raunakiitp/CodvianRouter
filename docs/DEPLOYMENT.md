# Deployment

> Written for operators running the gateway beyond a first `serve`. Every
> environment variable below was grepped against the code (file:line
> given), every CLI command was run against a local build, and the Docker
> files described are the repository's own `Dockerfile`,
> `Dockerfile.release` and `docker-compose.yml`.

**Docs in this set:**

| Doc | What it covers |
| --- | --- |
| [Getting started](GETTING-STARTED.md) | Install, first run, first provider, first request |
| [Deployment](DEPLOYMENT.md) (this file) | Services, Docker, reverse proxy, env vars, data and backups, upgrades |
| [Dashboard](DASHBOARD.md) | Every dashboard view, login and sessions, operators and roles |
| [CLI](CLI.md) | Full command surface |
| [Release checklist](RELEASE-CHECKLIST.md) | What "ready to release" means here |

## Running as a service

The CLI ships a service installer for user-level service managers:

```bash
codvian-router service install     # write the unit and enable it
codvian-router service status      # installed? which path?
codvian-router service uninstall   # remove the unit; refuses when not installed
```

What it writes (verified in `cmd/codvian-router/service_install.go` and
the command's `--help`):

- **Linux**: a systemd *user* unit under `$XDG_CONFIG_HOME/systemd/user`
  (default `~/.config/systemd/user`), `WantedBy=default.target`. Enable
  lingering for a boot start without an active login.
- **macOS**: a launchd agent under `~/Library/LaunchAgents`,
  `RunAtLoad` + `KeepAlive`.
- **Windows**: not implemented — the command fails with an explicit
  error (verified live): `service install is not implemented on windows
  (supported: linux — systemd user unit, darwin — launchd agent)`.

The unit starts the *supervisor* (`codvian-router tray` — despite the
historical name it draws no GUI; it is a foreground supervisor that runs
the gateway as a supervised child and restarts it once on an unexpected
exit). Around a supervisor-managed gateway the lifecycle commands do the
rest:

```bash
codvian-router status      # supervised pid + GET /healthz (exit 0 when running)
codvian-router health      # GET /healthz probe, exit 0 on 200
codvian-router logs --lines 100 [--follow]   # <config-dir>/router.log
codvian-router restart     # stop, then start a detached supervised gateway
codvian-router stop
```

A gateway started by hand (`serve` in a terminal) logs to its terminal;
`router.log` is written only by `restart`/`update`-launched gateways.
`--remote HOST[:PORT]` points `status`/`health`/`stop`/`restart`/`logs`
at another gateway; the mutating ones need the gateway key via `--key`
or `CODVIAN_ROUTER_GATEWAY_KEY`.

## One-click deploy (DigitalOcean Marketplace)

A single-droplet HTTPS deployment ships under
[`deploy/digitalocean/`](../deploy/digitalocean/README.md): the marketplace
image definition (`Dockerfile`), a Caddy reverse-proxy config, a systemd unit
that starts on boot and restarts on failure, a compose file for the container
form, a domain setup script (Caddy + ACME certificate) and an update script
that pulls the new image, restarts, health-checks `/healthz` and rolls back on
a failed check.

The three config files (Caddyfile, systemd unit, compose) share ONE source of
truth — `deploy/digitalocean/marketplace.conf` — and
`bash deploy/digitalocean/render.sh --check` fails any change where they
drift, so the binary path, data directory and listen address always agree.
The step-by-step lives in
[`deploy/digitalocean/README.md`](../deploy/digitalocean/README.md); this
section deliberately does not repeat it. To verify locally, run
`bash scripts/smoke-one-click-deploy.sh`: it builds the image, boots it to a
live `/healthz` 200, runs the update script and proves the rollback path.

## Docker

Three files, each documented in its own header:

- **`Dockerfile`** — builds from source: Go builder stage, then a
  distroless static runtime (`nonroot`), CA certs, and a tiny compiled
  healthcheck helper that GETs `/readyz` (readiness, not mere liveness)
  every 30 s. `ENTRYPOINT ["/usr/local/bin/codvian-router"]`,
  `CMD ["serve"]`, so `docker run <image> init` and `keygen` work too.
- **`Dockerfile.release`** — the GoReleaser release image: it receives
  pre-built per-platform binaries in its build context (no source, no
  `go build`) and copies exactly those bytes in; same distroless runtime
  shape and healthcheck as `Dockerfile`.
- **`docker-compose.yml`** — the composed local setup with named volumes
  for both persistent directories and `restart: unless-stopped`.

```bash
docker compose up -d --build            # build + start
docker compose run --rm codvian-router init   # first run: config + first key (printed ONCE)
docker compose up -d
curl http://127.0.0.1:20128/healthz
```

The plain-Docker equivalent:

```bash
docker build -t codvian-router:local .
docker run --rm -v codvian-router-data:/home/nonroot/.local/share/codvian-router \
  -v codvian-router-config:/home/nonroot/.config/codvian-router \
  codvian-router:local init
docker run -d --network host \
  -v codvian-router-data:/home/nonroot/.local/share/codvian-router \
  -v codvian-router-config:/home/nonroot/.config/codvian-router \
  codvian-router:local
```

**Two volumes on every run.** The data volume holds the ledger and the
vault secret; the config volume holds `config.json` with the gateway key
`init` created. Omit the config volume and `serve` loads a fresh empty
config and the key `init` printed is dead.

**Networking.** The router binds `127.0.0.1` by default, and a process
bound to a container's loopback cannot be reached through published-port
forwarding. Two supported options, both in the compose file:

- `--listen 0.0.0.0:20128` (what `docker-compose.yml` runs) — the only
  non-loopback bind the binary accepts; it prints an explicit warning and
  gateway-key auth stays ON; then `ports: ["127.0.0.1:20128:20128"]`
  works; or
- `network_mode: host` (or `--network host`) to share the host loopback.

The container healthcheck runs inside the container against
`127.0.0.1:20128` and is unaffected by either choice; inside that helper
`CODVIAN_ROUTER_PORT` (default `20128`) picks the port. `docker-compose
config` validates the compose file (rc 0 on the verification host).

## Reverse proxy

Verified bind facts to plan around:

- Default bind is loopback (`127.0.0.1:20128`); `--listen` accepts only
  `127.0.0.1`, `::1` and `0.0.0.0` (`cmd/codvian-router/main.go`,
  `effectiveListen`), refusing any other host with an explicit error.
- `0.0.0.0` is the explicit non-loopback opt-in: it warns on startup and
  gateway-key auth stays ON.
- Route guards enforce Tier 1 (`LOCAL_ONLY`) **by real TCP peer** — no
  `Host`/`X-Forwarded-For` trust. A proxy terminates TCP on the machine,
  so requests arriving through it appear as the proxy's own address;
  plan tier exposure accordingly instead of forwarding spoofable
  headers.
- `GET /healthz` and `GET /readyz` are deliberately unauthenticated and
  safe to probe from an orchestrator.

The gateway speaks plain HTTP; terminate TLS in the proxy. The dashboard
session cookie is set `Secure` when the request arrived over TLS
(`X-Forwarded-Proto: https`) or when `CODVIAN_DASH_COOKIE_SECURE` forces
it (`internal/server/dashauth.go`) — so once TLS terminates in front,
logins get the Secure flag without further configuration.

A minimal generic sketch (not codvian-router configuration — adjust to
your own proxy and network):

```nginx
server {
    listen 443 ssl;
    server_name gw.example.com;
    # tls_certificate / tls_certificate_key here
    location / {
        proxy_pass http://127.0.0.1:20128;
        proxy_set_header X-Forwarded-Proto https;
        proxy_http_version 1.1;
    }
}
```

Keep the proxy on the same host or a trusted network; the gateway still
authenticates every request with the gateway key regardless.

## Environment variables

Every variable below was grepped against the source at the cited
location. The router's own configuration is the JSON config file
(`--config`); these variables adjust specific behaviours around it.

| Variable | Effect | Evidence |
| --- | --- | --- |
| `CODVIAN_ROUTER_GATEWAY_KEY` | Gateway key for the mutating lifecycle verbs (`stop`, `restart`, `logs`, `mcp enable/disable/restart`) and remote management against `--remote` | `cmd/codvian-router/lifecycle.go:151` |
| `CODVIAN_ROUTER_API_KEY` | Provider/gateway key reused by the headless run wizard when an ephemeral gateway is already running | `cmd/codvian-router/headless_run_wizard.go:263` |
| `CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS` | `1`/`true`/`yes`/`on` opts the gateway into loopback/private provider base URLs (local Ollama-class or self-hosted upstreams); off by default (SSRF guard) — verified live: without it `provider add http://127.0.0.1/...` is refused | `cmd/codvian-router/main.go:2592` |
| `CODVIAN_DASH_COOKIE_SECURE` | `1`/`true`/`yes`/`on` forces the `Secure` flag on the dashboard session cookie even without TLS | `internal/server/dashauth.go:836` |
| `CODVIAN_ROUTER_SERVICE_DIR` | Overrides the service-unit directory for `service install` (default: `$XDG_CONFIG_HOME/systemd/user` on Linux, `~/Library/LaunchAgents` on macOS) | `cmd/codvian-router/service_install.go:290` |
| `CODVIAN_ROUTER_RELEASE_DOWNLOAD_BASE_URL` | Download base URL for `update`/release verification | `cmd/codvian-router/release.go:216` |
| `CODVIAN_ROUTER_NADIR_API_KEY` | API key the engine sends to the configured Nadir decision endpoint (composite routing mode); only relevant with a `nadir` routing config | `cmd/codvian-router/main.go:2914` |
| `CODVIAN_VAULT_ROOT` | Root for the MCP vault index surface | `cmd/codvian-router/doctor_configure_mcp.go:2452` |
| `CODVIAN_PROXY_ENDPOINTS` | Proxy pool endpoints for the MCP surface | `cmd/codvian-router/doctor_configure_mcp.go:2453` |
| `CODVIAN_CONFIG_PATH` | Path of the Codvian client config used by `setup`/`doctor` agent-integration checks (not the gateway config) | `cmd/codvian-router/setup.go:34` |
| `XDG_CONFIG_HOME` | Respected where the platform resolves it: the default gateway config path goes through `os.UserConfigDir()` (`internal/config/config.go:1801`), the systemd unit dir through `service_install.go:299` | — |

Diagnostics-only (default behaviour is unchanged without them):

| Variable | Effect | Evidence |
| --- | --- | --- |
| `CODVIAN_PPROF_ADDR` | Serve pprof on the given address | `cmd/codvian-router/main.go:5780` |
| `CODVIAN_CPU_PROFILE` / `CODVIAN_MEM_PROFILE` | Write CPU / memory profiles to the given paths | `main.go:5798`, `main.go:5812` |
| `CODVIAN_ROUTER_TRACE` | `1` enables request tracing output | `main.go:5839` |
| `CODVIAN_ROUTER_SSE_BATCH` | Batching knob for SSE writes (`0`/`false`/`off` disables) | `main.go:5581` |
| `CODVIAN_ROUTER_TFO` | `0`/`false`/`off` disables TCP Fast Open | `main.go:3116` |
| `CODVIAN_ROUTER_NO_ADAPTIVE_LIMITER` | `1` disables the adaptive concurrency limiter | `main.go:4432` |
| `CODVIAN_BENCH_HISTORY_DIR` | Directory for benchmark history artifacts | `main.go:5989` |
| `CODVIAN_ROUTER_SUPERVISED` | Internal: set by the supervisor for its child process — do not set by hand | `internal/tray/supervisor.go:49` |

## Live evaluation (`cmd/codvian-liveeval`)

The gated live-provider evaluation (`codvian-liveeval`) spends real provider
credits only when the operator opens the gate
(`LIVE_EVAL_ENABLED=true` **and** `LIVE_EVAL_API_KEY` set); every other case
is a successful no-op. With the gate open every piece of wiring is required
and a misconfiguration fails loudly.

| Variable | Effect | Default | Evidence |
| --- | --- | --- | --- |
| `LIVE_EVAL_ENABLED` | Opens the operator gate; must be exactly `true` (case-sensitive) | unset — gate closed | `cmd/codvian-liveeval/main.go:57` |
| `LIVE_EVAL_API_KEY` | Provider API key for the live run (secret) | unset — required with the gate | `cmd/codvian-liveeval/main.go:57,76` |
| `LIVE_EVAL_PROVIDER` | Upstream provider wire format for the live run | `openai` | `cmd/codvian-liveeval/main.go:67` |
| `LIVE_EVAL_BASE_URL` | Provider base URL for the live run | none — required with the gate | `cmd/codvian-liveeval/main.go:65` |
| `LIVE_EVAL_MODEL` | Model under test | none — required with the gate | `cmd/codvian-liveeval/main.go:66` |
| `LIVE_EVAL_LEDGER_DB` | Ledger DB the spend cap is enforced against | none — required with the gate | `cmd/codvian-liveeval/main.go:81` |
| `LIVE_EVAL_PRICES_FILE` | Operator price file every spend is priced against | none — required with the gate | `cmd/codvian-liveeval/main.go:88` |
| `LIVE_EVAL_CASES_FILE` | Live cases file for the run | none — required with the gate | `cmd/codvian-liveeval/main.go:92` |
| `LIVE_EVAL_SCORECARD` | Path the run summary is written to | `live-eval-scorecard.json` | `cmd/codvian-liveeval/main.go:97` |
| `LIVE_EVAL_RUNS_MD` | Path the per-run line is appended to | `docs/live-eval-runs.md` | `cmd/codvian-liveeval/main.go:101` |
| `LIVE_EVAL_MAX_SPEND_USD` | Capped spend in US dollars for the run | `$5.00` (`DefaultMaxSpendUSD`; empty means the default) | `internal/evalharness/liveeval.go:49,161` |

## Undocumented environment variables

The variables below are read by the code (`os.Getenv`/`os.LookupEnv`) but were not
previously documented. They are derived from the source by `scripts/gen-env-docs.py`
and listed in `.env.example` (empty values or obvious placeholders only — no real
credentials). `scripts/sync-env-check.py` fails if the code and `.env.example`
ever drift out of sync.

| Variable | Effect | Evidence |
| --- | --- | --- |
| `CODVIAN_BENCH_STAGE_TIMING` | `1` enables benchmark stage timing | `internal/stage/stage.go:40` |
| `CODVIAN_COPILOT_ENV_FILE` | Copilot env file used by `setup gb` agent-integration checks | `cmd/codvian-router/setup_gb.go:91` |
| `CODVIAN_DASH_PASSKEY_MODE` | Dashboard passkey mode (off / on / only) | `internal/server/passkey.go:871` |
| `CODVIAN_LETTA_SERVER_URL` | Letta server URL for `setup gb` agent integration | `cmd/codvian-router/setup_gb.go:204` |
| `CODVIAN_OAUTH_CURSOR_CLIENT_ID` / `_SECRET` | OAuth client credentials for the Cursor provider | `internal/oauth/providers/cursor.go:67,68` |
| `CODVIAN_OAUTH_GHE_HOST` | GitHub Enterprise host for OAuth | `internal/oauth/providers/ghecopilot.go:65` |
| `CODVIAN_OAUTH_GITLAB_DUO_CLIENT_ID` | GitLab Duo OAuth client ID | `internal/oauth/providers/gitlabduo.go:56` |
| `CODVIAN_OAUTH_OPENFERENCE_CLIENT_ID` | Openference OAuth client ID | `internal/oauth/providers/openference.go:53` |
| `CODVIAN_OAUTH_TRAE_REALM` | Trae OAuth realm | `internal/oauth/providers/trae.go:72` |
| `CODVIAN_OAUTH_WORKBUDDY_CLIENT_ID` / `_SECRET` | Workbuddy OAuth client credentials | `internal/oauth/providers/workbuddy.go:44,45` |
| `CODVIAN_ROUTER_ALLOW_REMOTE_ADMIN` | `1`/`true` allows remote admin/mutating operations | `internal/server/guard.go:787` |
| `CODVIAN_ROUTER_DECIDER` | Decider mode for composite routing | `cmd/codvian-router/main.go:2971` |
| `CODVIAN_ROUTER_DECIDER_URL` | Decider endpoint URL | `cmd/codvian-router/main.go:2977` |
| `CODVIAN_ROUTER_FORGE_LEGACY` | `1` enables the legacy forge setup path | `cmd/codvian-router/setup_ga1.go:278` |
| `CODVIAN_ROUTER_LOWEND` | `1` enables the low-end GC profile (GOGC=off + memory limit) | `internal/gctune/gctune.go:280` |
| `CODVIAN_ROUTER_MEMORY_LIMIT_MB` | Explicit Go memory limit in MiB | `internal/gctune/gctune.go:284` |
| `CODVIAN_ROUTER_REQUIRE_SIGNATURE` | `1` requires a valid signature for update downloads | `cmd/codvian-router/update.go:165` |
| `CODVIAN_ROUTER_UPDATE_API_BASE_URL` | API base URL for `update` release verification | `cmd/codvian-router/update.go:61` |
| `CODVIAN_ROUTER_UPDATE_DOWNLOAD_BASE_URL` | Download base URL for `update` release verification | `cmd/codvian-router/update.go:74` |
| `CODVIAN_VIDEO_BRIDGE_TEMP` | Temp directory for video bridge frames | `internal/modality/video.go:255` |
| `CODVIAN_WEBEXEC_NO_SANDBOX` | `1`/`true`/`yes`/`on` disables the Chrome sandbox for webexec | `internal/webexec/browser.go:103` |
| `CODEX_CONFIG_PATH` | Codex config path used by setup checks | `cmd/codvian-router/setup.go:172` |
| `GROK_HOME` / `OPENCLAUDE_CONFIG_DIR` / `WHYCODES_HOME` / `PI_CODING_AGENT_DIR` / `PRIME_AGENT_CODING_AGENT_DIR` | Third-party coding-agent config directories discovered by setup | `cmd/codvian-router/setup_ga2.go:189,344,498,548`; `cmd/codvian-router/setup_ga3.go:966` |
| `NOAUTH_DISABLED` | Any non-empty value disables the noauth bridge entirely (kill switch) | `internal/noauth/bridge.go:26` |
| `CODVIAN_OAUTH_RENDERHOUR_CLIENT_ID` | OAuth client ID for the RenderHour provider | `internal/oauth/providers/renderhour.go:46` |
| `CODVIAN_ROUTER_DISABLE_LOADSHED` | `1`/`true`/`yes`/`on` disables load shedding (fail-open shedder) | `cmd/codvian-router/main.go:2725` |
| `DISPLAY` | X11 display the Linux tray backend connects to | `internal/tray/tray_gui_linux.go:1076` |
| `TRAY_MENU_LOG` | Path the Linux tray backend writes menu JSON to when set | `internal/tray/tray_gui_linux.go:841` |
| `TRAY_X11_DEBUG` | Any non-empty value enables Linux tray X11 debug logging | `internal/tray/tray_gui_linux.go:215` |

Go runtime knobs: `GOGC` and `GOMEMLIMIT` are read by `internal/gctune` — the Go
runtime honours `GOMEMLIMIT` at startup and `gctune` re-applies and logs it.
They are Go runtime configuration, not router configuration, so they are
deliberately excluded from `.env.example` (stated in the file's own header
comments), and an explicitly set `GOGC` is never overridden by `gctune`.

| `CODVIAN_ROUTER_PORT` is read only by the Dockerfile's healthcheck
helper inside the container — the router binary itself takes its port
from the config file or `--port`/`--listen`.

## Data directory and backups

The data directory (default `~/.local/share/codvian-router`, `data_dir`
in the config file; the verification run's live contents) holds the
durable state:

| File | What it is |
| --- | --- |
| `ledger.db` | Usage ledger — the request/cost history every view reads |
| `audit.db` | Audit log |
| `feedback.db` | Eval feedback |
| `reasoning_cache.db` | Reasoning cache |
| `ccr.db` | Client-compatibility records |
| `master.key`, `kdf.salt` | Vault master secret — provider keys in the config are ciphertext under it |
| `dashboard_password.json` | Argon2id hash of the operator password (never the password) |
| `dashboard_jwt.json` | Dashboard JWT signing key (32 random bytes) |
| `dashboard_jwt_state.json` | Token epoch + bounded revocation records |
| `eval-schedules.json` | Scheduled evaluations |
| `health-history.json` (+ `.journal`/`.bak`) | Provider health probe history |
| `mcp/` | MCP audit trail |

Backup guidance:

- The built-in export is `codvian-router db export --out PATH` (writes a
  `codvian-router-db-export/v1` JSON, 0600, read-only — verified live;
  the inverse is `db import <file> --confirm IMPORT`, which merges usage
  history and never resets the ledger).
- For a full-file backup, stop the gateway (or pause the service) and
  copy the data directory as a whole: SQLite WAL files
  (`*-db-wal`, `*-db-shm`) must be captured together with their database.
- Losing `master.key`/`kdf.salt` means stored provider key ciphertext can
  no longer be unlocked — re-add provider keys after a restore. Losing
  `dashboard_jwt.json` invalidates issued dashboard sessions (log in
  again); losing `dashboard_password.json` means re-running the password
  setup (needs an admin gateway key).

## Upgrades

```bash
codvian-router update --check    # is there anything newer?
codvian-router update            # verify, swap the binary atomically, restart the supervised gateway
codvian-router update --tag TAG --yes
```

`update` verifies the download against the release's `checksums.txt`
(SHA-256) and a cosign signature when cosign is installed, then performs
an atomic binary swap; it stops and restarts the supervised gateway when
one is running. `release verify <tag>` re-checks a published release
(signature, checksums, SBOM shape, provenance) — see
[docs/RELEASE-SIGNING.md](RELEASE-SIGNING.md). As of this writing no
release is published yet (`update --check` answers "no published release
yet: nothing to update to" — verified live), so upgrades today are a
rebuild of the single binary plus a gateway restart; config and data
directories are forward-compatible inputs, and `db import` restores usage
history from an export. Back up the data directory before upgrading
(see above).

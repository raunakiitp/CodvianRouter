# DigitalOcean 1-click deploy

Deploy Codvian Router on a DigitalOcean droplet as a self-hosted LLM API
gateway reachable over HTTPS, with Caddy terminating TLS, a systemd unit that
starts on boot and restarts on failure, and an update script that rolls back
when a health check fails.

This directory is the **marketplace image definition**. It builds the router
from source (no new runtime dependency, no run-time download beyond the
image) and describes one service — the same binary, the same data directory
and the same listen address — three ways.

## Files

| File | Role |
| --- | --- |
| `marketplace.conf` | **The single source of truth.** Every value the three config files share (binary path, data dir, listen address, domain, image tag) is defined here and nowhere else. |
| `render.sh` | Renders `Caddyfile`, `codvian-router.service` and `docker-compose.yml` from `marketplace.conf`. `render.sh --check` fails when the committed files drift, so the three cannot disagree. |
| `Caddyfile` | Generated. Reverse proxy + automatic HTTPS (ACME) for `ROUTER_DOMAIN`; forwards to the router on loopback. |
| `codvian-router.service` | Generated. systemd unit: `WantedBy=multi-user.target` (start on boot), `Restart=on-failure`. |
| `docker-compose.yml` | Generated. Container form — an alternative to the unit; run one of the two. |
| `Dockerfile` | The image definition, built from source (same shape and pinned bases as the repository root `Dockerfile`). |
| `setup-domain.sh` | Point a domain at the droplet and obtain the certificate (validates first, backs up before it writes, typed failures). `--check` validates a plan without touching the system. |
| `update.sh` | Update the deployment: pull the new image (or binary), restart, health-check, and roll back on a failed check. `--mode container` / `--mode native`. |

## Deploy on a droplet

```bash
git clone https://github.com/raunakiitp/CodvianRouter
cd CodvianRouter

# 1. Build the image.
docker build -f deploy/digitalocean/Dockerfile -t codvian-router:marketplace .

# 2. First run: create the config and the first gateway key (printed once).
docker run --rm \
  -v codvian-router-config:/etc/codvian-router \
  -v codvian-router-data:/var/lib/codvian-router \
  codvian-router:marketplace --config /etc/codvian-router/config.json init

# 3. Start the service. Either the container form:
docker compose -f deploy/digitalocean/docker-compose.yml up -d
# ... or the native unit (install the binary to /usr/local/bin/codvian-router,
# copy codvian-router.service to /etc/systemd/system, then
# `systemctl enable --now codvian-router`). Run ONE of the two.

# 4. Point a domain and get a certificate (needs Caddy installed).
sudo bash deploy/digitalocean/setup-domain.sh --domain gw.example.com --email you@example.com

# 5. Update later (pulls the new image, restarts, health-checks, rolls back on failure).
bash deploy/digitalocean/update.sh --mode container --image <new-tag>
```

The router listens on `127.0.0.1:20128`; Caddy terminates TLS and proxies to
it. The data directory `/var/lib/codvian-router` (usage ledger + vault master
secret) and the config file `/etc/codvian-router/config.json` are the durable
state — back them up (see [docs/DEPLOYMENT.md](../../docs/DEPLOYMENT.md)).

## Single source of truth

Edit `marketplace.conf`, run `bash deploy/digitalocean/render.sh`, and commit
the regenerated `Caddyfile`, `codvian-router.service` and
`docker-compose.yml` together. `render.sh --check` (in
`.github/workflows/digitalocean-marketplace.yml` and in the smoke) fails a
change where a generated file disagrees with the conf, so the binary path,
data directory and listen address cannot drift apart.

## Verify locally

```bash
bash scripts/smoke-one-click-deploy.sh
```

It renders and parses the three files, builds the image, boots it to a live
`/healthz` 200, runs `update.sh` to a new tag, proves `update.sh` rolls back
from a deliberately broken image, and (with Caddy installed) validates the
Caddyfile. With no Caddy it skips the certificate stage with a clear reason.
Nothing is published: the "new image" is a local re-tag and updates use
`--no-pull`, because no release image exists yet (see `.goreleaser.yml`).

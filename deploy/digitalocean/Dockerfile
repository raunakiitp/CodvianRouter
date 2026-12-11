# deploy/digitalocean/Dockerfile — the DigitalOcean Marketplace image definition.
#
# Standalone, build-from-source image for the 1-click deploy. It is the same
# shape as the repository root `Dockerfile` (distroless non-root runtime, the
# router at /usr/local/bin/codvian-router, the same data/config directories
# and the same compiled healthcheck), kept under deploy/digitalocean/ so the
# Marketplace image can be built in isolation:
#
#   docker build -f deploy/digitalocean/Dockerfile -t codvian-router:marketplace .
#
# No new runtime dependency, no run-time download: the base images are the
# exact pinned digests the root Dockerfile uses, and the running image carries
# only the static router binary + the tiny healthcheck helper. The Caddy,
# systemd and compose files under this directory all start THIS binary
# (/usr/local/bin/codvian-router) over the /var/lib/codvian-router data dir.
#
# Keep in sync with ../../Dockerfile (the canonical build): the builder stage,
# the pinned digests and the inline healthcheck helper source track it.

# ---------------------------------------------------------------------------
# Builder
# ---------------------------------------------------------------------------
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS builder

WORKDIR /src

# Modules first so the layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Static binary: CGO_ENABLED=0 (pure-Go modernc.org/sqlite, no C toolchain).
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" \
      -o /out/codvian-router ./cmd/codvian-router

# Tiny healthcheck helper. Distroless has no shell, curl or wget, so the
# HEALTHCHECK needs a real binary. It GETs http://127.0.0.1:20128/readyz
# (unauthenticated readiness probe) and exits 0 only on HTTP 200.
RUN mkdir -p /tmp/healthcheck && cat > /tmp/healthcheck/main.go <<'EOF'
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

func main() {
	port := os.Getenv("CODVIAN_ROUTER_PORT")
	if port == "" {
		port = "20128"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/readyz")
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck: unexpected status %s\n", resp.Status)
		os.Exit(1)
	}
}
EOF
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" \
      -o /out/codvian-router-healthcheck /tmp/healthcheck/main.go

# Pre-create the two persisted directories with the nonroot owner so the
# VOLUMEs below initialise writable.
RUN mkdir -p /image-home/.config/codvian-router /image-home/.local/share/codvian-router \
    && chown -R 65532:65532 /image-home

# ---------------------------------------------------------------------------
# Runtime
# ---------------------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

# CA certificates (distroless/static has no package manager) so the router
# can reach upstream providers over TLS.
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

COPY --from=builder /out/codvian-router /usr/local/bin/codvian-router
COPY --from=builder /out/codvian-router-healthcheck /usr/local/bin/codvian-router-healthcheck
COPY --from=builder --chown=65532:65532 /image-home /home/nonroot/

# The nonroot user (uid 65532) has HOME /home/nonroot; the router's default
# data dir is $HOME/.local/share/codvian-router and its config lives in
# $HOME/.config/codvian-router. The 1-click compose file overrides both with
# the shared /var/lib/codvian-router and /etc/codvian-router bind mounts.
ENV HOME=/home/nonroot
VOLUME ["/home/nonroot/.local/share/codvian-router", "/home/nonroot/.config/codvian-router"]

USER nonroot:nonroot

EXPOSE 20128

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD ["/usr/local/bin/codvian-router-healthcheck"]

ENTRYPOINT ["/usr/local/bin/codvian-router"]
CMD ["serve"]

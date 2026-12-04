package main

// A10.1 item 7 - mcp status / enable / disable / restart, through the
// REAL CLI entry (run()), each against a RUNNING LOCAL TEST GATEWAY
// (an httptest server on loopback implementing the MCP management
// routes). The handlers assert the CLI's base URL is localhost-only
// and verify the --key flag / CODVIAN_ROUTER_GATEWAY_KEY fallback is
// sent as the Bearer credential.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

const a10GatewayKey = "crk_mcp-gateway-key-0001"

// a10MCPGateway is the running local test gateway: it records every
// authenticated mutating request and enforces Bearer auth exactly
// like the real /api/mcp/* routes.
type a10MCPGateway struct {
	srv *httptest.Server
	// last* hold the most recent authenticated mutating request.
	lastPath   atomic.Value // string
	lastBody   atomic.Value // string
	lastBearer atomic.Value // string
	// badAuth counts requests whose Bearer key was wrong.
	badAuth atomic.Int64
}

func a10NewMCPGateway(t *testing.T) *a10MCPGateway {
	t.Helper()
	g := &a10MCPGateway{}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "127.0.0.1:") {
			t.Errorf("mcp control request reached non-localhost host %q", r.Host)
		}
		body, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodGet && r.URL.Path == "/api/mcp/status" {
			// Status is auth-exempt, like the real route.
			_, _ = w.Write([]byte(`{"sse":{"enabled":false},"streamable":{"enabled":false}}`))
			return
		}
		if r.Method == http.MethodPost && (r.URL.Path == "/api/mcp/status" || r.URL.Path == "/api/mcp/restart") {
			if r.Header.Get("Authorization") != "Bearer "+a10GatewayKey {
				g.badAuth.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid gateway key"}`))
				return
			}
			g.lastPath.Store(r.URL.Path)
			g.lastBody.Store(string(body))
			g.lastBearer.Store(r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

// a10ConfigOnPort writes an isolated config whose listen port is the
// mock gateway's port, so the CLI targets the local gateway.
func a10ConfigOnPort(t *testing.T, port int) string {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig(filepath.Join(dir, "data"))
	if err := cfg.SetListenPort(port); err != nil {
		t.Fatalf("SetListenPort: %v", err)
	}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	return cfgPath
}

// a10ToggleIs reports whether body is the JSON toggle
// {"transport":<transport>,"enabled":<enabled>} in any key order.
func a10ToggleIs(body, transport string, enabled bool) bool {
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return false
	}
	return m["transport"] == transport && m["enabled"] == enabled
}

func a10PortOf(url string) int {
	_, portStr, _ := strings.Cut(strings.TrimPrefix(url, "http://"), ":")
	port := 0
	for _, c := range portStr {
		port = port*10 + int(c-'0')
	}
	return port
}

func TestRunMCPControlAgainstLocalGateway(t *testing.T) {
	g := a10NewMCPGateway(t)
	cfgPath := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	// status: auth-exempt GET, body printed.
	var code int
	var out string
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "mcp", "status"})
	})
	if code != 0 {
		t.Fatalf("mcp status exit = %d, want 0", code)
	}
	if !strings.Contains(out, `"sse":{"enabled":false}`) {
		t.Errorf("mcp status stdout %q does not show the gateway status", out)
	}

	// enable sse with the env key: authenticated POST with the
	// toggle body. (See the --key note at the bottom of this file.)
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", a10GatewayKey)
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "mcp", "enable", "sse"})
	})
	if code != 0 {
		t.Fatalf("mcp enable sse exit = %d, want 0", code)
	}
	if got, _ := g.lastPath.Load().(string); got != "/api/mcp/status" {
		t.Errorf("enable hit %q, want /api/mcp/status", got)
	}
	if got, _ := g.lastBody.Load().(string); !a10ToggleIs(got, "sse", true) {
		t.Errorf("enable body = %q, want the sse enabled toggle", got)
	}
	if got, _ := g.lastBearer.Load().(string); got != "Bearer "+a10GatewayKey {
		t.Errorf("enable bearer = %q, want the --key value", got)
	}

	// disable streamable with the CODVIAN_ROUTER_GATEWAY_KEY fallback.
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", a10GatewayKey)
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "mcp", "disable", "streamable"})
	})
	if code != 0 {
		t.Fatalf("mcp disable streamable (env key) exit = %d, want 0", code)
	}
	if got, _ := g.lastBody.Load().(string); !a10ToggleIs(got, "streamable", false) {
		t.Errorf("disable body = %q, want the streamable disabled toggle", got)
	}
	if got, _ := g.lastBearer.Load().(string); got != "Bearer "+a10GatewayKey {
		t.Errorf("disable bearer = %q, want the env fallback key", got)
	}
	// restart: authenticated POST to /api/mcp/restart (env key still set).
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "mcp", "restart"})
	})
	if code != 0 {
		t.Fatalf("mcp restart exit = %d, want 0", code)
	}
	if got, _ := g.lastPath.Load().(string); got != "/api/mcp/restart" {
		t.Errorf("restart hit %q, want /api/mcp/restart", got)
	}

	// A wrong key is rejected by the gateway: exit 1.
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "crk_wrong-key")
	_, _ = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "mcp", "restart"})
	})
	if code != 1 {
		t.Fatalf("mcp restart with a wrong key exit = %d, want 1", code)
	}
	if g.badAuth.Load() == 0 {
		t.Errorf("the wrong-key request never reached the gateway")
	}

	// Usage errors: no key for a mutating action (exit 2 before any
	// HTTP), unknown transport, unknown subcommand.
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	var errOut string
	_, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "mcp", "enable", "sse"})
	})
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("mcp enable without a key: exit = %d, stderr %q; want 2 + gateway key required", code, errOut)
	}
	if c := run([]string{"--config", cfgPath, "mcp", "enable", "grpc"}); c != 2 {
		t.Errorf("mcp enable grpc exit = %d, want 2", c)
	}
	if c := run([]string{"--config", cfgPath, "mcp", "bogus"}); c != 2 {
		t.Errorf("mcp bogus exit = %d, want 2", c)
	}
	// (Bare `mcp` runs the stdio MCP server per the run() dispatch —
	// covered by TestRunMCPRequiresConfig, not a control usage error.)
}

// TestMCPConsumeKeyFlagParsesKey: the --key parsing seam inside
// runMCPControl handles both flag forms and falls back to the env var.
// FINDING (recorded, not fixed): through the real run() entry the
// global parseArgs (main.go, another lane's file) consumes --key into
// options.releaseKey before runMCPControl ever sees it, so the
// documented `mcp enable --key X` form currently only works via
// CODVIAN_ROUTER_GATEWAY_KEY; the fix belongs to the main.go /
// doctor_configure_mcp.go owner. This test pins the seam's own
// contract so the fix cannot regress the parsing.
func TestMCPConsumeKeyFlagParsesKey(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "crk-env-fallback")
	key, rest, ok := mcpConsumeKeyFlag([]string{"enable", "sse", "--key", "crk-flag-value"})
	if !ok || key != "crk-flag-value" || len(rest) != 2 || rest[0] != "enable" {
		t.Fatalf("mcpConsumeKeyFlag --key form = %q, %v, %v; want the flag value winning", key, rest, ok)
	}
	key, rest, ok = mcpConsumeKeyFlag([]string{"--key=crk-eq", "restart"})
	if !ok || key != "crk-eq" || len(rest) != 1 {
		t.Fatalf("mcpConsumeKeyFlag --key= form = %q, %v, %v", key, rest, ok)
	}
	key, _, ok = mcpConsumeKeyFlag([]string{"restart"})
	if !ok || key != "crk-env-fallback" {
		t.Fatalf("mcpConsumeKeyFlag env fallback = %q, %v; want the env value", key, ok)
	}
	if _, _, ok := mcpConsumeKeyFlag([]string{"--key"}); ok {
		t.Fatal("mcpConsumeKeyFlag without a --key value must fail")
	}
}

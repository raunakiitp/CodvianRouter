package main

// A10.4.1 remote mode: --remote/--host targets a gateway other than
// the local one for the lifecycle commands (status/stop/restart/logs/
// health) and the mcp control commands. Every test here goes through
// the real CLI entry run(): a local test server stands in for the
// REMOTE gateway, and the assertions record which base the command
// actually hit — local vs remote, and with which credentials.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// recordingGateway is a test double for a gateway: it records every
// request (method, path, Authorization header) and answers /healthz,
// /admin/shutdown, /admin/restart, /api/mcp/status (GET + POST) and
// /api/logs, so a CLI run can be proven to have hit this base.
type recordingGateway struct {
	srv *httptest.Server

	mu       sync.Mutex
	requests []recGatewayRequest
}

type recGatewayRequest struct {
	Method string
	Path   string
	Auth   string // raw Authorization header ("" when absent)
	Query  string
}

func (g *recordingGateway) record(r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, recGatewayRequest{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Query: r.URL.RawQuery})
}

func (g *recordingGateway) seen() []recGatewayRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]recGatewayRequest(nil), g.requests...)
}

func (g *recordingGateway) addr() string {
	return strings.TrimPrefix(g.srv.URL, "http://")
}

func newRecordingGateway(t *testing.T, logsJSON string) *recordingGateway {
	t.Helper()
	g := &recordingGateway{}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("/admin/shutdown", func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"status":"shutting down"}`)
	})
	mux.HandleFunc("/admin/restart", func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"status":"restarting"}`)
	})
	mux.HandleFunc("/api/mcp/status", func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `{"ok":true}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"sse":{"enabled":false}}`)
	})
	mux.HandleFunc("/api/mcp/restart", func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"restarted":true}`)
	})
	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"gateway key required"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, logsJSON)
	})
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *recordingGateway) hit(t *testing.T, method, path string) *recGatewayRequest {
	t.Helper()
	for i := range g.seen() {
		req := g.seen()[i]
		if req.Method == method && req.Path == path {
			return &req
		}
	}
	t.Fatalf("%s %s was never recorded on %s; requests = %+v", method, path, g.addr(), g.seen())
	return nil
}

func TestParseArgsRemoteHostFlags(t *testing.T) {
	opts, pos, err := parseArgs([]string{"status", "--remote", "gateway.example.com:20128"})
	if err != nil {
		t.Fatalf("parseArgs --remote host:port: %v", err)
	}
	if opts.remoteHost != "gateway.example.com:20128" || len(pos) != 1 || pos[0] != "status" {
		t.Fatalf("opts = %+v, pos = %v", opts, pos)
	}
	opts, _, err = parseArgs([]string{"--remote=10.0.0.5", "health"})
	if err != nil {
		t.Fatalf("parseArgs --remote=host: %v", err)
	}
	if opts.remoteHost != "10.0.0.5" {
		t.Fatalf("opts.remoteHost = %q", opts.remoteHost)
	}
	opts, _, err = parseArgs([]string{"--host", "[::1]:20128"})
	if err != nil {
		t.Fatalf("parseArgs --host [::1]:20128: %v", err)
	}
	if opts.remoteHost != "[::1]:20128" {
		t.Fatalf("opts.remoteHost = %q", opts.remoteHost)
	}
	for _, bad := range []struct {
		args []string
		want string
	}{
		{[]string{"--remote"}, "--remote requires a value"},
		{[]string{"--remote", ""}, "requires a host or host:port"},
		{[]string{"--remote=http://host:20128"}, "not a URL"},
		{[]string{"--host", "host:0"}, "invalid port"},
		{[]string{"--host", "host:99999"}, "invalid port"},
		{[]string{"--host", "host:notaport"}, "invalid port"},
		{[]string{"--host", ":20128"}, "requires a host"},
	} {
		if _, _, err := parseArgs(bad.args); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("parseArgs(%v) err = %v, want it to contain %q", bad.args, err, bad.want)
		}
	}
}

func TestResolveRemoteTarget(t *testing.T) {
	// Local default: 127.0.0.1 on the resolved lifecycle port.
	tgt, err := resolveRemoteTarget(options{}, filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("resolveRemoteTarget local: %v", err)
	}
	if tgt.remote || tgt.host != "127.0.0.1" || tgt.port != 20128 {
		t.Fatalf("local target = %+v", tgt)
	}
	// Local with --port.
	tgt, err = resolveRemoteTarget(options{port: 20999}, filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("resolveRemoteTarget local --port: %v", err)
	}
	if tgt.remote || tgt.port != 20999 {
		t.Fatalf("local target = %+v", tgt)
	}
	// Remote host:port.
	tgt, err = resolveRemoteTarget(options{remoteHost: "gateway.example.com:20443"}, "unused")
	if err != nil {
		t.Fatalf("resolveRemoteTarget host:port: %v", err)
	}
	if !tgt.remote || tgt.host != "gateway.example.com" || tgt.port != 20443 {
		t.Fatalf("remote target = %+v", tgt)
	}
	if got := tgt.base(); got != "http://gateway.example.com:20443" {
		t.Fatalf("base = %q", got)
	}
	// Remote bare host: standard port unless --port.
	tgt, err = resolveRemoteTarget(options{remoteHost: "10.1.2.3"}, "unused")
	if err != nil {
		t.Fatalf("resolveRemoteTarget bare host: %v", err)
	}
	if !tgt.remote || tgt.port != 20128 {
		t.Fatalf("bare-host target = %+v", tgt)
	}
	tgt, err = resolveRemoteTarget(options{remoteHost: "10.1.2.3", port: 20555}, "unused")
	if err != nil {
		t.Fatalf("resolveRemoteTarget bare host + --port: %v", err)
	}
	if tgt.port != 20555 {
		t.Fatalf("bare-host + --port target = %+v", tgt)
	}
}

// TestRunHealthRemoteVsLocalBase proves the SAME command hits the
// remote base when --remote is given and the local base otherwise:
// two stand-in gateways are up, and each run must leave exactly one
// of them with a new /healthz request.
func TestRunHealthRemoteVsLocalBase(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, "{}")
	local := newRecordingGateway(t, "{}")

	localHits := len(local.seen())
	remoteHits := len(remote.seen())

	// Local: no --remote — only the local base is probed.
	if code := run([]string{"--config", cfg, "--port", portOf(t, local.srv), "health"}); code != 0 {
		t.Fatalf("local health: exit = %d, want 0", code)
	}
	if got := len(local.seen()) - localHits; got != 1 {
		t.Fatalf("local health hit the local base %d times, want 1", got)
	}
	if got := len(remote.seen()) - remoteHits; got != 0 {
		t.Fatalf("local health touched the remote base %d times, want 0", got)
	}

	// Remote: --remote host:port — only the remote base is probed.
	localHits, remoteHits = len(local.seen()), len(remote.seen())
	if code := run([]string{"--config", cfg, "--port", portOf(t, local.srv), "--remote", remote.addr(), "health"}); code != 0 {
		t.Fatalf("remote health: exit = %d, want 0", code)
	}
	if got := len(remote.seen()) - remoteHits; got != 1 {
		t.Fatalf("remote health hit the remote base %d times, want 1", got)
	}
	if got := len(local.seen()) - localHits; got != 0 {
		t.Fatalf("remote health touched the local base %d times, want 0", got)
	}
	req := remote.hit(t, http.MethodGet, "/healthz")
	_ = req // reached only if found

	// The health output names the base it probed and says the probe
	// is unauthenticated.
	out := captureStdout(t, func() {
		if code := run([]string{"--config", cfg, "--port", portOf(t, local.srv), "--remote", remote.addr(), "health"}); code != 0 {
			t.Errorf("remote health exit = %d, want 0", code)
		}
	})
	if !strings.Contains(out, remote.addr()) {
		t.Fatalf("health output %q does not name the remote base", out)
	}
	if !strings.Contains(out, "unauthenticated") {
		t.Fatalf("health output %q does not state the probe is unauthenticated", out)
	}
}

// TestRunStatusRemoteUnauthenticated: remote status is the health
// probe only (the supervisor PID file is a local file), says it is
// unauthenticated, and exits 1 when the remote gateway is unreachable.
func TestRunStatusRemoteUnauthenticated(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, "{}")
	out := captureStdout(t, func() {
		if code := run([]string{"--config", cfg, "--port", localUnused(t), "--remote", remote.addr(), "status"}); code != 0 {
			t.Errorf("remote status exit = %d, want 0", code)
		}
	})
	if !strings.Contains(out, remote.addr()) || !strings.Contains(out, "unauthenticated") {
		t.Fatalf("remote status output = %q, want the remote base and the unauthenticated note", out)
	}
	remote.hit(t, http.MethodGet, "/healthz")

	// Unreachable remote: exit 1.
	port := freeClosedPort(t)
	if code := run([]string{"--config", cfg, "--remote", fmt.Sprintf("127.0.0.1:%d", port), "status"}); code != 1 {
		t.Fatalf("remote status against a dead gateway: exit = %d, want 1", code)
	}
}

// TestRunStopRemote: without a credential the write action fails
// closed and sends NOTHING; with --key (or the env var) the POST goes
// to the REMOTE base with the bearer key. A local stop (no --remote)
// never touches the remote base.
func TestRunStopRemote(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, "{}")
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")

	// No credential: exit 2, no request sent.
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "stop"}); code != 2 {
		t.Fatalf("remote stop without a key: exit = %d, want 2", code)
	}
	if len(remote.seen()) != 0 {
		t.Fatalf("remote stop without a key sent requests: %+v", remote.seen())
	}

	// --key: the POST hits the remote /admin/shutdown with the bearer key.
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "--key", "sekrit-1", "stop"}); code != 0 {
		t.Fatalf("remote stop with --key: exit = %d, want 0", code)
	}
	req := remote.hit(t, http.MethodPost, "/admin/shutdown")
	if req.Auth != "Bearer sekrit-1" {
		t.Fatalf("remote stop Authorization = %q, want the --key value as a bearer token", req.Auth)
	}

	// Credential from the environment: same behaviour.
	remote.mu.Lock()
	remote.requests = nil
	remote.mu.Unlock()
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "env-key-2")
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "stop"}); code != 0 {
		t.Fatalf("remote stop with the env key: exit = %d, want 0", code)
	}
	req = remote.hit(t, http.MethodPost, "/admin/shutdown")
	if req.Auth != "Bearer env-key-2" {
		t.Fatalf("remote stop Authorization = %q, want the env key as a bearer token", req.Auth)
	}

	// Local stop (no --remote): nothing running locally, exit 0, and
	// the remote base is untouched.
	remote.mu.Lock()
	remote.requests = nil
	remote.mu.Unlock()
	if code := run([]string{"--config", cfg, "--port", fmt.Sprint(freeClosedPort(t)), "stop"}); code != 0 {
		t.Fatalf("local stop with no gateway: exit = %d, want 0", code)
	}
	if len(remote.seen()) != 0 {
		t.Fatalf("local stop touched the remote base: %+v", remote.seen())
	}
}

// TestRunRestartRemote: same contract as stop — credential required,
// POST /admin/restart on the remote base.
func TestRunRestartRemote(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, "{}")
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "restart"}); code != 2 {
		t.Fatalf("remote restart without a key: exit = %d, want 2", code)
	}
	if len(remote.seen()) != 0 {
		t.Fatalf("remote restart without a key sent requests: %+v", remote.seen())
	}
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "--key", "k3", "restart"}); code != 0 {
		t.Fatalf("remote restart with --key: exit = %d, want 0", code)
	}
	req := remote.hit(t, http.MethodPost, "/admin/restart")
	if req.Auth != "Bearer k3" {
		t.Fatalf("remote restart Authorization = %q", req.Auth)
	}
}

// TestRunLogsRemote: remote logs come from GET /api/logs with the
// gateway key and --lines maps to the limit; --follow is refused as
// local-only; without a key the command fails closed.
func TestRunLogsRemote(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	logsJSON := `{"captured":true,"lines":[{"line":"first"},{"line":"second"}],"total_captured":2}`
	remote := newRecordingGateway(t, logsJSON)
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")

	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "logs"}); code != 2 {
		t.Fatalf("remote logs without a key: exit = %d, want 2", code)
	}
	if len(remote.seen()) != 0 {
		t.Fatalf("remote logs without a key sent requests: %+v", remote.seen())
	}

	out := captureStdout(t, func() {
		if code := run([]string{"--config", cfg, "--remote", remote.addr(), "--key", "k4", "logs", "--lines", "7"}); code != 0 {
			t.Errorf("remote logs with --key: exit = %d, want 0", code)
		}
	})
	if !strings.Contains(out, "first") || !strings.Contains(out, "second") {
		t.Fatalf("remote logs output = %q, want the fetched lines", out)
	}
	req := remote.hit(t, http.MethodGet, "/api/logs")
	if req.Auth != "Bearer k4" {
		t.Fatalf("remote logs Authorization = %q", req.Auth)
	}
	if req.Query != "limit=7" {
		t.Fatalf("remote logs query = %q, want limit=7 (--lines)", req.Query)
	}

	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "--key", "k4", "logs", "--follow"}); code != 1 {
		t.Fatalf("remote logs --follow: exit = %d, want 1 (follow is local-only)", code)
	}
}

// TestRunMCPControlRemote: the mcp control commands target the
// --remote base; enable carries the --key bearer token; enable
// without any credential fails closed with no request.
func TestRunMCPControlRemote(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, "{}")
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")

	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "mcp", "status"}); code != 0 {
		t.Fatalf("remote mcp status: exit = %d, want 0", code)
	}
	remote.hit(t, http.MethodGet, "/api/mcp/status")

	// --key after the subcommand: parseArgs stores it, the control
	// command must still pick it up.
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "mcp", "enable", "sse", "--key", "k5"}); code != 0 {
		t.Fatalf("remote mcp enable with --key: exit = %d, want 0", code)
	}
	req := remote.hit(t, http.MethodPost, "/api/mcp/status")
	if req.Auth != "Bearer k5" {
		t.Fatalf("remote mcp enable Authorization = %q", req.Auth)
	}

	remote.mu.Lock()
	remote.requests = nil
	remote.mu.Unlock()
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "mcp", "enable", "sse"}); code != 2 {
		t.Fatalf("remote mcp enable without a key: exit = %d, want 2", code)
	}
	if len(remote.seen()) != 0 {
		t.Fatalf("remote mcp enable without a key sent requests: %+v", remote.seen())
	}

	// Credential from the environment works too.
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "env-k6")
	if code := run([]string{"--config", cfg, "--remote", remote.addr(), "mcp", "restart"}); code != 0 {
		t.Fatalf("remote mcp restart with the env key: exit = %d, want 0", code)
	}
	remote.hit(t, http.MethodPost, "/api/mcp/restart")
}

// TestRunMCPControlEnableKeyFlagPlacedEarly pins the --key placement
// bug this lane fixed: `--key K` BEFORE the mcp subcommand used to
// fall through to the environment only.
func TestRunMCPControlEnableKeyFlagPlacedEarly(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, "{}")
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	if code := run([]string{"--config", cfg, "--key", "early-k", "--remote", remote.addr(), "mcp", "enable", "streamable"}); code != 0 {
		t.Fatalf("mcp enable with --key before the subcommand: exit = %d, want 0", code)
	}
	req := remote.hit(t, http.MethodPost, "/api/mcp/status")
	if req.Auth != "Bearer early-k" {
		t.Fatalf("Authorization = %q, want the early --key value", req.Auth)
	}
}

// TestGatewayCredentialNeverHardcoded pins the credential source rule:
// flag wins over env, and with neither the credential is empty (the
// write actions then fail closed — see the stop/restart/mcp tests).
func TestGatewayCredentialNeverHardcoded(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	if got := gatewayCredential(options{}); got != "" {
		t.Fatalf("gatewayCredential with no flag and no env = %q, want empty (no hardcoded key)", got)
	}
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "env-value")
	if got := gatewayCredential(options{}); got != "env-value" {
		t.Fatalf("gatewayCredential env = %q", got)
	}
	if got := gatewayCredential(options{releaseKey: "flag-value"}); got != "flag-value" {
		t.Fatalf("gatewayCredential --key = %q, want the flag to win", got)
	}
}

// TestRemoteLogsResponseShape pins the parser against the real
// /api/logs payload shape (captured:false is an honest empty state).
func TestRemoteLogsResponseShape(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	remote := newRecordingGateway(t, `{"captured":false,"lines":[],"total_captured":0,"redaction":"always-on"}`)
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "k7")
	out := captureStdout(t, func() {
		if code := run([]string{"--config", cfg, "--remote", remote.addr(), "logs"}); code != 0 {
			t.Errorf("remote logs captured:false exit = %d, want 0", code)
		}
	})
	if !strings.Contains(out, "captured:false") || strings.Contains(out, "invented") {
		t.Fatalf("remote logs output for an empty capture = %q, want the honest empty state", out)
	}
	var payload struct {
		Redaction string `json:"redaction"`
	}
	if err := json.Unmarshal([]byte(`{"redaction":"always-on"}`), &payload); err != nil || payload.Redaction != "always-on" {
		t.Fatalf("shape sanity check failed: %v", err)
	}
}

// --- helpers ---

func portOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	return strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "127.0.0.1:")
}

func localUnused(t *testing.T) string {
	t.Helper()
	return fmt.Sprint(freeClosedPort(t))
}

// Silence an unused-warning risk if os stops being needed here.
var _ = os.Getenv

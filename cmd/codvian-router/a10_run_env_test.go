package main

// A10.2 RUN LIMITATION (item 4): buildRunEnv used to set only the
// OpenAI-wire, Anthropic and CODVIAN/CODVIAN variables — a launched
// Gemini-native CLI was never routed. It now also sets the
// Gemini-native pair (GOOGLE_GEMINI_BASE_URL + GEMINI_API_KEY), the
// same pattern as Anthropic.
//
// The reuse rule: when a gateway is ALREADY running, `run` reuses it
// without requiring CODVIAN_ROUTER_API_KEY by hand — it prints the
// exact per-shell command that sets the key (the raw key is
// hash-only in the config, exactly like the dashboard, where the
// operator types it into the Operator key field) plus the
// stop-first alternative, instead of the old vague refusal. With the
// key supplied it reuses the running gateway and launches the CLI.

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// a10GatewayMock serves /healthz (200) so gatewayRunning sees a live
// gateway, plus the provider endpoints a provider add probes.
func a10GatewayMock(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"mock-model"}]}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func a10MockPort(t *testing.T, rawURL string) int {
	t.Helper()
	hostport := strings.TrimPrefix(rawURL, "http://")
	_, portStr, err := net.SplitHostPort(hostport)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", hostport, err)
	}
	port := 0
	for _, c := range portStr {
		port = port*10 + int(c-'0')
	}
	return port
}

// a10ConfigWithMockGateway: init the isolated config, register the
// upstream mock as a provider, and point the config's listen port at
// the gateway mock.
func a10ConfigWithMockGateway(t *testing.T) (gatewayPort int, configPath string) {
	t.Helper()
	isolateUserDirs(t)
	gateway := a10GatewayMock(t)
	upstream := a10ProviderUpstream()
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}
	if c := run([]string{"provider", "add", upstream.URL, "sk-mock-key"}); c != 0 {
		t.Fatalf("provider add exit = %d, want 0", c)
	}
	path, err := resolveConfigPath("")
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load config: %v", err)
	}
	port := a10MockPort(t, gateway.URL)
	if err := cfg.SetListenPort(port); err != nil {
		t.Fatalf("SetListenPort: %v", err)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	return port, path
}

func TestRunReuseWithoutKeyPrintsExactCommands(t *testing.T) {
	gatewayPort, cfgPath := a10ConfigWithMockGateway(t)
	t.Setenv("CODVIAN_ROUTER_API_KEY", "")

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	var out, errOut bytes.Buffer
	code := runRunIO(options{model: "mock-model"}, []string{self, "-test.run=TestA10NoSuchChildProcess$"}, &bytes.Buffer{}, &out, &errOut)
	if code != 1 {
		t.Fatalf("run reusing a live gateway without a key exit = %d, want 1 (stderr %q)", code, errOut.String())
	}
	stderr := errOut.String()
	if !strings.Contains(stderr, "already running on 127.0.0.1") {
		t.Errorf("stderr %q does not name the running gateway", stderr)
	}
	// The exact per-shell commands that set the key.
	for _, want := range []string{
		"$env:CODVIAN_ROUTER_API_KEY=",
		"export CODVIAN_ROUTER_API_KEY=",
		"set CODVIAN_ROUTER_API_KEY=",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q does not carry the exact command %q", stderr, want)
		}
	}
	// The stop-first alternative, naming this config.
	if !strings.Contains(stderr, "codvian-router stop --config "+cfgPath) {
		t.Errorf("stderr %q does not carry the stop-first alternative for %s", stderr, cfgPath)
	}
	_ = gatewayPort
}

func TestRunReuseWithKeyLaunchesCLI(t *testing.T) {
	a10ConfigWithMockGateway(t)
	t.Setenv("CODVIAN_ROUTER_API_KEY", "crk_reuse-key")

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	var out, errOut bytes.Buffer
	// The launched CLI is the test binary with a filter matching no
	// test: it runs `go test` semantics (quick exit 0) as an ordinary
	// child process. The gateway mock means no gateway is spawned and
	// no ephemeral key is issued.
	code := runRunIO(options{model: "mock-model"}, []string{self, "-test.run=TestA10NoSuchChildProcess$"}, &bytes.Buffer{}, &out, &errOut)
	if code != 0 {
		t.Fatalf("run reusing a live gateway with the key exit = %d, want 0 (stdout %q, stderr %q)", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "reusing it") {
		t.Errorf("run stdout %q does not say the gateway is reused", out.String())
	}
	if strings.Contains(out.String(), "ephemeral key") {
		t.Errorf("reuse must not issue an ephemeral key: %q", out.String())
	}
}

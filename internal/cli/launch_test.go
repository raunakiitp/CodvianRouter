package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// launchGatewayMock is a REAL HTTP server standing in for the running
// gateway during the smoke tests: it answers the health probe and the
// admin routes launch uses to mint and revoke the per-launch session
// token, and it routes the chat call the launched tool makes — every
// response is computed from what actually arrived, nothing canned.
type launchGatewayMock struct {
	srv        *httptest.Server
	minted     int
	revoked    int
	chatCalls  int
	lastChatUA string
}

func newLaunchGatewayMock(t *testing.T) *launchGatewayMock {
	t.Helper()
	m := &launchGatewayMock{}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"mock-model"}]}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.chatCalls++
		m.lastChatUA = r.Header.Get("Authorization")
		model, _ := body["model"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   model,
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "routed"}}},
		})
	})
	mux.HandleFunc("/admin/keys", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(405)
			return
		}
		var req struct {
			Name      string `json:"name"`
			ExpiresAt string `json:"expires_at"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.ExpiresAt == "" {
			w.WriteHeader(400)
			return
		}
		m.minted++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"key_id":      fmt.Sprintf("gk_launch-%d", m.minted),
			"gateway_key": fmt.Sprintf("crk_launch-token-%d", m.minted),
		})
	})
	mux.HandleFunc("/admin/keys/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(405)
			return
		}
		m.revoked++
		w.WriteHeader(200)
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

// writeLaunchTestConfig writes a real router config whose listen port
// is the mock's, plus one configured provider (the mock itself), so
// launch sees a configured router with a live gateway.
func writeLaunchTestConfig(t *testing.T, hostPort string) string {
	t.Helper()
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{
  "version": 1,
  "listen": "%s",
  "data_dir": "%s",
  "providers": [
    {"id": "prov-mock", "name": "Mock provider", "base_url": "%s", "wire_format": "openai", "enabled": true}
  ]
}
`, hostPort, strings.ReplaceAll(filepath.ToSlash(t.TempDir()), "\\", "\\\\"), hostPort)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// launchTestBinaryPath returns the test binary to stand in for the
// launched tool (the child helper makes the REAL routed call).
func launchTestBinaryPath(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return self
}

// TestLaunchSmokeHelperChild is the launched child: it performs one
// REAL chat call against the gateway it was pointed at (via the
// launch environment) and exits 0 only when a routed answer arrives.
// It is driven by the launch-smoke tests via launchLookPath override;
// it never runs as a normal test.
func TestLaunchSmokeHelperChild(t *testing.T) {
	if os.Getenv("LAUNCH_SMOKE_CHILD") != "1" {
		return
	}
	base := os.Getenv("OPENAI_BASE_URL")
	key := os.Getenv("OPENAI_API_KEY")
	if base == "" || key == "" {
		fmt.Fprintln(os.Stderr, "child: missing launch environment")
		os.Exit(3)
	}
	body := `{"model":"mock-model","messages":[{"role":"user","content":"ping"}]}`
	req, err := http.NewRequest("POST", base+"/chat/completions", strings.NewReader(body))
	if err != nil {
		os.Exit(3)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{Timeout: 10 * 1e9}).Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "child: call failed: %v\n", err)
		os.Exit(4)
	}
	defer resp.Body.Close()
	var got map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "child: HTTP %d decode=%v\n", resp.StatusCode, err)
		os.Exit(5)
	}
	choices, _ := got["choices"].([]any)
	if len(choices) == 0 {
		fmt.Fprintln(os.Stderr, "child: no choices in the routed answer")
		os.Exit(6)
	}
	fmt.Fprintln(os.Stdout, "child: routed session confirmed")
	os.Exit(0)
}

// TestLaunchSubsystem is the launch gate: help without a terminal,
// honest refusals, and one launch-smoke per tool family proving the
// tool starts through the gateway and receives a routed session.
func TestLaunchSubsystem(t *testing.T) {
	t.Run("help lists the 19 wired tools without a terminal", func(t *testing.T) {
		var out, errOut strings.Builder
		code := RunLaunch(CLIOptions{In: strings.NewReader(""), Out: &out, ErrOut: &errOut}, []string{"--help"})
		if code != 0 {
			t.Fatalf("launch --help exit = %d (stderr %q)", code, errOut.String())
		}
		if !strings.Contains(out.String(), "codvian launch") {
			t.Errorf("help does not name the command: %q", out.String())
		}
		tools := LaunchTools()
		if len(tools) != 19 {
			t.Fatalf("LaunchTools = %d, want 19", len(tools))
		}
		for _, tool := range tools {
			if !strings.Contains(out.String(), tool.Name) {
				t.Errorf("help does not list tool %q", tool.Name)
			}
			if tool.Family != "openai" && tool.Family != "anthropic" && tool.Family != "gemini" {
				t.Errorf("tool %s has unknown family %q", tool.Name, tool.Family)
			}
		}
	})

	t.Run("unknown tool is an honest error", func(t *testing.T) {
		var out, errOut strings.Builder
		code := RunLaunch(CLIOptions{Out: &out, ErrOut: &errOut}, []string{"no-such-tool"})
		if code != 2 {
			t.Fatalf("unknown tool exit = %d, want 2", code)
		}
		if !strings.Contains(errOut.String(), "launchable tools are") {
			t.Errorf("stderr %q does not list the tools", errOut.String())
		}
	})

	t.Run("missing binary refuses honestly", func(t *testing.T) {
		old := launchLookPath
		launchLookPath = func(name string) (string, error) { return "", fmt.Errorf("not found") }
		t.Cleanup(func() { launchLookPath = old })
		var out, errOut strings.Builder
		code := RunLaunch(CLIOptions{Out: &out, ErrOut: &errOut}, []string{"codex"})
		if code != 1 {
			t.Fatalf("missing binary exit = %d, want 1", code)
		}
		if !strings.Contains(errOut.String(), "not found on PATH") || !strings.Contains(errOut.String(), "nothing was launched") {
			t.Errorf("stderr %q does not refuse honestly", errOut.String())
		}
	})

	families := map[string]string{"openai": "codex", "anthropic": "claude", "gemini": "gemini"}
	for family, tool := range families {
		t.Run("launch-smoke "+family+" ("+tool+")", func(t *testing.T) {
			mock := newLaunchGatewayMock(t)
			hostPort := strings.TrimPrefix(mock.srv.URL, "http://")
			cfgPath := writeLaunchTestConfig(t, hostPort)
			t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "crk_admin-for-mock")

			// The "tool binary" is this test binary running the
			// helper child, which makes a REAL chat call through the
			// gateway and exits 0 only on a routed answer.
			oldLook := launchLookPath
			launchLookPath = func(name string) (string, error) { return launchTestBinaryPath(t), nil }
			t.Cleanup(func() { launchLookPath = oldLook })
			t.Setenv("LAUNCH_SMOKE_CHILD", "1")

			var out, errOut strings.Builder
			code := RunLaunch(CLIOptions{
				ConfigPath: cfgPath,
				In:         strings.NewReader(""),
				Out:        &out,
				ErrOut:     &errOut,
			}, []string{tool, "--model", "mock-model", "-test.run=TestLaunchSmokeHelperChild$", "-test.v=false"})
			if code != 0 {
				t.Fatalf("launch %s exit = %d\nstdout:\n%s\nstderr:\n%s", tool, code, out.String(), errOut.String())
			}
			if mock.minted != 1 {
				t.Errorf("minted %d session tokens, want exactly 1 per launch", mock.minted)
			}
			if mock.revoked != 1 {
				t.Errorf("revoked %d session tokens, want exactly 1 on exit", mock.revoked)
			}
			if mock.chatCalls != 1 {
				t.Errorf("the gateway saw %d chat calls, want 1 (the tool's routed session)", mock.chatCalls)
			}
			if !strings.Contains(mock.lastChatUA, "crk_launch-token-") {
				t.Errorf("the routed session did not use the minted session token (Authorization %q)", mock.lastChatUA)
			}
			if !strings.Contains(out.String(), "session token minted on the running gateway") {
				t.Errorf("launch output does not report the minted token:\n%s", out.String())
			}
			if !strings.Contains(out.String(), "launching "+tool+" (family "+family+")") {
				t.Errorf("launch output does not report the tool and family:\n%s", out.String())
			}
		})
	}

	t.Run("gateway status sees the running gateway", func(t *testing.T) {
		mock := newLaunchGatewayMock(t)
		cfgPath := writeLaunchTestConfig(t, strings.TrimPrefix(mock.srv.URL, "http://"))
		var out, errOut strings.Builder
		code := RunGateway(CLIOptions{ConfigPath: cfgPath, Out: &out, ErrOut: &errOut}, []string{"status"})
		if code != 0 {
			t.Fatalf("gateway status exit = %d (stdout %q, stderr %q)", code, out.String(), errOut.String())
		}
		if !strings.Contains(out.String(), "gateway running") {
			t.Errorf("status output does not report the running gateway: %q", out.String())
		}
	})

	t.Run("gateway status reports not-running honestly", func(t *testing.T) {
		cfgPath := writeLaunchTestConfig(t, "127.0.0.1:1")
		var out, errOut strings.Builder
		code := RunGateway(CLIOptions{ConfigPath: cfgPath, Out: &out, ErrOut: &errOut}, []string{"status"})
		if code != 1 {
			t.Fatalf("gateway status (dead) exit = %d, want 1", code)
		}
		if !strings.Contains(out.String(), "NOT running") {
			t.Errorf("status output does not say the gateway is down: %q", out.String())
		}
	})

	t.Run("gateway help works without a terminal", func(t *testing.T) {
		var out, errOut strings.Builder
		code := RunGateway(CLIOptions{In: strings.NewReader(""), Out: &out, ErrOut: &errOut}, []string{"--help"})
		if code != 0 {
			t.Fatalf("gateway --help exit = %d", code)
		}
		for _, want := range []string{"status", "keep", "stop"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("gateway help misses %s", want)
			}
		}
	})
}

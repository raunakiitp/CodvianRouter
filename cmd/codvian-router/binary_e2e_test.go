// End-to-end test: the REAL router binary is built from this package,
// booted with an isolated config and a local stub upstream provider,
// and probed over real HTTP — health, the dashboard feed, chat
// completions routed through the stub, and auth refusal. Everything
// here runs exactly what an operator runs: the same binary, the same
// subcommands, the same wire.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// e2eUpstream is the stub OpenAI-wire provider the binary is pointed
// at. It counts its chat calls and echoes a fixed answer.
type e2eUpstream struct {
	mu        sync.Mutex
	chatCalls int
	models    []string
}

func (u *e2eUpstream) handler() http.Handler {
	// Catch-all (not a mux): the binary probes several discovery
	// paths while adding a provider, and every non-chat GET is
	// answered with the model list it expects.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") && r.Method == http.MethodPost {
			u.chat(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"object":"list","data":[{"id":"e2e-model","object":"model"}]}`)
	})
}

func (u *e2eUpstream) chat(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	u.chatCalls++
	u.mu.Unlock()
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	u.mu.Lock()
	u.models = append(u.models, req.Model)
	u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprint(w, `{"id":"cmpl-e2e","object":"chat.completion","model":"`+req.Model+`",`+
		`"choices":[{"index":0,"message":{"role":"assistant","content":"e2e stub answer"},"finish_reason":"stop"}],`+
		`"usage":{"prompt_tokens":3,"completion_tokens":3,"total_tokens":6}}`)
}

func (u *e2eUpstream) callCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.chatCalls
}

func (u *e2eUpstream) askedModels() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.models...)
}

// TestBinaryE2EBootsAndServes: build → init → validate → provider add
// → serve → probe /healthz, /dashboard, chat completions (with and
// without a key) → verify the stub upstream actually served the
// request.
func TestBinaryE2EBootsAndServes(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e binary boot skipped in -short mode")
	}

	// Build the real binary (native temp path — never an MSYS /tmp).
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "router")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	// Stub upstream: the binary will dial this over loopback.
	up := &e2eUpstream{}
	upstream := httptest.NewServer(up.handler())
	defer upstream.Close()

	// Isolated home so the binary never touches a real config.
	home := t.TempDir()
	cfgPath := filepath.Join(home, "config.json")
	keyPath := filepath.Join(home, "gateway-key.txt")
	env := append(os.Environ(),
		"HOME="+home, "USERPROFILE="+home, "APPDATA="+home, "LOCALAPPDATA="+home,
		"XDG_CONFIG_HOME="+home, "XDG_DATA_HOME="+home,
		// The stub upstream is a LOCAL provider on loopback — the
		// documented operator opt-in for local Ollama-style setups.
		"CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1",
		// This test asserts serving behaviour, not host state:
		// the production load shedder reads real host CPU/memory,
		// so a busy CI runner would shed the chat call below
		// nondeterministically. Shedding is pinned separately by
		// the admission tests with a fake prober.
		"CODVIAN_ROUTER_DISABLE_LOADSHED=1",
	)

	run := func(name string, args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Env = env
		cmd.Dir = home
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return buf.String(), code
	}

	// init: writes the config and the gateway key to the key file.
	if out, code := run(bin, "--config", cfgPath, "init", "--key-file", keyPath); code != 0 {
		t.Fatalf("init failed (exit %d):\n%s", code, out)
	}
	// validate: fail fast on a config the server would refuse.
	if out, code := run(bin, "--config", cfgPath, "validate"); code != 0 {
		t.Fatalf("validate failed (exit %d):\n%s", code, out)
	}
	// provider add: register the stub upstream (persisted to config).
	if out, code := run(bin, "--config", cfgPath, "provider", "add", upstream.URL, "sk-e2e-stub", "--name", "stub"); code != 0 {
		t.Fatalf("provider add failed (exit %d):\n%s", code, out)
	}

	// Read the gateway key the init step wrote.
	keyRaw, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read gateway key file: %v", err)
	}
	key := strings.TrimSpace(string(keyRaw))
	if key == "" {
		t.Fatal("gateway key file is empty")
	}

	// Boot the server on a loopback port we reserved.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	serve := exec.CommandContext(ctx, bin, "--config", cfgPath, "serve", "--listen", fmt.Sprintf("127.0.0.1:%d", port))
	serve.Env = env
	serve.Dir = home
	logs := &bytes.Buffer{}
	serve.Stdout = logs
	serve.Stderr = logs
	if err := serve.Start(); err != nil {
		t.Fatalf("serve start: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		done := make(chan struct{})
		go func() { _ = serve.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = serve.Process.Kill()
			<-done
		}
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", port)

	// Readiness: poll /healthz until the server answers 200.
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if strings.TrimSpace(string(body)) != `{"status":"ok"}` {
					t.Fatalf("healthz body = %q; want {\"status\":\"ok\"}", body)
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never became healthy:\n%s", logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}

	// Dashboard: served without auth, real HTML naming the product.
	resp, err := http.Get(base + "/dashboard")
	if err != nil {
		t.Fatalf("GET /dashboard: %v", err)
	}
	dashBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard status = %d; want 200", resp.StatusCode)
	}
	if !bytes.Contains(dashBody, []byte("Codvian Router")) {
		t.Error("dashboard does not name Codvian Router")
	}

	// Chat completions WITH the gateway key: routed through the stub
	// upstream over the real wire.
	chatBody := `{"model":"e2e-model","messages":[{"role":"user","content":"hello from e2e"}]}`
	req, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(chatBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions: %v", err)
	}
	respBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, body = %s; want 200", resp.StatusCode, respBytes)
	}
	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil {
		t.Fatalf("chat response is not JSON: %v\n%s", err, respBytes)
	}
	if len(chatResp.Choices) == 0 || chatResp.Choices[0].Message.Content != "e2e stub answer" {
		t.Errorf("chat content = %+v; want the stub upstream's answer", chatResp.Choices)
	}
	if chatResp.Model != "e2e-model" {
		t.Errorf("model = %q; want the requested model echoed", chatResp.Model)
	}
	if got := up.callCount(); got != 1 {
		t.Errorf("stub upstream chat calls = %d; want exactly 1", got)
	}
	if models := up.askedModels(); len(models) != 1 || models[0] != "e2e-model" {
		t.Errorf("stub upstream saw models %v; want [e2e-model]", models)
	}

	// Chat completions WITHOUT the key: refused before the upstream.
	req, _ = http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(chatBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST without key: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("chat without key status = %d; want 401", resp.StatusCode)
	}
	if got := up.callCount(); got != 1 {
		t.Errorf("stub upstream chat calls after unauthenticated request = %d; want still 1", got)
	}
}

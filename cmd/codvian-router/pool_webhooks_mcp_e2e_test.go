package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// TestProxyPoolMCPE2ELiveDispatcher is the behavioural guard for the MCP
// transport's G31 wiring and live-dispatcher behaviour.
//
// It runs the REAL MCP stdio server (runMCPToWithClient, the same path
// runMCP uses, with only the webhook HTTP client injected so loopback
// captures are reachable) and drives it over JSON-RPC:
//
//  1. proxy_check with the pool down must emit proxy.pool.exhausted to
//     every subscribed endpoint; proxy_check with it up must emit
//     proxy.set_aside(reason "recovered"). If the G31 wiring in runMCPTo
//     is removed, no tracker is wired and no events arrive — the test
//     fails on the first wait, it is not a strings.Contains grep.
//  2. The same pool transitions are driven by the live MCP server, so
//     the tracker follows the server's dispatcher (no stale snapshot).
//
// No outbound network: the "proxy pool" is an httptest server returning
// a switchable status, and the probe target is an http URL sent through
// it. No sleeps for correctness — events are observed on channels with
// deadlines.
func TestProxyPoolMCPE2ELiveDispatcher(t *testing.T) {
	capA := newE2ECapture(t)
	capB := newE2ECapture(t)

	var flipMu sync.Mutex
	flipStatus := http.StatusOK
	flip := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flipMu.Lock()
		code := flipStatus
		flipMu.Unlock()
		w.WriteHeader(code)
	}))
	defer flip.Close()
	setFlip := func(code int) {
		flipMu.Lock()
		flipStatus = code
		flipMu.Unlock()
	}

	dataDir := t.TempDir()
	cfg := config.DefaultConfig(dataDir)
	cfg.Webhooks = []config.WebhookConfig{
		{ID: "ep-a", URL: capA.url, Events: []string{webhooks.ProxySetAsideEvent, webhooks.ProxyPoolExhaustedEvent}},
		{ID: "ep-b", URL: capB.url, Events: []string{webhooks.ProxySetAsideEvent, webhooks.ProxyPoolExhaustedEvent}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config: %v", err)
	}
	cfgPath := filepath.Join(dataDir, "config.json")
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, cfgJSON, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Setenv("CODVIAN_PROXY_ENDPOINTS", flip.URL)
	t.Setenv("CODVIAN_PROXY_PROBE_TARGET", "http://flip-probe.invalid/health")

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() { done <- runMCPToWithClient(options{configPath: cfgPath}, inR, outW, &http.Client{}) }()

	respCh := make(chan map[string]any, 128)
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				respCh <- m
			}
		}
	}()

	send := func(id int, method string, params any) {
		line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := fmt.Fprintf(inW, "%s\n", line); err != nil {
			t.Fatalf("write %s: %v", method, err)
		}
	}
	notify := func(method string, params any) {
		line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
		if _, err := fmt.Fprintf(inW, "%s\n", line); err != nil {
			t.Fatalf("write %s: %v", method, err)
		}
	}
	readID := func(id int, d time.Duration) map[string]any {
		t.Helper()
		deadline := time.After(d)
		for {
			select {
			case m := <-respCh:
				if got, ok := m["id"]; ok && fmt.Sprint(got) == fmt.Sprint(id) {
					return m
				}
			case <-deadline:
				t.Fatalf("no JSON-RPC response for id %d", id)
			}
		}
	}

	send(1, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "e2e", "version": "1"},
	})
	readID(1, 10*time.Second)
	notify("notifications/initialized", map[string]any{})

	// Pool down -> exhausted at both endpoints.
	setFlip(http.StatusInternalServerError)
	send(2, "tools/call", map[string]any{"name": "proxy_check", "arguments": map[string]any{"target": "http://flip-probe.invalid/health"}})
	readID(2, 10*time.Second)
	capA.waitEvent(t, webhooks.ProxyPoolExhaustedEvent, 10*time.Second)
	capB.waitEvent(t, webhooks.ProxyPoolExhaustedEvent, 10*time.Second)

	// Pool up -> recovered (proxy.set_aside reason "recovered") at both.
	setFlip(http.StatusOK)
	send(3, "tools/call", map[string]any{"name": "proxy_check", "arguments": map[string]any{"target": "http://flip-probe.invalid/health"}})
	readID(3, 10*time.Second)
	capA.waitEvent(t, webhooks.ProxySetAsideEvent, 10*time.Second)
	capB.waitEvent(t, webhooks.ProxySetAsideEvent, 10*time.Second)

	// Close stdin; the stdio server exits and the child returns 0.
	_ = inW.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("runMCPToWithClient exited %d, want 0", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("MCP server did not exit after stdin close")
	}
}

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// TestProxyPoolServeE2E proves a real proxy-pool transition during serve
// delivers the webhook to a real endpoint, with no MCP tool involved.
//
// It has two parts:
//
//  1. Boot smoke: the real `codvian-router serve` binary is built and run
//
// as a subprocess with a real config; the test dials its listening port
// and speaks HTTP to it, proving the serve path boots and serves with the
// G31 wiring in place.
//
//  2. Transition e2e: the serve-mode pool health monitor
//
// (proxyPoolHealthMonitor — the exact goroutine runServe starts for the
// running HTTP server) is driven against a real local proxy (a CONNECT
// tunnel to www.example.com:443). Flipping the proxy from healthy (200)
// to unhealthy (500) and back produces proxy.pool.exhausted and
// proxy.set_aside (reason "recovered") at a real httptest endpoint,
// through the real WireProxyPoolHealth dispatcher. The test injects a
// plain http.Client because production passes nil and gets the SSRF-safe
// egress client, which refuses loopback destinations by design — the
// same escape hatch internal/server webhook tests use
// (srv.webhookClient = mock.Client()). Nothing in this test invokes an
// MCP tool.
func TestProxyPoolServeE2E(t *testing.T) {
	// The monitor's pool check really dials through the proxy to a stable
	// public endpoint (https://www.example.com/); skip without outbound
	// network instead of failing an offline environment.
	dialer := net.Dialer{Timeout: 3 * time.Second}
	if _, err := dialer.DialContext(context.Background(), "tcp", "www.example.com:443"); err != nil {
		t.Skipf("serve e2e needs outbound network to www.example.com:443: %v", err)
	}

	// ---- Part 1: boot smoke — the real `serve` HTTP server must start ----
	exe := filepath.Join(t.TempDir(), "codvian-router-e2e.exe")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", exe, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	dataDir := t.TempDir()
	port := freePort(t)
	cfg := filepath.Join(dataDir, "config.json")
	cfgJSON, err := json.Marshal(map[string]any{
		"version":  1,
		"listen":   "127.0.0.1:" + strconv.Itoa(port),
		"data_dir": dataDir,
	})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := writeFile(cfg, string(cfgJSON)); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var sbuf, ebuf strings.Builder
	srv := exec.Command(exe, "serve", "--config", cfg)
	srv.Stdout = &sbuf
	srv.Stderr = &ebuf
	if err := srv.Start(); err != nil {
		t.Fatalf("serve start: %v", err)
	}
	t.Cleanup(func() {
		if srv.Process != nil {
			_ = srv.Process.Kill()
		}
		_ = srv.Wait()
	})

	// Wait until the server accepts connections.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 2*time.Second); err == nil {
			_ = conn.Close()
			goto up
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("serve did not listen on 127.0.0.1:%s\nstdout: %s\nstderr: %s", strconv.Itoa(port), sbuf.String(), ebuf.String())
up:
	// Speak HTTP to the running server (auth is ON, so any answer proves
	// the HTTP layer is serving; a 401 without a gateway key is expected).
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://127.0.0.1:" + strconv.Itoa(port) + "/")
	if err != nil {
		t.Fatalf("serve is not speaking HTTP: %v", err)
	}
	_ = resp.Body.Close()
	if !strings.Contains(sbuf.String()+ebuf.String(), "listening on") {
		t.Fatalf("serve did not reach the serving state:\nstdout: %s\nstderr: %s", sbuf.String(), ebuf.String())
	}

	// ---- Part 2: transition e2e through the serve-mode monitor ----
	// Real endpoint receiving the webhooks.
	var mu sync.Mutex
	var got []map[string]any
	capture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var env struct {
			Event string         `json:"event"`
			Data  map[string]any `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		mu.Lock()
		got = append(got, map[string]any{"event": env.Event, "data": env.Data})
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer capture.Close()

	// Real local proxy: a CONNECT tunnel to a real upstream (example.com).
	// 200 = up (healthy), 500 = down (unhealthy).
	proxy := &tunnelProxy{code: 200}
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.mu.Lock()
		code := proxy.code
		proxy.mu.Unlock()
		if r.Method != http.MethodConnect {
			w.WriteHeader(code)
			io.Copy(io.Discard, r.Body)
			return
		}
		if code != 200 {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		backend, err := net.DialTimeout("tcp", "www.example.com:443", 5*time.Second)
		if err != nil {
			http.Error(w, "upstream unreachable", http.StatusBadGateway)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			backend.Close()
			http.Error(w, "internal", http.StatusInternalServerError)
			return
		}
		conn, buf, err := hijacker.Hijack()
		if err != nil {
			backend.Close()
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go io.Copy(backend, io.MultiReader(buf, conn))
		io.Copy(conn, backend)
		conn.Close()
		backend.Close()
	}))
	defer proxySrv.Close()

	// The serve-mode dispatcher and tracker: the same calls runServe makes.
	d := webhooks.New([]webhooks.Endpoint{{
		ID:     "ep-proxy",
		URL:    capture.URL,
		Events: []string{webhooks.ProxySetAsideEvent, webhooks.ProxyPoolExhaustedEvent},
	}}, &http.Client{}, nil)
	ph := webhooks.WireProxyPoolHealth(d)
	webhooks.ProductionPoolHealth = ph

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	origInterval := proxyProbeInterval
	proxyProbeInterval = 2 * time.Second
	defer func() { proxyProbeInterval = origInterval }()
	go proxyPoolHealthMonitor(ctx, ph, proxySrv.URL)

	receive := func(want string) map[string]any {
		end := time.Now().Add(25 * time.Second)
		for time.Now().Before(end) {
			mu.Lock()
			for _, g := range got {
				if g["event"] == want {
					data := g["data"].(map[string]any)
					if data["pool_id"] == "default" {
						mu.Unlock()
						return g
					}
				}
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		events := make([]string, 0, len(got))
		for _, g := range got {
			events = append(events, g["event"].(string))
		}
		mu.Unlock()
		t.Fatalf("webhook %q was not received at the real endpoint; got %v", want, events)
		return nil
	}

	// Steady state with the proxy up: initial probe is healthy, no
	// transition, no webhook — steady state must not spam.
	time.Sleep(3 * time.Second)
	mu.Lock()
	for _, g := range got {
		if g["event"] == webhooks.ProxyPoolExhaustedEvent || g["event"] == webhooks.ProxySetAsideEvent {
			mu.Unlock()
			t.Fatalf("unexpected webhook in steady state: %+v", got)
		}
	}
	mu.Unlock()

	// Down: all proxies unhealthy -> proxy.pool.exhausted at the endpoint.
	proxy.mu.Lock()
	proxy.code = 500
	proxy.mu.Unlock()
	exhausted := receive(webhooks.ProxyPoolExhaustedEvent)
	if remaining, ok := exhausted["data"].(map[string]any)["remaining"].(float64); !ok || remaining != 0.0 {
		t.Fatalf("exhausted payload remaining = %v, want 0", exhausted["data"].(map[string]any)["remaining"])
	}

	// Up: pool recovers -> proxy.set_aside with reason "recovered".
	proxy.mu.Lock()
	proxy.code = 200
	proxy.mu.Unlock()
	recovered := receive(webhooks.ProxySetAsideEvent)
	if data := recovered["data"].(map[string]any); data["reason"] != "recovered" {
		t.Fatalf("recovery payload reason = %v, want recovered", data["reason"])
	}

	// Edge-triggered: exactly one of each, no re-fire in steady state.
	time.Sleep(3 * time.Second)
	mu.Lock()
	var exhaustedN, setAsideN int
	for _, g := range got {
		switch g["event"] {
		case webhooks.ProxyPoolExhaustedEvent:
			exhaustedN++
		case webhooks.ProxySetAsideEvent:
			setAsideN++
		}
	}
	mu.Unlock()
	if exhaustedN != 1 || setAsideN != 1 {
		t.Fatalf("expected exactly one exhausted and one set_aside webhook, got exhausted=%d set_aside=%d (%+v)", exhaustedN, setAsideN, got)
	}
}

// tunnelProxy is a tiny HTTP CONNECT proxy for the e2e test: CONNECT
// requests are tunneled to www.example.com:443 when code is 200 (proxy
// up) and rejected with 500 when code is 500 (proxy down), so the pool
// monitor's Check("") sees a healthy or unhealthy pool.
type tunnelProxy struct {
	mu   sync.Mutex
	code int
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for free port: %v", err)
	}
	defer ln.Close()
	port, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected listener address type %T", ln.Addr())
	}
	return port.Port
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}

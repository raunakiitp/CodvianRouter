package main

import (
	"bytes"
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

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// TestProxyPoolServeE2ELiveDispatcher is the behavioural guard for the
// serve-mode G31 wiring and for the live-dispatcher requirement.
//
// It runs the REAL production serve path (runServeWith with the same
// openStack/server construction runServe uses, only the webhook client is
// injectable so loopback captures are reachable — production correctly
// refuses loopback through the SSRF-safe egress client) and drives it
// end to end:
//
//  1. a real proxy pool goes down, then up; the serve-mode monitor must
//     deliver proxy.pool.exhausted and proxy.set_aside(reason
//     "recovered") to real subscribed endpoints. If the G31 wiring in
//     runServe is commented out, no monitor runs and this test fails on
//     the first wait — it is not a strings.Contains grep.
//  2. DELETE /api/webhooks/ep-a through the HTTP API, then another
//     pool transition: the surviving endpoint must receive it and the
//     deleted endpoint must receive nothing. That proves the tracker is
//     bound to the server's LIVE dispatcher and rebinds on rebuild, not
//     to a startup snapshot.
//
// No outbound network, no fixed sleeps for correctness: events are
// observed on channels with deadlines, and the only waits are quiet
// windows derived from the monitor interval for the negative assertions.
func TestProxyPoolServeE2ELiveDispatcher(t *testing.T) {
	capA := newE2ECapture(t)
	capB := newE2ECapture(t)

	// The "proxy pool": an HTTP proxy that returns a switchable status
	// for every request. The pool probes an http target through it, so
	// the status is the pool health; no outbound traffic.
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

	// Real serve config: one admin gateway key, two subscribed webhook
	// endpoints, and the proxy pool supplied through the environment the
	// production monitor reads.
	dataDir := t.TempDir()
	key, raw, err := config.IssueKey("e2e-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue admin key: %v", err)
	}
	cfg := config.DefaultConfig(dataDir)
	cfg.Listen = "127.0.0.1:" + strconv.Itoa(freePort(t))
	cfg.GatewayKeys = []config.GatewayKey{key}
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

	interval := 200 * time.Millisecond
	t.Setenv("CODVIAN_PROXY_ENDPOINTS", flip.URL)
	t.Setenv("CODVIAN_PROXY_PROBE_TARGET", "http://flip-probe.invalid/health")
	t.Setenv("CODVIAN_PROXY_HEALTH_INTERVAL", interval.String())

	// Run the real serve path in a child process (the test binary itself,
	// with the test-only plain-client seam) so teardown is a real process
	// exit and the audit DB lock is released. The G31 wiring, monitor and
	// live-dispatcher rebind are the production ones; only the webhook
	// HTTP client is injectable so loopback captures are reachable.
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=TestServeProcessHelper", "-test.v=false")
	cmd.Env = append(os.Environ(),
		"CODVIAN_TEST_SERVE_HELPER=1",
		"CODVIAN_TEST_CONFIG="+cfgPath,
	)
	var childOut bytes.Buffer
	cmd.Stdout = &childOut
	cmd.Stderr = &childOut
	if err := cmd.Start(); err != nil {
		t.Fatalf("start serve helper: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	base := "http://" + cfg.Listen
	waitHTTP(t, base+"/healthz", raw, 200, 20*time.Second, "serve helper did not become ready")

	// Steady state must be quiet: the pool is up and no transition has
	// happened, so there must be no webhooks yet.
	assertSilentFor(t, capA, 5*interval, "serve startup steady state")
	assertSilentFor(t, capB, 5*interval, "serve startup steady state")

	// Pool down -> exhausted at both endpoints.
	setFlip(http.StatusInternalServerError)
	excA := capA.waitEvent(t, webhooks.ProxyPoolExhaustedEvent, 10*time.Second)
	excB := capB.waitEvent(t, webhooks.ProxyPoolExhaustedEvent, 10*time.Second)
	if excA.Remaining != 0 || excB.Remaining != 0 {
		t.Fatalf("exhausted remaining = %v/%v, want 0/0", excA.Remaining, excB.Remaining)
	}

	// Pool up -> recovered (proxy.set_aside reason "recovered") at both.
	setFlip(http.StatusOK)
	if got := capA.waitEvent(t, webhooks.ProxySetAsideEvent, 10*time.Second); got.Reason != "recovered" {
		t.Fatalf("recovery reason = %q, want recovered", got.Reason)
	}
	if got := capB.waitEvent(t, webhooks.ProxySetAsideEvent, 10*time.Second); got.Reason != "recovered" {
		t.Fatalf("recovery reason = %q, want recovered", got.Reason)
	}

	// Delete ep-a through the real HTTP API.
	resp, body := httpDo(t, base+"/api/webhooks/ep-a", http.MethodDelete, raw, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete ep-a status = %d, want 200: %s", resp.StatusCode, body)
	}
	resp, body = httpDo(t, base+"/api/webhooks", http.MethodGet, raw, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list after delete status = %d, want 200: %s", resp.StatusCode, body)
	}
	var list struct {
		Webhooks []struct {
			ID string `json:"id"`
		} `json:"webhooks"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Webhooks) != 1 || list.Webhooks[0].ID != "ep-b" {
		t.Fatalf("webhooks after delete = %+v, want only ep-b", list.Webhooks)
	}
	aCountAfterDelete := capA.count()

	// Another pool transition: the live dispatcher must deliver to the
	// surviving ep-b and must NOT attempt the deleted ep-a.
	setFlip(http.StatusInternalServerError)
	capB.waitEvent(t, webhooks.ProxyPoolExhaustedEvent, 10*time.Second)
	// A stale dispatcher would have delivered within one interval; wait a
	// quiet window derived from the monitor interval, then assert no new
	// delivery to the deleted endpoint.
	assertSilentSince(t, capA, aCountAfterDelete, 5*interval, "after deleting ep-a")

	// Recovery after deletion: ep-b gets it, ep-a stays silent.
	setFlip(http.StatusOK)
	if got := capB.waitEvent(t, webhooks.ProxySetAsideEvent, 10*time.Second); got.Reason != "recovered" {
		t.Fatalf("post-delete recovery reason = %q, want recovered", got.Reason)
	}
	assertSilentSince(t, capA, aCountAfterDelete, 5*interval, "after deleting ep-a (recovery)")

	// Shut the real serve path down cleanly.
	resp, body = httpDo(t, base+"/admin/shutdown", http.MethodPost, raw, "")
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("shutdown status = %d, want 202: %s", resp.StatusCode, body)
	}
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("serve helper exited: %v\n%s", err, childOut.String())
		}
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("serve helper did not exit after /admin/shutdown\n%s", childOut.String())
	}
}

// TestServeProcessHelper is the child process for the serve e2e: it runs
// the real serve path with the test-only plain webhook client so loopback
// captures are reachable. It exits when the parent posts /admin/shutdown.
// When run directly (no CODVIAN_TEST_SERVE_HELPER) it skips.
func TestServeProcessHelper(t *testing.T) {
	if os.Getenv("CODVIAN_TEST_SERVE_HELPER") != "1" {
		t.Skip("serve-process helper, spawned by TestProxyPoolServeE2ELiveDispatcher")
	}
	cfgPath := os.Getenv("CODVIAN_TEST_CONFIG")
	if cfgPath == "" {
		t.Fatal("CODVIAN_TEST_CONFIG not set")
	}
	code := runServeWith(options{configPath: cfgPath}, &http.Client{})
	if code != 0 {
		os.Exit(code)
	}
}

// e2EEvent is one decoded webhook envelope.
type e2EEvent struct {
	Event     string
	Reason    string
	Remaining float64
}

// e2ECapture is a real HTTP webhook endpoint that records envelopes and
// exposes them on a channel plus a count for negative assertions.
type e2ECapture struct {
	mu     sync.Mutex
	url    string
	events []e2EEvent
	ch     chan e2EEvent
}

func newE2ECapture(t *testing.T) *e2ECapture {
	t.Helper()
	c := &e2ECapture{ch: make(chan e2EEvent, 256)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		ev := e2EEvent{Event: env.Event}
		if reason, ok := env.Data["reason"].(string); ok {
			ev.Reason = reason
		}
		if rem, ok := env.Data["remaining"].(float64); ok {
			ev.Remaining = rem
		}
		c.mu.Lock()
		c.events = append(c.events, ev)
		c.mu.Unlock()
		select {
		case c.ch <- ev:
		default:
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	c.url = srv.URL
	return c
}

func (c *e2ECapture) snapshot() []e2EEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]e2EEvent(nil), c.events...)
}

func (c *e2ECapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

// waitEvent returns the next matching event, draining unrelated ones.
func (c *e2ECapture) waitEvent(t *testing.T, want string, d time.Duration) e2EEvent {
	t.Helper()
	deadline := time.After(d)
	for {
		select {
		case ev := <-c.ch:
			if ev.Event == want {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out after %s waiting for %q; got %v", d, want, c.snapshot())
		}
	}
}

// assertSilentFor fails if any event arrives during d.
func assertSilentFor(t *testing.T, c *e2ECapture, d time.Duration, why string) {
	t.Helper()
	before := c.count()
	time.Sleep(d)
	if after := c.count(); after != before {
		t.Fatalf("%s: endpoint received %d new event(s) in %s: %v", why, after-before, d, c.snapshot()[before:])
	}
}

// assertSilentSince fails if any event arrives after the given count
// during a quiet window derived from the monitor interval.
func assertSilentSince(t *testing.T, c *e2ECapture, since int, d time.Duration, why string) {
	t.Helper()
	time.Sleep(d)
	if after := c.count(); after != since {
		t.Fatalf("%s: endpoint received %d new event(s) after deletion: %v", why, after-since, c.snapshot()[since:])
	}
}

// httpDo performs a live HTTP request against the running server.
func httpDo(t *testing.T, url, method, token, body string) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, url, err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s body: %v", method, url, err)
	}
	return resp, raw
}

// waitHTTP polls url until it answers with wantStatus (or any response if
// wantStatus <= 0) or the deadline passes.
func waitHTTP(t *testing.T, url, token string, wantStatus int, d time.Duration, why string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(url)
		if err == nil {
			resp.Body.Close()
			if wantStatus <= 0 || resp.StatusCode == wantStatus {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: %s did not answer %d within %s", why, url, wantStatus, d)
}

// freePort returns a free TCP port on loopback.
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

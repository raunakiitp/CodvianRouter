package main

// A10.5 (§L6b1) — the five gateway-management CLI verbs (keys,
// budgets, models, cache, db export), each driven through the REAL
// CLI entry run([...]) against a local httptest server standing in
// for the gateway. Every test proves the happy path AND the honest
// failure paths (no gateway reachable / bad key), and asserts the
// request reached the right path with the right method + auth.
// Nothing here hits the network or spends money: the fake gateway
// answers from canned responses only.

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	l6bKey        = "crk_L6Bgatewaykey000000000000000000" // 32 alnum after crk_
	l6bRawNewKey  = "crk_NNNNNNNNNNNNNNNNNNNNNNNNNNNNNNNN"
	l6bRawRotated = "crk_RRRRRRRRRRRRRRRRRRRRRRRRRRRRRRRR"
	l6bExportJSON = `{"format":"codvian-router-db-export/v1","usage":{"events_total":0}}`
)

type l6bRecorded struct {
	method, path, query, auth, body string
}

// l6bGateway is the fake running gateway: it records every request
// and enforces Bearer auth on the routes that require it, exactly
// like the real guard table (only GET /dashboard/keys and
// GET /api/cache/stats are auth-exempt).
type l6bGateway struct {
	srv     *httptest.Server
	key     string
	mu      sync.Mutex
	reqs    []l6bRecorded
	badAuth int
}

func l6bNewGateway(t *testing.T) *l6bGateway {
	t.Helper()
	g := &l6bGateway{key: l6bKey}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.reqs = append(g.reqs, l6bRecorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(body)})
		g.mu.Unlock()
		exempt := r.Method == http.MethodGet && (r.URL.Path == "/dashboard/keys" || r.URL.Path == "/api/cache/stats")
		if !exempt && r.Header.Get("Authorization") != "Bearer "+g.key {
			g.mu.Lock()
			g.badAuth++
			g.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid gateway key"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/dashboard/keys":
			_, _ = w.Write([]byte(`{"keys":[{"id":"gk_1","name":"default","scopes":["chat","models"],"created_at":"2026-01-02T03:04:05Z","budget_usd":10,"masked":"crk_********","fingerprint":"sha256:abcdef012345","device_count":1}],"total":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/admin/keys":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"key_id":"gk_new","name":"svc","gateway_key":"` + l6bRawNewKey + `","persisted_to_config":true}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rotate"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"key_id":"gk_rot","gateway_key":"` + l6bRawRotated + `","rotated_from":"gk_1"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/admin/keys/"):
			_, _ = w.Write([]byte(`{"key_id":"gk_1","revoked":true,"persisted_to_config":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/usage/budget":
			_, _ = w.Write([]byte(`{"api_key_id":"gk_1","limit_usd":2,"spent_usd":0.5,"active_limit_usd":2,"budget_check":{"status":"allow"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/usage/budget":
			_, _ = w.Write([]byte(`{"api_key_id":"gk_1","note":"saved"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/dashboard/key-budgets":
			_, _ = w.Write([]byte(`{"key_id":"gk_1","limit_usd":3}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-x","object":"model"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models/health":
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-x","status":"up"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/cache/stats":
			_, _ = w.Write([]byte(`{"exact":{"entries":1,"bytes":10,"hits":2,"misses":1},"total_evicted":1}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/cache":
			_, _ = w.Write([]byte(`{"evicted":{"exact":1},"total_evicted":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/admin/db/export":
			_, _ = w.Write([]byte(l6bExportJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *l6bGateway) last(t *testing.T) l6bRecorded {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.reqs) == 0 {
		t.Fatal("no request reached the fake gateway")
	}
	return g.reqs[len(g.reqs)-1]
}

// l6bRun drives the real CLI entry and returns the exit code plus
// both output streams.
func l6bRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var code int
	out, errOut := a10CaptureOutput(t, func() { code = run(args) })
	return code, out, errOut
}

// l6bNoGatewayConfig writes a config whose listen port has nothing
// listening, so the CLI's request is refused.
func l6bNoGatewayConfig(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return a10ConfigOnPort(t, port)
}

// l6bAssertLast checks the method, path and Authorization header of
// one recorded request. wantAuth "" asserts an unauthenticated
// (auth-exempt) request; otherwise it is the exact header expected.
func l6bAssertLast(t *testing.T, r l6bRecorded, method, path, wantAuth string) {
	t.Helper()
	if r.method != method || r.path != path {
		t.Fatalf("request = %s %s, want %s %s", r.method, r.path, method, path)
	}
	if r.auth != wantAuth {
		t.Fatalf("Authorization = %q, want %q", r.auth, wantAuth)
	}
}

func l6bJSONField(t *testing.T, body, field string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("request body %q is not JSON: %v", body, err)
	}
	return m[field]
}

// ---------------------------------------------------------------------------
// keys
// ---------------------------------------------------------------------------

func TestL6bKeysVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := l6bNewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	// list: GET /dashboard/keys, prints the keys.
	code, out, errOut := l6bRun(t, "--config", cfg, "keys", "list")
	if code != 0 {
		t.Fatalf("keys list exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"gk_1"`) {
		t.Errorf("keys list stdout %q does not show gk_1", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/dashboard/keys", "")

	// add: POST /admin/keys, raw key written to --key-file at 0600.
	keyFile := filepath.Join(t.TempDir(), "new-key")
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "keys", "add", "svc", "--scopes", "chat,models", "--budget", "5", "--key-file", keyFile)
	if code != 0 {
		t.Fatalf("keys add exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r := g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/admin/keys", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "name"); got != "svc" {
		t.Errorf("keys add body name = %v, want svc", got)
	}
	scopes, _ := l6bJSONField(t, r.body, "scopes").([]any)
	if len(scopes) != 2 || scopes[0] != "chat" || scopes[1] != "models" {
		t.Errorf("keys add body scopes = %v, want [chat models]", scopes)
	}
	if got := l6bJSONField(t, r.body, "budget_usd"); got != float64(5) {
		t.Errorf("keys add body budget_usd = %v, want 5", got)
	}
	if b, err := os.ReadFile(keyFile); err != nil || strings.TrimSpace(string(b)) != l6bRawNewKey {
		t.Errorf("key file = %q, %v; want the once-only raw key", b, err)
	}

	// rotate: POST /admin/keys/{id}/rotate, raw key written once.
	rotFile := filepath.Join(t.TempDir(), "rot-key")
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "keys", "rotate", "gk_1", "--key-file", rotFile)
	if code != 0 {
		t.Fatalf("keys rotate exit = %d, want 0 (stderr %q)", code, errOut)
	}
	l6bAssertLast(t, g.last(t), http.MethodPost, "/admin/keys/gk_1/rotate", "Bearer "+l6bKey)
	if b, err := os.ReadFile(rotFile); err != nil || strings.TrimSpace(string(b)) != l6bRawRotated {
		t.Errorf("rotated key file = %q, %v; want the once-only raw key", b, err)
	}

	// revoke: DELETE /admin/keys/{id} with the typed phrase.
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "keys", "revoke", "gk_1")
	if code != 0 {
		t.Fatalf("keys revoke exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r = g.last(t)
	l6bAssertLast(t, r, http.MethodDelete, "/admin/keys/gk_1", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "confirm"); got != "DELETE gk_1" {
		t.Errorf("keys revoke body confirm = %v, want DELETE gk_1", got)
	}

	// honest failure 1: a mutating verb with no key at all → exit 2.
	code, _, errOut = l6bRun(t, "--config", cfg, "keys", "add", "x")
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("keys add without a key: exit = %d stderr %q; want 2 + gateway key required", code, errOut)
	}

	// honest failure 2: a bad key is refused by the gateway → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "keys", "revoke", "gk_1")
	if code != 1 {
		t.Fatalf("keys revoke with a wrong key exit = %d, want 1", code)
	}
	g.mu.Lock()
	bad := g.badAuth
	g.mu.Unlock()
	if bad == 0 {
		t.Errorf("the wrong-key request never reached the gateway")
	}
}

// ---------------------------------------------------------------------------
// budgets
// ---------------------------------------------------------------------------

func TestL6bBudgetsVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := l6bNewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	// show: GET /api/usage/budget?apiKeyId=...
	code, out, errOut := l6bRun(t, "--config", cfg, "--key", l6bKey, "budgets", "show", "gk_1")
	if code != 0 {
		t.Fatalf("budgets show exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"spent_usd"`) {
		t.Errorf("budgets show stdout %q does not show spend", out)
	}
	r := g.last(t)
	l6bAssertLast(t, r, http.MethodGet, "/api/usage/budget", "Bearer "+l6bKey)
	if r.query != "apiKeyId=gk_1" {
		t.Errorf("budgets show query = %q, want apiKeyId=gk_1", r.query)
	}

	// set-calendar: POST /api/usage/budget with the supplied limits.
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "budgets", "set-calendar", "gk_1",
		"--limit", "2", "--daily", "5", "--weekly", "20", "--monthly", "50",
		"--warning", "0.8", "--reset-interval", "daily", "--reset-time", "00:00")
	if code != 0 {
		t.Fatalf("budgets set-calendar exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r = g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/api/usage/budget", "Bearer "+l6bKey)
	for field, want := range map[string]any{
		"apiKeyId": "gk_1", "limitUsd": float64(2), "dailyLimitUsd": float64(5),
		"weeklyLimitUsd": float64(20), "monthlyLimitUsd": float64(50),
		"warningThreshold": float64(0.8), "resetInterval": "daily", "resetTime": "00:00",
	} {
		if got := l6bJSONField(t, r.body, field); got != want {
			t.Errorf("set-calendar body %s = %v, want %v", field, got, want)
		}
	}

	// set-rolling: POST /dashboard/key-budgets with the 5h cap.
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "budgets", "set-rolling", "gk_1",
		"--limit", "3", "--unpriced-policy", "count_as_zero")
	if code != 0 {
		t.Fatalf("budgets set-rolling exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r = g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/dashboard/key-budgets", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "key_id"); got != "gk_1" {
		t.Errorf("set-rolling body key_id = %v, want gk_1", got)
	}
	if got := l6bJSONField(t, r.body, "limit_usd"); got != float64(3) {
		t.Errorf("set-rolling body limit_usd = %v, want 3", got)
	}
	if got := l6bJSONField(t, r.body, "unpriced_policy"); got != "count_as_zero" {
		t.Errorf("set-rolling body unpriced_policy = %v, want count_as_zero", got)
	}

	// set-rolling without --limit is a usage error → exit 2.
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "budgets", "set-rolling", "gk_1")
	if code != 2 || !strings.Contains(errOut, "--limit") {
		t.Errorf("set-rolling without --limit: exit = %d stderr %q; want 2 + --limit", code, errOut)
	}

	// honest failure: a bad key is refused → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "budgets", "show", "gk_1")
	if code != 1 {
		t.Fatalf("budgets show with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// models
// ---------------------------------------------------------------------------

func TestL6bModelsVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := l6bNewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	code, out, errOut := l6bRun(t, "--config", cfg, "--key", l6bKey, "models")
	if code != 0 {
		t.Fatalf("models exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, "gpt-x") {
		t.Errorf("models stdout %q does not list gpt-x", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/v1/models", "Bearer "+l6bKey)

	code, out, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "models", "health")
	if code != 0 {
		t.Fatalf("models health exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"status":"up"`) {
		t.Errorf("models health stdout %q does not show health", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/v1/models/health", "Bearer "+l6bKey)

	// honest failure: a bad key → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "models")
	if code != 1 {
		t.Fatalf("models with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// cache
// ---------------------------------------------------------------------------

func TestL6bCacheVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := l6bNewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	// stats: GET /api/cache/stats (auth-exempt).
	code, out, errOut := l6bRun(t, "--config", cfg, "cache", "stats")
	if code != 0 {
		t.Fatalf("cache stats exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"entries":1`) {
		t.Errorf("cache stats stdout %q does not show entries", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/api/cache/stats", "")

	// flush: DELETE /api/cache with the admin key.
	code, out, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "cache", "flush")
	if code != 0 {
		t.Fatalf("cache flush exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"total_evicted":1`) {
		t.Errorf("cache flush stdout %q does not show the evicted count", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodDelete, "/api/cache", "Bearer "+l6bKey)

	// honest failure 1: flush with no key → exit 2.
	code, _, errOut = l6bRun(t, "--config", cfg, "cache", "flush")
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("cache flush without a key: exit = %d stderr %q; want 2 + gateway key required", code, errOut)
	}

	// honest failure 2: a bad key → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "cache", "flush")
	if code != 1 {
		t.Fatalf("cache flush with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// db export
// ---------------------------------------------------------------------------

func TestL6bDBExportVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := l6bNewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	outFile := filepath.Join(t.TempDir(), "export.json")
	code, _, errOut := l6bRun(t, "--config", cfg, "--key", l6bKey, "db", "export", "--out", outFile)
	if code != 0 {
		t.Fatalf("db export exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r := g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/admin/db/export", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "confirm"); got != "EXPORT" {
		t.Errorf("db export body confirm = %v, want EXPORT", got)
	}
	b, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("export file: %v", err)
	}
	if !strings.Contains(string(b), `"codvian-router-db-export/v1"`) {
		t.Errorf("export file %q is not the export payload", string(b))
	}

	// honest failure: a bad key → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "db", "export", "--out", outFile+".2")
	if code != 1 {
		t.Fatalf("db export with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// honest "no gateway reachable" path (every verb), and usage drift
// ---------------------------------------------------------------------------

func TestL6bVerbsNoGateway(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	cfg := l6bNoGatewayConfig(t)
	cases := [][]string{
		{"keys", "list"},
		{"keys", "add", "x"},
		{"keys", "rotate", "gk_1"},
		{"keys", "revoke", "gk_1"},
		{"budgets", "show", "gk_1"},
		{"budgets", "set-calendar", "gk_1", "--daily", "5"},
		{"budgets", "set-rolling", "gk_1", "--limit", "3"},
		{"models"},
		{"models", "health"},
		{"cache", "stats"},
		{"cache", "flush"},
		{"db", "export"},
	}
	for _, c := range cases {
		args := append([]string{"--config", cfg, "--key", l6bKey}, c...)
		code, _, errOut := l6bRun(t, args...)
		if code != 1 {
			t.Errorf("%v with no gateway: exit = %d, want 1", c, code)
		}
		if !strings.Contains(errOut, "codvian-router serve") {
			t.Errorf("%v with no gateway: stderr %q does not name the command to start one", c, errOut)
		}
	}
}

// TestL6bUsageDocumentsVerbs extends the usage-drift guarantee to the
// new verbs: each must appear in usage() output, so a verb cannot
// ship undocumented any more than a flag can.
func TestL6bUsageDocumentsVerbs(t *testing.T) {
	text := usageText()
	for _, want := range []string{
		"keys list", "keys add", "keys rotate", "keys revoke",
		"budgets show", "budgets set-calendar", "budgets set-rolling",
		"models", "cache stats", "cache flush", "db export",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("usage() does not document %q — every verb must be listed", want)
		}
	}
}

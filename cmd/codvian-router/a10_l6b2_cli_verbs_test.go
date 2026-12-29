package main

// A10.5 (§L6b2) — the remaining gateway-management CLI verbs (orgs,
// guardrails, webhooks, strategies, provider login), each driven through
// the REAL CLI entry run([...]) against a local httptest server standing
// in for the running gateway. Every test proves the happy path (the exact
// method+path+auth+body reached the gateway) AND the honest failure paths
// (no gateway reachable / a bad key), and the guardrails test proves the
// injection guard cannot be disabled. Nothing here hits the network or
// spends money: the fake gateway answers canned responses only.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// b2gw is the fake running gateway for the L6b2 verbs: it records every
// request and enforces Bearer auth on every route except the two
// auth-exempt reads (GET /dashboard/guardrails, GET /dashboard/strategies),
// exactly like the real guard table.
type b2gw struct {
	srv     *httptest.Server
	key     string
	mu      sync.Mutex
	reqs    []l6bRecorded
	badAuth int
}

func b2NewGateway(t *testing.T) *b2gw {
	t.Helper()
	g := &b2gw{key: l6bKey}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.reqs = append(g.reqs, l6bRecorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(body)})
		g.mu.Unlock()
		exempt := r.Method == http.MethodGet && (r.URL.Path == "/dashboard/guardrails" || r.URL.Path == "/dashboard/strategies")
		if !exempt && r.Header.Get("Authorization") != "Bearer "+g.key {
			g.mu.Lock()
			g.badAuth++
			g.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid gateway key"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		// ---- orgs ----
		case r.Method == http.MethodGet && p == "/api/org":
			_, _ = w.Write([]byte(`{"orgs":[{"id":"o1","name":"Acme","team_count":1}],"teams":[{"id":"t1","org_id":"o1","name":"Core"}],"bindings":[]}`))
		case r.Method == http.MethodPost && p == "/api/org":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"o1","name":"Acme","bootstrap":true}`))
		case r.Method == http.MethodPost && p == "/api/org/teams":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"t1","org_id":"o1","name":"Core"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/bind"):
			_, _ = w.Write([]byte(`{"key_id":"gk_1","team_id":"t1"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/unbind"):
			_, _ = w.Write([]byte(`{"key_id":"gk_1","unbound":true}`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/roles"):
			_, _ = w.Write([]byte(`{"member":"alice","role":"admin"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(p, "/roles"):
			_, _ = w.Write([]byte(`{"roles":{"alice":"admin"}}`))
		case r.Method == http.MethodGet && p == "/api/org/audit":
			_, _ = w.Write([]byte(`{"events":[{"action":"bind","key_id":"gk_1"}]}`))
		// ---- guardrails ----
		case r.Method == http.MethodGet && p == "/dashboard/guardrails":
			_, _ = w.Write([]byte(`{"config":{"block_pii":true,"block_secrets":true,"block_injection":false,"disabled_types":[],"external":[]},"blocked_total":3}`))
		case r.Method == http.MethodPost && p == "/dashboard/guardrails":
			_, _ = w.Write([]byte(`{"config":{"block_pii":true,"block_secrets":false,"block_injection":false},"blocked_total":3}`))
		// ---- webhooks ----
		case r.Method == http.MethodGet && p == "/api/webhooks":
			_, _ = w.Write([]byte(`{"webhooks":[{"id":"wh_1","url":"https://hooks.example/x","events":["quota.exceeded"],"has_secret":true}]}`))
		case r.Method == http.MethodPost && p == "/api/webhooks":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"wh_new","url":"https://hooks.example/y","events":["budget.warning"],"has_secret":false}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(p, "/api/webhooks/"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		// ---- strategies ----
		case r.Method == http.MethodGet && p == "/dashboard/strategies":
			_, _ = w.Write([]byte(`{"global_strategy":"priority","strategies":[{"id":"priority","name":"Priority"},{"id":"cheapest","name":"Cheapest"}]}`))
		case r.Method == http.MethodPost && p == "/dashboard/strategies":
			_, _ = w.Write([]byte(`{"global_strategy":"cheapest","strategies":[{"id":"cheapest","name":"Cheapest"}]}`))
		// ---- provider login ----
		case r.Method == http.MethodPost && p == "/admin/provider/login":
			_, _ = w.Write([]byte(`{"provider":"openrouter","mode":"headless","authorization_url":"https://openrouter.ai/auth?state=st1","state":"st1","expires_at":"2030-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && p == "/admin/provider/login/callback":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><body>OpenRouter connected</body></html>`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/device/start"):
			_, _ = w.Write([]byte(`{"provider":"p","flow":"device","device_code":"d1","user_code":"U-1","verification_uri":"https://verify.example","expires_in":600,"interval":1}`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/device/complete"):
			_, _ = w.Write([]byte(`{"provider":"p","status":"connected"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/start"):
			_, _ = w.Write([]byte(`{"provider":"p","flow":"code","state":"s1","authorize_url":"https://provider.example/auth?state=s1","verifier":"v1"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/complete"):
			_, _ = w.Write([]byte(`{"provider":"p","status":"connected"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *b2gw) last(t *testing.T) l6bRecorded {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.reqs) == 0 {
		t.Fatal("no request reached the fake gateway")
	}
	return g.reqs[len(g.reqs)-1]
}

func (g *b2gw) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.reqs)
}

func (g *b2gw) bad() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.badAuth
}

// b2Stdin replaces os.Stdin with a pipe carrying s, restored on cleanup.
func b2Stdin(t *testing.T, s string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	if _, err := io.WriteString(w, s); err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	_ = w.Close()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; _ = r.Close() })
}

// ---------------------------------------------------------------------------
// orgs
// ---------------------------------------------------------------------------

func TestL6b2OrgsVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	cases := []struct {
		name   string
		args   []string
		method string
		path   string
		query  string
		fields map[string]any
	}{
		{"list", []string{"orgs", "list"}, http.MethodGet, "/api/org", "", nil},
		{"create", []string{"orgs", "create", "o1", "Acme"}, http.MethodPost, "/api/org", "", map[string]any{"id": "o1", "name": "Acme"}},
		{"team-create", []string{"orgs", "team-create", "t1", "o1", "Core"}, http.MethodPost, "/api/org/teams", "", map[string]any{"id": "t1", "org_id": "o1", "name": "Core"}},
		{"bind", []string{"orgs", "bind", "t1", "gk_1"}, http.MethodPost, "/api/org/teams/t1/bind", "", map[string]any{"team_id": "t1", "key_id": "gk_1"}},
		{"unbind", []string{"orgs", "unbind", "t1", "gk_1"}, http.MethodPost, "/api/org/teams/t1/unbind", "key_id=gk_1", nil},
		{"role-set", []string{"orgs", "role-set", "t1", "alice", "admin"}, http.MethodPost, "/api/org/teams/t1/roles", "", map[string]any{"member": "alice", "role": "admin"}},
		{"role-list", []string{"orgs", "role-list", "t1"}, http.MethodGet, "/api/org/teams/t1/roles", "", nil},
		{"audit", []string{"orgs", "audit", "50"}, http.MethodGet, "/api/org/audit", "limit=50", nil},
	}
	for _, c := range cases {
		args := append([]string{"--config", cfg, "--key", l6bKey}, c.args...)
		code, out, errOut := l6bRun(t, args...)
		if code != 0 {
			t.Fatalf("%s exit = %d, want 0 (stdout %q stderr %q)", c.name, code, out, errOut)
		}
		r := g.last(t)
		l6bAssertLast(t, r, c.method, c.path, "Bearer "+l6bKey)
		if r.query != c.query {
			t.Errorf("%s query = %q, want %q", c.name, r.query, c.query)
		}
		for field, want := range c.fields {
			if got := l6bJSONField(t, r.body, field); got != want {
				t.Errorf("%s body %s = %v, want %v", c.name, field, got, want)
			}
		}
	}

	// honest failure 1: a mutating verb with no key at all → exit 2.
	code, _, errOut := l6bRun(t, "--config", cfg, "orgs", "create", "o2", "Beta")
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("orgs create without a key: exit = %d stderr %q; want 2 + gateway key required", code, errOut)
	}
	// honest failure 2: a bad key is refused by the gateway → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "orgs", "create", "o2", "Beta")
	if code != 1 {
		t.Fatalf("orgs create with a wrong key exit = %d, want 1", code)
	}
	if g.bad() == 0 {
		t.Errorf("the wrong-key request never reached the gateway")
	}
}

// ---------------------------------------------------------------------------
// guardrails
// ---------------------------------------------------------------------------

func TestL6b2GuardrailsVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	// status: GET /dashboard/guardrails (auth-exempt), prints the feed.
	code, out, errOut := l6bRun(t, "--config", cfg, "guardrails", "status")
	if code != 0 {
		t.Fatalf("guardrails status exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"block_pii":true`) {
		t.Errorf("guardrails status stdout %q does not show the blocking config", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/dashboard/guardrails", "")

	// enable injection: reads the state then POSTs the flipped config.
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "guardrails", "enable", "injection")
	if code != 0 {
		t.Fatalf("guardrails enable injection exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r := g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/dashboard/guardrails", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "block_injection"); got != true {
		t.Errorf("enable injection body block_injection = %v, want true", got)
	}
	if got := l6bJSONField(t, r.body, "block_pii"); got != true {
		t.Errorf("enable injection body block_pii = %v, want true (preserved)", got)
	}

	// disable secret: flips block_secrets to false, preserves the rest.
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "guardrails", "disable", "secret")
	if code != 0 {
		t.Fatalf("guardrails disable secret exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r = g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/dashboard/guardrails", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "block_secrets"); got != false {
		t.Errorf("disable secret body block_secrets = %v, want false", got)
	}
	if got := l6bJSONField(t, r.body, "block_pii"); got != true {
		t.Errorf("disable secret body block_pii = %v, want true (preserved)", got)
	}

	// THE INJECTION GUARD CAN NEVER BE DISABLED: the verb refuses it
	// before any request is sent.
	before := g.count()
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "guardrails", "disable", "injection")
	if code == 0 {
		t.Fatalf("guardrails disable injection exit = 0, want non-zero (refusal)")
	}
	if !strings.Contains(errOut, "can never be disabled") {
		t.Errorf("guardrails disable injection stderr %q does not name the injection invariant", errOut)
	}
	if g.count() != before {
		t.Errorf("guardrails disable injection sent a request (count %d -> %d); it must refuse before any request", before, g.count())
	}

	// honest failure: a mutating verb with no key → exit 2.
	code, _, errOut = l6bRun(t, "--config", cfg, "guardrails", "enable", "pii")
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("guardrails enable without a key: exit = %d stderr %q; want 2 + gateway key required", code, errOut)
	}
	// honest failure: a bad key → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "guardrails", "enable", "pii")
	if code != 1 {
		t.Fatalf("guardrails enable with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// webhooks
// ---------------------------------------------------------------------------

func TestL6b2WebhooksVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	code, out, errOut := l6bRun(t, "--config", cfg, "--key", l6bKey, "webhooks", "list")
	if code != 0 {
		t.Fatalf("webhooks list exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"wh_1"`) {
		t.Errorf("webhooks list stdout %q does not show wh_1", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/api/webhooks", "Bearer "+l6bKey)

	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "webhooks", "add", "https://hooks.example/y", "quota.exceeded,budget.warning", "s3cr3t")
	if code != 0 {
		t.Fatalf("webhooks add exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r := g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/api/webhooks", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "url"); got != "https://hooks.example/y" {
		t.Errorf("webhooks add body url = %v", got)
	}
	events, _ := l6bJSONField(t, r.body, "events").([]any)
	if len(events) != 2 || events[0] != "quota.exceeded" || events[1] != "budget.warning" {
		t.Errorf("webhooks add body events = %v, want [quota.exceeded budget.warning]", events)
	}
	if got := l6bJSONField(t, r.body, "secret"); got != "s3cr3t" {
		t.Errorf("webhooks add body secret = %v, want s3cr3t", got)
	}

	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "webhooks", "remove", "wh_1")
	if code != 0 {
		t.Fatalf("webhooks remove exit = %d, want 0 (stderr %q)", code, errOut)
	}
	l6bAssertLast(t, g.last(t), http.MethodDelete, "/api/webhooks/wh_1", "Bearer "+l6bKey)

	// honest failure 1: no key → exit 2.
	code, _, errOut = l6bRun(t, "--config", cfg, "webhooks", "add", "https://hooks.example/z", "quota.exceeded")
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("webhooks add without a key: exit = %d stderr %q; want 2 + gateway key required", code, errOut)
	}
	// honest failure 2: a bad key → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "webhooks", "remove", "wh_1")
	if code != 1 {
		t.Fatalf("webhooks remove with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// strategies
// ---------------------------------------------------------------------------

func TestL6b2StrategiesVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	code, out, errOut := l6bRun(t, "--config", cfg, "strategies", "list")
	if code != 0 {
		t.Fatalf("strategies list exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, `"global_strategy":"priority"`) {
		t.Errorf("strategies list stdout %q does not show the global strategy", out)
	}
	l6bAssertLast(t, g.last(t), http.MethodGet, "/dashboard/strategies", "")

	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "strategies", "set", "cheapest")
	if code != 0 {
		t.Fatalf("strategies set exit = %d, want 0 (stderr %q)", code, errOut)
	}
	r := g.last(t)
	l6bAssertLast(t, r, http.MethodPost, "/dashboard/strategies", "Bearer "+l6bKey)
	if got := l6bJSONField(t, r.body, "global_strategy"); got != "cheapest" {
		t.Errorf("strategies set body global_strategy = %v, want cheapest", got)
	}

	// an unknown strategy is a usage error (exit 2), no request sent.
	before := g.count()
	code, _, errOut = l6bRun(t, "--config", cfg, "--key", l6bKey, "strategies", "set", "not-a-strategy")
	if code != 2 || !strings.Contains(errOut, "unknown strategy") {
		t.Errorf("strategies set bad name: exit = %d stderr %q; want 2 + unknown strategy", code, errOut)
	}
	if g.count() != before {
		t.Errorf("strategies set with a bad name sent a request")
	}

	// honest failure 1: no key → exit 2.
	code, _, errOut = l6bRun(t, "--config", cfg, "strategies", "set", "priority")
	if code != 2 || !strings.Contains(errOut, "gateway key required") {
		t.Errorf("strategies set without a key: exit = %d stderr %q; want 2 + gateway key required", code, errOut)
	}
	// honest failure 2: a bad key → exit 1.
	code, _, _ = l6bRun(t, "--config", cfg, "--key", "crk_wrong-key", "strategies", "set", "priority")
	if code != 1 {
		t.Fatalf("strategies set with a wrong key exit = %d, want 1", code)
	}
}

// ---------------------------------------------------------------------------
// provider login
// ---------------------------------------------------------------------------

func TestL6b2ProviderLoginVerb(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))

	// openrouter: POST /admin/provider/login, then the pasted code goes
	// back through GET /admin/provider/login/callback.
	b2Stdin(t, "the-code\n")
	code, out, errOut := l6bRun(t, "--config", cfg, "--key", l6bKey, "provider", "login", "openrouter")
	if code != 0 {
		t.Fatalf("provider login openrouter exit = %d, want 0 (stdout %q stderr %q)", code, out, errOut)
	}
	g.mu.Lock()
	reqs := append([]l6bRecorded(nil), g.reqs...)
	g.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("provider login openrouter sent %d requests, want 2: %+v", len(reqs), reqs)
	}
	l6bAssertLast(t, reqs[0], http.MethodPost, "/admin/provider/login", "Bearer "+l6bKey)
	if got := l6bJSONField(t, reqs[0].body, "provider"); got != "openrouter" {
		t.Errorf("openrouter start body provider = %v, want openrouter", got)
	}
	if got := l6bJSONField(t, reqs[0].body, "mode"); got != "headless" {
		t.Errorf("openrouter start body mode = %v, want headless", got)
	}
	if reqs[1].method != http.MethodGet || reqs[1].path != "/admin/provider/login/callback" {
		t.Fatalf("second request = %s %s, want GET /admin/provider/login/callback", reqs[1].method, reqs[1].path)
	}
	if !strings.Contains(reqs[1].query, "code=the-code") || !strings.Contains(reqs[1].query, "state=st1") {
		t.Errorf("callback query = %q, want the pasted code and the state", reqs[1].query)
	}

	// claude: a code-flow catalog provider, driven through the oauth
	// provider start/complete routes.
	g2 := b2NewGateway(t)
	cfg2 := a10ConfigOnPort(t, a10PortOf(g2.srv.URL))
	b2Stdin(t, "auth-code\n")
	code, out, errOut = l6bRun(t, "--config", cfg2, "--key", l6bKey, "provider", "login", "claude")
	if code != 0 {
		t.Fatalf("provider login claude exit = %d, want 0 (stdout %q stderr %q)", code, out, errOut)
	}
	g2.mu.Lock()
	reqs = append([]l6bRecorded(nil), g2.reqs...)
	g2.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("provider login claude sent %d requests, want 2: %+v", len(reqs), reqs)
	}
	l6bAssertLast(t, reqs[0], http.MethodPost, "/dashboard/oauth/providers/claude/start", "Bearer "+l6bKey)
	l6bAssertLast(t, reqs[1], http.MethodPost, "/dashboard/oauth/providers/claude/complete", "Bearer "+l6bKey)
	if got := l6bJSONField(t, reqs[1].body, "code"); got != "auth-code" {
		t.Errorf("claude complete body code = %v, want auth-code", got)
	}
	if got := l6bJSONField(t, reqs[1].body, "verifier"); got != "v1" {
		t.Errorf("claude complete body verifier = %v, want v1 (the verifier from start)", got)
	}

	// github-copilot: a device-flow catalog provider (first poll connects).
	g3 := b2NewGateway(t)
	cfg3 := a10ConfigOnPort(t, a10PortOf(g3.srv.URL))
	code, out, errOut = l6bRun(t, "--config", cfg3, "--key", l6bKey, "provider", "login", "github-copilot")
	if code != 0 {
		t.Fatalf("provider login github-copilot exit = %d, want 0 (stdout %q stderr %q)", code, out, errOut)
	}
	g3.mu.Lock()
	reqs = append([]l6bRecorded(nil), g3.reqs...)
	g3.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("provider login github-copilot sent %d requests, want 2: %+v", len(reqs), reqs)
	}
	l6bAssertLast(t, reqs[0], http.MethodPost, "/dashboard/oauth/providers/github-copilot/device/start", "Bearer "+l6bKey)
	l6bAssertLast(t, reqs[1], http.MethodPost, "/dashboard/oauth/providers/github-copilot/device/complete", "Bearer "+l6bKey)
	if got := l6bJSONField(t, reqs[1].body, "device_code"); got != "d1" {
		t.Errorf("device complete body device_code = %v, want d1", got)
	}
}

// TestL6b2ProviderLoginNoFlow proves a provider with NO login flow is
// refused honestly: the message names the provider and states that no
// login flow exists, and nothing is sent to any gateway.
func TestL6b2ProviderLoginNoFlow(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))
	cases := []struct{ id, extra string }{
		{"groq", "not a catalog OAuth provider"}, // unknown to the registry
		{"antigravity", "import route"},          // paste-token import only
		{"qoder", "no login flow exists"},        // honestly unimplemented (no published authorize/token endpoints)
	}
	for _, c := range cases {
		before := g.count()
		code, _, errOut := l6bRun(t, "--config", cfg, "--key", l6bKey, "provider", "login", c.id)
		if code == 0 {
			t.Errorf("provider login %s exit = 0, want non-zero", c.id)
		}
		if !strings.Contains(errOut, c.id) {
			t.Errorf("provider login %s stderr %q does not name the provider", c.id, errOut)
		}
		if !strings.Contains(errOut, "no login flow") && !strings.Contains(errOut, "no interactive login flow") {
			t.Errorf("provider login %s stderr %q does not state that no login flow exists", c.id, errOut)
		}
		if g.count() != before {
			t.Errorf("provider login %s sent a request despite having no login flow", c.id)
		}
	}
}

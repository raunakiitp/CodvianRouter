package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// doLocalReq sends an authenticated request with RemoteAddr set to loopback (127.0.0.1).
func doLocalReq(t *testing.T, srv *Server, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "127.0.0.1:54321"
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestBlockB8DashboardPart2Gate checks the Dashboard Part 2 routes
// that are backed by real router state.
//
// Phase 0 (2026-11-21) made the B8 routes that only stored values in a
// process-local map nothing read answer 501 feature_unavailable; that
// contract was checked route by route in TestUnavailableRoutesHonest.
//
// Lane D1 implemented the key-management family: the per-key budget
// (PATCH /admin/keys/{id}/budget) writes a REAL key_budgets row through
// the enforced ledger store and now refuses unknown keys with 404; the
// management tokens (POST /admin/management-tokens) issue a REAL
// revocable token stored in the ledger that now authenticates against
// the management tier (hash lookup, scope check, last_used update, DELETE
// revokes); and the log feeds (GET /api/logs/proxy and friends) serve
// genuinely recorded data (ledger attempts, compression records,
// conversation sessions, audit events) with an honest recorded:false
// when their source is not wired. The routes that are still NOT
// built (the global IP filter) keep their honest 501.
func TestBlockB8DashboardPart2Gate(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := config.DefaultConfig(tmpDir)

	_, rawAdminKey := issueScopedKey(t, cfg, "b8-admin-key", []string{"admin", "models"})
	k2, rawChatKey := issueScopedKey(t, cfg, "b8-test-worker", []string{"chat"})

	// The D1 surfaces persist through the enforced ledger store, so the
	// gate wires a REAL ledger (the same one production uses) instead
	// of asserting a 501.
	led, err := ledger.Open(filepath.Join(t.TempDir(), "b8-gate.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })

	srv := newTestServer(t, &fakeEngine{},
		WithConfig(cfg),
		WithLedger(led),
		WithVersion("0.1.0"),
		WithDashboardProviders(mcpTestProviders{providers: []provider.DashboardProvider{
			{ID: "prov-openai", Name: "OpenAI", Enabled: true, WireFormat: "openai"},
		}}),
	)

	t.Run("KeyManagement", func(t *testing.T) {
		rec := doLocalReq(t, srv, http.MethodPost, "/admin/keys/"+k2.ID+"/disable", "", rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("disable: status %d, body: %s", rec.Code, rec.Body.String())
		}
		disabled := false
		for _, k := range cfg.GatewayKeys {
			if k.ID == k2.ID {
				disabled = k.Disabled
			}
		}
		if !disabled {
			t.Fatal("disable answered 200 but the key is not disabled in config")
		}
		rec = doLocalReq(t, srv, http.MethodPost, "/admin/keys/"+k2.ID+"/enable", "", rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("enable: status %d, body: %s", rec.Code, rec.Body.String())
		}
		for _, p := range []string{"/api/keys/" + k2.ID + "/devices", "/dashboard/keys/" + k2.ID + "/routing", "/dashboard/keys/" + k2.ID + "/access"} {
			if rec := doLocalReq(t, srv, http.MethodGet, p, "", rawAdminKey); rec.Code != http.StatusOK {
				t.Errorf("GET %s: status %d", p, rec.Code)
			}
		}

		// Lane D1: the per-key budget is REAL. The write answers 200 and
		// lands in the enforced ledger store — not in a map nothing reads.
		rec = doLocalReq(t, srv, http.MethodPatch, "/admin/keys/"+k2.ID+"/budget",
			`{"limit_usd":15.5,"warning_threshold":0.5,"reset_interval":"daily"}`, rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH /admin/keys/%s/budget: status %d, want 200: %s", k2.ID, rec.Code, rec.Body.String())
		}
		var budgetResp struct {
			KeyID  string `json:"key_id"`
			Budget struct {
				LimitUSD         float64 `json:"limit_usd"`
				WarningThreshold float64 `json:"warning_threshold"`
				ResetInterval    string  `json:"reset_interval"`
			} `json:"budget"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &budgetResp); err != nil {
			t.Fatalf("budget body is not JSON: %v (body: %s)", err, rec.Body.String())
		}
		if budgetResp.KeyID != k2.ID || budgetResp.Budget.LimitUSD != 15.5 ||
			budgetResp.Budget.WarningThreshold != 0.5 || budgetResp.Budget.ResetInterval != "daily" {
			t.Errorf("budget = %+v, want key %s limit 15.5 warn 0.5 reset daily", budgetResp, k2.ID)
		}
		stored, err := led.GetKeyBudget(context.Background(), k2.ID)
		if err != nil {
			t.Fatalf("ledger GetKeyBudget(%s): %v", k2.ID, err)
		}
		if stored.LimitUSD != 15.5 || stored.WarningThreshold != 0.5 || string(stored.ResetInterval) != "daily" {
			t.Errorf("stored budget = %+v, want limit 15.5 warn 0.5 reset daily", stored)
		}

		// Lane D1: management tokens are REAL and now authenticate.
		// One is issued (201) with a raw secret returned exactly once.
		rec = doLocalReq(t, srv, http.MethodPost, "/admin/management-tokens",
			`{"name":"b8-gate-token","scopes":["admin"]}`, rawAdminKey)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /admin/management-tokens: status %d, want 201: %s", rec.Code, rec.Body.String())
		}
		var issued struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Token string `json:"token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
			t.Fatalf("management token body is not JSON: %v (body: %s)", err, rec.Body.String())
		}
		if issued.ID == "" || issued.Name != "b8-gate-token" || issued.Token == "" {
			t.Errorf("issued management token = %+v, want an id, the name b8-gate-token and a raw token", issued)
		}

		// The issued token itself authenticates on management routes
		// (hash lookup against the ledger, scope check).
		for _, p := range []string{"/admin/management-tokens", "/admin/key-pools"} {
			rec = doLocalReq(t, srv, http.MethodGet, p, "", issued.Token)
			if rec.Code != http.StatusOK {
				t.Fatalf("issued management token on GET %s: status %d, want 200: %s", p, rec.Code, rec.Body.String())
			}
		}
		// The token shows up in the admin list.
		rec = doLocalReq(t, srv, http.MethodGet, "/admin/management-tokens", "", rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /admin/management-tokens: status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var listed struct {
			Tokens []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"tokens"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
			t.Fatalf("management token list is not JSON: %v (body: %s)", err, rec.Body.String())
		}
		found := false
		for _, tok := range listed.Tokens {
			if tok.ID == issued.ID && tok.Name == "b8-gate-token" {
				found = true
			}
		}
		if !found {
			t.Errorf("management token %q is not in the list %+v", issued.ID, listed.Tokens)
		}

		// Deleting the token revokes it: authenticating with it answers 401.
		if rec := doLocalReq(t, srv, http.MethodDelete, "/admin/management-tokens/"+issued.ID, "", rawAdminKey); rec.Code != http.StatusOK {
			t.Fatalf("DELETE /admin/management-tokens/%s: status %d, want 200: %s", issued.ID, rec.Code, rec.Body.String())
		}
		if rec := doLocalReq(t, srv, http.MethodGet, "/admin/management-tokens", "", issued.Token); rec.Code != http.StatusUnauthorized {
			t.Errorf("deleted management token on GET /admin/management-tokens: status %d, want 401", rec.Code)
		}

		// The gate's scope enforcement still holds on the implemented
		// routes: no key is 401, a key without the admin scope is 403.
		for _, c := range []struct{ m, p, b string }{
			{http.MethodPatch, "/admin/keys/" + k2.ID + "/budget", `{"limit_usd":15.5}`},
			{http.MethodPost, "/admin/management-tokens", `{"name":"x"}`},
		} {
			if rec := doLocalReq(t, srv, c.m, c.p, c.b, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s without a key: status %d, want 401", c.m, c.p, rec.Code)
			}
			if rec := doLocalReq(t, srv, c.m, c.p, c.b, rawChatKey); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s with a chat-only key: status %d, want 403", c.m, c.p, rec.Code)
			}
		}

		// Still-never-enforced controls refuse instead of pretending.
		if rec := doLocalReq(t, srv, http.MethodPatch, "/api/settings/ip-filter", `{"enabled":true}`, rawAdminKey); rec.Code != http.StatusNotImplemented {
			t.Errorf("PATCH /api/settings/ip-filter: status %d, want 501 feature_unavailable", rec.Code)
		}
	})

	t.Run("AnalyticsSurfaces", func(t *testing.T) {
		for _, ep := range []string{
			"/api/analytics/cost-explorer",
			"/api/analytics/spend-projection",
			"/api/analytics/budget-table",
			"/api/analytics/cost-by-key",
			"/api/analytics/weekly-pattern",
			"/api/analytics/heatmap",
			"/api/analytics/utilization",
			"/api/analytics/search",
			"/api/analytics/free-rankings",
			"/api/analytics/scoring-inspector",
			"/api/analytics/candidates",
		} {
			if rec := doLocalReq(t, srv, http.MethodGet, ep, "", rawAdminKey); rec.Code != http.StatusOK {
				t.Errorf("GET %s status = %d, want 200: %s", ep, rec.Code, rec.Body.String())
			}
		}
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/analytics/cost-by-account", "", rawAdminKey); rec.Code != http.StatusNotImplemented {
			t.Errorf("cost-by-account: status %d, want 501", rec.Code)
		}
	})

	t.Run("Logs", func(t *testing.T) {
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/export", "", rawAdminKey); rec.Code != http.StatusOK {
			t.Errorf("GET /api/logs/export: status %d", rec.Code)
		}
		// The proxy feed serves recorded ledger attempts; this
		// server's ledger has none yet, so it answers 200 with
		// recorded:true and an empty entries list — real rows only,
		// never invented ones.
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/proxy", "", rawAdminKey); rec.Code != http.StatusOK {
			t.Errorf("GET /api/logs/proxy: status %d, want 200 recorded feed: %s", rec.Code, rec.Body.String())
		} else if !strings.Contains(rec.Body.String(), `"recorded":true`) {
			t.Errorf("GET /api/logs/proxy: body %s, want recorded:true (ledger wired)", rec.Body.String())
		}
		// Scope enforcement holds on the live feed.
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/export", "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET /api/logs/export without a key: status %d, want 401", rec.Code)
		}
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/export", "", rawChatKey); rec.Code != http.StatusForbidden {
			t.Errorf("GET /api/logs/export with a chat-only key: status %d, want 403", rec.Code)
		}
	})

	t.Run("D1PoolEnforcement", func(t *testing.T) {
		// A D1 key pool at fair share refuses chat with 429 before any
		// provider is called (the gate now reads key_pools, not only
		// quota_pools). Use a key with no budget set so the unpriced
		// model doesn't trip the rolling budget first.
		d1Key, d1Raw, err := config.IssueKey("d1-chat", []string{"chat"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.AddGatewayKey(d1Key); err != nil {
			t.Fatal(err)
		}
		if err := srv.ledger.SetKeyPool(context.Background(), ledger.KeyPool{
			ID: "d1-pool", Name: "d1 team",
			Dimensions:  []ledger.KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 2}},
			Allocations: []ledger.KeyPoolAllocation{{KeyID: d1Key.ID, Weight: 50, Policy: "hard"}},
		}); err != nil {
			t.Fatalf("SetKeyPool: %v", err)
		}
		if _, err := srv.ledger.RecordUsage(context.Background(), ledger.Usage{
			GatewayKeyID: d1Key.ID, Provider: "p", Model: "unpriced-model",
			PromptTokens: 1, CompletionTokens: 1, OK: true,
		}, ledger.Prices{}); err != nil {
			t.Fatalf("RecordUsage: %v", err)
		}
		body := `{"model":"unpriced-model","messages":[{"role":"user","content":"hello"}]}`
		rec := doLocalReq(t, srv, http.MethodPost, "/v1/chat/completions", body, d1Raw)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("D1 pool at fair share: chat status %d, want 429: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "key_pool_limit") {
			t.Errorf("429 body = %s, want error type key_pool_limit", rec.Body.String())
		}
	})

	t.Run("DestinationSecrecy", func(t *testing.T) {
		// The raw secret is returned at create time ...
		rec := doLocalReq(t, srv, http.MethodPost, "/api/logs/destinations",
			`{"name":"d1-dest","url":"https://logs.example.com/ingest","secret":"d1-secret","scopes":["audit"]}`, rawAdminKey)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/logs/destinations: status %d, want 201: %s", rec.Code, rec.Body.String())
		}
		// ... but never in the list body.
		rec = doLocalReq(t, srv, http.MethodGet, "/api/logs/destinations", "", rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/logs/destinations: status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "d1-secret") {
			t.Errorf("GET /api/logs/destinations list body contains the raw secret: %s", rec.Body.String())
		}
	})

	t.Run("UnknownKey404", func(t *testing.T) {
		// The budget family refuses unknown keys with 404 and writes no row.
		if rec := doLocalReq(t, srv, http.MethodPatch, "/admin/keys/no-such-key-xyz/budget",
			`{"limit_usd":10}`, rawAdminKey); rec.Code != http.StatusNotFound {
			t.Errorf("PATCH /admin/keys/no-such-key-xyz/budget: status %d, want 404: %s", rec.Code, rec.Body.String())
		}
		if _, err := srv.ledger.GetKeyBudget(context.Background(), "no-such-key-xyz"); err == nil {
			t.Error("GetKeyBudget(no-such-key-xyz) succeeded, want sql.ErrNoRows (no row written)")
		}
	})

	t.Run("SettingsAndControls", func(t *testing.T) {
		if rec := doLocalReq(t, srv, http.MethodDelete, "/api/lkgp/cache", "", rawAdminKey); rec.Code != http.StatusOK {
			t.Errorf("DELETE /api/lkgp/cache status = %d", rec.Code)
		}
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/routing/strategies", "", rawAdminKey); rec.Code != http.StatusOK {
			t.Errorf("GET /api/routing/strategies status = %d", rec.Code)
		}
		if rec := doLocalReq(t, srv, http.MethodDelete, "/api/cache/gpt-4o", "", rawAdminKey); rec.Code != http.StatusOK {
			t.Errorf("DELETE /api/cache/{model} status = %d", rec.Code)
		}
		if rec := doLocalReq(t, srv, http.MethodPatch, "/api/features", `{"flags":{"x":true}}`, rawAdminKey); rec.Code != http.StatusNotImplemented {
			t.Errorf("PATCH /api/features: status %d, want 501", rec.Code)
		}
	})

	t.Run("CombosExtended", func(t *testing.T) {
		rec := doLocalReq(t, srv, http.MethodGet, "/api/settings/scoring-modes", "", rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/settings/scoring-modes status = %d", rec.Code)
		}
		var modesRes map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &modesRes)
		factors, _ := modesRes["factors"].([]any)
		if len(factors) != 16 {
			t.Errorf("expected 16 scoring factors, got %d", len(factors))
		}
		modePacks, _ := modesRes["mode_packs"].([]any)
		if len(modePacks) != 6 {
			t.Errorf("expected 6 mode packs, got %d", len(modePacks))
		}
		// An unknown combo is 404, not an empty "active" cascade.
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/combos/no-such-combo/studio-cascade", "", rawAdminKey); rec.Code != http.StatusNotFound {
			t.Errorf("unknown combo studio-cascade: status %d, want 404", rec.Code)
		}
	})

	t.Run("BrandLeakVerification", func(t *testing.T) {
		prohibited := []string{"omni" + "route"}
		for _, ep := range []string{
			"/api/routing/strategies",
			"/api/settings/scoring-modes",
			"/api/analytics/scoring-inspector",
		} {
			rec := doLocalReq(t, srv, http.MethodGet, ep, "", rawAdminKey)
			body := strings.ToLower(rec.Body.String())
			for _, p := range prohibited {
				if strings.Contains(body, p) {
					t.Fatalf("CRITICAL: Prohibited brand name %q found in %s response", p, ep)
				}
			}
		}
	})
}

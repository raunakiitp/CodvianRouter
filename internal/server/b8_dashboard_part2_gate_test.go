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
// Lane D1 then implemented the key-management family for real: the
// per-key budget (PATCH /admin/keys/{id}/budget) writes a REAL
// key_budgets row through the enforced ledger store, the management
// tokens (POST /admin/management-tokens) issue a REAL revocable token
// stored in the ledger, and the log feeds (GET /api/logs/proxy and
// friends) answer with honest, never-invented data. Those routes left
// the unavailable list, so this gate now asserts the NEW real
// behaviour — the surfaces work, they persist, and they stay behind
// the same guard (401 without a key, 403 without the admin scope).
// The controls that are still NOT built (the global IP filter) keep
// their honest 501.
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

		// Lane D1: management tokens are REAL. One is issued (201) with a
		// raw secret returned exactly once, and it shows up in the list.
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
		// Lane D1: the proxy feed is REAL. It answers 200 with honest
		// empty data and says why it is empty — it never invents lines.
		rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/proxy", "", rawAdminKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/logs/proxy: status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var proxy struct {
			Lines []any  `json:"lines"`
			Note  string `json:"note"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &proxy); err != nil {
			t.Fatalf("proxy log body is not JSON: %v (body: %s)", err, rec.Body.String())
		}
		if len(proxy.Lines) != 0 {
			t.Errorf("GET /api/logs/proxy returned %d lines, want 0 (no proxy log is recorded)", len(proxy.Lines))
		}
		if proxy.Note == "" {
			t.Error("GET /api/logs/proxy returned no note: an empty feed must say why it is empty")
		}
		// The scope enforcement still holds on the implemented feed.
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/proxy", "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET /api/logs/proxy without a key: status %d, want 401", rec.Code)
		}
		if rec := doLocalReq(t, srv, http.MethodGet, "/api/logs/proxy", "", rawChatKey); rec.Code != http.StatusForbidden {
			t.Errorf("GET /api/logs/proxy with a chat-only key: status %d, want 403", rec.Code)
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

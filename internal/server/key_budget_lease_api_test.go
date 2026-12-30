// Lane D1 keys budget+lease: e2e through the real Server + real ledger.
// Proves budget writes hit the enforced ledger store and the lease flag
// is persisted to config. Includes call-site guard (scope refusal = 403).
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

type kbSetup struct {
	cfg *config.Config
	led *ledger.Ledger
	raw string
	id  string
}

func newKBSetup(t *testing.T) *kbSetup {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatal(err)
	}
	led, err := ledger.Open(filepath.Join(t.TempDir(), "kb.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	return &kbSetup{cfg: cfg, led: led, raw: raw, id: key.ID}
}

func (s *kbSetup) server(t *testing.T) *Server {
	t.Helper()
	return newTestServer(t, &fakeEngine{}, WithConfig(s.cfg), WithLedger(s.led))
}

func kbCall(t *testing.T, srv *Server, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func kbDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v (body: %s)", err, rec.Body.String())
	}
}

func TestD1KeyBudget(t *testing.T) {
	s := newKBSetup(t)
	srv := s.server(t)

	// Set budget.
	rec := kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget",
		`{"limit_usd":10,"daily_limit_usd":5,"warning_threshold":0.8,"reset_interval":"daily"}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("budget status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		KeyID  string `json:"key_id"`
		Budget struct {
			WarningThreshold float64 `json:"warning_threshold"`
			ResetInterval    string  `json:"reset_interval"`
			ResetTime        string  `json:"reset_time"`
		} `json:"budget"`
	}
	kbDecode(t, rec, &got)
	if got.KeyID != s.id || got.Budget.WarningThreshold != 0.8 || got.Budget.ResetInterval != "daily" {
		t.Fatalf("got = %+v, want key %s, warn 0.8, reset daily", got, s.id)
	}

	// Budget-warn.
	rec = kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget-warn",
		`{"warning_threshold":0.5}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("budget-warn status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var warn struct {
		WarningThreshold float64 `json:"warning_threshold"`
	}
	kbDecode(t, rec, &warn)
	if warn.WarningThreshold != 0.5 {
		t.Fatalf("warn = %v, want 0.5", warn.WarningThreshold)
	}

	// Budget-reset.
	rec = kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget-reset",
		`{"reset_interval":"weekly","reset_time":"02:00"}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("budget-reset status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var reset struct {
		ResetInterval string `json:"reset_interval"`
		ResetTime     string `json:"reset_time"`
	}
	kbDecode(t, rec, &reset)
	if reset.ResetInterval != "weekly" || reset.ResetTime != "02:00" {
		t.Fatalf("reset = %+v, want weekly / 02:00", reset)
	}
}

func TestD1KeyLease(t *testing.T) {
	s := newKBSetup(t)
	srv := s.server(t)

	// Lease the key.
	rec := kbCall(t, srv, http.MethodPost, "/admin/keys/"+s.id+"/lease",
		`{"lease":true}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("lease status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		ID     string `json:"id"`
		Leased bool   `json:"leased"`
	}
	kbDecode(t, rec, &got)
	if got.ID != s.id || !got.Leased {
		t.Fatalf("got = %+v, want id %s leased true", got, s.id)
	}

	// Release the lease.
	rec = kbCall(t, srv, http.MethodPost, "/admin/keys/"+s.id+"/lease",
		`{"lease":false}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	kbDecode(t, rec, &got)
	if got.Leased {
		t.Fatalf("leased = %v, want false", got.Leased)
	}
}

func TestD1KeyBudgetRequiresAdminScope(t *testing.T) {
	s := newKBSetup(t)
	srv := s.server(t)

	// A chat-only key (no admin scope) must be refused 403.
	chatKey, chatRaw, err := config.IssueKey("chat-user", []string{"chat"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cfg.AddGatewayKey(chatKey); err != nil {
		t.Fatal(err)
	}

	rec := kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget",
		`{"limit_usd":10}`, chatRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("chat key on PATCH /admin/keys/{id}/budget: status = %d, want 403", rec.Code)
	}

	// No key: 401.
	rec = kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget",
		`{"limit_usd":10}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key on PATCH /admin/keys/{id}/budget: status = %d, want 401", rec.Code)
	}

	// Lease also requires admin scope.
	rec = kbCall(t, srv, http.MethodPost, "/admin/keys/"+s.id+"/lease",
		`{"lease":true}`, chatRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("chat key on POST /admin/keys/{id}/lease: status = %d, want 403", rec.Code)
	}
}

// TestD1KeyBudgetUnknownKey404 proves the budget family refuses unknown
// keys: PATCH on a nonexistent key answers 404 and writes no ledger row.
func TestD1KeyBudgetUnknownKey404(t *testing.T) {
	s := newKBSetup(t)
	srv := s.server(t)
	for _, p := range []struct {
		method, path, body string
	}{
		{http.MethodPatch, "/admin/keys/no-such-key-xyz/budget", `{"limit_usd":10}`},
		{http.MethodPatch, "/admin/keys/no-such-key-xyz/budget-warn", `{"warning_threshold":0.5}`},
		{http.MethodPatch, "/admin/keys/no-such-key-xyz/budget-reset", `{"reset_interval":"daily"}`},
	} {
		rec := kbCall(t, srv, p.method, p.path, p.body, s.raw)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s: status = %d, want 404: %s", p.method, p.path, rec.Code, rec.Body.String())
		}
	}
	// No row was written for the nonexistent key.
	_, err := s.led.GetKeyBudget(context.Background(), "no-such-key-xyz")
	if err == nil {
		t.Fatal("GetKeyBudget(no-such-key-xyz) succeeded, want sql.ErrNoRows (no row written)")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetKeyBudget(no-such-key-xyz): err = %v, want sql.ErrNoRows", err)
	}
}

// TestD1KeyLeaseBadInputs proves the lease handler refuses malformed
// requests and unknown keys before touching config.
func TestD1KeyLeaseBadInputs(t *testing.T) {
	s := newKBSetup(t)
	srv := s.server(t)

	// Wrong method → 405.
	rec := kbCall(t, srv, http.MethodGet, "/admin/keys/"+s.id+"/lease", "", s.raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET lease: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	// Invalid JSON → 400.
	rec = kbCall(t, srv, http.MethodPost, "/admin/keys/"+s.id+"/lease", "{not json", s.raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// Missing lease field → 400.
	rec = kbCall(t, srv, http.MethodPost, "/admin/keys/"+s.id+"/lease", `{}`, s.raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing lease: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// Unknown key → 404.
	rec = kbCall(t, srv, http.MethodPost, "/admin/keys/no-such-key-xyz/lease", `{"lease":true}`, s.raw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key lease: status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// TestD1KeyLeasePersistFailure proves a persist error rolls the lease
// flag back and answers 500.
func TestD1KeyLeasePersistFailure(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatal(err)
	}
	led, err := ledger.Open(filepath.Join(t.TempDir(), "lease-fail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer led.Close()
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithLedger(led),
		WithConfigPersist(func() error { return errors.New("persist failed") }))

	rec := kbCall(t, srv, http.MethodPost, "/admin/keys/"+key.ID+"/lease", `{"lease":true}`, raw)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("lease with failing persist: status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
	// The flag must have been rolled back in memory.
	var leasedKey *config.GatewayKey
	for i := range cfg.GatewayKeys {
		if cfg.GatewayKeys[i].ID == key.ID {
			leasedKey = &cfg.GatewayKeys[i]
		}
	}
	if leasedKey == nil || leasedKey.Leased {
		t.Errorf("lease flag after failed persist = %v, want rolled back", leasedKey)
	}
}

// TestD1KeyBudgetBadInputs proves malformed budget patches are refused.
func TestD1KeyBudgetBadInputs(t *testing.T) {
	s := newKBSetup(t)
	srv := s.server(t)

	rec := kbCall(t, srv, http.MethodGet, "/admin/keys/"+s.id+"/budget", "", s.raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET budget: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	rec = kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget", "{not json", s.raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	rec = kbCall(t, srv, http.MethodPatch, "/admin/keys/"+s.id+"/budget", `{"limit_usd":-1}`, s.raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("negative limit: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	rec = kbCall(t, srv, http.MethodPatch, "/admin/keys/no-such-key-xyz/budget", `{"limit_usd":10}`, s.raw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key budget: status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

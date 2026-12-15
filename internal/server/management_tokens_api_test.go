// Lane D1 management-tokens: e2e through the real Server + real ledger.
// Proves token CRUD through the live handlers and the guard (auth + scope).
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// mtSetup builds a real Server with a real ledger and an admin-scoped key.
type mtSetup struct {
	cfg *config.Config
	led *ledger.Ledger
	raw string
}

func newMTSetup(t *testing.T) *mtSetup {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatal(err)
	}
	led, err := ledger.Open(filepath.Join(t.TempDir(), "mt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	return &mtSetup{cfg: cfg, led: led, raw: raw}
}

func (s *mtSetup) server(t *testing.T) *Server {
	t.Helper()
	return newTestServer(t, &fakeEngine{}, WithConfig(s.cfg), WithLedger(s.led))
}

func mtCall(t *testing.T, srv *Server, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func mtDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v (body: %s)", err, rec.Body.String())
	}
}

func TestD1ManagementTokenCRUD(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)

	// Create a token (authenticated as the admin gateway key).
	rec := mtCall(t, srv, http.MethodPost, "/admin/management-tokens",
		`{"name":"ops-token","scopes":["admin","chat"]}`, s.raw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Name  string `json:"name"`
	}
	mtDecode(t, rec, &created)
	if created.ID == "" || created.Token == "" || created.Name != "ops-token" {
		t.Fatalf("created = %+v, want id, token and name ops-token", created)
	}
	rawToken := created.Token

	// The issued token authenticates on management routes: it is the
	// credential, not the admin gateway key that issued it.
	rec = mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", rawToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("issued token on GET /admin/management-tokens: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Tokens []struct {
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			Scopes []string `json:"scopes"`
		} `json:"tokens"`
	}
	mtDecode(t, rec, &list)
	if len(list.Tokens) != 1 || list.Tokens[0].ID != created.ID {
		t.Fatalf("list tokens = %+v, want one token %q", list.Tokens, created.ID)
	}

	// Authenticating with the issued token touches last_used.
	rec = mtCall(t, srv, http.MethodGet, "/admin/management-tokens/"+created.ID, "", rawToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		ID       string    `json:"id"`
		Name     string    `json:"name"`
		LastUsed time.Time `json:"last_used"`
	}
	mtDecode(t, rec, &got)
	if got.ID != created.ID || got.Name != "ops-token" {
		t.Fatalf("got = %+v, want id %q name ops-token", got, created.ID)
	}
	if got.LastUsed.IsZero() {
		t.Error("last_used was not touched on authenticated use")
	}

	// The token authenticates on the other management surface too.
	rec = mtCall(t, srv, http.MethodGet, "/admin/key-pools", "", rawToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("issued token on GET /admin/key-pools: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Delete the token with the issued token itself.
	rec = mtCall(t, srv, http.MethodDelete, "/admin/management-tokens/"+created.ID, "", rawToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Revoked: authenticating with the deleted token answers 401.
	rec = mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", rawToken)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("deleted token on GET /admin/management-tokens: status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
}

// TestD1ManagementTokenWrongScope proves a management token that lacks
// the route's required scope is refused 403 (management auth, not just
// gateway-key auth, is scope-checked).
func TestD1ManagementTokenWrongScope(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)

	rec := mtCall(t, srv, http.MethodPost, "/admin/management-tokens",
		`{"name":"chat-token","scopes":["chat"]}`, s.raw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	mtDecode(t, rec, &created)
	if created.ID == "" || created.Token == "" {
		t.Fatalf("created = %+v, want id and token", created)
	}

	// A chat-scoped management token on an admin-scoped route is 403.
	rec = mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", created.Token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("chat-scoped management token on GET /admin/management-tokens: status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "scope") {
		t.Errorf("403 body %q must name the missing scope", rec.Body.String())
	}
}

func TestD1ManagementTokenRequiresAdminScope(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)

	// A chat-only key (no admin scope) must be refused 403.
	chatKey, chatRaw, err := config.IssueKey("chat-user", []string{"chat"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cfg.AddGatewayKey(chatKey); err != nil {
		t.Fatal(err)
	}

	rec := mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", chatRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("chat key on GET /admin/management-tokens: status = %d, want 403", rec.Code)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "scope") {
		t.Errorf("403 body %q must name the missing scope", rec.Body.String())
	}

	// No key: 401.
	rec = mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key on GET /admin/management-tokens: status = %d, want 401", rec.Code)
	}
}

// TestD1ManagementTokenBadRequests proves invalid bodies and bad methods
// are refused before the ledger is touched.
func TestD1ManagementTokenBadRequests(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)

	// Invalid JSON → 400.
	rec := mtCall(t, srv, http.MethodPost, "/admin/management-tokens", "{not json", s.raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// Missing name → 400.
	rec = mtCall(t, srv, http.MethodPost, "/admin/management-tokens", `{"scopes":["chat"]}`, s.raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing name: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// PUT is not allowed on the collection → 405.
	rec = mtCall(t, srv, http.MethodPut, "/admin/management-tokens", "", s.raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT collection: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	// DELETE is not allowed on the collection → 405.
	rec = mtCall(t, srv, http.MethodDelete, "/admin/management-tokens", "", s.raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE collection: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
}

// TestD1ManagementTokenGetUnknown proves GET on an unknown id is 404.
func TestD1ManagementTokenGetUnknown(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)
	rec := mtCall(t, srv, http.MethodGet, "/admin/management-tokens/no-such-mt-xyz", "", s.raw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get unknown: status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// TestD1ManagementTokenNoLedger proves the handler answers 503 when no
// ledger is wired instead of inventing an empty list.
func TestD1ManagementTokenNoLedger(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	rec := mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", raw)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger GET: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	rec = mtCall(t, srv, http.MethodPost, "/admin/management-tokens", `{"name":"n"}`, raw)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger POST: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
}

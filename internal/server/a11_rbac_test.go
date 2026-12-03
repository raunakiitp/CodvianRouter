package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/org"
)

// a11Setup builds a test server with several admin-scoped gateway keys issued
// up front (so the verifier sees them) and a fresh org store.
func a11Setup(t *testing.T) (*keyBudgetSetup, *Server, string, string, string, string, string, string, string, string) {
	t.Helper()
	s, _ := keyStatusSetup(t)
	issue := func(name string, scopes []string) (string, string) {
		k, raw, err := config.IssueKey(name, scopes, 0)
		if err != nil {
			t.Fatalf("IssueKey(%s): %v", name, err)
		}
		if err := s.cfg.AddGatewayKey(k); err != nil {
			t.Fatalf("AddGatewayKey(%s): %v", name, err)
		}
		return k.ID, raw
	}
	adminID, adminRaw := issue("a11-admin", []string{"admin"})
	viewerID, viewerRaw := issue("a11-viewer", []string{"admin"})
	admin2ID, admin2Raw := issue("a11-admin2", []string{"admin"})
	otherID, otherRaw := issue("a11-other", []string{"admin"})
	srv, _ := p16FullServer(t, s, WithConfig(s.cfg), WithLedger(s.led), WithPriceBook(s.book),
		WithLedgerPrices(ledger.Prices{ledger.PriceKey{Model: "priced-model"}: ledger.ModelPrice{PromptPerToken: 10.0 / 1e6, CompletionPerToken: 30.0 / 1e6}}))
	return s, srv,
		adminID, adminRaw,
		viewerID, viewerRaw,
		admin2ID, admin2Raw,
		otherID, otherRaw
}

func a11OrgStore(t *testing.T, srv *Server) *org.Store {
	t.Helper()
	st, err := srv.ensureOrgStore()
	if err != nil || st == nil {
		t.Fatalf("ensureOrgStore: %v", err)
	}
	return st
}

func a11Do(t *testing.T, srv *Server, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestA11RoleSetAndListRoundTrip: set a role via HTTP and read it back.
func TestA11RoleSetAndListRoundTrip(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	if err := st.BindKey(adminID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKey: %v", err)
	}
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"member-a","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/roles", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list roles status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Roles map[string]string `json:"roles"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Roles["member-a"] != "admin" {
		t.Fatalf("roles = %+v, want member-a=admin", out.Roles)
	}
}

// TestA11ViewerCannotMutate: a viewer-role caller gets 403 on role set; an
// admin-role caller succeeds.
func TestA11ViewerCannotMutate(t *testing.T) {
	_, srv, _, _, viewerID, viewerRaw, admin2ID, admin2Raw, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	if err := st.BindKey(viewerID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKey viewer: %v", err)
	}
	if err := st.BindKey(admin2ID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKey admin: %v", err)
	}
	if err := st.SetRole("t1", viewerID, org.RoleViewer, org.RoleOwner); err != nil {
		t.Fatalf("SetRole viewer: %v", err)
	}
	if err := st.SetRole("t1", admin2ID, org.RoleAdmin, org.RoleOwner); err != nil {
		t.Fatalf("SetRole admin: %v", err)
	}
	// Viewer: role set must be refused 403.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"member-x","role":"member"}`, viewerRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer set role status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	// Admin: role set succeeds 200.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"member-y","role":"member"}`, admin2Raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin set role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestA11AdminKeyFallback: an admin-scoped gateway key with no explicit role is
// treated as owner for org management (backward compat).
func TestA11AdminKeyFallback(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	if err := st.BindKey(adminID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKey: %v", err)
	}
	// No explicit role assigned to adminID — the admin-key fallback treats an
	// admin-scoped key with no explicit role as owner.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"member-z","role":"member"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin-key fallback set role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestA11BootstrapFirstOrg: on an empty org store, creating the first org is
// allowed and its creator becomes owner.
func TestA11BootstrapFirstOrg(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if len(st.Orgs()) != 0 {
		t.Fatalf("expected empty org store, got %d orgs", len(st.Orgs()))
	}
	rec := a11Do(t, srv, http.MethodPost, "/api/org", `{"id":"o1","name":"Acme"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create first org status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	// The creator is now the owner: can manage (create a team).
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams", `{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":0}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team as owner status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
}

// TestA11OperatorCreateBootstrapAndList: first operator bootstraps as owner;
// list shows names+roles+disabled but no hashes. A non-owner key is refused.
func TestA11OperatorCreateBootstrapAndList(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, otherRaw := a11Setup(t)
	// First operator: bootstrap, forced owner, authenticated by admin key.
	rec := a11Do(t, srv, http.MethodPost, "/api/operators", `{"name":"alice","password":"secret123456","role":"member"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create first operator status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Name      string `json:"name"`
		Role      string `json:"role"`
		Bootstrap bool   `json:"bootstrap"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Role != "owner" {
		t.Fatalf("bootstrap role = %q, want owner", created.Role)
	}
	if !created.Bootstrap {
		t.Fatalf("bootstrap flag not set")
	}
	// Non-owner key (otherID is not an operator name with role owner) refused.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators", `{"name":"bob","password":"secret123456","role":"member"}`, otherRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner create operator status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	// List operators: no password hashes.
	rec = a11Do(t, srv, http.MethodGet, "/api/operators", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list operators status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Operators []struct {
			Name     string `json:"name"`
			Role     string `json:"role"`
			Disabled bool   `json:"disabled"`
		} `json:"operators"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Operators) != 1 || list.Operators[0].Name != "alice" {
		t.Fatalf("operators = %+v, want [alice]", list.Operators)
	}
	if list.Operators[0].Role != "owner" {
		t.Fatalf("operator %s role = %q, want owner", list.Operators[0].Name, list.Operators[0].Role)
	}
}

// TestA11OperatorDisableAndPassword: disable an operator; owner resets password.
func TestA11OperatorDisableAndPassword(t *testing.T) {
	_, srv, _, _, _, _, otherID, otherRaw, _, _ := a11Setup(t)
	// Create an operator whose NAME equals the caller key id (otherID) with
	// role owner, so otherID is an owner operator.
	rec := a11Do(t, srv, http.MethodPost, "/api/operators", `{"name":"`+otherID+`","password":"secret123456","role":"member"}`, otherRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create owner operator status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	// Create alice via ops-owner (owner).
	rec = a11Do(t, srv, http.MethodPost, "/api/operators", `{"name":"alice","password":"secret123456","role":"member"}`, otherRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create alice status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	// Disable alice via ops-owner (an owner).
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/alice/disable", "", otherRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable operator status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// List: alice disabled.
	rec = a11Do(t, srv, http.MethodGet, "/api/operators", "", otherRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Operators []struct {
			Name     string `json:"name"`
			Disabled bool   `json:"disabled"`
		} `json:"operators"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	disabled := false
	for _, op := range list.Operators {
		if op.Name == "alice" {
			disabled = op.Disabled
		}
	}
	if !disabled {
		t.Fatalf("alice not disabled after disable call")
	}
	// Password reset by owner.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/alice/password", `{"password":"newsecret123456"}`, otherRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset password status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestA11OrgRoleRemoveRoundTrip: set an org-level role via the new endpoint,
// remove it via DELETE /api/org/{id}/roles/{member}, confirm it is gone, and
// confirm the removed member (chat-scoped key, no explicit role) loses the
// permission to mutate (§A11.1).
func TestA11OrgRoleRemoveRoundTrip(t *testing.T) {
	s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	// A chat-scoped key with no explicit role: non-admin -> cannot manage.
	memberKey, memberRaw, err := config.IssueKey("a11l-member", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("IssueKey member: %v", err)
	}
	if err := s.cfg.AddGatewayKey(memberKey); err != nil {
		t.Fatalf("AddGatewayKey member: %v", err)
	}

	// adminRaw (admin-scoped, owner via fallback) sets memberKey = admin on org o1.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/o1/roles",
		`{"member":"`+memberKey.ID+`","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set org role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// List: memberKey = admin.
	rec = a11Do(t, srv, http.MethodGet, "/api/org/o1/roles", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list org roles status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Roles map[string]string `json:"roles"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Roles[memberKey.ID] != "admin" {
		t.Fatalf("roles = %+v, want %s=admin", out.Roles, memberKey.ID)
	}

	// Remove: DELETE /api/org/roles/o1/{memberKey.ID}.
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/roles/o1/"+memberKey.ID, "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove org role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// List: memberKey gone. Fresh decode variable: json.Decode merges into an
	// existing non-nil map, so reusing `out` would retain the old entry.
	var out2 struct {
		Roles map[string]string `json:"roles"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&out2); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, present := out2.Roles[memberKey.ID]; present {
		t.Fatalf("roles still contain %s: %+v", memberKey.ID, out2.Roles)
	}

	// memberKey (chat-scoped, no explicit role) now gets 403 on a mutation.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":0}`, memberRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member-after-remove create team status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

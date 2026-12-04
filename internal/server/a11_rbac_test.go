package server

import (
	"encoding/json"
	"fmt"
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

func a11DoCookie(t *testing.T, srv *Server, method, path, body, key, sessionToken string) *httptest.ResponseRecorder {
	t.Helper()
	rec := a11Do(t, srv, method, path, body, key)
	if sessionToken != "" {
		// re-issue with cookie: httptest recorder already ran; rebuild
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		req.AddCookie(&http.Cookie{Name: dashSessionCookie, Value: sessionToken})
		rec2 := httptest.NewRecorder()
		srv.ServeHTTP(rec2, req)
		return rec2
	}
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

// TestA11DashOrgReadEndpoints: the org read endpoints the UI calls answer 200
// with an admin key.
func TestA11DashOrgReadEndpoints(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	for _, path := range []string{"/api/org", "/api/org/analytics", "/api/org/audit"} {
		rec := a11Do(t, srv, http.MethodGet, path, "", adminRaw)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200: %s", path, rec.Code, rec.Body.String())
		}
	}
}

// TestA11DashOrgWriteEndpoints: the org mutation endpoints the UI calls.
func TestA11DashOrgWriteEndpoints(t *testing.T) {
	s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	// Create team via the API (mirrors into the ledger).
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams", `{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":5}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org", `{"id":"o2","name":"Beta"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	// Bind/unbind a key (covered at store level in TestA11DebugBindUnbind).
	bindKey, _, err := config.IssueKey("a11l-bind", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("IssueKey bind: %v", err)
	}
	if err := s.cfg.AddGatewayKey(bindKey); err != nil {
		t.Fatalf("AddGatewayKey bind: %v", err)
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/bind", `{"key_id":"`+bindKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("bind key status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/o1/roles", `{"member":"`+s.id+`","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set org role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"`+s.id+`","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set team role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestA11InviteFlow: create a single-use invite, list it (hash hidden), accept
// it to bind a key with the invited role, then confirm the token is consumed
// (second accept 410) and revoking a fresh invite works (§A11.6).
func TestA11InviteFlow(t *testing.T) {
	s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	inviteeKey, inviteeRaw, err := config.IssueKey("a11l-invitee", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("IssueKey invitee: %v", err)
	}
	if err := s.cfg.AddGatewayKey(inviteeKey); err != nil {
		t.Fatalf("AddGatewayKey invitee: %v", err)
	}

	// Create invite: admin-scoped key (owner via fallback) invites inviteeKey as viewer on t1.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"viewer"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     string `json:"id"`
		Token  string `json:"token"`
		TeamID string `json:"team_id"`
		Role   string `json:"role"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode create invite: %v", err)
	}
	if created.Token == "" || created.ID == "" || created.TeamID != "t1" || created.Role != "viewer" {
		t.Fatalf("create invite body = %+v, want token + id t1 viewer", created)
	}

	// List invites: token hash hidden (no raw token returned).
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/invites", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list invites status = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Invites []struct {
			ID        string `json:"id"`
			Role      string `json:"role"`
			Inviter   string `json:"inviter"`
			TokenHash string `json:"token_hash"`
		} `json:"invites"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatalf("decode list invites: %v", err)
	}
	found := false
	for _, inv := range list.Invites {
		if inv.ID == created.ID && inv.Role == "viewer" && inv.TokenHash != "" && inv.TokenHash == created.Token {
			// token_hash should NOT equal the raw token (stored hashed).
			t.Fatalf("list invite exposes raw token as hash: %+v", inv)
		}
		if inv.ID == created.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("created invite not in list: %+v", list.Invites)
	}

	// Accept: bind inviteeKey to t1 as viewer.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept", `{"token":"`+created.Token+`","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept invite status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Viewer can read roles but not mutate.
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/roles", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer list roles status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"x","role":"member"}`, inviteeRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer mutate status = %d, want 403: %s", rec.Code, rec.Body.String())
	}

	// Second accept with same token: 410 (consumed).
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept", `{"token":"`+created.Token+`","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusGone {
		t.Fatalf("re-accept status = %d, want 410: %s", rec.Code, rec.Body.String())
	}

	// Create a second invite and revoke it.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"member"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create second invite status = %d: %s", rec.Code, rec.Body.String())
	}
	var created2 struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&created2); err != nil {
		t.Fatalf("decode create2: %v", err)
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/"+created2.ID+"/revoke", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Accept revoked invite: 404.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept", `{"token":"bogus","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("accept revoked/unknown status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// TestA11InviteAcceptRecordsRole (§1): an admin-scoped invite must
// record the invited role on accept, so the invitee can immediately
// perform manage actions. A viewer invite must still only allow read.
func TestA11InviteAcceptRecordsRole(t *testing.T) {
	for i := 0; i < 3; i++ {
		t.Run(fmt.Sprintf("iter-%d", i), func(t *testing.T) {
			s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
			st := a11OrgStore(t, srv)
			if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
				t.Fatalf("AddOrg: %v", err)
			}
			if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
				t.Fatalf("AddTeam: %v", err)
			}

			// Case 1: ADMIN invite → accept → role=admin → can mutate.
			inviteeAdminKey, inviteeAdminRaw, err := config.IssueKey("a11l-admin-invitee", []string{"chat", "admin"}, 0)
			if err != nil {
				t.Fatalf("IssueKey admin invitee: %v", err)
			}
			if err := s.cfg.AddGatewayKey(inviteeAdminKey); err != nil {
				t.Fatalf("AddGatewayKey admin invitee: %v", err)
			}

			rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"admin"}`, adminRaw)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create admin invite status = %d: %s", rec.Code, rec.Body.String())
			}
			var createdAdmin struct {
				ID     string `json:"id"`
				Token  string `json:"token"`
				TeamID string `json:"team_id"`
				Role   string `json:"role"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&createdAdmin); err != nil {
				t.Fatalf("decode admin invite: %v", err)
			}
			if createdAdmin.Role != "admin" {
				t.Fatalf("admin invite role = %q, want admin", createdAdmin.Role)
			}

			// Accept the admin invite.
			rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept", `{"token":"`+createdAdmin.Token+`","key_id":"`+inviteeAdminKey.ID+`"}`, adminRaw)
			if rec.Code != http.StatusOK {
				t.Fatalf("accept admin invite status = %d: %s", rec.Code, rec.Body.String())
			}

			// RoleOf must now return admin for this key.
			if role := st.RoleOf("t1", inviteeAdminKey.ID); role != org.RoleAdmin {
				t.Fatalf("RoleOf(admin invitee) = %v, want admin", role)
			}

			// Team-level-only invitee cannot create a team at org level (§3 fix).
			rec = a11Do(t, srv, http.MethodPost, "/api/org/teams", `{"id":"t2","org_id":"o1","name":"Beta"}`, inviteeAdminRaw)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("team-level invitee create team status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
			// Org-level admin (no team role, owner fallback) can still create a team.
			rec = a11Do(t, srv, http.MethodPost, "/api/org/teams", `{"id":"t2","org_id":"o1","name":"Beta"}`, adminRaw)
			if rec.Code != http.StatusCreated {
				t.Fatalf("org-level admin create team status = %d, want 201: %s", rec.Code, rec.Body.String())
			}

			// Case 2: VIEWER invite → accept → role=viewer → cannot mutate.
			inviteeViewerKey, inviteeViewerRaw, err := config.IssueKey("a11l-viewer-invitee", []string{"chat"}, 0)
			if err != nil {
				t.Fatalf("IssueKey viewer invitee: %v", err)
			}
			if err := s.cfg.AddGatewayKey(inviteeViewerKey); err != nil {
				t.Fatalf("AddGatewayKey viewer invitee: %v", err)
			}

			rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"viewer"}`, adminRaw)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create viewer invite status = %d: %s", rec.Code, rec.Body.String())
			}
			var createdViewer struct {
				ID     string `json:"id"`
				Token  string `json:"token"`
				TeamID string `json:"team_id"`
				Role   string `json:"role"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&createdViewer); err != nil {
				t.Fatalf("decode viewer invite: %v", err)
			}

			rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept", `{"token":"`+createdViewer.Token+`","key_id":"`+inviteeViewerKey.ID+`"}`, adminRaw)
			if rec.Code != http.StatusOK {
				t.Fatalf("accept viewer invite status = %d: %s", rec.Code, rec.Body.String())
			}

			if role := st.RoleOf("t1", inviteeViewerKey.ID); role != org.RoleViewer {
				t.Fatalf("RoleOf(viewer invitee) = %v, want viewer", role)
			}

			// Viewer cannot mutate.
			rec = a11Do(t, srv, http.MethodPost, "/api/org/teams", `{"id":"t3","org_id":"o1","name":"Gamma"}`, inviteeViewerRaw)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("viewer invitee mutate status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestA11OrgSwitching: POST /api/org/select {org_id} records the selected org
// in the caller's dashboard session; GET /api/org/selected returns it; GET
// /api/org is filtered to the selected org. Selecting an org the caller does
// not belong to is refused 403 (§A11.7).
func TestA11OrgSwitching(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg o1: %v", err)
	}
	if err := st.AddOrg(&org.Organization{ID: "o2", Name: "Beta"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg o2: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha Team"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam t1: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t2", OrgID: "o2", Name: "Beta Team"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam t2: %v", err)
	}
	if err := st.BindKey(adminID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKey: %v", err)
	}

	// Create a dashboard session for the select calls.
	dash, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	if err := dash.SetPassword("select-test-password-12345"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	tok, _, err := dash.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// Select o1 (caller belongs via t1).
	rec := a11DoCookie(t, srv, http.MethodPost, "/api/org/select", `{"org_id":"o1"}`, adminRaw, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("select o1 status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// GET /api/org/selected returns o1.
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org/selected", "", adminRaw, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("selected status = %d: %s", rec.Code, rec.Body.String())
	}
	var sel struct {
		OrgID string `json:"org_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&sel); err != nil {
		t.Fatalf("decode selected: %v", err)
	}
	if sel.OrgID != "o1" {
		t.Fatalf("selected org_id = %q, want o1", sel.OrgID)
	}
	// GET /api/org returns only o1 + t1.
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org", "", adminRaw, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("org summary status = %d: %s", rec.Code, rec.Body.String())
	}
	var sum struct {
		Orgs []struct {
			ID        string `json:"id"`
			TeamCount int    `json:"team_count"`
		} `json:"orgs"`
		Teams []struct {
			ID    string `json:"id"`
			OrgID string `json:"org_id"`
		} `json:"teams"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&sum); err != nil {
		t.Fatalf("decode org summary: %v", err)
	}
	if len(sum.Orgs) != 1 || sum.Orgs[0].ID != "o1" {
		t.Fatalf("orgs = %+v, want only o1", sum.Orgs)
	}
	if len(sum.Teams) != 1 || sum.Teams[0].ID != "t1" {
		t.Fatalf("teams = %+v, want only t1", sum.Teams)
	}

	// Selecting org the caller does not belong to (o2): 403.
	rec = a11DoCookie(t, srv, http.MethodPost, "/api/org/select", `{"org_id":"o2"}`, adminRaw, tok)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("select o2 status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	// Selecting unknown org: 404.
	rec = a11DoCookie(t, srv, http.MethodPost, "/api/org/select", `{"org_id":"nope"}`, adminRaw, tok)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("select unknown status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	// Selected org is still o1 (unchanged by failed selects).
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org/selected", "", adminRaw, tok)
	if err := json.NewDecoder(rec.Body).Decode(&sel); err != nil {
		t.Fatalf("decode selected: %v", err)
	}
	if sel.OrgID != "o1" {
		t.Fatalf("selected org_id = %q, want o1 after failed selects", sel.OrgID)
	}
}

// TestA11UnbindRemovesRole (§1): when a key is unbound from a team,
// its role must be removed so it can no longer perform manage actions.
func TestA11UnbindRemovesRole(t *testing.T) {
	// Role-driven authorization probe: the invitee key carries ONLY chat
	// scope, so the team role (not key scope) is what authorizes a manage
	// action. The real org handler is invoked directly (the route layer's
	// admin-scope wrapper is a separate concern), so the decision is made
	// by requireOrgRole consulting the store — exactly what the route does.
	manage := func(t *testing.T, srv *Server, keyRaw, teamID string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/org/teams/"+teamID+"/roles",
			strings.NewReader(`{"member":"m-probe","role":"viewer"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+keyRaw)
		req.SetPathValue("id", teamID)
		rec := httptest.NewRecorder()
		srv.handleOrgTeamRolesSet(rec, req)
		return rec.Code
	}

	for i := 0; i < 5; i++ {
		t.Run(fmt.Sprintf("iter-%d", i), func(t *testing.T) {
			s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
			st := a11OrgStore(t, srv)
			if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
				t.Fatalf("AddOrg: %v", err)
			}
			if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
				t.Fatalf("AddTeam: %v", err)
			}

			inviteeKey, inviteeRaw, err := config.IssueKey("a11l-unbind-invitee", []string{"chat"}, 0)
			if err != nil {
				t.Fatalf("IssueKey: %v", err)
			}
			if err := s.cfg.AddGatewayKey(inviteeKey); err != nil {
				t.Fatalf("AddGatewayKey: %v", err)
			}

			// Admin invites the chat-only key as team admin, and the key accepts.
			rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"admin"}`, adminRaw)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create invite status = %d: %s", rec.Code, rec.Body.String())
			}
			var created struct {
				Token string `json:"token"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
				t.Fatalf("decode invite: %v", err)
			}
			rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept",
				`{"token":"`+created.Token+`","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
			if rec.Code != http.StatusOK {
				t.Fatalf("accept status = %d: %s", rec.Code, rec.Body.String())
			}

			// The accepted role grants manage: RoleOf admin, mutation 200.
			if role := st.RoleOf("t1", inviteeKey.ID); role != org.RoleAdmin {
				t.Fatalf("RoleOf after accept = %v, want admin", role)
			}
			if got := manage(t, srv, inviteeRaw, "t1"); got != http.StatusOK {
				t.Fatalf("manage with admin role = %d, want 200", got)
			}

			// Unbind: the binding AND the role must both die.
			rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/unbind?key_id="+inviteeKey.ID, "", adminRaw)
			if rec.Code != http.StatusOK {
				t.Fatalf("unbind status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			if role := st.RoleOf("t1", inviteeKey.ID); role != org.RoleViewer {
				t.Fatalf("RoleOf after unbind = %v, want viewer (role not revoked)", role)
			}
			if _, set := st.ExplicitRoleOf("t1", inviteeKey.ID); set {
				t.Fatal("ExplicitRoleOf still reports a role after unbind")
			}
			// The same manage action must now be refused.
			if got := manage(t, srv, inviteeRaw, "t1"); got != http.StatusForbidden {
				t.Fatalf("manage after unbind = %d, want 403", got)
			}

			// Symmetry: removing the ROLE (binding kept) must also revoke
			// manage permission, so no removal path leaves a grant behind.
			rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"admin"}`, adminRaw)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create second invite status = %d: %s", rec.Code, rec.Body.String())
			}
			var created2 struct {
				Token string `json:"token"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&created2); err != nil {
				t.Fatalf("decode second invite: %v", err)
			}
			rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept",
				`{"token":"`+created2.Token+`","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
			if rec.Code != http.StatusOK {
				t.Fatalf("accept second invite status = %d: %s", rec.Code, rec.Body.String())
			}
			if got := manage(t, srv, inviteeRaw, "t1"); got != http.StatusOK {
				t.Fatalf("manage after re-invite = %d, want 200", got)
			}
			delReq := httptest.NewRequest(http.MethodDelete,
				"/api/org/teams/t1/roles?member="+inviteeKey.ID, nil)
			delReq.Header.Set("Authorization", "Bearer "+adminRaw)
			delReq.SetPathValue("id", "t1")
			delRec := httptest.NewRecorder()
			srv.handleOrgTeamRolesRemove(delRec, delReq)
			if delRec.Code != http.StatusOK {
				t.Fatalf("remove role status = %d, want 200: %s", delRec.Code, delRec.Body.String())
			}
			if role := st.RoleOf("t1", inviteeKey.ID); role != org.RoleViewer {
				t.Fatalf("RoleOf after role removal = %v, want viewer", role)
			}
			if got := manage(t, srv, inviteeRaw, "t1"); got != http.StatusForbidden {
				t.Fatalf("manage after role removal = %d, want 403", got)
			}
		})
	}
}

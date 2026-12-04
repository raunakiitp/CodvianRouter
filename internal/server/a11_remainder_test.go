package server

import (
	"net/http"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/org"
)

// ---------------------------------------------------------------------------
// §1 remainder: four small deviations.
// ---------------------------------------------------------------------------

// TestA11RemainderClearSelection: an empty org_id on POST /api/org/select
// CLEARS the selection (200) instead of rejecting with 400.
func TestA11RemainderClearSelection(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	if err := st.BindKeyLocked(adminID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKeyLocked: %v", err)
	}

	// Dashboard password so the feed gate is active; admin key sets it.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": "correct-horse-battery"}), adminRaw, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup = %d: %s", rec.Code, rec.Body.String())
	}

	// A session for select (select requires a session cookie).
	dst, _ := srv.dashboardAuth()
	tok, _, err := dst.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	ck := &http.Cookie{Name: dashSessionCookie, Value: tok}

	// Select org o1.
	rec = dashReq(t, srv, http.MethodPost, "/api/org/select",
		dashJSONBody(t, map[string]string{"org_id": "o1"}), adminRaw, "", ck)
	if rec.Code != http.StatusOK {
		t.Fatalf("select o1 = %d: %s", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodGet, "/api/org/selected", "", adminRaw, "", ck)
	if rec.Code != http.StatusOK {
		t.Fatalf("selected read = %d", rec.Code)
	}
	if got := dashBody(t, rec)["org_id"]; got != "o1" {
		t.Fatalf("selected org_id = %v, want o1", got)
	}

	// Clear with empty org_id -> 200 (pre-fix: 400 "org_id required").
	rec = dashReq(t, srv, http.MethodPost, "/api/org/select",
		dashJSONBody(t, map[string]string{"org_id": ""}), adminRaw, "", ck)
	if rec.Code != http.StatusOK {
		t.Fatalf("select empty = %d: %s (want 200 clear)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["org_id"]; got != "" {
		t.Fatalf("clear response org_id = %v, want empty", got)
	}

	// Selection is now empty.
	rec = dashReq(t, srv, http.MethodGet, "/api/org/selected", "", adminRaw, "", ck)
	if rec.Code != http.StatusOK {
		t.Fatalf("selected read after clear = %d", rec.Code)
	}
	if got := dashBody(t, rec)["org_id"]; got != "" {
		t.Fatalf("selected org_id after clear = %v, want empty", got)
	}
}

// TestA11RemainderScheduleClearBinding: PATCH with an explicit empty team_id
// CLEARS the binding; an absent team_id field leaves it unchanged.
func TestA11RemainderScheduleClearBinding(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	if err := st.BindKeyLocked(adminID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKeyLocked: %v", err)
	}

	// Create a schedule bound to t1.
	rec := a11Do(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"s-clear","suite":"general-quality","model":"m","every":"1h","team_id":"t1"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("schedule create = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/eval/schedules/s-clear", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule get = %d", rec.Code)
	}
	if got := dashBody(t, rec)["team_id"]; got != "t1" {
		t.Fatalf("team_id after create = %v, want t1", got)
	}

	// Explicit empty team_id clears the binding (team_id omitted from JSON).
	rec = a11Do(t, srv, http.MethodPatch, "/api/eval/schedules/s-clear",
		`{"team_id":""}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule clear team = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/eval/schedules/s-clear", "", adminRaw)
	if got := dashBody(t, rec)["team_id"]; got != nil {
		t.Fatalf("team_id after clear = %v, want absent (cleared)", got)
	}

	// Absent team_id field leaves it unchanged (still empty).
	rec = a11Do(t, srv, http.MethodPatch, "/api/eval/schedules/s-clear",
		`{"suite":"general-quality"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule patch no team = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/eval/schedules/s-clear", "", adminRaw)
	if got := dashBody(t, rec)["team_id"]; got != nil {
		t.Fatalf("team_id after absent-field patch = %v, want absent", got)
	}

	// Rebind works.
	rec = a11Do(t, srv, http.MethodPatch, "/api/eval/schedules/s-clear",
		`{"team_id":"t1"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule rebind = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/eval/schedules/s-clear", "", adminRaw)
	if got := dashBody(t, rec)["team_id"]; got != "t1" {
		t.Fatalf("team_id after rebind = %v, want t1", got)
	}
}

// TestA11RemainderUnknownTeam404: role set/remove on an unknown team -> 404;
// on a real team behaviour is unchanged (200).
func TestA11RemainderUnknownTeam404(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	if err := st.BindKeyLocked(adminID, "t1", org.RoleOwner); err != nil {
		t.Fatalf("BindKeyLocked: %v", err)
	}

	// Unknown team: set -> 404, remove -> 404.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/nope/roles",
		`{"member":"m-1","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("set role unknown team = %d: %s (want 404)", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/nope/roles?member=m-1", "", adminRaw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("remove role unknown team = %d: %s (want 404)", rec.Code, rec.Body.String())
	}

	// Real team: set -> 200, remove -> 200.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles",
		`{"member":"m-1","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set role real team = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/t1/roles?member=m-1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove role real team = %d: %s", rec.Code, rec.Body.String())
	}
}

// TestA11RemainderOperatorOwnerOnly: disable and password reset are
// owner-operator-only; an admin-scoped API key alone gets 403.
func TestA11RemainderOperatorOwnerOnly(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)

	// Issue a gateway key whose id becomes the operator name (bootstrap).
	ownerID, ownerRaw := issueOperatorKey(t, srv, "ops-owner")
	st, err := srv.ensureOperatorStore()
	if err != nil {
		t.Fatalf("ensureOperatorStore: %v", err)
	}
	if err := st.Create(ownerID, "owner-password-123", string(org.RoleOwner)); err != nil {
		t.Fatalf("st.Create %s: %v", ownerID, err)
	}

	// An admin-scoped API key alone (no owner-operator) -> 403 on both.
	rec := a11Do(t, srv, http.MethodPost, "/api/operators/"+ownerID+"/disable", "", adminRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin key disable = %d: %s (want 403)", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/"+ownerID+"/password",
		`{"password":"new-password-456"}`, adminRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin key password reset = %d: %s (want 403)", rec.Code, rec.Body.String())
	}

	// The owner operator (gateway key id == operator name) -> 200.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/"+ownerID+"/disable", "", ownerRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner disable = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/"+ownerID+"/password",
		`{"password":"new-password-789"}`, ownerRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner password reset = %d: %s", rec.Code, rec.Body.String())
	}
}

// issueOperatorKey issues a gateway key and registers it on the server config,
// returning its id and raw token.
func issueOperatorKey(t *testing.T, srv *Server, name string) (string, string) {
	t.Helper()
	k, raw, err := config.IssueKey(name, []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("IssueKey(%s): %v", name, err)
	}
	if err := srv.cfg.AddGatewayKey(k); err != nil {
		t.Fatalf("AddGatewayKey(%s): %v", name, err)
	}
	return k.ID, raw
}

// ---------------------------------------------------------------------------
// §3 probe: team-level-only role on org-level mutation.
// ---------------------------------------------------------------------------

// TestA11RemainderTeamLevelOnlyOrgCreate probes whether a caller whose ONLY
// explicit role is team-level can create a team (an org-level mutation).
// On unfixed main this returns 201 (the admin-key fallback grants owner);
// the fix makes it 403.
func TestA11RemainderTeamLevelOnlyOrgCreate(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	// admin key bound to t1 with role viewer: ONLY a team-level role.
	if err := st.BindKeyLocked(adminID, "t1", org.RoleViewer); err != nil {
		t.Fatalf("BindKeyLocked: %v", err)
	}

	// Org-level team create with a team-level-only caller.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t2","org_id":"o1","name":"Beta"}`, adminRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("team-level-only org create = %d: %s (want 403)", rec.Code, rec.Body.String())
	}

	// Sanity: org-level create by a key with NO roles still works (owner fallback).
	admin2ID, admin2Raw := issueOperatorKey(t, srv, "a11-norole")
	if err := st.AddOrg(&org.Organization{ID: "o2", Name: "BetaOrg"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg o2: %v", err)
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t3","org_id":"o2","name":"Gamma"}`, admin2Raw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("no-role org create = %d: %s (want 201)", rec.Code, rec.Body.String())
	}
	_ = admin2ID
}

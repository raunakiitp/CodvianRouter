package server

// A11 gap-closing tests (2026-12-04):
//  §1 team create/bind/unbind must honour the caller's resolved role;
//  §2 the dashboard operator identity flows into RBAC and a disabled
//     operator's session dies immediately;
//  §3 operator and schedule-binding mutations land in the append-only
//     audit log read by GET /api/org/audit.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/org"
)

// TestA11TeamMutationsRequireRole: an admin-SCOPED key whose org role is
// viewer must be refused (403) on team create, bind and unbind; an owner
// (admin key, no explicit role) succeeds (201/200).
func TestA11TeamMutationsRequireRole(t *testing.T) {
	_, srv, _, adminRaw, viewerID, viewerRaw, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	// Give the admin-scoped "viewer" key an explicit viewer role at org level.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/o1/roles",
		`{"member":"`+viewerID+`","role":"viewer"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set viewer role status = %d: %s", rec.Code, rec.Body.String())
	}

	// viewer → team create 403; owner → 201.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha"}`, viewerRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer create team = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner create team = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	// viewer → bind 403; owner → 200.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/bind", `{"key_id":"gk_probe"}`, viewerRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer bind = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/bind", `{"key_id":"gk_probe"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner bind = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// viewer → unbind 403; owner → 200.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/unbind?key_id=gk_probe", "", viewerRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer unbind = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/unbind?key_id=gk_probe", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner unbind = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestA11OperatorSessionIdentity: logging in as an operator binds its name
// to the session, the name is the RBAC identity (a viewer operator cannot
// manage even when the request carries an admin-scoped key), and disabling
// the operator kills the session at once (feed 401).
func TestA11OperatorSessionIdentity(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	// A dashboard password so the feed gate is active.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": "correct-horse-battery"}), adminRaw, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}
	// Create the operator (bootstrap → owner account) and give it an org
	// role of viewer: RBAC uses the org role, not the operator record role.
	rec = dashReq(t, srv, http.MethodPost, "/api/operators",
		dashJSONBody(t, map[string]string{"name": "ops-bob", "password": "bob-password-123", "role": "viewer"}), adminRaw, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create operator = %d: %s", rec.Code, rec.Body.String())
	}
	// A gateway key whose id is the operator name, so ops-bob can disable
	// itself as the owner operator (§1(d): disable is owner-only).
	bobRaw := "bob-raw-token-0123456789abcdef"
	bobKey := config.GatewayKey{ID: "ops-bob", Name: "ops-bob", Scopes: []string{"admin"}, KeyHash: config.HashKey(bobRaw)}
	if err := srv.cfg.AddGatewayKey(bobKey); err != nil {
		t.Fatalf("AddGatewayKey ops-bob: %v", err)
	}

	rec = dashReq(t, srv, http.MethodPost, "/api/org/o1/roles",
		dashJSONBody(t, map[string]string{"member": "ops-bob", "role": "viewer"}), adminRaw, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("set operator org role = %d: %s", rec.Code, rec.Body.String())
	}

	// Login as the operator: VerifyOperator must accept it and the session
	// must record the operator name.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "ops-bob", "password": "bob-password-123"}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator login = %d: %s", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["operator"]; got != "ops-bob" {
		t.Fatalf("login operator = %v, want ops-bob", got)
	}
	ck := dashSessionCookieFrom(t, rec)

	// dashOperatorName resolves the operator from the session.
	probe := httptest.NewRequest(http.MethodGet, "/dashboard/providers", nil)
	probe.AddCookie(ck)
	if got := srv.dashOperatorName(probe); got != "ops-bob" {
		t.Fatalf("dashOperatorName = %q, want ops-bob", got)
	}

	// Identity precedence: an admin-scoped key + the viewer operator's cookie
	// is refused, because the operator's role (viewer) is the identity.
	rec = dashReq(t, srv, http.MethodPost, "/api/org/teams/t1/roles",
		dashJSONBody(t, map[string]string{"member": "m-x", "role": "viewer"}), adminRaw, "", ck)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer operator with admin key = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	// The same admin key without the operator session keeps the owner fallback.
	rec = dashReq(t, srv, http.MethodPost, "/api/org/teams/t1/roles",
		dashJSONBody(t, map[string]string{"member": "m-x", "role": "viewer"}), adminRaw, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin key without session = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// The session works before disable...
	rec = dashReq(t, srv, http.MethodGet, "/dashboard/providers", "", "", "", ck)
	if rec.Code != http.StatusOK {
		t.Fatalf("feed before disable = %d, want 200", rec.Code)
	}
	// ...and is dead the instant the operator is disabled.
	rec = dashReq(t, srv, http.MethodPost, "/api/operators/ops-bob/disable", "", bobRaw, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("disable = %d: %s", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodGet, "/dashboard/providers", "", "", "", ck)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed after disable = %d, want 401", rec.Code)
	}
}

// TestA11AuditOperatorAndSchedule: operator create/disable/password-reset
// and a schedule→team binding each append an entry to the shared
// append-only log, readable newest-first via GET /api/org/audit.
func TestA11AuditOperatorAndSchedule(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}

	// Bootstrap the operator under the admin key's own id, so adminRaw is
	// both an admin-scoped gateway key and an owner operator (gateway key
	// id == operator name). All operator mutations are then attributed to
	// adminID.
	rec := a11Do(t, srv, http.MethodPost, "/api/operators",
		`{"name":"`+adminID+`","password":"audit-password-123","role":"owner"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create operator = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/"+adminID+"/disable", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/"+adminID+"/password",
		`{"password":"audit-password-456"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("password reset = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"s-audit","suite":"general-quality","model":"m","every":"1h","team_id":"t1"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("schedule create = %d: %s", rec.Code, rec.Body.String())
	}

	// Enable the operator: operator.enable must be audited.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/"+adminID+"/enable", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable = %d: %s", rec.Code, rec.Body.String())
	}

	// PATCH rebind: clear the team binding, then rebind it. Each explicit
	// team_id change emits schedule.team.bind.
	rec = a11Do(t, srv, http.MethodPatch, "/api/eval/schedules/s-audit",
		`{"team_id":""}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule clear team = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPatch, "/api/eval/schedules/s-audit",
		`{"team_id":"t1"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule rebind team = %d: %s", rec.Code, rec.Body.String())
	}

	rec = a11Do(t, srv, http.MethodGet, "/api/org/audit?limit=50", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit read = %d: %s", rec.Code, rec.Body.String())
	}
	var out []struct {
		Actor  string `json:"actor"`
		Action string `json:"action"`
		Target string `json:"target"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	got := map[string]string{}
	for _, e := range out {
		if _, seen := got[e.Action]; !seen {
			got[e.Action] = e.Actor
		}
	}
	for _, want := range []string{"operator.create", "operator.disable", "operator.enable", "operator.password.reset", "schedule.team.bind"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("audit missing action %q (have %v)", want, got)
		}
	}
	// Every mutation must be attributed to the acting admin key, not just
	// operator.create: enable and the PATCH rebind are checked too.
	for _, action := range []string{"operator.create", "operator.enable", "schedule.team.bind"} {
		if got[action] != adminID {
			t.Fatalf("%s actor = %q, want acting admin key %q", action, got[action], adminID)
		}
	}
	// Newest first: the schedule binding happened last, so it leads.
	if len(out) == 0 || out[0].Action != "schedule.team.bind" {
		t.Fatalf("audit not newest-first: first = %v", out[:1])
	}
}

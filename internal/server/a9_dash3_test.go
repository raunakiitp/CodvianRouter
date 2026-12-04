// Lane DASH-3 (§A9.4 items 1-5): the org invites, org select,
// org/team edit+delete, role list/remove and org/team analytics
// surfaces of the Organization / Team actions view.
//
// Each surface is proven against the SERVED dashboard (the view-org-actions
// section + the inline-script wiring) AND against the real HTTP handler
// chain (ServeHTTP): the live endpoint is driven with real data and the
// response the wiring renders is asserted, so markup-only rendering is
// never accepted as proof.
package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/org"
)

// a9d3OrgActionsView returns the served view-org-actions section HTML.
func a9d3OrgActionsView(t *testing.T) string {
	t.Helper()
	body := m10_0DashboardBody(t)
	start := strings.Index(body, `id="view-org-actions"`)
	if start < 0 {
		t.Fatal("served dashboard has no view-org-actions section")
	}
	rest := body[start:]
	end := strings.Index(rest, "</section>")
	if end < 0 {
		t.Fatal("view-org-actions section is not closed")
	}
	return rest[:end]
}

// ---- §A9.4.1 Org invites ----

func TestA9Dash3InvitesViewWired(t *testing.T) {
	view := a9d3OrgActionsView(t)
	script := a9d2Script(t)
	for _, want := range []string{
		`id="oiInviteTeamId"`, `id="oiInviteRole"`, `id="oiInviteCreateBtn"`,
		`id="oiInviteTokenOut"`, `id="oiInviteTokenNote"`,
		`id="oiAcceptToken"`, `id="oiAcceptKeyId"`, `id="oiAcceptBtn"`,
		`id="oiInviteListBtn"`, `id="oiInviteListBody"`, `id="oiInviteListEmpty"`,
		`id="oiKeyCard"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("org-actions view missing invite marker %q", want)
		}
	}
	// The single-use token is shown once, with the out-of-band note.
	if !strings.Contains(view, "shown once and never again") {
		t.Error("invites card does not carry the once-only token note")
	}
	for _, want := range []string{
		"function oiInviteCreate(",
		"function oiInviteList(",
		"function oiAccept(",
		`fetch("/api/org/teams/" + encodeURIComponent(team) + "/invites"`,
		`fetch("/api/org/invites/accept"`,
		`"/revoke"`,
		`data-oi-revoke`,
		`$("#oiInviteCreateBtn").addEventListener("click", oiInviteCreate)`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("invite wiring missing %q", want)
		}
	}
}

func TestA9Dash3InvitesRoundTripLive(t *testing.T) {
	s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}
	// A distinct invitee key: accepting must not attach an explicit role
	// to the admin key, or later manage calls would be refused.
	inviteeKey, _, err := config.IssueKey("a9d3-invitee", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("IssueKey invitee: %v", err)
	}
	if err := s.cfg.AddGatewayKey(inviteeKey); err != nil {
		t.Fatalf("AddGatewayKey invitee: %v", err)
	}

	// Create: 201 returns the raw token exactly once.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"viewer"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create invite: %v", err)
	}
	if created.ID == "" || created.Token == "" {
		t.Fatalf("create invite = %+v, want id + token", created)
	}

	// List: the token is NEVER returned again.
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/invites", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list invites status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), created.Token) {
		t.Error("list invites leaked the raw single-use token")
	}
	var list struct {
		Invites []map[string]any `json:"invites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list invites: %v", err)
	}
	found := false
	for _, inv := range list.Invites {
		if inv["id"] == created.ID {
			found = true
			if _, has := inv["token"]; has {
				t.Error("list invite exposes a token field; the token is once-only")
			}
		}
	}
	if !found {
		t.Fatalf("created invite %q not in list %+v", created.ID, list.Invites)
	}

	// Accept binds the key; the single-use token is then consumed (410).
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept",
		`{"token":"`+created.Token+`","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept invite status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept",
		`{"token":"`+created.Token+`","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusGone {
		t.Fatalf("re-accept status = %d, want 410 (consumed)", rec.Code)
	}

	// Revoke: a pending invite can be revoked; an unknown token is 404.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"role":"member"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create second invite status = %d: %s", rec.Code, rec.Body.String())
	}
	var created2 struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created2); err != nil {
		t.Fatalf("decode create2: %v", err)
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/"+created2.ID+"/revoke", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/invites/accept",
		`{"token":"bogus","key_id":"`+inviteeKey.ID+`"}`, adminRaw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("accept unknown token status = %d, want 404", rec.Code)
	}
}

// ---- §A9.4.2 Org select ----

func TestA9Dash3OrgSelectViewWired(t *testing.T) {
	view := a9d3OrgActionsView(t)
	script := a9d2Script(t)
	for _, want := range []string{
		`id="osOrgId"`, `id="osSelectBtn"`, `id="osClearBtn"`, `id="osRefreshBtn"`,
		`id="osSelectedOut"`, `id="osKeyCard"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("org-actions view missing org-select marker %q", want)
		}
	}
	if !strings.Contains(view, "the list honours the session selection") {
		t.Error("org-select card does not document that the org list honours the selection")
	}
	for _, want := range []string{
		"function osSelect(", "function osRefresh(",
		`fetch("/api/org/select"`, `fetch("/api/org/selected"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("org-select wiring missing %q", want)
		}
	}
}

func TestA9Dash3OrgSelectLive(t *testing.T) {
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
	dash, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	if err := dash.SetPassword("d3-select-password-123456"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	tok, _, err := dash.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// Select o1 (the caller belongs via t1).
	rec := a11DoCookie(t, srv, http.MethodPost, "/api/org/select", `{"org_id":"o1"}`, adminRaw, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("select o1 status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org/selected", "", adminRaw, tok)
	var sel struct {
		OrgID string `json:"org_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sel); err != nil {
		t.Fatalf("decode selected: %v", err)
	}
	if sel.OrgID != "o1" {
		t.Fatalf("selected org_id = %q, want o1", sel.OrgID)
	}
	// GET /api/org honours the selection: only o1 + t1.
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org", "", adminRaw, tok)
	var sum struct {
		Orgs []struct {
			ID string `json:"id"`
		} `json:"orgs"`
		Teams []struct {
			ID string `json:"id"`
		} `json:"teams"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatalf("decode org summary: %v", err)
	}
	if len(sum.Orgs) != 1 || sum.Orgs[0].ID != "o1" {
		t.Fatalf("orgs = %+v, want only o1 (selection not honoured)", sum.Orgs)
	}
	if len(sum.Teams) != 1 || sum.Teams[0].ID != "t1" {
		t.Fatalf("teams = %+v, want only t1", sum.Teams)
	}
	// Selecting an org the caller does not belong to is 403.
	rec = a11DoCookie(t, srv, http.MethodPost, "/api/org/select", `{"org_id":"o2"}`, adminRaw, tok)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("select o2 status = %d, want 403", rec.Code)
	}
	// Clearing the selection (empty org_id) succeeds and un-filters the list.
	rec = a11DoCookie(t, srv, http.MethodPost, "/api/org/select", `{"org_id":""}`, adminRaw, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear selection status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org/selected", "", adminRaw, tok)
	if err := json.Unmarshal(rec.Body.Bytes(), &sel); err != nil {
		t.Fatalf("decode selected after clear: %v", err)
	}
	if sel.OrgID != "" {
		t.Fatalf("selected org_id = %q, want empty after clear", sel.OrgID)
	}
	rec = a11DoCookie(t, srv, http.MethodGet, "/api/org", "", adminRaw, tok)
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatalf("decode org summary after clear: %v", err)
	}
	if len(sum.Orgs) != 2 {
		t.Fatalf("orgs = %+v, want all 2 after clearing the selection", sum.Orgs)
	}
}

// ---- §A9.4.3 Org/team edit + delete ----

func TestA9Dash3OrgTeamEditDeleteViewWired(t *testing.T) {
	view := a9d3OrgActionsView(t)
	script := a9d2Script(t)
	for _, want := range []string{
		`id="oeOrgId"`, `id="oeOrgName"`, `id="oeOrgBudget"`,
		`id="oeOrgUpdateBtn"`, `id="oeOrgDeleteBtn"`,
		`id="oeTeamId"`, `id="oeTeamName"`, `id="oeTeamBudget"`,
		`id="oeTeamModels"`, `id="oeTeamStrategies"`, `id="oeTeamMinEval"`,
		`id="oeTeamUpdateBtn"`, `id="oeTeamDeleteBtn"`, `id="oeDeleteRuleNote"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("org-actions view missing edit/delete marker %q", want)
		}
	}
	// The delete-refuses-while-teams-exist rule is surfaced to the user.
	if !strings.Contains(view, "has teams; delete them first") {
		t.Error("edit/delete card does not surface the delete-refuses-while-teams-exist rule")
	}
	for _, want := range []string{
		"function oePatchOrg(", "function oeDeleteOrg(",
		"function oePatchTeam(", "function oeDeleteTeam(",
		`fetch("/api/org/" + encodeURIComponent(id), {method:"PATCH"`,
		`fetch("/api/org/" + encodeURIComponent(id), {method:"DELETE"`,
		`fetch("/api/org/teams/" + encodeURIComponent(id), {method:"PATCH"`,
		`fetch("/api/org/teams/" + encodeURIComponent(id), {method:"DELETE"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("edit/delete wiring missing %q", want)
		}
	}
}

func TestA9Dash3OrgTeamEditDeleteLive(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}

	// PATCH org: rename + default budget.
	rec := a11Do(t, srv, http.MethodPatch, "/api/org/o1", `{"name":"Renamed","default_budget_usd":25}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch org status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if o := st.OrgByID("o1"); o == nil || o.Name != "Renamed" || o.DefaultBudgetUSD != 25 {
		t.Fatalf("org after patch = %+v, want Renamed / 25", o)
	}

	// PATCH team: rename + budget + allowed models.
	rec = a11Do(t, srv, http.MethodPatch, "/api/org/teams/t1", `{"name":"Beta","budget_usd":5,"allowed_models":["m-1"]}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch team status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if tm, _ := st.Team("t1"); tm == nil || tm.Name != "Beta" || tm.BudgetUSD != 5 {
		t.Fatalf("team after patch = %+v, want Beta / 5", tm)
	}

	// DELETE org is REFUSED while a team exists — the rule the UI surfaces.
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/o1", "", adminRaw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete org with teams status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "teams") {
		t.Fatalf("delete refusal body = %q, want the has-teams rule", rec.Body.String())
	}
	if st.OrgByID("o1") == nil {
		t.Fatal("org o1 was deleted despite having a team")
	}

	// DELETE team, then DELETE org succeeds.
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/t1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete team status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/o1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete org status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if st.OrgByID("o1") != nil {
		t.Fatal("org o1 still present after delete")
	}
}

// ---- §A9.4.4 Role list / remove ----

func TestA9Dash3RolesViewWired(t *testing.T) {
	view := a9d3OrgActionsView(t)
	script := a9d2Script(t)
	for _, want := range []string{
		`id="rlTeamId"`, `id="rlTeamListBtn"`, `id="rlTeamRolesBody"`, `id="rlTeamRolesEmpty"`,
		`id="rlOrgId"`, `id="rlOrgListBtn"`, `id="rlOrgRolesBody"`, `id="rlOrgRolesEmpty"`,
		`id="rlKeyCard"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("org-actions view missing role marker %q", want)
		}
	}
	for _, want := range []string{
		"function rlLoadTeam(", "function rlLoadOrg(", "function rlRender(",
		`+ "/roles"`,              // team roles GET
		`+ "/roles?member="`,      // team roles DELETE
		`fetch("/api/org/roles/"`, // org member role DELETE
		`data-rl-remove-team`, `data-rl-remove-org`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("role wiring missing %q", want)
		}
	}
}

func TestA9Dash3RolesRoundTripLive(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}

	// Team roles: set, list, remove.
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/roles", `{"member":"member-a","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set team role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/roles", "", adminRaw)
	var team struct {
		Roles map[string]string `json:"roles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode team roles: %v", err)
	}
	if team.Roles["member-a"] != "admin" {
		t.Fatalf("team roles = %+v, want member-a=admin", team.Roles)
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/t1/roles?member=member-a", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove team role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	team = struct {
		Roles map[string]string `json:"roles"`
	}{}
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/roles", "", adminRaw)
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode team roles after remove: %v", err)
	}
	if _, still := team.Roles["member-a"]; still {
		t.Fatalf("team roles = %+v, want member-a removed", team.Roles)
	}

	// Org roles: set, list, remove via /api/org/roles/{org_id}/{member}.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/o1/roles", `{"member":"m1","role":"viewer"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set org role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/org/o1/roles", "", adminRaw)
	var orgRoles struct {
		Roles map[string]string `json:"roles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &orgRoles); err != nil {
		t.Fatalf("decode org roles: %v", err)
	}
	if orgRoles.Roles["m1"] != "viewer" {
		t.Fatalf("org roles = %+v, want m1=viewer", orgRoles.Roles)
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/roles/o1/m1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove org role status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	orgRoles = struct {
		Roles map[string]string `json:"roles"`
	}{}
	rec = a11Do(t, srv, http.MethodGet, "/api/org/o1/roles", "", adminRaw)
	if err := json.Unmarshal(rec.Body.Bytes(), &orgRoles); err != nil {
		t.Fatalf("decode org roles after remove: %v", err)
	}
	if _, still := orgRoles.Roles["m1"]; still {
		t.Fatalf("org roles = %+v, want m1 removed", orgRoles.Roles)
	}
}

// ---- §A9.4.5 Org/team analytics ----

func TestA9Dash3AnalyticsViewWired(t *testing.T) {
	view := a9d3OrgActionsView(t)
	script := a9d2Script(t)
	for _, want := range []string{
		`id="oaOrgLoadBtn"`, `id="oaOrgRequests"`, `id="oaOrgTokens"`,
		`id="oaOrgMetered"`, `id="oaOrgEval"`, `id="oaOrgTeamsBody"`,
		`id="oaOrgTeamsEmpty"`, `id="oaTeamId"`, `id="oaTeamLoadBtn"`,
		`id="oaTeamOut"`, `id="oaTeamEvalLine"`, `id="oaKeyCard"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("org-actions view missing analytics marker %q", want)
		}
	}
	// Eval spend is broken out as its own line, in its own KPI + table column.
	if !strings.Contains(view, "Eval spend") {
		t.Error("analytics card does not break out eval spend as its own line")
	}
	for _, want := range []string{
		"function oaLoadOrg(", "function oaLoadTeam(",
		`fetch("/api/org/analytics"`,
		`fetch("/api/org/teams/" + encodeURIComponent(id) + "/analytics"`,
		`$("#oaOrgEval").textContent`,
		"eval_cost_usd",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("analytics wiring missing %q", want)
		}
	}
}

func TestA9Dash3AnalyticsLive(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	// Create the team through the API so the ledger twin exists (org
	// analytics reads the ledger team list).
	rec := a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":10}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	// Org analytics: the summary + per-team rows the wiring renders,
	// with eval spend as its own field.
	rec = a11Do(t, srv, http.MethodGet, "/api/org/analytics", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("org analytics status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var org struct {
		Teams []map[string]any `json:"teams"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &org); err != nil {
		t.Fatalf("decode org analytics: %v", err)
	}
	if len(org.Teams) == 0 {
		t.Fatal("org analytics returned no teams; the created team should appear")
	}
	sawTeam, sawEval := false, false
	for _, tm := range org.Teams {
		if tm["team_id"] == "t1" {
			sawTeam = true
			if _, ok := tm["eval_cost_usd"]; !ok {
				t.Error("org analytics team row lacks eval_cost_usd (the eval line)")
			} else {
				sawEval = true
			}
		}
	}
	if !sawTeam {
		t.Fatalf("org analytics teams = %+v, want t1", org.Teams)
	}
	if !sawEval {
		t.Fatal("org analytics did not expose eval_cost_usd for the team")
	}

	// Team analytics: eval spend is a top-level field on the team view.
	rec = a11Do(t, srv, http.MethodGet, "/api/org/teams/t1/analytics", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("team analytics status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var team map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode team analytics: %v", err)
	}
	if team["team_id"] != "t1" {
		t.Fatalf("team analytics team_id = %v, want t1", team["team_id"])
	}
	if _, ok := team["eval_cost_usd"]; !ok {
		t.Fatal("team analytics lacks eval_cost_usd (the eval line)")
	}
}

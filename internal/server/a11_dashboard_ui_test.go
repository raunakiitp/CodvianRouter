// A11 §5 — dashboard org/team UI wired (§A11.5): the served dashboard
// must carry every control and data target the org wiring needs (orgs and
// teams tables, create-org/team, bind/unbind, set-role, audit log), the
// markup must be REAL HTML (no JSON-escaped literal text), and the inline
// script must call the live org API endpoints — the view is a real
// client, not a static shell.
package server

import (
	"strings"
	"testing"
)

// orgSection returns the <section id="view-org-teams">… plus the
// org-actions section that follows it, from the served dashboard body.
func orgSections(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `id="view-org-teams"`)
	if start < 0 {
		t.Fatal("view-org-teams section is missing from the served dashboard")
	}
	secStart := strings.LastIndex(body[:start], "<section")
	if secStart < 0 {
		t.Fatal("view-org-teams section opener not found")
	}
	// The org-teams section ends right before the org-actions section;
	// take both sections together.
	actionStart := strings.Index(body, `id="view-org-actions"`)
	if actionStart < 0 {
		t.Fatal("view-org-actions section is missing from the served dashboard")
	}
	closeStart := strings.Index(body[actionStart:], "</section>")
	if closeStart < 0 {
		t.Fatal("org-actions section is not closed")
	}
	return body[secStart : actionStart+closeStart+len("</section>")]
}

// TestDashboardOrgViewWired proves the served page carries the org view:
// every control/target id the wiring needs, no JSON-escaped markup
// (a literal backslash-quote in an id attribute means the markup was
// written escaped and the browser never sees the element), and the
// inline script referencing the live org API.
func TestDashboardOrgViewWired(t *testing.T) {
	body := m10_0DashboardBody(t)
	section := orgSections(t, body)

	wantIDs := []string{
		"orgsBody", "teamsBody", "orgsEmpty", "teamsEmpty",
		"orgTeamsRefreshBtn", "orgTeamsLoadBtn",
		"orgCreateForm", "orgCreateId", "orgCreateName", "orgCreateBudget",
		"teamCreateForm", "teamCreateId", "teamCreateOrgId", "teamCreateName", "teamCreateBudget",
		"teamBindForm", "bindTeamId", "bindKeyId", "teamUnbindBtn",
		"roleSetForm", "roleOrgId", "roleTeamId", "roleMember", "roleRole",
		"orgAuditLoadBtn", "orgAuditLimit", "orgAuditBody", "orgAuditEmpty", "orgAuditMeta",
	}
	for _, id := range wantIDs {
		if !strings.Contains(section, `id="`+id+`"`) {
			t.Errorf("org view missing control/target id=%q", id)
		}
	}
	// The markup must be REAL HTML: a JSON-escaped write leaves
	// literal backslash-quote (\") in the id attributes, so the
	// browser never creates the element and every addEventListener
	// in the script throws on load. The playwright smoke catches
	// exactly that as a pageerror; this test catches it at the
	// markup level.
	if strings.Contains(section, `id=\"`) || strings.Contains(section, `\r\n`) {
		t.Error("org view markup contains JSON-escaped literal text (broken HTML)")
	}
	// The view names the live API it reads.
	if !strings.Contains(section, "/api/org") {
		t.Error("org view copy should name the live org API it reads")
	}

	script := m10_0InlineScript(t, body)
	wants := []string{
		`fetch("/api/org"`, `"/api/org/teams"`, `"/api/org/audit?limit=`,
		`"/bind"`, `"/unbind"`, `"/roles"`, `orgTeamsLoad()`,
	}
	for _, w := range wants {
		if !strings.Contains(script, w) {
			t.Errorf("org view script does not reference %q", w)
		}
	}

	// §A9.2 reachability: a wired view that is not OPENABLE is dead UI.
	// This must prove the view can actually be reached — a nav button,
	// a go("org-actions") dispatch, and a per-org Manage action in the
	// Organizations list that opens it with that org selected. Markup
	// ids and fetch strings alone do not prove reachability.
	if !strings.Contains(body, `data-view="org-actions"`) {
		t.Error("org view has no nav button (data-view=\"org-actions\") — unreachable from the nav")
	}
	if !strings.Contains(script, `if(view === "org-actions")`) {
		t.Error("go() has no org-actions case — the view is unreachable")
	}
	if !strings.Contains(script, "data-org-manage") || !strings.Contains(script, `go("org-actions")`) {
		t.Error("the Organizations list carries no Manage action that opens org-actions")
	}
	if !strings.Contains(section, `id="orgActionsSelected"`) {
		t.Error("org-actions view has no selected-org line for the Manage action to update")
	}
}

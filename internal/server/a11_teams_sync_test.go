package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

// TestA11TeamSyncBothWays: a team created through either API must be
// visible and consistent through the other (§A11.4), and PATCH/DELETE
// mirror into both stores.
func TestA11TeamSyncBothWays(t *testing.T) {
	s, srv, _, adminRaw := a11lSetup(t)
	st := a11lOrg(t, srv)

	if rec := a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o1","name":"Acme"}`, adminRaw); rec.Code != http.StatusCreated {
		t.Fatalf("create org: %d %s", rec.Code, rec.Body.String())
	}

	// Create team via /api/org/teams with budget + allowlists.
	if rec := a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":7,"allowed_models":["priced-model"],"allowed_strategies":["lit"]}`, adminRaw); rec.Code != http.StatusCreated {
		t.Fatalf("create team via org api: %d %s", rec.Code, rec.Body.String())
	}

	// Visible via /api/teams (ledger mirror).
	rec := a11Do(t, srv, http.MethodGet, "/api/teams", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list teams: %d %s", rec.Code, rec.Body.String())
	}
	var list teamsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode teams: %v", err)
	}
	found := false
	for _, tm := range list.Teams {
		if tm.ID == "t1" {
			found = true
			if tm.MaxBudgetUSD == nil || *tm.MaxBudgetUSD != 7 {
				t.Fatalf("team t1 max_budget_usd via /api/teams = %v, want 7", tm.MaxBudgetUSD)
			}
		}
	}
	if !found {
		t.Fatal("team t1 not visible via /api/teams after org-api create")
	}

	// PATCH via /api/teams -> org store reflects (budget).
	if rec := a11Do(t, srv, http.MethodPatch, "/api/teams/t1",
		`{"max_budget_usd":9,"budget_duration":"30d","name":"Alpha 2"}`, adminRaw); rec.Code != http.StatusOK {
		t.Fatalf("patch team via teams api: %d %s", rec.Code, rec.Body.String())
	}
	ott, ok := st.Team("t1")
	if !ok {
		t.Fatal("org store team t1 gone after teams-api patch")
	}
	if ott.Name != "Alpha 2" || ott.BudgetUSD != 9 {
		t.Fatalf("org store team after teams-api patch = %+v, want name Alpha 2 budget 9", ott)
	}

	// PATCH via /api/org/teams -> org store reflects allowlists change.
	if rec := a11Do(t, srv, http.MethodPatch, "/api/org/teams/t1",
		`{"allowed_strategies":["lit","rtk"]}`, adminRaw); rec.Code != http.StatusOK {
		t.Fatalf("patch team via org api: %d %s", rec.Code, rec.Body.String())
	}
	ott, ok = st.Team("t1")
	if !ok || len(ott.AllowedStrategies) != 2 || ott.AllowedStrategies[1] != "rtk" {
		t.Fatalf("org store team allowlists after org-api patch = %+v", ott)
	}

	// DELETE via /api/teams -> gone from org store + ledger.
	if rec := a11Do(t, srv, http.MethodDelete, "/api/teams/t1", "", adminRaw); rec.Code != http.StatusOK {
		t.Fatalf("delete team via teams api: %d %s", rec.Code, rec.Body.String())
	}
	if ott2, ok := st.Team("t1"); ok {
		t.Fatalf("org store team still exists after teams-api delete: %+v", ott2)
	}
	if s.led != nil {
		if team, _ := s.led.GetTeam(context.Background(), "t1"); team != nil {
			t.Fatal("ledger team still exists after teams-api delete")
		}
	}
}

// TestA11TeamCreateViaTeamsAPIWithOrgID: creating a team through
// /api/teams with an org_id attaches it to the org store.
func TestA11TeamCreateViaTeamsAPIWithOrgID(t *testing.T) {
	_, srv, _, adminRaw := a11lSetup(t)
	st := a11lOrg(t, srv)

	if rec := a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o1","name":"Acme"}`, adminRaw); rec.Code != http.StatusCreated {
		t.Fatalf("create org: %d %s", rec.Code, rec.Body.String())
	}
	if rec := a11Do(t, srv, http.MethodPost, "/api/teams",
		`{"id":"t9","org_id":"o1","name":"TeamsAPI Team"}`, adminRaw); rec.Code != http.StatusCreated {
		t.Fatalf("create team via teams api with org_id: %d %s", rec.Code, rec.Body.String())
	}
	ot, ok := st.Team("t9")
	if !ok {
		t.Fatal("org store team t9 not attached after teams-api create with org_id")
	}
	if ot.OrgID != "o1" || ot.Name != "TeamsAPI Team" || ot.BudgetUSD != 0 {
		t.Fatalf("org store team t9 = %+v, want org_id o1 name TeamsAPI Team budget 0", ot)
	}
	// Visible via /api/org teams summary (org store face).
	rec := a11Do(t, srv, http.MethodGet, "/api/org", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("get org: %d %s", rec.Code, rec.Body.String())
	}
	if !containsTeam(rec.Body.Bytes(), "t9") {
		t.Fatal("team t9 not visible via /api/org after teams-api create with org_id")
	}
}

func containsTeam(body []byte, id string) bool {
	return containsString(string(body), `"`+id+`"`)
}

func containsString(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

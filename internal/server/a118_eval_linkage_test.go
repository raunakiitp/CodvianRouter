// A11 §8 — eval linkage (§A11.8): (1) a schedule's team_id round-trips
// through create/PATCH/list, (2) the per-team min_eval_quality floor is
// enforced by the team-policy gate with the distinct error type
// "eval_quality", and a model with NO eval signal is still allowed.
package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/org"
)

// TestA118ScheduleTeamIDRoundTrip: POST /api/eval/schedules with team_id,
// GET /api/eval/schedules returns it, PATCH changes it.
func TestA118ScheduleTeamIDRoundTrip(t *testing.T) {
	s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	st := a11OrgStore(t, srv)
	if err := st.AddOrg(&org.Organization{ID: "o1", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := st.AddTeam(&org.Team{ID: "t1", OrgID: "o1", Name: "Alpha"}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}

	rec := a11Do(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"s1","suite":"general-quality","model":"eval-model","every":"1h","team_id":"t1"}`, adminRaw)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("create schedule status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/eval/schedules", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list schedules status = %d: %s", rec.Code, rec.Body.String())
	}
	var views []struct {
		ID     string `json:"id"`
		TeamID string `json:"team_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&views); err != nil {
		t.Fatalf("decode schedules: %v", err)
	}
	var found bool
	for _, v := range views {
		if v.ID == "s1" {
			found = true
			if v.TeamID != "t1" {
				t.Fatalf("s1 team_id = %q, want t1", v.TeamID)
			}
		}
	}
	if !found {
		t.Fatalf("schedule s1 not in list: %+v", views)
	}

	// PATCH rebinds to t2 (still must exist? not validated — stored verbatim).
	rec = a11Do(t, srv, http.MethodPatch, "/api/eval/schedules/s1", `{"team_id":"t2"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch schedule status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodGet, "/api/eval/schedules", "", adminRaw)
	if err := json.NewDecoder(rec.Body).Decode(&views); err != nil {
		t.Fatalf("decode schedules: %v", err)
	}
	for _, v := range views {
		if v.ID == "s1" && v.TeamID != "t2" {
			t.Fatalf("s1 team_id after patch = %q, want t2", v.TeamID)
		}
	}
	_ = s
}

// TestA118QualityFloorGate: a team with min_eval_quality refuses (403,
// type eval_quality) a model whose measured eval signal is below the
// floor, and allows a model with NO eval signal at all.
func TestA118QualityFloorGate(t *testing.T) {
	s, srv, st, _ := p16Setup(t, nil, nil)

	// Seed a completed eval run: model "pricey-model" measured at 0.40.
	est, err := srv.ensureEvalStore()
	if err != nil || est == nil {
		t.Fatalf("ensureEvalStore: %v", err)
	}
	if _, err := est.AddRun(&eval.Run{
		Model: "pricey-model", Status: "completed", PassRate: 0.40,
		Suite: "general-quality", Total: 10, Passed: 4, StartedAt: nowish(), FinishedAt: nowish(),
	}); err != nil {
		t.Fatalf("AddRun: %v", err)
	}

	// Raise the team's quality floor to 0.80.
	if err := st.UpdateTeam("t1", "Alpha", 0, nil, nil, 0.80, org.RoleOwner); err != nil {
		t.Fatalf("UpdateTeam floor: %v", err)
	}

	// pricey-model (signal 0.40 < 0.80): refused 403 eval_quality,
	// and the engine never dials.
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"pricey-model","messages":[{"role":"user","content":"hi"}]}`, s.raw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("below-floor status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if got := p16ErrorType(t, rec.Body.Bytes()); got != "eval_quality" {
		t.Fatalf("error type = %q, want eval_quality", got)
	}

	// cheap-model has NO eval signal: absence of evidence is allowed.
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"cheap-model","messages":[{"role":"user","content":"hi"}]}`, s.raw)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("no-signal model refused: %s", rec.Body.String())
	}
	if got := p16ErrorType(t, rec.Body.Bytes()); got == "eval_quality" {
		t.Fatalf("no-signal model got eval_quality refusal: %s", rec.Body.String())
	}
}

func nowish() time.Time { return time.Now() }

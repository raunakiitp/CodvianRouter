package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/org"
)

// a11lSetup builds a server with a real ledger, a price book, a catalog
// registry where "priced-model" costs $10/1M in + $30/1M out, a chat-scoped
// gateway key (s.raw / s.id) and an admin-scoped key (adminRaw) for org
// management. s.eng is a counting engine so we can prove zero provider
// calls on a pre-call refusal.
func a11lSetup(t *testing.T) (*keyBudgetSetup, *Server, string, string) {
	t.Helper()
	s := newKeyBudgetSetup(t)
	adminKey, adminRaw, err := config.IssueKey("a11l-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("IssueKey admin: %v", err)
	}
	if err := s.cfg.AddGatewayKey(adminKey); err != nil {
		t.Fatalf("AddGatewayKey admin: %v", err)
	}
	srv := newTestServer(t, s.eng,
		WithConfig(s.cfg), WithLedger(s.led), WithPriceBook(s.book),
		WithRegistry(mcpTestRegistry{models: []Model{
			{ID: "priced-model", InputPriceUSD: 10, OutputPriceUSD: 30},
		}}),
		WithLedgerPrices(ledger.Prices{ledger.PriceKey{Model: "priced-model"}: ledger.ModelPrice{
			PromptPerToken: 10.0 / 1e6, CompletionPerToken: 30.0 / 1e6,
		}}))
	return s, srv, s.raw, adminRaw
}

func a11lOrg(t *testing.T, srv *Server) *org.Store {
	t.Helper()
	st, err := srv.ensureOrgStore()
	if err != nil || st == nil {
		t.Fatalf("ensureOrgStore: %v", err)
	}
	return st
}

func a11lOrgBudget(t *testing.T, st *org.Store, id string) float64 {
	t.Helper()
	o := st.OrgByID(id)
	if o == nil {
		t.Fatalf("org %s not found", id)
	}
	return o.DefaultBudgetUSD
}

func a11lChat(t *testing.T, srv *Server, chatRaw string) *httptest.ResponseRecorder {
	body := `{"model":"priced-model","messages":[{"role":"user","content":"hello"}]}`
	return a11Do(t, srv, http.MethodPost, "/v1/chat/completions", body, chatRaw)
}

// TestA11OrgBudgetPatchDelete: POST /api/org accepts default_budget_usd;
// PATCH /api/org/{id} renames/sets budget; DELETE refuses while teams exist
// and succeeds when empty. Every mutation is role-checked and audited.
func TestA11OrgBudgetPatchDelete(t *testing.T) {
	_, srv, _, adminRaw := a11lSetup(t)
	st := a11lOrg(t, srv)

	// Create org WITH a budget via the API (no direct store access).
	rec := a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o1","name":"Acme","default_budget_usd":0.01}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if got := a11lOrgBudget(t, st, "o1"); got != 0.01 {
		t.Fatalf("org budget = %v, want 0.01", got)
	}

	// PATCH: rename + raise budget.
	rec = a11Do(t, srv, http.MethodPatch, "/api/org/o1",
		`{"name":"Acme Corp","default_budget_usd":100}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch org status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := a11lOrgBudget(t, st, "o1"); got != 100 {
		t.Fatalf("org budget after patch = %v, want 100", got)
	}

	// DELETE empty org succeeds.
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/o1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete empty org status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if st.OrgByID("o1") != nil {
		t.Fatal("org o1 still exists after delete")
	}

	// Create org o2 with a team; DELETE o2 must refuse 400 while teams exist.
	rec = a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o2","name":"Widgets"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org o2 status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o2","name":"Alpha","budget_usd":5}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/o2", "", adminRaw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete org with teams status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if st.OrgByID("o2") == nil {
		t.Fatal("org o2 should still exist (refused delete)")
	}

	// Now delete the team, then the org succeeds.
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/t1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete team status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if _, ok := st.Team("t1"); ok {
		t.Fatal("team t1 still exists after delete")
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/o2", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete empty org o2 status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if st.OrgByID("o2") != nil {
		t.Fatal("org o2 still exists after delete")
	}
}

// TestA11OrgTeamPatchDelete: PATCH /api/org/teams/{id} updates name/budget/
// allowlists (mirrored to the ledger twin); DELETE unbinds keys and removes
// the ledger twin.
func TestA11OrgTeamPatchDelete(t *testing.T) {
	s, srv, _, adminRaw := a11lSetup(t)
	st := a11lOrg(t, srv)

	rec := a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o1","name":"Acme"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":5}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	// PATCH team: rename, lower budget, restrict models/strategies.
	rec = a11Do(t, srv, http.MethodPatch, "/api/org/teams/t1",
		`{"name":"Alpha 2","budget_usd":9,"allowed_models":["priced-model"],"allowed_strategies":["lit"]}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch team status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	tm, ok := st.Team("t1")
	if !ok {
		t.Fatal("team t1 gone after patch")
	}
	if tm.Name != "Alpha 2" || tm.BudgetUSD != 9 {
		t.Fatalf("team after patch = %+v, want name Alpha 2 budget 9", tm)
	}
	if len(tm.AllowedModels) != 1 || tm.AllowedModels[0] != "priced-model" {
		t.Fatalf("team allowed models = %v", tm.AllowedModels)
	}
	if len(tm.AllowedStrategies) != 1 || tm.AllowedStrategies[0] != "lit" {
		t.Fatalf("team allowed strategies = %v", tm.AllowedStrategies)
	}

	// DELETE team: unbinds keys + removes ledger twin.
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/t1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete team status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if _, ok := st.Team("t1"); ok {
		t.Fatal("team t1 still exists after delete")
	}
	if s.led != nil {
		if team, _ := s.led.GetTeam(context.Background(), "t1"); team != nil {
			t.Fatal("ledger twin for t1 still exists after delete")
		}
	}
}

// TestA11OrgBudgetGateRefusesOverBudget: org with a budget refuses chat
// pre-call when team spend exceeds it (400 org_budget, zero provider calls);
// raising the budget via PATCH lets the same request pass.
func TestA11OrgBudgetGateRefusesOverBudget(t *testing.T) {
	s, srv, chatRaw, adminRaw := a11lSetup(t)
	// Org with a $0.01 budget.
	rec := a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o1","name":"Tight","default_budget_usd":0.01}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"T1","budget_usd":0}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	recBind := a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/bind",
		`{"key_id":"`+s.id+`"}`, adminRaw)
	if recBind.Code != http.StatusOK {
		t.Fatalf("bind key status = %d, want 200: %s", recBind.Code, recBind.Body.String())
	}

	// Seed $0.02 of priced-model spend (2,000 prompt tokens at $10/1M)
	// under the chat key -> attributed to team t1 -> over the $0.01 org budget.
	prices := ledger.Prices{ledger.PriceKey{Model: "priced-model"}: ledger.ModelPrice{
		PromptPerToken: 10.0 / 1e6, CompletionPerToken: 30.0 / 1e6,
	}}
	if _, err := s.led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: s.id, Provider: "p", Model: "priced-model",
		PromptTokens: 2000, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("seed spend: %v", err)
	}

	// Refused pre-call: 400 org_budget, no provider call.
	rec = a11lChat(t, srv, chatRaw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("over-budget chat status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "org_budget") {
		t.Fatalf("over-budget chat body does not name org_budget: %s", rec.Body.String())
	}
	if calls := s.eng.chatCalls.Load(); calls != 0 {
		t.Fatalf("engine calls = %d, want 0 (refused before provider)", calls)
	}

	// Raise the org budget via PATCH -> same request now passes.
	rec = a11Do(t, srv, http.MethodPatch, "/api/org/o1",
		`{"default_budget_usd":100}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch org budget status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = a11lChat(t, srv, chatRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("after-raise chat status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if calls := s.eng.chatCalls.Load(); calls != 1 {
		t.Fatalf("engine calls = %d, want 1 (provider dispatched after raise)", calls)
	}
}

// TestA11OrgAuditLogsMutations: every org/team mutation writes an audit entry
// readable via GET /api/org/audit in order.
func TestA11OrgAuditLogsMutations(t *testing.T) {
	_, srv, _, adminRaw := a11lSetup(t)

	rec := a11Do(t, srv, http.MethodPost, "/api/org",
		`{"id":"o1","name":"Acme"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams",
		`{"id":"t1","org_id":"o1","name":"Alpha","budget_usd":5}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPatch, "/api/org/o1",
		`{"default_budget_usd":1}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch org status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/teams/t1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete team status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/o1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete org status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = a11Do(t, srv, http.MethodGet, "/api/org/audit", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d: %s", rec.Code, rec.Body.String())
	}
	var out []struct {
		Actor  string `json:"actor"`
		Action string `json:"action"`
		Target string `json:"target"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	want := []string{"org.create", "team.create", "org.update", "team.delete", "org.delete"}
	got := []string{}
	for _, e := range out {
		got = append(got, e.Action)
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("audit missing action %q; got %v", w, got)
		}
	}
	if len(out) == 0 || out[0].Action != "org.delete" {
		t.Fatalf("audit newest-first violated: first = %v", out[:1])
	}
}

// TestA11OrgAuditCoversRBAC (§A11.9): the RBAC actions added by this run
// — role set/remove, key bind, invite create — are audited like every
// other mutation, newest-first via GET /api/org/audit.
func TestA11OrgAuditCoversRBAC(t *testing.T) {
	_, srv, _, adminRaw := a11lSetup(t)

	rec := a11Do(t, srv, http.MethodPost, "/api/org", `{"id":"o1","name":"Acme"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams", `{"id":"t1","org_id":"o1","name":"Alpha"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d: %s", rec.Code, rec.Body.String())
	}
	// Role set + remove at org level.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/o1/roles", `{"member":"m-1","role":"admin"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("set org role status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodDelete, "/api/org/roles/o1/m-1", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove org role status = %d: %s", rec.Code, rec.Body.String())
	}
	// Key bind + invite create.
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/bind", `{"key_id":"k-1"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("bind key status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = a11Do(t, srv, http.MethodPost, "/api/org/teams/t1/invites", `{"member":"m-2","role":"viewer"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = a11Do(t, srv, http.MethodGet, "/api/org/audit", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d: %s", rec.Code, rec.Body.String())
	}
	var out []struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	got := []string{}
	for _, e := range out {
		got = append(got, e.Action)
	}
	for _, w := range []string{"org.role.set", "org.role.remove", "key.bind", "team.invite.create"} {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("audit missing action %q; got %v", w, got)
		}
	}
}

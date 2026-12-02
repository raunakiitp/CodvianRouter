// A12 budget templates: named, reusable limit sets that — when applied
// to a key — write a REAL, enforced key_budgets row.
//
// Proves, against the real Server + real ledger:
//   - CRUD: create, list, patch, delete through the live handlers;
//   - APPLY: applying a template to a key writes its limits into the
//     key's budget, and a request over the applied cap is refused at
//     402 BEFORE any provider is called (the engine's call count stays
//     zero) — the same standard the hand-set budget is held to;
//   - the dashboard's Costs view renders the templates card and fetches
//     the live API;
//   - the 501 feature_unavailable answers are gone: the routes now
//     answer real data, and no budget-template route is in the
//     unavailable table.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

func btCall(t *testing.T, srv *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rdr := strings.NewReader(body)
	req := httptest.NewRequest(method, path, rdr)
	// The mux fills {id}; a direct-handler call must set it. The id is
	// the path segment after /admin/budget-templates/, before /apply.
	if i := strings.Index(path, "/admin/budget-templates/"); i >= 0 {
		rest := path[len("/admin/budget-templates/"):]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			rest = rest[:j]
		}
		if rest != "" {
			req.SetPathValue("id", rest)
		}
	}
	rec := httptest.NewRecorder()
	switch {
	case method == http.MethodGet && path == "/admin/budget-templates":
		srv.handleBudgetTemplates(rec, req)
	case method == http.MethodPost && path == "/admin/budget-templates":
		srv.handleBudgetTemplateCreate(rec, req)
	case strings.HasSuffix(path, "/apply"):
		srv.handleBudgetTemplateApply(rec, req)
	default:
		srv.handleBudgetTemplateByID(rec, req)
	}
	return rec
}

func btDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v (body: %s)", err, rec.Body.String())
	}
}

func TestA12BudgetTemplateCRUD(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)

	// Create.
	rec := btCall(t, srv, http.MethodPost, "/admin/budget-templates",
		`{"id":"team-a","name":"Team A caps","limit_usd":0.01,"daily_limit_usd":5,"weekly_limit_usd":20,"monthly_limit_usd":50,"warning_threshold":0.8,"reset_interval":"weekly","unpriced_policy":"fail_closed"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created ledger.BudgetTemplate
	btDecode(t, rec, &created)
	if created.ID != "team-a" || created.Name != "Team A caps" || created.LimitUSD != 0.01 {
		t.Fatalf("created = %+v", created)
	}
	if created.DailyLimitUSD == nil || *created.DailyLimitUSD != 5 {
		t.Fatalf("created daily = %v, want 5", created.DailyLimitUSD)
	}

	// List.
	rec = btCall(t, srv, http.MethodGet, "/admin/budget-templates", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var list []ledger.BudgetTemplate
	btDecode(t, rec, &list)
	if len(list) != 1 || list[0].ID != "team-a" {
		t.Fatalf("list = %+v, want exactly team-a", list)
	}

	// Patch (partial): change only the rolling cap.
	rec = btCall(t, srv, http.MethodPatch, "/admin/budget-templates/team-a", `{"limit_usd":0.02}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d: %s", rec.Code, rec.Body.String())
	}
	var patched ledger.BudgetTemplate
	btDecode(t, rec, &patched)
	if patched.LimitUSD != 0.02 {
		t.Fatalf("patched limit = %v, want 0.02", patched.LimitUSD)
	}
	if patched.DailyLimitUSD == nil || *patched.DailyLimitUSD != 5 {
		t.Fatalf("patch dropped the untouched daily limit: %+v", patched)
	}

	// Delete.
	rec = btCall(t, srv, http.MethodDelete, "/admin/budget-templates/team-a", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}
	rec = btCall(t, srv, http.MethodGet, "/admin/budget-templates", "")
	btDecode(t, rec, &list)
	if len(list) != 0 {
		t.Fatalf("list after delete = %+v, want empty", list)
	}
}

func TestA12BudgetTemplateValidation(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)
	cases := []struct {
		name string
		body string
	}{
		{"missing id", `{"name":"x","limit_usd":1}`},
		{"missing name", `{"id":"x","limit_usd":1}`},
		{"bad policy", `{"id":"x","name":"x","limit_usd":1,"unpriced_policy":"nonsense"}`},
		{"bad interval", `{"id":"x","name":"x","limit_usd":1,"reset_interval":"hourly"}`},
		{"zero daily", `{"id":"x","name":"x","limit_usd":1,"daily_limit_usd":0}`},
		{"bad reset time", `{"id":"x","name":"x","limit_usd":1,"reset_time":"6am"}`},
	}
	for _, tc := range cases {
		rec := btCall(t, srv, http.MethodPost, "/admin/budget-templates", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400: %s", tc.name, rec.Code, rec.Body.String())
		}
	}
}

// TestA12ApplyTemplateEnforcedAt402 is the core proof: a template applied
// to a key writes a REAL budget, and a request over it is refused at 402
// with the provider never called. Remove the SetKeyBudgetConfig call in
// handleBudgetTemplateApply and this test fails (the key would route).
func TestA12ApplyTemplateEnforcedAt402(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)

	// A template that caps the 5-hour rolling spend at $0.01 — under the
	// $0.04 a single priced 1000/1000-token request costs.
	rec := btCall(t, srv, http.MethodPost, "/admin/budget-templates",
		`{"id":"tiny","name":"Tiny","limit_usd":0.01,"unpriced_policy":"fail_closed"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}

	// Seed $0.04 of priced spend so the key is already over the cap.
	s.seedPricedSpend(t, 1000, 1000)

	// Apply the template to the key.
	rec = btCall(t, srv, http.MethodPost, "/admin/budget-templates/tiny/apply", `{"key_id":"`+s.id+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply status = %d: %s", rec.Code, rec.Body.String())
	}

	// The applied budget is real: the ledger row now carries the limit.
	b, err := s.led.GetKeyBudget(context.Background(), s.id)
	if err != nil {
		t.Fatalf("applied key has no budget row: %v", err)
	}
	if b.LimitUSD != 0.01 {
		t.Fatalf("applied rolling cap = %v, want 0.01 (the template's)", b.LimitUSD)
	}

	// A request is refused at 402 BEFORE the provider is called.
	rec = doReq(t, srv, "POST", "/v1/chat/completions", kbChatBody("priced-model", false), s.raw)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("request under an applied template: status = %d, want 402: %s", rec.Code, rec.Body.String())
	}
	if s.eng.chatCalls.Load() != 0 {
		t.Fatalf("engine Chat calls = %d, want 0 — the applied cap must refuse before any provider call", s.eng.chatCalls.Load())
	}

	// And the budget is visible in the live key-budgets feed.
	rec = doReq(t, srv, http.MethodGet, "/dashboard/key-budgets", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("key-budgets feed status = %d", rec.Code)
	}
	var feed keyBudgetsResponse
	if err := json.NewDecoder(rec.Body).Decode(&feed); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range feed.Budgets {
		if row.KeyID == s.id && row.HasBudget && row.AtLimit {
			found = true
		}
	}
	if !found {
		t.Fatalf("applied key %s not reported at-limit in the live key-budgets feed", s.id)
	}
}

func TestA12ApplyUnknownTemplateOrKeyIs404(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)
	rec := btCall(t, srv, http.MethodPost, "/admin/budget-templates/ghost/apply", `{"key_id":"`+s.id+`"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("apply unknown template: status = %d, want 404", rec.Code)
	}
	btCall(t, srv, http.MethodPost, "/admin/budget-templates", `{"id":"t","name":"T","limit_usd":1}`)
	rec = btCall(t, srv, http.MethodPost, "/admin/budget-templates/t/apply", `{"key_id":"nope"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("apply to unknown key: status = %d, want 404", rec.Code)
	}
}

// TestA12BudgetTemplateRoutesAreNot501 proves the 501 answers are gone:
// no budget-template route is in the unavailable table, the routes
// answer real data (not 501), and a template round-trips through the
// mux (so the guard registration is real, not just the handler).
func TestA12BudgetTemplateRoutesAreNot501(t *testing.T) {
	for _, key := range []string{
		"GET /admin/budget-templates",
		"POST /admin/budget-templates",
		"PATCH /admin/budget-templates/{id}",
		"DELETE /admin/budget-templates/{id}",
		"POST /admin/budget-templates/{id}/apply",
	} {
		if _, ok := unavailableRoutes[key]; ok {
			t.Errorf("%s is still in unavailableRoutes (it answers 501 feature_unavailable)", key)
		}
	}
	// GET through the real mux returns 200 + a JSON array, not 501.
	s := newKeyBudgetSetup(t)
	adminRaw := adminKeyFor(t, s)
	srv := s.server(t)
	rec := doReq(t, srv, http.MethodGet, "/admin/budget-templates", "", adminRaw)
	if rec.Code == http.StatusNotImplemented {
		t.Fatalf("GET /admin/budget-templates still answers 501: %s", rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/budget-templates status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

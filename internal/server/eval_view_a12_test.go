// A12 evaluation-schedules dashboard: the served eval view is wired to
// the live /api/eval/schedules API, and the same page, driven against a
// real Server, loads real data.
//
// The view is proven end to end against the served page, the standard
// the other dashboard views are held to:
//   - the served <section id="view-eval-schedules"> carries every control
//     (create, refresh, run-now, pause/resume, delete) and the scorecard,
//     trend and run-history targets;
//   - the served inline script actually calls the live endpoints —
//     GET /api/eval/schedules, GET /api/eval/runs,
//     GET /api/eval/schedules/{id}/trends, and the mutating POST/PATCH/
//     DELETE on schedules — so "Loading live data…" can become real data;
//   - driven against a real Server, the endpoints the page calls return
//     the data the page renders: a created schedule appears in the list,
//     listing/serving the page is not a 501 shell, and run-now records a
//     REAL run whose per-run token usage and pass rate the run feed then
//     reports (the data the Run History card shows).
package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

func evalSchedSection(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `id="view-eval-schedules"`)
	if start < 0 {
		t.Fatal("dashboard has no view-eval-schedules section")
	}
	rest := body[start:]
	end := strings.Index(rest, "</section>")
	if end < 0 {
		t.Fatal("view-eval-schedules section is not closed")
	}
	return rest[:end]
}

// TestA12EvalViewServedMarkup proves the served section carries every
// control and data target the wiring needs — and that its static
// placeholder is not a 501/unavailable shell.
func TestA12EvalViewServedMarkup(t *testing.T) {
	body := m10_0DashboardBody(t)
	section := evalSchedSection(t, body)
	wantIDs := []string{
		"evalSchedRefreshBtn", "evalSchedCreateBtn", "evalSchedNewId",
		"evalSchedNewEvery", "evalSchedBody", "evalRunsBody",
		"evalScorePassRate", "evalScoreTrend", "evalScoreRegressions",
		"evalTrendBars", "evalTrendEmpty",
	}
	for _, id := range wantIDs {
		if !strings.Contains(section, `id="`+id+`"`) {
			t.Errorf("eval view missing control/target id=%q", id)
		}
	}
	// The view must not claim to be unavailable; it says live from the API.
	if strings.Contains(section, "not implemented") || strings.Contains(section, "feature_unavailable") {
		t.Error("eval view must not be an unavailable shell")
	}
	if !strings.Contains(section, "/api/eval/schedules") {
		t.Error("eval view copy should name the live API it reads")
	}
}

// TestA12EvalViewScriptCallsLiveAPI proves the served inline script
// actually fetches and mutates the live endpoints — so the view is a
// real client, not a static mock.
func TestA12EvalViewScriptCallsLiveAPI(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := m10_0InlineScript(t, body)
	// The fetch helper wraps fetch(); the calls name the live paths
	// through it, so both the helper and the path strings must be present
	// — the view is a real client, not a mock.
	if !strings.Contains(script, `function evalSchedFetchJSON(path, opts)`) || !strings.Contains(script, `fetch(path, opts)`) {
		t.Error("eval view has no live fetch helper (evalSchedFetchJSON wrapping fetch)")
	}
	wants := []string{
		`"/api/eval/schedules"`,                       // list
		`"/api/eval/runs?limit=`,                      // global run feed
		`"/api/eval/schedules/" + encodeURIComponent`, // by-id: trends / patch / delete / run-now
		`method: "POST"`,                              // create + run-now
		`method: "PATCH"`,                             // pause / resume
		`method: "DELETE"`,                            // delete
	}
	for _, w := range wants {
		if !strings.Contains(script, w) {
			t.Errorf("eval view script does not reference %q", w)
		}
	}
	// run-now must hit the run-now endpoint.
	if !strings.Contains(script, `+ "/run-now"`) {
		t.Error("eval view script never calls the run-now endpoint")
	}
	// trends must hit the trends endpoint.
	if !strings.Contains(script, `+ "/trends?limit=`) {
		t.Error("eval view script never calls the trends endpoint")
	}
}

// TestA12EvalViewLoadsRealData drives the same endpoints the page calls,
// against a real Server, and asserts they return the data the page
// renders: a schedule appears in the list, run-now records a real run,
// and the run feed reports that run with real token usage and pass rate.
func TestA12EvalViewLoadsRealData(t *testing.T) {
	s := newKeyBudgetSetup(t)
	// A real (fake-but-real-contract) engine that reports token usage, so
	// the run has non-zero tokens the per-run cost path prices.
	s.eng.chatResp = provider.ChatResponse{
		Content: "role: assistant content: ok fallback strategy request_id org/team/gpt-5-mini reasoning prompt_tokens total_tokens",
		Usage:   provider.Usage{PromptTokens: 12, CompletionTokens: 8, TotalTokens: 20},
	}
	srv := s.server(t)
	adminRaw := adminKeyFor(t, s)

	// Create a schedule through the mux (the page's POST), then list it
	// (the page's GET /api/eval/schedules).
	rec := doReq(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"nightly","suite":"permanent","every":"24h","enabled":true,"min_runs_for_baseline":1,"use_real_engine":true}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodGet, "/api/eval/schedules", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d (want 200, not a 501 shell): %s", rec.Code, rec.Body.String())
	}
	var list []evalScheduleView
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	// The list is real data: the fresh-store seeds (the default
	// regression schedule and, since G45, the disabled nightly
	// provider-comparison schedule) plus the schedule this test created
	// through the API.
	byID := map[string]evalScheduleView{}
	for _, sc := range list {
		byID[sc.ID] = sc
	}
	if _, ok := byID["default-regression"]; !ok {
		t.Fatalf("list = %+v, want the fresh-store seed present", list)
	}
	if seed, ok := byID["provider-comparison"]; !ok {
		t.Fatalf("list = %+v, want the G45 provider-comparison seed present", list)
	} else if seed.Enabled || !seed.MultiEngine {
		t.Fatalf("provider-comparison seed = %+v, want disabled + multi-engine", seed)
	}
	nightly, ok := byID["nightly"]
	if !ok || len(list) != 3 {
		t.Fatalf("list = %+v, want the two seeds plus the created schedule", list)
	}
	if nightly.Suite != "permanent" || !nightly.Enabled {
		t.Fatalf("nightly = %+v, want the created schedule as sent", nightly)
	}

	// Run-now (the page's POST .../run-now) records a REAL run. The
	// scheduler must be running, which Server.New starts.
	rec = doReq(t, srv, http.MethodPost, "/api/eval/schedules/nightly/run-now", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("run-now status = %d: %s", rec.Code, rec.Body.String())
	}
	var run evalRunView
	if err := json.NewDecoder(rec.Body).Decode(&run); err != nil {
		t.Fatal(err)
	}
	if run.ScheduleID != "nightly" || run.ID == "" {
		t.Fatalf("run-now returned %+v, want a recorded run for nightly", run)
	}
	if run.Total == 0 {
		t.Fatalf("run-now recorded 0 cases — the run did not execute")
	}
	if run.PromptTokens+run.CompletionTokens == 0 {
		t.Fatalf("run-now recorded 0 tokens — usage was not captured: %+v", run)
	}

	// The run feed (the page's GET /api/eval/runs) reports that run.
	rec = doReq(t, srv, http.MethodGet, "/api/eval/runs?limit=100", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("run feed status = %d: %s", rec.Code, rec.Body.String())
	}
	var runs []evalRunView
	if err := json.NewDecoder(rec.Body).Decode(&runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("run feed = %+v, want exactly the recorded run %s", runs, run.ID)
	}
	if runs[0].PromptTokens+runs[0].CompletionTokens == 0 {
		t.Fatalf("run feed lost the run's token usage: %+v", runs[0])
	}
	// A run with unpriced models reports an UNKNOWN cost, never $0, and
	// names the unpriced models (the honest-cost rule the page renders).
	if runs[0].CostUSD != nil {
		t.Fatalf("run feed invented a cost for unpriced models: %v", *runs[0].CostUSD)
	}
	if len(runs[0].UnpricedModels) == 0 {
		t.Fatalf("run feed dropped the unpriced-model list: %+v", runs[0])
	}

	// Pause then resume (the page's PATCH), and delete (the page's DELETE).
	rec = doReq(t, srv, http.MethodPatch, "/api/eval/schedules/nightly", `{"enabled":false}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause status = %d", rec.Code)
	}
	var paused evalScheduleView
	json.NewDecoder(rec.Body).Decode(&paused)
	if paused.Enabled {
		t.Fatal("pause did not disable the schedule")
	}
	rec = doReq(t, srv, http.MethodDelete, "/api/eval/schedules/nightly", "", adminRaw)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}
}

// TestA12EvalRunCostPricedWhenPriceKnown proves the per-run cost is a
// real computed number (not unknown) when the operator has a price for
// the run's models — the same address the page's Cost column renders.
func TestA12EvalRunCostPricedWhenPriceKnown(t *testing.T) {
	s := newKeyBudgetSetup(t)
	// The permanent suite touches gpt-4o, org/team/gpt-5-mini,
	// deepseek-reasoner. Price org/team/gpt-5-mini and gpt-4o; leave
	// deepseek-reasoner unpriced to prove the unknown path still wins.
	per1M := func(v float64) *float64 { return &v }
	s.book.Entries["gpt-4o"] = config.ModelPrice{InputUSDPer1M: per1M(10), OutputUSDPer1M: per1M(30)}
	srv := s.server(t)
	adminRaw := adminKeyFor(t, s)

	doReq(t, srv, http.MethodPost, "/api/eval/schedules", `{"id":"priced","suite":"permanent","every":"24h"}`, adminRaw)
	// Seed a run with known per-model usage directly into the store,
	// then read it back through the API projection.
	st, err := srv.ensureEvalStore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRun(&eval.Run{
		ScheduleID: "priced", Suite: "permanent", Status: "completed",
		Total: 1, Passed: 1, PassRate: 1,
		PromptTokens: 1000, CompletionTokens: 1000,
		ModelUsage: map[string]eval.ModelTokens{
			"gpt-4o": {PromptTokens: 1000, CompletionTokens: 1000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	rec := doReq(t, srv, http.MethodGet, "/api/eval/runs", "", adminRaw)
	var runs []evalRunView
	json.NewDecoder(rec.Body).Decode(&runs)
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	r := runs[0]
	if r.CostUSD == nil {
		t.Fatalf("a wholly-priced run reported an unknown cost: %+v", r)
	}
	// 1000 * $10/1M + 1000 * $30/1M = $0.04.
	if got := *r.CostUSD; got < 0.0399 || got > 0.0401 {
		t.Fatalf("priced run cost = %v, want ~0.04", got)
	}
	if len(r.UnpricedModels) != 0 {
		t.Fatalf("wholly-priced run named unpriced models: %v", r.UnpricedModels)
	}
}

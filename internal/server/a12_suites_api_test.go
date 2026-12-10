// A12-S3: named-suite CRUD, comparison/scorecard and trend endpoints,
// driven through the real handlers against a real server. Every number
// asserted here comes from a real run of a real suite through the real
// scheduler, never from a seeded summary.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// a12ModelEngine answers per model with a fixed body and reports token
// usage, so the two comparison legs differ by what the ENGINE says (not by
// a different scoring rule) and the cost math has real tokens to price.
type a12ModelEngine struct {
	bodies map[string]string
	usage  provider.Usage
}

func (e *a12ModelEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: e.bodies[req.Model], Model: req.Model, Usage: e.usage}, nil
}

func (e *a12ModelEngine) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return e.Chat(ctx, req)
}

// a12EvalSrv builds a server with an eval engine that answers "red" for
// model-a and "purple" for model-b, both priced in the price book.
func a12EvalSrv(t *testing.T) (*Server, *keyBudgetSetup) {
	t.Helper()
	s := newKeyBudgetSetup(t)
	s.book.Entries["model-a"] = config.ModelPrice{InputUSDPer1M: usdPer1M(10), OutputUSDPer1M: usdPer1M(30)}
	s.book.Entries["model-b"] = config.ModelPrice{InputUSDPer1M: usdPer1M(20), OutputUSDPer1M: usdPer1M(60)}
	eng := &a12ModelEngine{
		bodies: map[string]string{"model-a": "red", "model-b": "purple"},
		usage:  provider.Usage{PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500},
	}
	return s.server(t, WithEvalEngine(eng)), s
}

func a12Call(t *testing.T, srv *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rdr)
	// Direct-handler calls must set the {id} path value the mux would set.
	if i := strings.Index(path, "/api/eval/"); i >= 0 {
		rest := path[len("/api/eval/"):]
		switch {
		case strings.HasPrefix(rest, "suites/"):
			id := strings.TrimPrefix(rest, "suites/")
			if id != "" {
				req.SetPathValue("id", id)
			}
		case strings.HasPrefix(rest, "comparisons/"):
			id := strings.TrimPrefix(rest, "comparisons/")
			if id != "" {
				req.SetPathValue("id", id)
			}
		case strings.HasPrefix(rest, "schedules/"):
			id := strings.TrimPrefix(rest, "schedules/")
			if j := strings.IndexByte(id, '/'); j >= 0 {
				id = id[:j]
			}
			if id != "" {
				req.SetPathValue("id", id)
			}
		}
	}
	rec := httptest.NewRecorder()
	clean := strings.SplitN(path, "?", 2)[0]
	switch {
	case clean == "/api/eval/schedules" && method == http.MethodPost:
		srv.handleEvalScheduleCreate(rec, req)
	case clean == "/api/eval/schedules":
		srv.handleEvalSchedules(rec, req)
	case clean == "/api/eval/suites":
		srv.handleEvalSuites(rec, req)
	case clean == "/api/eval/comparisons":
		if method == http.MethodPost {
			srv.handleEvalComparisonCreate(rec, req)
		} else {
			srv.handleEvalComparisons(rec, req)
		}
	case strings.HasPrefix(clean, "/api/eval/suites/"):
		if method == http.MethodPost {
			srv.handleEvalSuiteCreate(rec, req)
		} else {
			srv.handleEvalSuiteByID(rec, req)
		}
	case strings.HasPrefix(clean, "/api/eval/comparisons/"):
		srv.handleEvalComparisonByID(rec, req)
	case clean == "/api/eval/scorecard":
		srv.handleEvalScorecard(rec, req)
	case clean == "/api/eval/trends/models":
		srv.handleEvalModelTrends(rec, req)
	case clean == "/api/eval/trends/cost":
		srv.handleEvalCostTrend(rec, req)
	case strings.HasSuffix(clean, "/run"):
		srv.handleEvalScheduleRun(rec, req)
	case strings.HasSuffix(clean, "/history"):
		srv.handleEvalScheduleHistory(rec, req)
	case strings.HasSuffix(clean, "/trends"):
		srv.handleEvalScheduleTrends(rec, req)
	case method == http.MethodDelete && strings.HasPrefix(clean, "/api/eval/schedules/"):
		srv.handleEvalScheduleDelete(rec, req)
	case strings.HasPrefix(clean, "/api/eval/schedules/"):
		srv.handleEvalScheduleByID(rec, req)
	default:
		t.Fatalf("a12Call has no route for %s %s", method, clean)
	}
	return rec
}

// TestA12SuiteAPIListsBuiltinsWithStrategies: two shipped suites beyond
// permanent, each case naming a real scoring strategy.
func TestA12SuiteAPIListsBuiltinsWithStrategies(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	rec := a12Call(t, srv, http.MethodGet, "/api/eval/suites", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Suites     []evalSuiteView `json:"suites"`
		Strategies []string        `json:"strategies"`
	}
	decodeEval(t, rec, &body)
	ids := map[string]evalSuiteView{}
	for _, su := range body.Suites {
		ids[su.ID] = su
	}
	for _, want := range []string{"permanent", "general-quality", "coding"} {
		if _, ok := ids[want]; !ok {
			t.Fatalf("suite %q missing from the API list: %+v", want, ids)
		}
	}
	if len(body.Suites) < 3 {
		t.Fatalf("suites = %d, want permanent + at least two built-ins", len(body.Suites))
	}
	for _, want := range []string{"contains", "exact", "regex"} {
		found := false
		for _, got := range body.Strategies {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("strategies list %v does not name %q", body.Strategies, want)
		}
	}
	for _, id := range []string{"general-quality", "coding"} {
		su := ids[id]
		if !su.Builtin || su.CaseCount == 0 || su.CaseCount != len(su.Cases) {
			t.Fatalf("suite %q = %+v, want a builtin with cases", id, su)
		}
		for _, c := range su.Cases {
			if c.Strategy == "" || c.Strategy == "none" {
				t.Fatalf("suite %q case %q names strategy %q", id, c.ID, c.Strategy)
			}
			if c.Prompt == "" || c.MaxLatencyMs <= 0 {
				t.Fatalf("suite %q case %q is not a real case: %+v", id, c.ID, c)
			}
		}
	}
}

// TestA12SuiteAPICRUD: create, read, edit, delete through the handlers; a
// built-in refuses edit/delete; a referenced suite refuses delete.
func TestA12SuiteAPICRUD(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	def := `{"name":"Ops checks","cases":[{"id":"ops/hello","prompt":"Say hi","expect_contains":["hi"],"strategy":"contains","max_latency_ms":5000}]}`
	rec := a12Call(t, srv, http.MethodPost, "/api/eval/suites/ops-checks", def)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var created evalSuiteView
	decodeEval(t, rec, &created)
	if created.ID != "ops-checks" || created.Builtin || created.CaseCount != 1 {
		t.Fatalf("created = %+v", created)
	}
	rec = a12Call(t, srv, http.MethodGet, "/api/eval/suites/ops-checks", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("read status = %d", rec.Code)
	}
	// Edit the whole case list.
	rec = a12Call(t, srv, http.MethodPatch, "/api/eval/suites/ops-checks",
		`{"name":"Ops checks v2","cases":[{"id":"ops/hello","prompt":"Say hi","expect_exact":"hi","strategy":"exact","max_latency_ms":5000}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d: %s", rec.Code, rec.Body.String())
	}
	var patched evalSuiteView
	decodeEval(t, rec, &patched)
	if patched.Name != "Ops checks v2" || patched.Cases[0].Strategy != "exact" {
		t.Fatalf("patched = %+v", patched)
	}
	// Built-ins are immutable.
	if rec := a12Call(t, srv, http.MethodPatch, "/api/eval/suites/coding", `{"name":"hijack"}`); rec.Code != http.StatusBadRequest && rec.Code != http.StatusConflict {
		t.Fatalf("patching a built-in status = %d, want a refusal", rec.Code)
	}
	if rec := a12Call(t, srv, http.MethodDelete, "/api/eval/suites/coding", ""); rec.Code == http.StatusNoContent {
		t.Fatal("deleting a built-in suite must be refused")
	}
	// A schedule naming the suite blocks the delete.
	rec = a12Call(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"ops-sched","suite":"ops-checks","every":"1h","enabled":false}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("schedule create status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := a12Call(t, srv, http.MethodDelete, "/api/eval/suites/ops-checks", ""); rec.Code != http.StatusConflict {
		t.Fatalf("deleting a referenced suite status = %d, want 409", rec.Code)
	}
	if rec := a12Call(t, srv, http.MethodDelete, "/api/eval/schedules/ops-sched", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("schedule delete status = %d", rec.Code)
	}
	if rec := a12Call(t, srv, http.MethodDelete, "/api/eval/suites/ops-checks", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := a12Call(t, srv, http.MethodGet, "/api/eval/suites/ops-checks", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("get-after-delete status = %d, want 404", rec.Code)
	}
	// An unscoreable case is refused with 400.
	bad := `{"name":"bad","cases":[{"id":"b","prompt":"p","strategy":"exact"}]}`
	if rec := a12Call(t, srv, http.MethodPost, "/api/eval/suites/bad", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("unscoreable suite status = %d, want 400", rec.Code)
	}
}

// TestA12ComparisonAPIBuildsScorecardFromRealRuns: one suite, two models,
// real runs, per-model rows and a per-case table.
func TestA12ComparisonAPIBuildsScorecardFromRealRuns(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	// model-a answers "red" (passes one-word-colour), model-b "purple"
	// (fails it); the rest of the suite fails for both, which is honest.
	rec := a12Call(t, srv, http.MethodPost, "/api/eval/comparisons",
		`{"name":"pick","suite":"general-quality","models":["model-a","model-b"],"run":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var cmp evalComparisonView
	decodeEval(t, rec, &cmp)
	if cmp.Status != eval.ComparisonCompleted {
		t.Fatalf("status = %q, want completed", cmp.Status)
	}
	if len(cmp.Models) != 2 || len(cmp.RunIDs) != 2 {
		t.Fatalf("comparison = %+v, want two models and two runs", cmp)
	}
	if cmp.Scorecard.Runs != 2 {
		t.Fatalf("scorecard runs = %d, want 2", cmp.Scorecard.Runs)
	}
	var a, b eval.ModelScore
	for _, ms := range cmp.Scorecard.Models {
		switch ms.Model {
		case "model-a":
			a = ms
		case "model-b":
			b = ms
		}
	}
	if a.Model == "" || b.Model == "" {
		t.Fatalf("scorecard models = %+v", cmp.Scorecard.Models)
	}
	if a.PassRate == nil || b.PassRate == nil {
		t.Fatalf("pass rates = %v / %v, want measured", a.PassRate, b.PassRate)
	}
	if *a.PassRate <= *b.PassRate {
		t.Fatalf("model-a %v vs model-b %v: the colour answer should separate them", *a.PassRate, *b.PassRate)
	}
	// Cost is priced from real reported tokens (1500 * the book rate).
	if a.CostUSD == nil || *a.CostUSD <= 0 {
		t.Fatalf("model-a cost = %v, want > 0", a.CostUSD)
	}
	if a.AvgLatencyMs == nil {
		t.Fatal("model-a latency should be measured")
	}
	// Per-case table: one row set per model, one row per suite case.
	if len(cmp.Scorecard.CaseTable) != 2 {
		t.Fatalf("case table = %+v", cmp.Scorecard.CaseTable)
	}
	for _, tbl := range cmp.Scorecard.CaseTable {
		if len(tbl.Cases) != len(cmp.Scorecard.Cases) {
			t.Fatalf("model %q rows = %d, want %d", tbl.Model, len(tbl.Cases), len(cmp.Scorecard.Cases))
		}
		for _, cs := range tbl.Cases {
			if cs.Strategy == "" {
				t.Fatalf("model %q case %q has no strategy", tbl.Model, cs.CaseID)
			}
		}
	}
	// The scorecard endpoint returns the same rows for that comparison.
	rec = a12Call(t, srv, http.MethodGet, "/api/eval/scorecard?comparison="+urlQueryEscape(cmp.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scorecard status = %d", rec.Code)
	}
	var card eval.Scorecard
	decodeEval(t, rec, &card)
	if card.Runs != 2 || len(card.Models) != 2 {
		t.Fatalf("scorecard endpoint = %+v", card)
	}
}

func urlQueryEscape(s string) string {
	return strings.ReplaceAll(s, "-", "%2D")
}

// TestA12ComparisonWithoutRunsIsEmpty: a stored comparison with no runs
// reads as empty, never as zeros.
func TestA12ComparisonWithoutRunsIsEmpty(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	rec := a12Call(t, srv, http.MethodPost, "/api/eval/comparisons",
		`{"suite":"coding","models":["model-a","model-b"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var cmp evalComparisonView
	decodeEval(t, rec, &cmp)
	if cmp.Status != eval.ComparisonPending {
		t.Fatalf("status = %q, want pending", cmp.Status)
	}
	if cmp.Scorecard.Runs != 0 || len(cmp.Scorecard.Models) != 0 {
		t.Fatalf("empty scorecard = %+v", cmp.Scorecard)
	}
	// The raw JSON must carry an empty list, not a zero-filled model row.
	rec = a12Call(t, srv, http.MethodGet, "/api/eval/scorecard?suite=coding", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scorecard status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"runs":0`) {
		t.Fatalf("empty scorecard JSON = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"pass_rate":0`) {
		t.Fatalf("empty scorecard invented a 0%% pass rate: %s", rec.Body.String())
	}
	var card eval.Scorecard
	decodeEval(t, rec, &card)
	if len(card.Models) != 0 || card.Models == nil {
		t.Fatalf("models = %+v, want an empty non-nil list", card.Models)
	}
}

// TestA12TrendEndpointsFromRealRuns: per-model and cost trends read from
// real run history.
func TestA12TrendEndpointsFromRealRuns(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	st, err := srv.ensureEvalStore()
	if err != nil {
		t.Fatal(err)
	}
	// Real runs through the scheduler: one suite, one model, twice.
	// UseRealEngine opts in so the injected a12ModelEngine is the one that
	// runs; a default schedule is mock-backed (a12 §3).
	if err := st.Upsert(&eval.Schedule{ID: "t1", Suite: "general-quality", Model: "model-a", Every: time.Hour, Enabled: true, UseRealEngine: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		// Run-now is asynchronous by contract (a12 §3): 202 with the
		// reserved run id, 409 while a run is already in flight. The run
		// lands in history under that id, so poll for it.
		rec := a12Call(t, srv, http.MethodPost, "/api/eval/schedules/t1/run", "")
		if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
			t.Fatalf("run-now status = %d: %s", rec.Code, rec.Body.String())
		}
		var started struct {
			RunID string `json:"run_id"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&started); err != nil {
			t.Fatalf("decode run-now: %v", err)
		}
		if started.RunID == "" {
			t.Fatalf("run-now returned no run id: %s", rec.Body.String())
		}
		var run *evalRunView
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			for _, r := range evalRunHistory(t, srv, "t1") {
				if r.ID == started.RunID && r.Status == "completed" {
					cp := r
					run = &cp
				}
			}
			if run != nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if run == nil {
			for _, r := range evalRunHistory(t, srv, "t1") {
				if r.ID == started.RunID {
					t.Fatalf("run %s ended %q (error %q), want completed", started.RunID, r.Status, r.Error)
				}
			}
			t.Fatalf("run %s never completed (never recorded)", started.RunID)
		}
		// G41 grew the general-quality suite to 10 cases (every built-in
		// suite now has at least 10, pinned by eval.TestBuiltinSuites).
		if run.Total != 10 {
			t.Fatalf("run = %+v, want a real 10-case run", run)
		}
		if run.Model != "model-a" || len(run.CaseResults) != 10 {
			t.Fatalf("run = %+v, want model-a and per-case results", run)
		}
		if run.CostUSD != nil && *run.CostUSD <= 0 {
			t.Fatalf("run cost = %v", *run.CostUSD)
		}
	}

	rec := a12Call(t, srv, http.MethodGet, "/api/eval/trends/models?suite=general-quality", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("models trend status = %d: %s", rec.Code, rec.Body.String())
	}
	var trends []eval.ModelTrend
	decodeEval(t, rec, &trends)
	if len(trends) != 1 || trends[0].Model != "model-a" {
		t.Fatalf("model trends = %+v, want one for model-a", trends)
	}
	if trends[0].CompletedRuns != 2 || trends[0].LatestPassRate == nil {
		t.Fatalf("model-a trend = %+v, want two completed runs", trends[0])
	}
	if trends[0].Direction == "unknown" {
		t.Fatalf("direction = unknown with two runs: %+v", trends[0])
	}

	rec = a12Call(t, srv, http.MethodGet, "/api/eval/trends/cost?suite=general-quality", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cost trend status = %d: %s", rec.Code, rec.Body.String())
	}
	var cost eval.CostTrend
	decodeEval(t, rec, &cost)
	if len(cost.Points) != 2 {
		t.Fatalf("cost points = %d, want 2 priced runs: %+v", len(cost.Points), cost)
	}
	if cost.TotalCostUSD == nil || *cost.TotalCostUSD <= 0 {
		t.Fatalf("total cost = %v, want measured", cost.TotalCostUSD)
	}
	if cost.Points[0].Model != "model-a" {
		t.Fatalf("cost point model = %q", cost.Points[0].Model)
	}
	// Unknown suite is a 404 on the scorecard, never an empty success.
	if rec := a12Call(t, srv, http.MethodGet, "/api/eval/scorecard?suite=ghost", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown-suite scorecard status = %d, want 404", rec.Code)
	}
}

// TestA12ScheduleNamesTheSuiteItRuns: the schedule's suite field is
// stored, editable, and is the suite that actually runs.
func TestA12ScheduleNamesTheSuiteItRuns(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	rec := a12Call(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"named","suite":"coding","model":"model-a","every":"1h","enabled":false}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var sch evalScheduleView
	decodeEval(t, rec, &sch)
	if sch.Suite != "coding" || sch.Model != "model-a" {
		t.Fatalf("schedule = %+v, want suite coding + model-a", sch)
	}
	rec = a12Call(t, srv, http.MethodPatch, "/api/eval/schedules/named", `{"suite":"general-quality"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d: %s", rec.Code, rec.Body.String())
	}
	decodeEval(t, rec, &sch)
	if sch.Suite != "general-quality" {
		t.Fatalf("suite after patch = %q, want general-quality", sch.Suite)
	}
}

// evalRunHistory reads a schedule's run history through the real API.
func evalRunHistory(t *testing.T, srv *Server, id string) []evalRunView {
	t.Helper()
	rec := a12Call(t, srv, http.MethodGet, "/api/eval/schedules/"+id+"/history", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("history status = %d: %s", rec.Code, rec.Body.String())
	}
	var runs []evalRunView
	if err := json.NewDecoder(rec.Body).Decode(&runs); err != nil {
		t.Fatalf("decode history: %v (body: %s)", err, rec.Body.String())
	}
	return runs
}

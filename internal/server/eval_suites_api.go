// A12-S3: named suites, per-case scoring in the API, model comparison /
// scorecards, and per-model + cost trends.
//
// Everything here is derived from real persisted runs: a scorecard is a
// projection of run history (never a stored summary), a trend point is a
// measured run, and a cost figure is nil when the model is unpriced.
// "No runs" reads as empty — the JSON carries an empty list and a run
// count of 0, never zero-filled rates.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// evalSchedulerPrices is the price view the eval schedulers price eval
// spend from: the SAME source every request is priced from — the operator
// price book first, then the ledger price map (operator config + synced
// prices) — so a model priced in either place is priced for eval spend
// too, and a model priced in neither is honestly unknown (never $0).
func (s *Server) evalSchedulerPrices() ledger.Prices {
	out := ledger.Prices{}
	for k, v := range s.getLedgerPrices() {
		out[k] = v
	}
	if s.priceBook != nil {
		for _, model := range s.priceBook.SortedModels() {
			k := ledger.PriceKey{Model: model}
			if _, ok := out[k]; !ok {
				if mp, ok := s.priceBook.LookupModel(model); ok && mp.InputUSDPer1M != nil && mp.OutputUSDPer1M != nil {
					out[k] = ledger.ModelPrice{
						PromptPerToken:     *mp.InputUSDPer1M / 1e6,
						CompletionPerToken: *mp.OutputUSDPer1M / 1e6,
					}
				}
			}
		}
	}
	return out
}

// evalPriceFn prices a model from its provider-reported token usage using
// this server's configured price book, then the ledger price map. It
// returns ok=false when neither knows the model's price, so the eval store
// records CostUSD as nil (unknown) instead of 0 (free).
func (s *Server) evalPriceFn() eval.PriceFn {
	return func(model string, promptTokens, completionTokens int) (float64, bool) {
		if model == "" {
			return 0, false
		}
		if s.priceBook != nil {
			if p, ok := s.priceBook.LookupModel(model); ok {
				cost := 0.0
				known := true
				if promptTokens > 0 {
					if p.InputUSDPer1M == nil {
						known = false
					} else {
						cost += float64(promptTokens) * (*p.InputUSDPer1M / 1e6)
					}
				}
				if completionTokens > 0 {
					if p.OutputUSDPer1M == nil {
						known = false
					} else {
						cost += float64(completionTokens) * (*p.OutputUSDPer1M / 1e6)
					}
				}
				if known && (promptTokens > 0 || completionTokens > 0) {
					return cost, true
				}
			}
		}
		if prices := s.getLedgerPrices(); prices.KnownModel(model) {
			return prices.CostForModel(model, promptTokens, completionTokens), true
		}
		return 0, false
	}
}

// evalSuiteView is the API projection of a suite: its cases carry the
// scoring strategy each one names, so an operator can see HOW a suite is
// scored without reading the code.
type evalSuiteView struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Builtin     bool        `json:"builtin"`
	CaseCount   int         `json:"case_count"`
	Cases       []eval.Case `json:"cases"`
	Usage       []string    `json:"used_by_schedules,omitempty"`
}

func (s *Server) evalSuiteViewOf(st *eval.Store, su eval.Suite) evalSuiteView {
	v := evalSuiteView{
		ID:          su.ID,
		Name:        su.Name,
		Description: su.Description,
		Builtin:     su.Builtin,
		CaseCount:   len(su.Cases),
		Cases:       su.Cases,
		Usage:       st.SuiteUsage(su.ID),
	}
	return v
}

// evalSuiteInput is the POST/PATCH body. Cases are full case bodies so a
// suite is edited as a whole (a partial case merge would make "which
// strategy scores this case" ambiguous after an edit).
type evalSuiteInput struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Cases       []eval.Case `json:"cases"`
	// Strategies, when set, is a per-case strategy override applied in
	// order (used by PATCH to retarget scoring without resending bodies).
	Strategies []string `json:"strategies,omitempty"`
}

// handleEvalSuites (GET /api/eval/suites) lists every suite with its cases.
func (s *Server) handleEvalSuites(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	suites := st.Suites()
	views := make([]evalSuiteView, 0, len(suites))
	for _, su := range suites {
		views = append(views, s.evalSuiteViewOf(st, su))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"suites":     views,
		"strategies": eval.KnownStrategies(),
	})
}

// handleEvalSuiteCreate (POST /api/eval/suites) creates an operator suite.
func (s *Server) handleEvalSuiteCreate(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing suite id in path")
		return
	}
	var in evalSuiteInput
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	su := &eval.Suite{ID: id, Name: in.Name, Description: in.Description, Cases: in.Cases}
	if err := st.UpsertSuite(su); err != nil {
		writeError(w, http.StatusBadRequest, "invalid suite: "+err.Error())
		return
	}
	got, _ := st.SuiteDefinition(id)
	writeJSON(w, http.StatusCreated, s.evalSuiteViewOf(st, *got))
}

// handleEvalSuiteByID handles GET/PATCH/DELETE of one suite.
func (s *Server) handleEvalSuiteByID(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		su, ok := st.SuiteDefinition(id)
		if !ok {
			writeError(w, http.StatusNotFound, "no such suite")
			return
		}
		writeJSON(w, http.StatusOK, s.evalSuiteViewOf(st, *su))
	case http.MethodPatch:
		cur, ok := st.SuiteDefinition(id)
		if !ok {
			writeError(w, http.StatusNotFound, "no such suite")
			return
		}
		var in evalSuiteInput
		r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		if len(in.Cases) > 0 {
			cur.Cases = in.Cases
		}
		if len(in.Strategies) > 0 {
			if len(in.Strategies) != len(cur.Cases) {
				writeError(w, http.StatusBadRequest, "strategies must name one strategy per case")
				return
			}
			cases := make([]eval.Case, len(cur.Cases))
			copy(cases, cur.Cases)
			for i := range cases {
				cases[i].Strategy = in.Strategies[i]
			}
			cur.Cases = cases
		}
		if in.Name != "" {
			cur.Name = in.Name
		}
		if in.Description != "" {
			cur.Description = in.Description
		}
		cur.Builtin = false
		if err := st.UpsertSuite(cur); err != nil {
			writeError(w, http.StatusBadRequest, "invalid suite: "+err.Error())
			return
		}
		got, _ := st.SuiteDefinition(id)
		writeJSON(w, http.StatusOK, s.evalSuiteViewOf(st, *got))
	case http.MethodDelete:
		switch err := st.DeleteSuite(id); {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case strings.Contains(err.Error(), "no such suite"):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusConflict, err.Error())
		}
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// evalComparisonView is the API projection of a stored comparison plus the
// scorecard built from its real runs.
type evalComparisonView struct {
	ID         string         `json:"id"`
	Name       string         `json:"name,omitempty"`
	Suite      string         `json:"suite"`
	Models     []string       `json:"models"`
	Status     string         `json:"status"`
	RunIDs     []string       `json:"run_ids,omitempty"`
	StartedAt  any            `json:"started_at"`
	FinishedAt any            `json:"finished_at,omitempty"`
	Error      string         `json:"error,omitempty"`
	Scorecard  eval.Scorecard `json:"scorecard"`
}

func (s *Server) evalComparisonViewOf(st *eval.Store, c eval.Comparison) evalComparisonView {
	return evalComparisonView{
		ID:         c.ID,
		Name:       c.Name,
		Suite:      c.Suite,
		Models:     c.Models,
		Status:     c.Status,
		RunIDs:     c.RunIDs,
		StartedAt:  c.StartedAt,
		FinishedAt: c.FinishedAt,
		Error:      c.Error,
		Scorecard:  st.Scorecard(c.Suite, c.ID),
	}
}

// evalComparisonInput is the POST body.
type evalComparisonInput struct {
	Name   string   `json:"name,omitempty"`
	Suite  string   `json:"suite"`
	Models []string `json:"models"`
	// Run is an explicit "run it now" opt-in. Without it the comparison
	// is stored pending with no runs: its scorecard reads as empty, never
	// as zeros.
	Run bool `json:"run"`
}

// handleEvalComparisons (GET /api/eval/comparisons) lists comparisons,
// newest first, each with its scorecard.
func (s *Server) handleEvalComparisons(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	list := st.ListComparisons(limit)
	views := make([]evalComparisonView, 0, len(list))
	for _, c := range list {
		views = append(views, s.evalComparisonViewOf(st, c))
	}
	writeJSON(w, http.StatusOK, views)
}

// handleEvalComparisonCreate (POST /api/eval/comparisons) creates a
// comparison, optionally running it immediately.
func (s *Server) handleEvalComparisonCreate(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	var in evalComparisonInput
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if in.Suite == "" {
		writeError(w, http.StatusBadRequest, "missing suite")
		return
	}
	_, known := st.SuiteCases(in.Suite)
	if !known {
		writeError(w, http.StatusBadRequest, "unknown suite "+strconv.Quote(in.Suite))
		return
	}
	cmp, err := st.CreateComparison(in.Name, in.Suite, in.Models, known)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Run {
		sched := s.evalSchedulerForStore(st)
		cmp = sched.RunComparison(r.Context(), cmp)
	}
	writeJSON(w, http.StatusCreated, s.evalComparisonViewOf(st, *cmp))
}

// handleEvalComparisonByID (GET /api/eval/comparisons/{id}) returns one
// comparison with its scorecard.
func (s *Server) handleEvalComparisonByID(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	c, ok := st.GetComparison(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such comparison")
		return
	}
	writeJSON(w, http.StatusOK, s.evalComparisonViewOf(st, *c))
}

// handleEvalScorecard (GET /api/eval/scorecard?suite=&comparison=) builds
// a scorecard from real runs. With no suite the scorecard spans every
// suite. With no runs it is empty ([] and 0), never zeros.
func (s *Server) handleEvalScorecard(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	suite := r.URL.Query().Get("suite")
	comparisonID := r.URL.Query().Get("comparison")
	if suite != "" {
		if _, known := st.SuiteCases(suite); !known {
			writeError(w, http.StatusNotFound, "unknown suite "+strconv.Quote(suite))
			return
		}
	}
	writeJSON(w, http.StatusOK, st.Scorecard(suite, comparisonID))
}

// handleEvalModelTrends (GET /api/eval/trends/models?suite=&limit=)
// returns one pass-rate trend per model that has run the suite.
func (s *Server) handleEvalModelTrends(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, st.ModelTrends(r.URL.Query().Get("suite"), limit))
}

// handleEvalCostTrend (GET /api/eval/trends/cost?suite=&schedule=&limit=)
// returns the priced cost series. Unpriced runs are counted, not priced.
func (s *Server) handleEvalCostTrend(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, st.CostOverTime(q.Get("suite"), q.Get("schedule"), limit))
}

// evalSchedulerForStore returns the server's scheduler bound to st, or a
// throwaway one when the scheduler goroutine has not started (tests and
// headless builds still get the same single scoring path).
func (s *Server) evalSchedulerForStore(st *eval.Store) *eval.Scheduler {
	s.evalStateMu.Lock()
	existing := s.evalState
	if existing != nil && existing.scheduler != nil && existing.store == st {
		sch := existing.scheduler
		s.evalStateMu.Unlock()
		return sch
	}
	s.evalStateMu.Unlock()
	eng := s.evalEngine
	if eng == nil {
		eng = s.engine
	}
	return &eval.Scheduler{
		Store:     st,
		NewEngine: func() eval.Engine { return eng },
		Notify:    s.evalNotify,
		Logf:      func(format string, args ...any) { s.logger.Printf(format, args...) },
		// G37: same floor wiring as the loop scheduler — a run now is
		// dispatched under the same team quality floor as a timer run.
		TeamEvalQualityFloor: s.teamEvalQualityFloor,
		// G45: same connected-provider leg source as the loop scheduler.
		MultiEngineLegs: s.evalMultiEngineLegs,
		// Same spend wiring as the loop scheduler (a12 §4): a run-now
		// spends exactly like a scheduled run and its dollars land in
		// the ledger the same way.
		Prices: s.evalSchedulerPrices(),
		RecordUsage: func(ctx context.Context, u ledger.Usage) (float64, error) {
			if s.ledger == nil {
				return 0, nil
			}
			return s.ledger.RecordUsage(ctx, u, s.evalSchedulerPrices())
		},
	}
}

// ensureEvalPricing installs the cost function on the store once.
func (s *Server) ensureEvalPricing(st *eval.Store) {
	st.SetPriceFn(s.evalPriceFn())
}

// handleEvalScheduleRun (POST /api/eval/schedules/{id}/run) runs one
// schedule immediately — the operator-initiated path that makes a
// scorecard or comparison fillable without waiting for the interval. It
// records the same real run a due tick would.

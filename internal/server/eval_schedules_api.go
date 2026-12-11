// P3-B: scheduled evaluation REST API.
//
// Exposes the eval.Scheduler engine through the management API so an
// operator can create/pause/resume/delete recurring evaluations, read
// their history, and see recent regression flags. All mutations require
// admin scope (guard Tier); reads require gateway-key auth unless the
// dashboard feed gate is open. The scheduler itself runs in a goroutine
// owned by the Server and emits webhook events on completion/regression.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// evalState holds the lazily-opened P3-B eval store/scheduler on THIS
// Server instance (not package globals), so two Servers with different
// data dirs stay fully isolated. A corrupt persisted store is
// remembered so endpoints answer 503 instead of silently wiping history.
type evalState struct {
	mu        sync.Mutex
	store     *eval.Store
	scheduler *eval.Scheduler
	cancel    context.CancelFunc
	storeErr  error
}

func (s *Server) evalStateInit() *evalState {
	s.evalStateMu.Lock()
	defer s.evalStateMu.Unlock()
	if s.evalState == nil {
		s.evalState = &evalState{}
	}
	return s.evalState
}

// ensureEvalStore lazily opens the eval schedule store at
// <cfg.DataDir>/eval-schedules.json (or an in-memory store when the
// config has no data dir). A corrupt file is remembered so the
// endpoints answer 503 instead of silently wiping history.
func (s *Server) ensureEvalStore() (*eval.Store, error) {
	st := s.evalStateInit()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.storeErr != nil {
		return nil, st.storeErr
	}
	if st.store != nil {
		return st.store, nil
	}
	var path string
	if s.cfg != nil && s.cfg.DataDir != "" {
		path = filepath.Join(s.cfg.DataDir, "eval-schedules.json")
	}
	store, err := eval.Open(path)
	if err != nil {
		st.storeErr = err
		return nil, err
	}
	// Seed the default schedule on a fresh install so scheduled evaluation
	// exists out of the box instead of only after a hand-made API call.
	// DefaultSchedule is disabled and mock-backed, so seeding it can never
	// spend provider credits. A store that already has schedules is left
	// untouched (an operator may have deleted the default deliberately).
	if len(store.List()) == 0 {
		if err := store.Upsert(eval.DefaultSchedule()); err != nil {
			s.logger.Printf("eval scheduler: could not seed the default schedule: %v", err)
		}
		// G45: the nightly per-provider comparison. Disabled and
		// mock-backed like the default, so seeding it never spends
		// credits; it runs the general-quality suite across every
		// connected provider once the operator enables it.
		if err := store.Upsert(eval.DefaultProviderComparisonSchedule()); err != nil {
			s.logger.Printf("eval scheduler: could not seed the provider-comparison schedule: %v", err)
		}
	}
	st.store = store
	// Cost on a run record is priced from this server's price book and
	// ledger prices; unpriced models stay nil (unknown), never 0.
	store.SetPriceFn(s.evalPriceFn())
	return st.store, nil
}

// EvalModelSignal returns the aggregated per-model eval quality signal
// from completed scheduled runs attributed to one model (Schedule.Model).
// ok is false when the eval store is unavailable or no completed run is
// attributed to the model — callers must treat that as "unknown", never
// as a measured zero. It is the read the router/scoring signal path uses
// to carry a completed eval run into routing honestly.
func (s *Server) EvalModelSignal(model string, limit int) (eval.ModelSignal, bool) {
	store, err := s.ensureEvalStore()
	if err != nil {
		return eval.ModelSignal{}, false
	}
	sig := store.ModelSignal(model, limit)
	return sig, sig.Known
}

// teamEvalQualityFloor resolves a team's minimum eval quality from the
// org model — the SAME org.Team.MinEvalQuality field evaluateTeamPolicy
// enforces on the interactive routing path (internal/server/teams.go).
// ok is false when the org store is unavailable, the team does not
// exist, or the team has no floor (0 = floor off), so the scheduler
// applies the floor only when the routing path would have one too.
func (s *Server) teamEvalQualityFloor(teamID string) (float64, bool) {
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		return 0, false
	}
	team, ok := st.Team(teamID)
	if !ok || team == nil || team.MinEvalQuality <= 0 {
		return 0, false
	}
	return team.MinEvalQuality, true
}

// evalNotify forwards an eval scheduler event (eval.completed /
// eval.run.failed / eval.regression) to the webhook dispatcher as
// {schedule_id, run_id}. A nil dispatcher is a no-op. Named (not an
// inline closure) so the wiring is directly testable — A4 requires
// proving the eval events actually reach a subscriber.
func (s *Server) evalNotify(event, scheduleID, runID string) {
	if s.webhooks == nil {
		return
	}
	s.webhooks.Notify(event, map[string]any{
		"schedule_id": scheduleID,
		"run_id":      runID,
	})
}

// evalMultiEngineLegs returns one (provider, model) leg per connected
// provider: every ENABLED provider with at least one enabled model,
// paired with that provider's first model in registry order. It is the
// server's wiring of Scheduler.MultiEngineLegs, so a multi-engine
// schedule (the nightly per-provider comparison) evaluates the suite
// across every connected provider — and reports a failed run with a named
// error when none is connected, never an invented table. A server with no
// provider registry reports no legs.
func (s *Server) evalMultiEngineLegs() []eval.MultiEngineLeg {
	lister, ok := s.registry.(dashboardModelLister)
	if !ok {
		return nil
	}
	enabled := map[string]bool{}
	if s.dashboardProviders != nil {
		for _, p := range s.dashboardProviders.DashboardProviders() {
			if p.Enabled && p.ID != "" {
				enabled[p.ID] = true
			}
		}
	}
	legs := []eval.MultiEngineLeg{}
	seen := map[string]bool{}
	for _, m := range lister.DashboardModels() {
		if m.ProviderID == "" || m.ID == "" || !m.Enabled || m.Deprecated || seen[m.ProviderID] {
			continue
		}
		// A provider the dashboard lister says is disabled is skipped;
		// with no lister wired, every registry provider with a model is
		// treated as connected.
		if len(enabled) > 0 && !enabled[m.ProviderID] {
			continue
		}
		seen[m.ProviderID] = true
		legs = append(legs, eval.MultiEngineLeg{Provider: m.ProviderID, Model: m.ID})
	}
	return legs
}

// startEvalScheduler starts the scheduler loop owned by the Server. It
// is called from New once. The scheduler uses the Server's routing
// engine by default (real provider-backed evaluations). Use
// WithEvalEngine to override for testing or mock scenarios.
func (s *Server) startEvalScheduler() {
	if _, err := s.ensureEvalStore(); err != nil {
		// AUD-REL-003 (second half): this used to return silently, so a
		// store that could not be opened disabled every scheduled
		// evaluation with no operator signal at all.
		s.logger.Printf("eval scheduler: store unavailable, scheduled evaluations are DISABLED: %v", err)
		return
	}
	st := s.evalStateInit()
	st.mu.Lock()
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	// P2-BG-003: register with the background-worker registry so
	// Close() stops all workers at once.
	s.RegisterBackgroundWorker("eval-scheduler", cancel)
	var eng eval.Engine
	if st.scheduler == nil {
		eng = s.evalEngine
		if eng == nil {
			eng = s.engine
		}
	}
	// Adapter: server.Engine has Chat and ChatStream; eval.Engine only needs Chat.
	// Since server.Engine implements eval.Engine's Chat method, we can wrap it.
	st.scheduler = &eval.Scheduler{
		Store:     st.store,
		NewEngine: func() eval.Engine { return eng },
		Notify:    s.evalNotify,
		// G37: the scheduler path now enforces the team quality
		// floor exactly like the routing path: the SAME floor value
		// (org.Team.MinEvalQuality) and the SAME comparison, read
		// per dispatch. See teamEvalQualityFloor below.
		TeamEvalQualityFloor: s.teamEvalQualityFloor,
		// G45: the legs a multi-engine schedule (the nightly
		// provider comparison) evaluates — every connected provider.
		MultiEngineLegs: s.evalMultiEngineLegs,
		// Eval spend lands in the ledger, priced from the same price
		// book every request is priced from. Each case's usage is
		// recorded as eval spend (Kind = ledger.KindEval) under the
		// eval gateway key, so it is visible in the analytics cost
		// endpoints and separable from user traffic. Nil ledger is a
		// no-op: no recording, no invented spend.
		Prices: s.evalSchedulerPrices(),
		RecordUsage: func(ctx context.Context, u ledger.Usage) (float64, error) {
			if s.ledger == nil {
				return 0, nil
			}
			return s.ledger.RecordUsage(ctx, u, s.evalSchedulerPrices())
		},
	}
	sch := st.scheduler
	st.mu.Unlock()
	// AUD-REL-006 (second half): the loop goroutine gets its own panic
	// isolation, so a panic in the scheduler loop ends the loop and is
	// logged instead of terminating the gateway process.
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.logger.Printf("eval scheduler: loop panicked and stopped: %v", r)
			}
		}()
		sch.Run(ctx, 15*time.Second)
	}()
}

// stopEvalScheduler cancels the scheduler loop and waits (bounded) for
// any in-flight run goroutine to finish persisting, so a shutdown never
// races a background write against the store's directory cleanup.
func (s *Server) stopEvalScheduler() {
	st := s.evalStateInit()
	st.mu.Lock()
	cancel := st.cancel
	sched := st.scheduler
	st.cancel = nil
	st.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if sched != nil {
		sched.Wait(10 * time.Second)
	}
}

// auditScheduleTeam appends a schedule/team binding change to the shared
// append-only audit log (the org store's), so binding a schedule to a team
// is auditable alongside org/team/invite/operator mutations. A store error
// is logged, never returned: the binding already succeeded.
func (s *Server) auditScheduleTeam(r *http.Request, action, scheduleID, teamID string) {
	ost, err := s.ensureOrgStore()
	if err != nil || ost == nil {
		return
	}
	actor := s.dashOperatorName(r)
	if actor == "" {
		actor = s.callerKeyID(r)
	}
	if actor == "" {
		actor = "system"
	}
	if err := ost.RecordAudit(actor, action, scheduleID, "team_id="+teamID); err != nil {
		s.logger.Printf("audit: could not record %s for schedule %s: %v", action, scheduleID, err)
	}
}

// evalScheduleView is the API projection of a schedule (no internals).
type evalScheduleView struct {
	ID                    string    `json:"id"`
	Suite                 string    `json:"suite"`
	Model                 string    `json:"model,omitempty"`
	Every                 string    `json:"every"`
	Enabled               bool      `json:"enabled"`
	TimeZone              string    `json:"time_zone,omitempty"`
	MinRunsForBaseline    int       `json:"min_runs_for_baseline,omitempty"`
	RegressionMaxPassDrop float64   `json:"regression_max_pass_rate_drop,omitempty"`
	UseRealEngine         bool      `json:"use_real_engine,omitempty"`
	MultiEngine           bool      `json:"multi_engine,omitempty"`
	TeamID                string    `json:"team_id,omitempty"`
	LastRun               time.Time `json:"last_run,omitempty"`
}

func (s *Server) evalScheduleViewOf(sch *eval.Schedule) evalScheduleView {
	v := evalScheduleView{
		ID:                    sch.ID,
		Suite:                 sch.Suite,
		Model:                 sch.Model,
		Every:                 sch.Every.String(),
		Enabled:               sch.Enabled,
		TimeZone:              sch.TimeZone,
		MinRunsForBaseline:    sch.MinRunsForBaseline,
		RegressionMaxPassDrop: sch.RegressionMaxPassRateDrop,
		UseRealEngine:         sch.UseRealEngine,
		MultiEngine:           sch.MultiEngine,
		TeamID:                sch.TeamID,
		LastRun:               sch.LastRun,
	}
	return v
}

// handleEvalSchedules lists all schedules (GET /api/eval/schedules).
func (s *Server) handleEvalSchedules(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	views := make([]evalScheduleView, 0)
	for _, sch := range st.List() {
		views = append(views, s.evalScheduleViewOf(sch))
	}
	writeJSON(w, http.StatusOK, views)
}

// evalScheduleInput is the POST/PATCH body.
type evalScheduleInput struct {
	ID                    string   `json:"id"`
	Suite                 string   `json:"suite"`
	Model                 string   `json:"model,omitempty"`
	Every                 string   `json:"every"` // Go duration string
	Enabled               *bool    `json:"enabled"`
	TimeZone              string   `json:"time_zone,omitempty"`
	MinRunsForBaseline    *int     `json:"min_runs_for_baseline,omitempty"`
	RegressionMaxPassDrop *float64 `json:"regression_max_pass_rate_drop,omitempty"`
	MaxConcurrent         *int     `json:"max_concurrent,omitempty"`
	UseRealEngine         *bool    `json:"use_real_engine,omitempty"`
	MultiEngine           *bool    `json:"multi_engine,omitempty"`
	TeamID                *string  `json:"team_id,omitempty"`
}

// handleEvalScheduleCreate (POST /api/eval/schedules).
func (s *Server) handleEvalScheduleCreate(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	var in evalScheduleInput
	// AUD-SEC-003: bound the body before decoding, like every other handler.
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if in.ID == "" {
		writeError(w, http.StatusBadRequest, "missing schedule id")
		return
	}
	every, err := time.ParseDuration(in.Every)
	if err != nil || every <= 0 {
		writeError(w, http.StatusBadRequest, "invalid or missing 'every' duration (e.g. 1h30m)")
		return
	}
	var teamID string
	if in.TeamID != nil {
		teamID = *in.TeamID
	}
	sch := &eval.Schedule{ID: in.ID, Suite: in.Suite, Model: in.Model, Every: every, TimeZone: in.TimeZone, TeamID: teamID}
	if in.Enabled != nil {
		sch.Enabled = *in.Enabled
	} else {
		sch.Enabled = true
	}
	if in.MinRunsForBaseline != nil {
		sch.MinRunsForBaseline = *in.MinRunsForBaseline
	}
	if in.RegressionMaxPassDrop != nil {
		sch.RegressionMaxPassRateDrop = *in.RegressionMaxPassDrop
	}
	if in.MaxConcurrent != nil {
		sch.MaxConcurrent = *in.MaxConcurrent
	}
	if in.UseRealEngine != nil {
		sch.UseRealEngine = *in.UseRealEngine
	}
	if in.MultiEngine != nil {
		sch.MultiEngine = *in.MultiEngine
	}
	if err := st.Upsert(sch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid schedule: "+err.Error())
		return
	}
	if sch.TeamID != "" {
		s.auditScheduleTeam(r, "schedule.team.bind", sch.ID, sch.TeamID)
	}
	writeJSON(w, http.StatusCreated, s.evalScheduleViewOf(sch))
}

// handleEvalScheduleByID handles GET (read) and PATCH (partial update)
// of one schedule.
func (s *Server) handleEvalScheduleByID(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		sch, ok := st.Get(id)
		if !ok {
			writeError(w, http.StatusNotFound, "no such schedule")
			return
		}
		writeJSON(w, http.StatusOK, s.evalScheduleViewOf(sch))
	case http.MethodPatch:
		sch, ok := st.Get(id)
		if !ok {
			writeError(w, http.StatusNotFound, "no such schedule")
			return
		}
		var in evalScheduleInput
		// AUD-SEC-003: bound the body before decoding, like every other handler.
		r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		if in.Suite != "" {
			sch.Suite = in.Suite
		}
		if in.Model != "" {
			sch.Model = in.Model
		}
		if in.Every != "" {
			every, err := time.ParseDuration(in.Every)
			if err != nil || every <= 0 {
				writeError(w, http.StatusBadRequest, "invalid 'every' duration")
				return
			}
			sch.Every = every
		}
		if in.Enabled != nil {
			sch.Enabled = *in.Enabled
		}
		if in.TimeZone != "" {
			sch.TimeZone = in.TimeZone
		}
		if in.Model != "" {
			sch.Model = in.Model
		}
		if in.MinRunsForBaseline != nil {
			sch.MinRunsForBaseline = *in.MinRunsForBaseline
		}
		if in.RegressionMaxPassDrop != nil {
			sch.RegressionMaxPassRateDrop = *in.RegressionMaxPassDrop
		}
		if in.MaxConcurrent != nil {
			sch.MaxConcurrent = *in.MaxConcurrent
		}
		if in.UseRealEngine != nil {
			sch.UseRealEngine = *in.UseRealEngine
		}
		if in.MultiEngine != nil {
			sch.MultiEngine = *in.MultiEngine
		}
		bindChanged := in.TeamID != nil && *in.TeamID != sch.TeamID
		if in.TeamID != nil {
			// Explicit team_id (including "") clears or rebinds the binding.
			sch.TeamID = *in.TeamID
		}
		if err := st.Upsert(sch); err != nil {
			writeError(w, http.StatusBadRequest, "invalid schedule: "+err.Error())
			return
		}
		if bindChanged {
			s.auditScheduleTeam(r, "schedule.team.bind", sch.ID, sch.TeamID)
		}
		writeJSON(w, http.StatusOK, s.evalScheduleViewOf(sch))
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleEvalScheduleDelete (DELETE /api/eval/schedules/{id}).
func (s *Server) handleEvalScheduleDelete(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	if err := st.Delete(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, "delete failed: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// evalRunView is the history projection.
type evalRunView struct {
	ID               string             `json:"id"`
	ScheduleID       string             `json:"schedule_id"`
	ComparisonID     string             `json:"comparison_id,omitempty"`
	Suite            string             `json:"suite"`
	Model            string             `json:"model,omitempty"`
	StartedAt        time.Time          `json:"started_at"`
	FinishedAt       time.Time          `json:"finished_at"`
	Status           string             `json:"status"`
	PassRate         float64            `json:"pass_rate"`
	Total            int                `json:"total"`
	Passed           int                `json:"passed"`
	FailedCases      []string           `json:"failed_cases,omitempty"`
	Failures         []eval.CaseFailure `json:"failures,omitempty"`
	CaseResults      []eval.CaseResult  `json:"case_results,omitempty"`
	LatencyMs        int64              `json:"latency_ms"`
	PromptTokens     int                `json:"prompt_tokens,omitempty"`
	CompletionTokens int                `json:"completion_tokens,omitempty"`
	CostUSD          *float64           `json:"cost_usd"`
	// UnpricedModels names every model the run touched that has no
	// configured price; CostNote explains the unknown-cost case. A run
	// with any unpriced model is reported as unknown, never as $0.
	UnpricedModels []string `json:"unpriced_models,omitempty"`
	CostNote       string   `json:"cost_note,omitempty"`
	Error          string   `json:"error,omitempty"`
	IsRegression   bool     `json:"is_regression"`
}

func (s *Server) evalRunViewOf(run eval.Run) evalRunView {
	v := evalRunView{
		ID:               run.ID,
		ScheduleID:       run.ScheduleID,
		ComparisonID:     run.ComparisonID,
		Suite:            run.Suite,
		Model:            run.Model,
		StartedAt:        run.StartedAt,
		FinishedAt:       run.FinishedAt,
		Status:           run.Status,
		PassRate:         run.PassRate,
		Total:            run.Total,
		Passed:           run.Passed,
		FailedCases:      run.FailedCases,
		Failures:         run.Failures,
		CaseResults:      run.CaseResults,
		LatencyMs:        run.LatencyMs,
		PromptTokens:     run.PromptTokens,
		CompletionTokens: run.CompletionTokens,
		CostUSD:          run.CostUSD,
		Error:            run.Error,
		IsRegression:     run.IsRegression,
	}
	// Per-run cost: price each model the run touched with the operator's
	// price book. Every model must have a price for the cost to be
	// known; any unpriced model makes the total unknown (CostUSD nil)
	// and is named, so a partially-priced run is never reported as a $0
	// or a guess (the ledger's unpriced rule). A run with no usage at
	// all (0 tokens) prices to $0 — that is a real zero, not unknown.
	total := 0.0
	allPriced := true
	for model, mt := range run.ModelUsage {
		priced := false
		if s.priceBook != nil {
			if price, ok := s.priceBook.Entries[model]; ok && price.InputUSDPer1M != nil && price.OutputUSDPer1M != nil {
				total += float64(mt.PromptTokens)*(*price.InputUSDPer1M)/1e6 +
					float64(mt.CompletionTokens)*(*price.OutputUSDPer1M)/1e6
				priced = true
			}
		}
		if !priced {
			allPriced = false
			v.UnpricedModels = append(v.UnpricedModels, model)
		}
	}
	sort.Strings(v.UnpricedModels)
	switch {
	case len(run.ModelUsage) == 0:
		// No usage recorded (a failed run, or an engine that reported
		// none): a real $0, not an unknown price.
		zero := 0.0
		v.CostUSD = &zero
		v.CostNote = "no token usage recorded for this run"
	case allPriced:
		v.CostUSD = &total
	default:
		v.CostNote = "cost unknown: no configured price for " + strings.Join(v.UnpricedModels, ", ")
	}
	return v
}

// handleEvalRuns serves GET /api/eval/runs: every recorded run across
// all schedules, newest first (?limit=, default 100). The dashboard's
// Run History card reads this global feed; a per-schedule view uses the
// /{id}/history endpoint. A deleted schedule's history is preserved and
// still appears here.
func (s *Server) handleEvalRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	runs := st.History("", limit)
	views := make([]evalRunView, 0, len(runs))
	for _, rn := range runs {
		views = append(views, s.evalRunViewOf(rn))
	}
	writeJSON(w, http.StatusOK, views)
}

// handleEvalScheduleHistory (GET /api/eval/schedules/{id}/history) lists
// runs newest-first, optionally limited by ?limit=.
func (s *Server) handleEvalScheduleHistory(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	runs := st.History(r.PathValue("id"), limit)
	views := make([]evalRunView, 0, len(runs))
	for _, rn := range runs {
		views = append(views, s.evalRunViewOf(rn))
	}
	writeJSON(w, http.StatusOK, views)
}

// handleEvalScheduleTrends (GET /api/eval/schedules/{id}/trends) returns
// the schedule's pass-rate series (oldest first, ?limit= default 20) plus
// a baseline comparison. Direction is "unknown" until two completed runs
// exist — one number is a measurement, not a trend.
func (s *Server) handleEvalScheduleTrends(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	id := r.PathValue("id")
	if _, ok := st.Get(id); !ok {
		writeError(w, http.StatusNotFound, "no such schedule")
		return
	}
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, st.PassRateTrend(id, limit))
}

// handleEvalScheduleRunNow serves POST /api/eval/schedules/{id}/run-now:
// execute one schedule once, immediately, through the Server's
// scheduler and return the recorded run. This is a REAL evaluation run
// (the same the loop performs) — it writes history and can flag a
// regression — not a dry run. A missing schedule answers 404; a server
// with no running scheduler answers 503 rather than pretending it ran.
func (s *Server) handleEvalScheduleRunNow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if _, err := s.ensureEvalStore(); err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	st := s.evalStateInit()
	st.mu.Lock()
	sched := st.scheduler
	st.mu.Unlock()
	if sched == nil {
		writeError(w, http.StatusServiceUnavailable, "eval scheduler unavailable")
		return
	}
	run, ok := sched.RunNowSync(r.Context(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such schedule")
		return
	}
	writeJSON(w, http.StatusOK, s.evalRunViewOf(*run))
}

// handleEvalScheduleRun starts one evaluation for a schedule immediately
// (POST /api/eval/schedules/{id}/run) and returns the run id. It refuses
// honestly with 409 when a run for that schedule is already in flight and
// 404 for an unknown id — an operator is never told work was queued when
// it was not.
func (s *Server) handleEvalScheduleRun(w http.ResponseWriter, r *http.Request) {
	st := s.evalStateInit()
	st.mu.Lock()
	sch := st.scheduler
	st.mu.Unlock()
	if sch == nil {
		writeError(w, http.StatusServiceUnavailable, "eval scheduler is not running")
		return
	}
	id := r.PathValue("id")
	runID, err := sch.RunNow(id)
	switch {
	case errors.Is(err, eval.ErrScheduleNotFound):
		writeError(w, http.StatusNotFound, "no such schedule")
		return
	case errors.Is(err, eval.ErrRunInFlight):
		writeError(w, http.StatusConflict, "a run for this schedule is already in flight")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"schedule_id": id,
		"run_id":      runID,
		"status":      "started",
	})
}

// registerEvalRoutes wires the P3-B evaluation API. guard rows already
// exist, so register() will not panic on a missing classification.
func (s *Server) registerEvalRoutes(mux *http.ServeMux) {
	s.register(mux, "GET", "/api/eval/schedules", s.handleEvalSchedules)
	s.register(mux, "GET", "/api/eval/runs", s.handleEvalRuns)
	s.register(mux, "POST", "/api/eval/schedules", s.handleEvalScheduleCreate)
	s.register(mux, "GET", "/api/eval/schedules/{id}", s.handleEvalScheduleByID)
	s.register(mux, "PATCH", "/api/eval/schedules/{id}", s.handleEvalScheduleByID)
	s.register(mux, "DELETE", "/api/eval/schedules/{id}", s.handleEvalScheduleDelete)
	s.register(mux, "GET", "/api/eval/schedules/{id}/history", s.handleEvalScheduleHistory)
	s.register(mux, "GET", "/api/eval/schedules/{id}/trends", s.handleEvalScheduleTrends)
	s.register(mux, "POST", "/api/eval/schedules/{id}/run-now", s.handleEvalScheduleRunNow)

	// A12-S3: named suites, model comparison/scorecards, per-model and
	// cost trends. Reads are MANAGEMENT; anything that rewrites a suite,
	// spends provider credits or creates a comparison is admin-scoped.
	s.register(mux, "GET", "/api/eval/suites", s.handleEvalSuites)
	s.register(mux, "POST", "/api/eval/suites/{id}", s.handleEvalSuiteCreate)
	s.register(mux, "GET", "/api/eval/suites/{id}", s.handleEvalSuiteByID)
	s.register(mux, "PATCH", "/api/eval/suites/{id}", s.handleEvalSuiteByID)
	s.register(mux, "DELETE", "/api/eval/suites/{id}", s.handleEvalSuiteByID)
	s.register(mux, "GET", "/api/eval/comparisons", s.handleEvalComparisons)
	s.register(mux, "POST", "/api/eval/comparisons", s.handleEvalComparisonCreate)
	s.register(mux, "GET", "/api/eval/comparisons/{id}", s.handleEvalComparisonByID)
	s.register(mux, "GET", "/api/eval/scorecard", s.handleEvalScorecard)
	s.register(mux, "GET", "/api/eval/compare/providers", s.handleEvalProviderCompare)
	s.register(mux, "GET", "/api/eval/trends/models", s.handleEvalModelTrends)
	s.register(mux, "GET", "/api/eval/trends/cost", s.handleEvalCostTrend)
	s.register(mux, "POST", "/api/eval/schedules/{id}/run", s.handleEvalScheduleRun)
}

// Per-provider comparison (G45).
//
// The harness could already run ONE suite against ONE engine (a schedule
// run) or one suite against several MODELS (a comparison). Neither answers
// "how did each connected PROVIDER do on the same suite": a single
// schedule run evaluates one engine, and a model comparison keys on the
// model, not on the provider that served it. A MultiEngineRun closes that
// gap: it runs one named suite ONCE PER (provider, model) leg — each leg a
// real Run built through the same buildRun the scheduler uses — so one
// score per (provider, model, suite) triple lands in the same store the
// per-model Scorecard reads. A provider's pass rate is then DERIVED from
// those real runs, never fabricated.
//
// Empty is empty: a suite with no multi-engine run returns no rows, and
// the honest answer is "no multi-engine run recorded yet" — never a
// zero-filled table, because 0% and "not measured" are different claims.
package eval

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// MultiEngineRunStatus values.
const (
	MultiEnginePending   = "pending"
	MultiEngineRunning   = "running"
	MultiEngineCompleted = "completed"
	MultiEngineFailed    = "failed"
)

// MultiEngineLeg is one (provider, model) pair a multi-engine run
// evaluates. Provider is the configured provider id; Model is the model
// the suite runs against through that provider.
type MultiEngineLeg struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// MultiEngineRun is one named suite run once per listed (provider, model)
// pair in a single run. Every leg is a real Run (Run.MultiEngineRunID ties
// it to this run; Run.Provider names the provider), so the per-provider
// view is derived from run history, never from a stored summary.
type MultiEngineRun struct {
	ID string `json:"id"`
	// ScheduleID is the schedule that requested this run, when one did
	// ("" for an operator-created run). Leg runs carry it too, so a
	// schedule's history and run-now polling stay coherent.
	ScheduleID string `json:"schedule_id,omitempty"`
	// Suite is the suite every leg runs.
	Suite string `json:"suite"`
	// Legs are the (provider, model) pairs evaluated, in request order.
	Legs []MultiEngineLeg `json:"legs"`
	// Status is pending until the run is requested, running while legs
	// execute, completed when at least one leg finished, failed when
	// every leg failed (or there was no leg to run at all).
	Status string `json:"status"`
	// RunIDs are the leg run ids, in Legs order, as they complete.
	RunIDs     []string  `json:"run_ids,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	// Error names why the run failed.
	Error string `json:"error,omitempty"`
}

// ErrMultiEngineNoLegs is returned for a multi-engine run with no
// (provider, model) leg: there is nothing to evaluate.
var ErrMultiEngineNoLegs = errors.New("eval: a multi-engine run needs at least one provider/model leg")

// CreateMultiEngineRun validates and stores a multi-engine run request
// (status running) and returns it. The caller then drives it with
// RunMultiEngine. Every connector of a leg must be non-empty; duplicate
// (provider, model) pairs are collapsed.
func (s *Store) CreateMultiEngineRun(suite string, legs []MultiEngineLeg, suiteKnown bool) (*MultiEngineRun, error) {
	return s.createMultiEngineRun("", suite, legs, suiteKnown)
}

// createMultiEngineRun is the schedule-aware core of CreateMultiEngineRun:
// scheduleID ("" for an operator-created run) is stamped on the run and,
// through RunMultiEngine, on every leg run.
func (s *Store) createMultiEngineRun(scheduleID, suite string, legs []MultiEngineLeg, suiteKnown bool) (*MultiEngineRun, error) {
	if !suiteKnown {
		return nil, fmt.Errorf("eval: unknown suite %q", suite)
	}
	dedup := make([]MultiEngineLeg, 0, len(legs))
	seen := map[MultiEngineLeg]bool{}
	for _, l := range legs {
		if l.Provider == "" || l.Model == "" || seen[l] {
			continue
		}
		seen[l] = true
		dedup = append(dedup, l)
	}
	if len(dedup) == 0 {
		return nil, ErrMultiEngineNoLegs
	}
	s.mu.Lock()
	s.nextMultiEngine++
	mer := &MultiEngineRun{
		ID:         fmt.Sprintf("mer-%d", s.nextMultiEngine),
		ScheduleID: scheduleID,
		Suite:      suite,
		Legs:       dedup,
		Status:     MultiEnginePending,
		StartedAt:  time.Now().UTC(),
	}
	if s.multiEngines == nil {
		s.multiEngines = map[string]*MultiEngineRun{}
	}
	s.multiEngines[mer.ID] = mer
	s.mu.Unlock()
	if err := s.persist(); err != nil {
		return nil, err
	}
	c := *mer
	c.Legs = append([]MultiEngineLeg(nil), mer.Legs...)
	return &c, nil
}

// recordFailedMultiEngineRun stores a multi-engine run that could not run
// — an unknown suite, or no connected provider to evaluate — so the
// failure is visible data with a named error, never an empty pass. It
// persists under the same store the successful runs land in.
func (s *Store) recordFailedMultiEngineRun(scheduleID, suite, msg string) *MultiEngineRun {
	s.mu.Lock()
	s.nextMultiEngine++
	mer := &MultiEngineRun{
		ID:         fmt.Sprintf("mer-%d", s.nextMultiEngine),
		ScheduleID: scheduleID,
		Suite:      suite,
		Legs:       []MultiEngineLeg{},
		Status:     MultiEngineFailed,
		StartedAt:  time.Now().UTC(),
		FinishedAt: time.Now().UTC(),
		Error:      msg,
	}
	if s.multiEngines == nil {
		s.multiEngines = map[string]*MultiEngineRun{}
	}
	s.multiEngines[mer.ID] = mer
	s.mu.Unlock()
	_ = s.persist()
	c := *mer
	return &c
}

// GetMultiEngineRun returns a stored multi-engine run by id.
func (s *Store) GetMultiEngineRun(id string) (*MultiEngineRun, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mer, ok := s.multiEngines[id]
	if !ok || mer == nil {
		return nil, false
	}
	c := *mer
	c.Legs = append([]MultiEngineLeg(nil), mer.Legs...)
	c.RunIDs = append([]string(nil), mer.RunIDs...)
	return &c, true
}

// ListMultiEngineRuns returns stored multi-engine runs, newest first,
// optionally filtered to one suite ("" = every suite), bounded by limit.
func (s *Store) ListMultiEngineRuns(suite string, limit int) []MultiEngineRun {
	s.mu.Lock()
	out := make([]MultiEngineRun, 0, len(s.multiEngines))
	for _, mer := range s.multiEngines {
		if mer == nil || (suite != "" && mer.Suite != suite) {
			continue
		}
		c := *mer
		c.Legs = append([]MultiEngineLeg(nil), mer.Legs...)
		c.RunIDs = append([]string(nil), mer.RunIDs...)
		out = append(out, c)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// LatestMultiEngineRun returns the newest stored multi-engine run for a
// suite ("" = any suite). ok is false when none exists.
func (s *Store) LatestMultiEngineRun(suite string) (*MultiEngineRun, bool) {
	list := s.ListMultiEngineRuns(suite, 1)
	if len(list) == 0 {
		return nil, false
	}
	return &list[0], true
}

// updateMultiEngine applies fn to the stored run and persists.
func (s *Store) updateMultiEngine(id string, fn func(*MultiEngineRun)) error {
	s.mu.Lock()
	mer, ok := s.multiEngines[id]
	if ok && mer != nil {
		fn(mer)
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("eval: no such multi-engine run %q", id)
	}
	return s.persist()
}

// RunMultiEngine runs every leg of a multi-engine run synchronously: the
// suite against each (provider, model) leg, one after another, recording a
// real run per leg through buildRun (the single scoring path). It returns
// the completed run. Run.MultiEngineRunID and Run.Provider are stamped on
// each leg so the per-provider view can be derived from run history alone.
//
// engFor, when non-nil, supplies the engine for a leg (a provider-pinned
// engine); a nil engine falls back to s.NewEngine, or the local mock when
// none is installed. A leg that resolves to no cases is recorded as a
// failed run and the run still completes (the failure is data). A run
// whose every leg failed is marked failed.
func (s *Scheduler) RunMultiEngine(ctx context.Context, mer *MultiEngineRun, engFor func(MultiEngineLeg) Engine) *MultiEngineRun {
	if mer == nil || s.Store == nil {
		return mer
	}
	cases, known := s.Store.SuiteCases(mer.Suite)
	failedLegs := 0
	runIDs := make([]string, 0, len(mer.Legs))
	for _, leg := range mer.Legs {
		eng := Engine(nil)
		if engFor != nil {
			eng = engFor(leg)
		}
		if eng == nil {
			if s.NewEngine != nil {
				eng = s.NewEngine()
			} else {
				eng = localMockEngine{}
			}
		}
		run := buildRun(ctx, eng, cases, known, runSpec{
			ScheduleID:       mer.ScheduleID,
			MultiEngineRunID: mer.ID,
			Suite:            mer.Suite,
			Model:            leg.Model,
			Provider:         leg.Provider,
		})
		run.CostUSD = s.Store.priceRun(leg.Model, run.PromptTokens, run.CompletionTokens)
		if run.Status == "failed" {
			failedLegs++
		}
		if _, err := s.Store.AddRun(run); err != nil && s.Logf != nil {
			s.Logf("eval: could not persist multi-engine leg %s/%s: %v", leg.Provider, leg.Model, err)
		}
		runIDs = append(runIDs, run.ID)
	}
	status := MultiEngineCompleted
	if failedLegs == len(mer.Legs) {
		status = MultiEngineFailed
	}
	_ = s.Store.updateMultiEngine(mer.ID, func(m *MultiEngineRun) {
		m.Status = status
		m.RunIDs = runIDs
		m.FinishedAt = time.Now().UTC()
		if status == MultiEngineFailed {
			m.Error = "eval: every leg failed"
		}
	})
	if got, ok := s.Store.GetMultiEngineRun(mer.ID); ok {
		return got
	}
	return mer
}

// ProviderScore is one provider's aggregate over its legs of a
// multi-engine run. A pointer field is nil when the value was not
// measured, which is different from a measured zero.
type ProviderScore struct {
	Provider string `json:"provider"`
	// Runs is how many legs of this provider contributed.
	Runs int `json:"runs"`
	// CompletedRuns is how many of those legs actually scored (had cases
	// and produced a strategy verdict). Only scored legs contribute to
	// PassRate.
	CompletedRuns int `json:"completed_runs"`
	// PassRate is the mean pass rate over the provider's scored legs;
	// nil when none scored (no data, not 0%).
	PassRate *float64 `json:"pass_rate"`
	// TotalCases / PassedCases are the summed case counts across the
	// provider's legs — the raw tallies behind PassRate.
	TotalCases  int `json:"total_cases"`
	PassedCases int `json:"passed_cases"`
	// Models are the models this provider ran, in leg order.
	Models []string `json:"models"`
	// RunIDs are the leg run ids for this provider, in leg order.
	RunIDs []string `json:"run_ids"`
}

// ProviderComparison is the derived per-provider view over ONE
// multi-engine run: per-provider pass rates and case counts, and the
// per-model rows (reused from the Scorecard) for the same legs. Runs is
// how many leg runs the view is built from; 0 means there is no
// multi-engine run to report — Providers and Models are empty, never
// zero-filled.
type ProviderComparison struct {
	Suite string `json:"suite"`
	// MultiEngineRunID is the run the view is derived from ("" when none).
	MultiEngineRunID string `json:"multi_engine_run_id,omitempty"`
	// Status is the multi-engine run's status ("" when none).
	Status string `json:"status,omitempty"`
	// Runs is how many leg runs the view is built from. 0 = no data.
	Runs int `json:"runs"`
	// Providers are the per-provider aggregates, in leg order.
	Providers []ProviderScore `json:"providers"`
	// Models are the per-model aggregates over the same legs, reusing
	// the Scorecard's per-model shape.
	Models []ModelScore `json:"models"`
	// Cases is the suite's case ids in order, so a client can render a
	// stable column set.
	Cases []string `json:"cases"`
}

// ProviderComparison builds the derived per-provider view for one
// multi-engine run: the run named by runID, else the newest run of the
// given suite ("" = any suite). With no such run it returns an empty view
// (Runs 0, empty slices), the honest "no multi-engine run recorded yet".
func (s *Store) ProviderComparison(suite, runID string) ProviderComparison {
	out := ProviderComparison{
		Suite:     suite,
		Providers: []ProviderScore{},
		Models:    []ModelScore{},
		Cases:     []string{},
	}
	var mer *MultiEngineRun
	if runID != "" {
		if got, ok := s.GetMultiEngineRun(runID); ok {
			mer = got
		}
	} else if got, ok := s.LatestMultiEngineRun(suite); ok {
		mer = got
	}
	if mer == nil {
		return out
	}
	// The leg runs, in the run's leg order, looked up by the recorded
	// run id so the view follows the real runs even if the store's slice
	// order changes. A leg whose run is missing is skipped: it is not
	// recorded, so it is not measured.
	byID := map[string]Run{}
	for _, r := range s.allRuns() {
		if r.MultiEngineRunID == mer.ID {
			byID[r.ID] = r
		}
	}
	legRuns := make([]Run, 0, len(mer.RunIDs))
	for _, id := range mer.RunIDs {
		if r, ok := byID[id]; ok {
			legRuns = append(legRuns, r)
		}
	}
	out.MultiEngineRunID = mer.ID
	out.Status = mer.Status
	out.Runs = len(legRuns)

	// Per-provider aggregates, in the order providers first appear in
	// the leg runs (a MultiEngineRun's legs are stored in request order).
	order := []string{}
	byProvider := map[string]*ProviderScore{}
	for _, r := range legRuns {
		ps := byProvider[r.Provider]
		if ps == nil {
			ps = &ProviderScore{Provider: r.Provider, Models: []string{}, RunIDs: []string{}}
			byProvider[r.Provider] = ps
			order = append(order, r.Provider)
		}
		ps.Runs++
		ps.RunIDs = append(ps.RunIDs, r.ID)
		if r.Model != "" {
			ps.Models = append(ps.Models, r.Model)
		}
		ps.TotalCases += r.Total
		ps.PassedCases += r.Passed
		if r.Scored && r.Total > 0 {
			ps.CompletedRuns++
		}
	}
	for _, p := range order {
		ps := byProvider[p]
		if ps.CompletedRuns > 0 {
			sum := 0.0
			for _, r := range legRuns {
				if r.Provider == p && r.Scored && r.Total > 0 {
					sum += r.PassRate
				}
			}
			pr := sum / float64(ps.CompletedRuns)
			ps.PassRate = &pr
		}
		out.Providers = append(out.Providers, *ps)
	}
	// Per-model rows reuse the Scorecard's own builder over the same
	// legs, so a model's pass rate is computed by the identical rule the
	// per-model scorecard uses.
	card := scorecardFromRuns(mer.Suite, "", legRuns)
	out.Models = card.Models
	out.Cases = card.Cases
	return out
}

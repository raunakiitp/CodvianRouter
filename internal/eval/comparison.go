// Model comparison and scorecards (A12-S3, GAP 3).
//
// A comparison runs ONE suite against two or more models and keeps each
// leg as a real Run (Run.ComparisonID ties it to the comparison). The
// scorecard is DERIVED from those runs — never from a separate scoring
// path, never from a stored summary — so a number on a scorecard is
// always the result of the same buildRun the scheduler uses.
//
// Empty is empty: a comparison with no runs yet (or a suite with no runs
// at all) returns Models: [] and Runs: 0. It never returns a zero-filled
// table, because "0%" and "no data" are different claims. PassRate,
// AvgLatencyMs and CostUSD are pointers for the same reason: nil means
// "not measured".
package eval

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// ComparisonStatus values.
const (
	ComparisonPending   = "pending"
	ComparisonRunning   = "running"
	ComparisonCompleted = "completed"
	ComparisonFailed    = "failed"
)

// Comparison is a stored request to run one suite against several models.
type Comparison struct {
	ID string `json:"id"`
	// Name is an operator label (optional).
	Name string `json:"name,omitempty"`
	// Suite is the suite every leg runs.
	Suite string `json:"suite"`
	// Models are the models compared, in request order.
	Models []string `json:"models"`
	// Status is pending until the run is requested, running while legs
	// execute, completed when every leg finished, failed when every leg
	// failed.
	Status string `json:"status"`
	// RunIDs are the leg runs, in Models order, as they complete.
	RunIDs     []string  `json:"run_ids,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	// Error names why a comparison failed.
	Error string `json:"error,omitempty"`
}

// ErrComparisonEmptyModels is returned for a comparison with fewer than
// two models: comparing one model to itself is not a comparison.
var ErrComparisonEmptyModels = errors.New("eval: a comparison needs at least two models")

// CreateComparison validates and stores a comparison request (status
// running) and returns it. The caller then drives it with RunComparison.
func (s *Store) CreateComparison(name, suite string, models []string, suiteKnown bool) (*Comparison, error) {
	if !suiteKnown {
		return nil, fmt.Errorf("eval: unknown suite %q", suite)
	}
	dedup := make([]string, 0, len(models))
	seen := map[string]bool{}
	for _, m := range models {
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		dedup = append(dedup, m)
	}
	if len(dedup) < 2 {
		return nil, ErrComparisonEmptyModels
	}
	s.mu.Lock()
	s.nextCompare++
	cmp := &Comparison{
		ID:        fmt.Sprintf("cmp-%d", s.nextCompare),
		Name:      name,
		Suite:     suite,
		Models:    dedup,
		Status:    ComparisonPending,
		StartedAt: time.Now().UTC(),
	}
	if s.comparisons == nil {
		s.comparisons = map[string]*Comparison{}
	}
	s.comparisons[cmp.ID] = cmp
	s.mu.Unlock()
	if err := s.persist(); err != nil {
		return nil, err
	}
	c := *cmp
	c.Models = append([]string(nil), cmp.Models...)
	return &c, nil
}

// GetComparison returns a stored comparison by id.
func (s *Store) GetComparison(id string) (*Comparison, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.comparisons[id]
	if !ok || c == nil {
		return nil, false
	}
	cp := *c
	cp.Models = append([]string(nil), c.Models...)
	cp.RunIDs = append([]string(nil), c.RunIDs...)
	return &cp, true
}

// ListComparisons returns stored comparisons, newest first.
func (s *Store) ListComparisons(limit int) []Comparison {
	s.mu.Lock()
	out := make([]Comparison, 0, len(s.comparisons))
	for _, c := range s.comparisons {
		if c == nil {
			continue
		}
		cp := *c
		cp.Models = append([]string(nil), c.Models...)
		cp.RunIDs = append([]string(nil), c.RunIDs...)
		out = append(out, cp)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// updateComparison applies fn to the stored comparison and persists.
func (s *Store) updateComparison(id string, fn func(*Comparison)) error {
	s.mu.Lock()
	c, ok := s.comparisons[id]
	if ok && c != nil {
		fn(c)
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("eval: no such comparison %q", id)
	}
	return s.persist()
}

// RunComparison runs every leg of a comparison synchronously: the suite
// against each model, one leg after another, recording a real run per
// model. It returns the completed comparison.
//
// A leg that resolves to no cases is recorded as a failed run and the
// comparison still completes (the failure is data, visible on the
// scorecard). A comparison whose every leg failed is marked failed.
func (s *Scheduler) RunComparison(ctx context.Context, cmp *Comparison) *Comparison {
	if cmp == nil || s.Store == nil {
		return cmp
	}
	cases, known := s.Store.SuiteCases(cmp.Suite)
	eng := s.NewEngine
	if eng == nil {
		eng = func() Engine { return localMockEngine{} }
	}
	failedLegs := 0
	runIDs := make([]string, 0, len(cmp.Models))
	for _, model := range cmp.Models {
		run := buildRun(ctx, eng(), cases, known, runSpec{
			ComparisonID: cmp.ID,
			Suite:        cmp.Suite,
			Model:        model,
		})
		run.CostUSD = s.Store.priceRun(model, run.PromptTokens, run.CompletionTokens)
		if run.Status == "failed" {
			failedLegs++
		}
		if _, err := s.Store.AddRun(run); err != nil && s.Logf != nil {
			s.Logf("eval: could not persist comparison leg %q: %v", model, err)
		}
		runIDs = append(runIDs, run.ID)
	}
	status := ComparisonCompleted
	if failedLegs == len(cmp.Models) {
		status = ComparisonFailed
	}
	_ = s.Store.updateComparison(cmp.ID, func(c *Comparison) {
		c.Status = status
		c.RunIDs = runIDs
		c.FinishedAt = time.Now().UTC()
		if status == ComparisonFailed {
			c.Error = "eval: every leg failed"
		}
	})
	if got, ok := s.Store.GetComparison(cmp.ID); ok {
		return got
	}
	return cmp
}

// ModelScore is one model's aggregate over that model's runs in a suite.
// Every measured field is a pointer: nil means "not measured", which is
// different from a measured zero.
type ModelScore struct {
	Model string `json:"model"`
	// Runs is how many runs of this model contributed. 0 means the model
	// has no runs — the other fields are nil, never 0.
	Runs int `json:"runs"`
	// CompletedRuns is how many of those runs completed (had cases and at
	// least one pass). Only completed runs contribute to PassRate.
	CompletedRuns int `json:"completed_runs"`
	// PassRate is the mean pass rate over completed runs.
	PassRate *float64 `json:"pass_rate"`
	// AvgLatencyMs is the mean wall-clock run latency over all runs.
	AvgLatencyMs *int64 `json:"avg_latency_ms"`
	// CostUSD is the summed priced cost of runs whose price is known;
	// nil when no contributing run was priced (unknown, not free).
	CostUSD *float64 `json:"cost_usd"`
	// UnpricedRuns counts runs excluded from CostUSD because the model's
	// price is unknown. A scorecard says so rather than reporting $0.
	UnpricedRuns int `json:"unpriced_runs"`
}

// CaseScore is one case's outcome for one model across that model's runs
// in the suite. Passes/Failures are counts over all runs of that model;
// AvgLatencyMs is the mean per-case latency when any run measured it.
type CaseScore struct {
	CaseID       string `json:"case_id"`
	Strategy     string `json:"strategy"`
	Passes       int    `json:"passes"`
	Failures     int    `json:"failures"`
	AvgLatencyMs *int64 `json:"avg_latency_ms"`
}

// ModelCaseTable is one model's per-case row set.
type ModelCaseTable struct {
	Model string      `json:"model"`
	Cases []CaseScore `json:"cases"`
}

// Scorecard is a per-model comparison over real runs of one suite.
type Scorecard struct {
	Suite string `json:"suite"`
	// ComparisonID is set when the scorecard is scoped to one comparison.
	ComparisonID string `json:"comparison_id,omitempty"`
	// Runs is how many runs the scorecard is built from. 0 means there
	// is no data: Models and CaseTable are empty, never zero-filled.
	Runs int `json:"runs"`
	// Models are the per-model aggregates, in the order first seen.
	Models []ModelScore `json:"models"`
	// CaseTable is the per-model, per-case breakdown.
	CaseTable []ModelCaseTable `json:"case_table"`
	// Cases is the suite's case ids in order, so a client can render a
	// stable column set.
	Cases []string `json:"cases"`
}

// Scorecard builds a scorecard for a suite from real run history,
// optionally scoped to one comparison. A run with no cases (a failed,
// unknown-suite run) is counted in Runs but never in a pass rate.
func (s *Store) Scorecard(suite, comparisonID string) Scorecard {
	return scorecardFromRuns(suite, comparisonID, s.allRuns())
}

// scorecardFromRuns is the single scorecard derivation, over an explicit
// run slice. Store.Scorecard is the per-model entry point (it passes the
// store's full history); the A/B compare reuses the SAME derivation for
// each configuration's slice, so a delta table is computed by exactly the
// scoring rule every other scorecard uses — never a second, looser one.
func scorecardFromRuns(suite, comparisonID string, runs []Run) Scorecard {
	card := Scorecard{
		Suite:        suite,
		ComparisonID: comparisonID,
		Models:       []ModelScore{},
		CaseTable:    []ModelCaseTable{},
		Cases:        []string{},
	}
	cases := map[string]string{} // case id -> strategy seen
	order := []string{}
	type caseAcc struct {
		passes, failures int
		latencySum       int64
		latencyN         int64
		strategy         string
	}
	type acc struct {
		runs, completed      int
		passSum              float64
		latencySum, latencyN int64
		costSum              float64
		costRuns, unpriced   int
		cases                map[string]*caseAcc
	}
	models := map[string]*acc{}
	modelOrder := []string{}
	for _, r := range runs {
		if suite != "" && r.Suite != suite {
			continue
		}
		if comparisonID != "" && r.ComparisonID != comparisonID {
			continue
		}
		model := r.Model
		if model == "" {
			// A run with no run-level model was scored against each
			// case's own model; it cannot be attributed to one model,
			// so it is counted under "case-model" and carries no
			// cost. Reporting it is honest; dropping it would hide
			// runs from the run count.
			model = "(per-case model)"
		}
		a := models[model]
		if a == nil {
			a = &acc{cases: map[string]*caseAcc{}}
			models[model] = a
			modelOrder = append(modelOrder, model)
		}
		a.runs++
		a.latencySum += r.LatencyMs
		a.latencyN++
		card.Runs++
		// A pass rate exists only for a run that actually scored its
		// cases: "ran and every case failed" is a measured 0%, while
		// "could not score anything" is no data at all.
		if r.Scored && r.Total > 0 {
			a.completed++
			a.passSum += r.PassRate
		}
		if r.CostUSD != nil {
			a.costSum += *r.CostUSD
			a.costRuns++
		} else if r.PromptTokens > 0 || r.CompletionTokens > 0 {
			a.unpriced++
		}
		for _, cr := range r.CaseResults {
			ca := a.cases[cr.CaseID]
			if ca == nil {
				ca = &caseAcc{}
				a.cases[cr.CaseID] = ca
			}
			if cr.Strategy != "" {
				ca.strategy = cr.Strategy
			}
			if _, ok := cases[cr.CaseID]; !ok {
				cases[cr.CaseID] = cr.Strategy
				order = append(order, cr.CaseID)
			}
			if cr.OK {
				ca.passes++
			} else {
				ca.failures++
			}
			if cr.LatencyMs > 0 {
				ca.latencySum += cr.LatencyMs
				ca.latencyN++
			}
		}
	}
	card.Cases = order
	for _, m := range modelOrder {
		a := models[m]
		ms := ModelScore{Model: m, Runs: a.runs, CompletedRuns: a.completed, UnpricedRuns: a.unpriced}
		if a.completed > 0 {
			pr := a.passSum / float64(a.completed)
			ms.PassRate = &pr
		}
		if a.latencyN > 0 {
			avg := a.latencySum / a.latencyN
			ms.AvgLatencyMs = &avg
		}
		if a.costRuns > 0 {
			c := a.costSum
			ms.CostUSD = &c
		}
		card.Models = append(card.Models, ms)
		table := ModelCaseTable{Model: m, Cases: make([]CaseScore, 0, len(order))}
		for _, cid := range order {
			cs := CaseScore{CaseID: cid}
			if ca, ok := a.cases[cid]; ok {
				cs.Passes = ca.passes
				cs.Failures = ca.failures
				cs.Strategy = ca.strategy
				if ca.latencyN > 0 {
					avg := ca.latencySum / ca.latencyN
					cs.AvgLatencyMs = &avg
				}
			}
			table.Cases = append(table.Cases, cs)
		}
		card.CaseTable = append(card.CaseTable, table)
	}
	return card
}

// allRuns returns a copy of every run, oldest first.
func (s *Store) allRuns() []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, len(s.runs))
	copy(out, s.runs)
	return out
}

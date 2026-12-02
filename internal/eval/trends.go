// Per-model and cost-over-time trends (A12-S3, GAP 4).
//
// PassRateTrend already existed but answered only "how is THIS schedule's
// pass rate moving". Two questions an operator actually asks were
// unanswerable from real history:
//
//  1. how is each MODEL's pass rate moving (per-model trend), and
//  2. what is this suite costing over time (cost over time)?
//
// Both are derived from the same persisted runs the scheduler writes, so
// a trend point is a real measurement or it is absent. A model with no
// completed run has no point and no rate — nil, never 0, because a 0%
// trend line for a model nobody ran is a lie. A cost point exists only
// for a run whose price was known; unpriced runs are counted, not priced.
package eval

import (
	"sort"
	"time"
)

// ModelTrendPoint is one model's pass rate from one completed run.
type ModelTrendPoint struct {
	RunID     string    `json:"run_id"`
	Suite     string    `json:"suite"`
	StartedAt time.Time `json:"started_at"`
	PassRate  float64   `json:"pass_rate"`
	Total     int       `json:"total"`
	Passed    int       `json:"passed"`
	LatencyMs int64     `json:"latency_ms"`
	CostUSD   *float64  `json:"cost_usd"`
}

// ModelTrend is one model's pass-rate series over real completed runs.
// Points are chronological (oldest first) and bounded by limit. Direction
// is "unknown" with fewer than two completed points; LatestPassRate and
// BaselinePassRate follow the same rule as Trend. A model with no
// completed runs returns Points: [] and a nil LatestPassRate.
type ModelTrend struct {
	Model            string            `json:"model"`
	Suite            string            `json:"suite,omitempty"`
	Points           []ModelTrendPoint `json:"points"`
	LatestPassRate   *float64          `json:"latest_pass_rate"`
	BaselinePassRate *float64          `json:"baseline_pass_rate"`
	Delta            *float64          `json:"delta"`
	Direction        string            `json:"direction"`
	CompletedRuns    int               `json:"completed_runs"`
}

// ModelTrends returns one ModelTrend per model that has at least one
// completed run for the suite ("" = every suite), sorted by model name.
// A model with runs but no completed run is reported too, with an empty
// series and a nil rate — the absence is the measurement.
func (s *Store) ModelTrends(suite string, limit int) []ModelTrend {
	runs := s.allRuns()
	// Group completed runs per model, chronological.
	byModel := map[string][]Run{}
	models := map[string]bool{}
	for _, r := range runs {
		if suite != "" && r.Suite != suite {
			continue
		}
		model := r.Model
		if model == "" {
			model = "(per-case model)"
		}
		models[model] = true
		if r.Scored && r.Total > 0 {
			byModel[model] = append(byModel[model], r)
		}
	}
	out := make([]ModelTrend, 0, len(models))
	for model := range models {
		completed := byModel[model]
		sort.Slice(completed, func(i, j int) bool { return completed[i].StartedAt.Before(completed[j].StartedAt) })
		if limit > 0 && len(completed) > limit {
			completed = completed[len(completed)-limit:]
		}
		mt := ModelTrend{Model: model, Suite: suite, Points: make([]ModelTrendPoint, 0, len(completed)), Direction: "unknown"}
		for _, r := range completed {
			mt.Points = append(mt.Points, ModelTrendPoint{
				RunID:     r.ID,
				Suite:     r.Suite,
				StartedAt: r.StartedAt,
				PassRate:  r.PassRate,
				Total:     r.Total,
				Passed:    r.Passed,
				LatencyMs: r.LatencyMs,
				CostUSD:   r.CostUSD,
			})
		}
		mt.CompletedRuns = len(completed)
		if len(completed) == 0 {
			out = append(out, mt)
			continue
		}
		latest := completed[len(completed)-1].PassRate
		mt.LatestPassRate = &latest
		if len(completed) < 2 {
			out = append(out, mt)
			continue
		}
		sum := 0.0
		for _, r := range completed[:len(completed)-1] {
			sum += r.PassRate
		}
		baseline := sum / float64(len(completed)-1)
		delta := latest - baseline
		mt.BaselinePassRate = &baseline
		mt.Delta = &delta
		switch {
		case delta > 0:
			mt.Direction = "up"
		case delta < 0:
			mt.Direction = "down"
		default:
			mt.Direction = "flat"
		}
		out = append(out, mt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}

// CostTrendPoint is one run's priced cost over time.
type CostTrendPoint struct {
	RunID            string    `json:"run_id"`
	ScheduleID       string    `json:"schedule_id,omitempty"`
	Model            string    `json:"model,omitempty"`
	Suite            string    `json:"suite"`
	StartedAt        time.Time `json:"started_at"`
	CostUSD          float64   `json:"cost_usd"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
}

// CostTrend is a suite's (or schedule's) cost over time, oldest first.
// Points hold ONLY runs whose price was known: pricing a run from a
// missing price would invent money. UnpricedRuns counts the runs left
// out, so the trend is never silently narrower than the history.
// TotalCostUSD is the sum of the points — nil, not 0, when there are no
// priced runs.
type CostTrend struct {
	Suite        string           `json:"suite"`
	ScheduleID   string           `json:"schedule_id,omitempty"`
	Points       []CostTrendPoint `json:"points"`
	UnpricedRuns int              `json:"unpriced_runs"`
	TotalCostUSD *float64         `json:"total_cost_usd"`
	// CostPerRunUSD is TotalCostUSD / len(Points) — the mean priced cost
	// of one run. nil when no run was priced.
	CostPerRunUSD *float64 `json:"cost_per_run_usd"`
}

// CostOverTime returns the priced-cost series for a suite (or, when
// scheduleID is non-empty, that schedule only), oldest first, bounded by
// limit. A run whose model price is unknown is excluded from the series
// and counted in UnpricedRuns.
func (s *Store) CostOverTime(suite, scheduleID string, limit int) CostTrend {
	runs := s.allRuns()
	ct := CostTrend{Suite: suite, ScheduleID: scheduleID, Points: make([]CostTrendPoint, 0)}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartedAt.Before(runs[j].StartedAt) })
	total := 0.0
	for _, r := range runs {
		if suite != "" && r.Suite != suite {
			continue
		}
		if scheduleID != "" && r.ScheduleID != scheduleID {
			continue
		}
		if r.CostUSD == nil {
			if r.PromptTokens > 0 || r.CompletionTokens > 0 {
				ct.UnpricedRuns++
			}
			continue
		}
		ct.Points = append(ct.Points, CostTrendPoint{
			RunID:            r.ID,
			ScheduleID:       r.ScheduleID,
			Model:            r.Model,
			Suite:            r.Suite,
			StartedAt:        r.StartedAt,
			CostUSD:          *r.CostUSD,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
		})
		total += *r.CostUSD
	}
	if limit > 0 && len(ct.Points) > limit {
		ct.Points = ct.Points[len(ct.Points)-limit:]
	}
	if len(ct.Points) > 0 {
		t := total
		per := total / float64(len(ct.Points))
		ct.TotalCostUSD = &t
		ct.CostPerRunUSD = &per
	}
	return ct
}

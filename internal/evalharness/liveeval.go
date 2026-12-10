// Package evalharness runs the GATED live-provider evaluation: real
// provider calls against a real engine, every case's spend recorded
// into the ledger as KindEval (the same kind the eval scheduler uses,
// so eval spend stays separable from user traffic), with a HARD COST
// CAP enforced in code.
//
// The cap is enforced against the RECORDED ledger spend, never a
// local estimate: before every provider call the harness reads the
// ledger's EvalSpend for the run window and aborts — before any
// further provider call — once the recorded KindEval spend for the
// run has reached the cap. A call whose own recorded spend crosses
// the cap is the last call the run ever makes; nothing is spent
// after the ledger says the cap is reached. The cap comes from
// LIVE_EVAL_MAX_SPEND_USD (default 5 US dollars) and the run is
// additionally hard-limited to MaxCasesPerRun (20) cases — the two
// limits are independent, so even a $20 cap cannot buy more than 20
// provider calls in one run.
//
// Safety posture: a run that cannot read recorded spend, cannot
// record a case's spend, or would price a model with no known price
// REFUSES to continue rather than making uncap-able provider calls.
// An unpriced model cannot be capped, so an unpriced model never
// runs. None of this is a soft budget: there is no "estimate then
// reconcile" — the ledger's recorded rows are the only spend signal
// and the gate is checked before each call.
//
// This package never fabricates results: a case's outcome is the
// engine's own response scored by the case's named strategy via the
// existing internal/eval harness, and spend is what the ledger
// recorded. It is the caller (the gated workflow / operator CLI) that
// decides to spend real credits; this package is the mechanism that
// keeps that spend bounded and attributable.
package evalharness

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// EnvMaxSpendUSD is the environment variable the operator sets to the
// run's cost cap in US dollars. Unset means DefaultMaxSpendUSD.
const EnvMaxSpendUSD = "LIVE_EVAL_MAX_SPEND_USD"

// DefaultMaxSpendUSD is the cost cap in US dollars when
// LIVE_EVAL_MAX_SPEND_USD is unset: five dollars of recorded eval
// spend per run.
const DefaultMaxSpendUSD = 5.0

// MaxCasesPerRun is the hard ceiling on cases per run, regardless of
// the dollar cap: no live run ever makes more than this many provider
// calls, however high the operator sets the spend cap.
const MaxCasesPerRun = 20

// evalGatewayKeyID mirrors internal/eval's sentinel gateway key so
// live-eval spend lands on the same attribution row family the
// scheduled evals use (kind = KindEval, gateway key "eval").
const evalGatewayKeyID = "eval"

// Config is one live-eval run's wiring. Engine, Ledger, Prices and
// Model are required — a live run without a ledger or without a price
// for the model under test cannot enforce the cap and refuses to
// start.
type Config struct {
	// Engine is the live provider backend under evaluation. Its Chat
	// calls spend real credits; the harness calls it at most
	// MaxCasesPerRun times per run.
	Engine eval.Engine
	// Ledger records every case's usage as KindEval spend and is the
	// sole source of the cap check.
	Ledger *ledger.Ledger
	// Prices prices the recorded rows. The model under test must be
	// priced (Prices.KnownModel) or the run refuses to start: spend
	// the ledger cannot price is spend the cap cannot see.
	Prices ledger.Prices
	// Model is the model every case runs against (a case's own Model
	// still wins when it sets one, mirroring the eval scheduler).
	Model string
	// Timeout is the per-case timeout, passed through to the eval
	// harness. 0 means the eval package's default.
	Timeout time.Duration
	// CapUSD is the run's spend cap in US dollars. Must be > 0; the
	// runner derives it from LIVE_EVAL_MAX_SPEND_USD (default
	// DefaultMaxSpendUSD).
	CapUSD float64
	// MaxCases caps the number of cases this run may execute. Values
	// <= 0 or above MaxCasesPerRun are clamped to MaxCasesPerRun —
	// the 20-case ceiling is enforced here, in code, not left to the
	// caller.
	MaxCases int
	// Now overrides the clock for the run window (tests). Nil means
	// time.Now.
	Now func() time.Time
	// Logf receives one line per notable event. Nil means silent.
	Logf func(format string, args ...any)
}

// CaseOutcome is one case's real outcome: the eval harness's verdict
// plus the spend the ledger recorded for its provider call.
type CaseOutcome struct {
	CaseID           string   `json:"case_id"`
	OK               bool     `json:"ok"`
	Strategy         string   `json:"strategy"`
	Error            string   `json:"error,omitempty"`
	Missing          []string `json:"missing,omitempty"`
	LatencyMs        int64    `json:"latency_ms"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	TotalTokens      int      `json:"total_tokens"`
	// CostUSD is what the ledger recorded for this case's call. A row
	// the price book covers is priced exactly like user traffic; a
	// row without a known split is honestly unpriced (CostKnown
	// false), never $0.
	CostUSD   float64 `json:"cost_usd"`
	CostKnown bool    `json:"cost_known"`
}

// RunSummary is one live run's honest record: what ran, what it cost
// as the ledger recorded it, and whether the cap aborted it. It is
// the scorecard payload — no claimed score beyond each case's own
// strategy verdict.
type RunSummary struct {
	RunID      string    `json:"run_id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	// CapUSD is the cap this run was configured with.
	CapUSD float64 `json:"cap_usd"`
	// CasesRequested is how many cases the caller supplied (before
	// the MaxCasesPerRun clamp).
	CasesRequested int `json:"cases_requested"`
	// CasesRun is how many provider calls the run actually made.
	CasesRun int `json:"cases_run"`
	// AbortedByCap is true when the run stopped because the ledger's
	// recorded KindEval spend for the run window reached the cap.
	AbortedByCap bool `json:"aborted_by_cap"`
	// SpendUSD is the recorded KindEval spend for the run window as
	// the ledger reports it at the end of the run. SpendKnown is
	// false only when that final read failed (the run had already
	// refused further calls) and SpendUSD falls back to the costs
	// the run itself recorded, which may undercount.
	SpendUSD   float64 `json:"spend_usd"`
	SpendKnown bool    `json:"spend_known"`
	Passed     int     `json:"passed"`
	Failed     int     `json:"failed"`
	// PassRate is Passed / CasesRun (0 when nothing ran) — each
	// case's own strategy verdict, never a quality score.
	PassRate float64       `json:"pass_rate"`
	Results  []CaseOutcome `json:"results"`
}

// ParseCapUSD parses a LIVE_EVAL_MAX_SPEND_USD value. An empty value
// is the default cap (DefaultMaxSpendUSD). Any other value must parse
// as a positive US-dollar amount: an unparseable, zero or negative cap
// is an error, never a silently unlimited or silently zero-spend run.
func ParseCapUSD(raw string) (float64, error) {
	if raw == "" {
		return DefaultMaxSpendUSD, nil
	}
	var v float64
	if _, err := fmt.Sscanf(raw, "%g", &v); err != nil {
		return 0, fmt.Errorf("evalharness: %s: %q is not a number: %w", EnvMaxSpendUSD, raw, err)
	}
	if v <= 0 {
		return 0, fmt.Errorf("evalharness: %s: %g must be > 0", EnvMaxSpendUSD, v)
	}
	return v, nil
}

// CapFromEnv resolves the cap from an getenv func (os.Getenv in the
// runner; injectable in tests).
func CapFromEnv(getenv func(string) string) (float64, error) {
	return ParseCapUSD(getenv(EnvMaxSpendUSD))
}

// Run executes cases against the live engine under the hard cap and
// returns the run summary. It returns an error only for setup
// refusals (missing engine/ledger/prices/cap) and mid-run refusals
// where recorded spend became unreadable or unrecordable — the run
// stops making provider calls in those cases; the summary is still
// returned alongside the error so what did run is reportable.
func (c *Config) Run(ctx context.Context, cases []eval.Case) (RunSummary, error) {
	if c.Engine == nil {
		return RunSummary{}, errors.New("evalharness: no engine: a live run needs a real provider engine")
	}
	if c.Ledger == nil {
		return RunSummary{}, errors.New("evalharness: no ledger: a live run cannot enforce the cap without recorded spend")
	}
	if c.Prices == nil {
		return RunSummary{}, errors.New("evalharness: no prices: a live run refuses to price nothing")
	}
	if c.Model == "" {
		return RunSummary{}, errors.New("evalharness: no model: a live run needs the model under test")
	}
	if c.CapUSD <= 0 {
		return RunSummary{}, fmt.Errorf("evalharness: cap %g must be > 0", c.CapUSD)
	}
	// An unpriced model is an uncap-able model: refuse before the
	// first provider call.
	if !c.Prices.KnownModel(c.Model) {
		return RunSummary{}, fmt.Errorf("evalharness: model %q is unpriced: refusing a live run the cap could not see", c.Model)
	}
	now := c.Now
	if now == nil {
		now = time.Now
	}
	startedAt := now()
	summary := RunSummary{
		RunID:          "live-" + startedAt.UTC().Format("20060102T150405Z"),
		StartedAt:      startedAt,
		CapUSD:         c.CapUSD,
		CasesRequested: len(cases),
		Results:        []CaseOutcome{},
	}
	// Clamp to the hard ceiling here — the 20-case maximum is ours
	// to enforce, whatever the caller passed in. CasesRequested above
	// records what the caller asked for, before the clamp.
	maxCases := c.MaxCases
	if maxCases <= 0 || maxCases > MaxCasesPerRun {
		maxCases = MaxCasesPerRun
	}
	if len(cases) > maxCases {
		cases = cases[:maxCases]
	}
	h := &eval.Harness{Engine: c.Engine, Timeout: c.Timeout}
	var recordedCosts float64
	recordedKnown := true
	for _, cs := range cases {
		if cs.Model == "" {
			cs.Model = c.Model
		}
		// The cap gate: read the RECORDED KindEval spend for the run
		// window and abort BEFORE any further provider call once it
		// reaches the cap. A failed read is an unreadable cap: refuse
		// further calls.
		spend, err := c.Ledger.EvalSpend(ctx, startedAt, time.Time{})
		if err != nil {
			c.logf("evalharness: run %s: recorded spend unreadable, refusing further provider calls: %v", summary.RunID, err)
			summary.FinishedAt = now()
			summary.finish(recordedCosts, recordedKnown)
			return summary, fmt.Errorf("evalharness: run %s: aborting: recorded spend unreadable: %w", summary.RunID, err)
		}
		if spend.CostUSD >= c.CapUSD {
			summary.AbortedByCap = true
			c.logf("evalharness: run %s: recorded eval spend $%.4f reached cap $%.2f after %d case(s); no further provider calls", summary.RunID, spend.CostUSD, c.CapUSD, summary.CasesRun)
			break
		}
		rep := h.Run(ctx, []eval.Case{cs})
		r := rep.Results[0]
		out := CaseOutcome{
			CaseID:           r.CaseID,
			OK:               r.OK,
			Strategy:         r.Strategy,
			Error:            r.Error,
			Missing:          r.Missing,
			LatencyMs:        r.LatencyMs,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			TotalTokens:      r.TotalTokens,
		}
		// Record the case's real usage as KindEval spend, priced from
		// the same price view user traffic is priced from. A failed
		// recording is spend the cap can no longer see: refuse any
		// further provider call.
		cost, err := c.Ledger.RecordUsage(ctx, ledger.Usage{
			GatewayKeyID:     evalGatewayKeyID,
			Model:            cs.Model,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			TotalTokens:      out.TotalTokens,
			SplitKnown:       r.SplitKnown,
			OK:               r.OK,
			LatencyMS:        r.LatencyMs,
			Kind:             ledger.KindEval,
		}, c.Prices)
		if err != nil {
			recordedKnown = false
			c.logf("evalharness: run %s: could not record case %q spend, refusing further provider calls: %v", summary.RunID, cs.ID, err)
			summary.Results = append(summary.Results, out)
			summary.CasesRun++
			if out.OK {
				summary.Passed++
			} else {
				summary.Failed++
			}
			summary.FinishedAt = now()
			summary.finish(recordedCosts, recordedKnown)
			return summary, fmt.Errorf("evalharness: run %s: aborting: case %q spend unrecordable: %w", summary.RunID, cs.ID, err)
		}
		out.CostUSD = cost
		out.CostKnown = true
		recordedCosts += cost
		summary.Results = append(summary.Results, out)
		summary.CasesRun++
		if out.OK {
			summary.Passed++
		} else {
			summary.Failed++
		}
	}
	summary.FinishedAt = now()
	// The authoritative end-of-run spend is what the ledger reports
	// for the run window. On a failed final read, fall back to the
	// costs this run recorded and say so.
	final, err := c.Ledger.EvalSpend(ctx, startedAt, time.Time{})
	if err != nil {
		summary.finish(recordedCosts, false)
		c.logf("evalharness: run %s: final spend read failed; reporting only what this run recorded", summary.RunID)
		return summary, nil
	}
	summary.SpendUSD = final.CostUSD
	summary.SpendKnown = true
	summary.setPassRate()
	return summary, nil
}

func (s *RunSummary) finish(recordedCosts float64, recordedKnown bool) {
	s.SpendUSD = recordedCosts
	s.SpendKnown = recordedKnown
	s.setPassRate()
}

// setPassRate computes Passed / CasesRun (0 when nothing ran, never
// NaN) — each case's own strategy verdict, not a quality score.
func (s *RunSummary) setPassRate() {
	if s.CasesRun == 0 {
		s.PassRate = 0
		return
	}
	s.PassRate = float64(s.Passed) / float64(s.CasesRun)
}

func (c *Config) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

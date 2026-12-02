package scoring

import (
	"testing"
)

// The eval signal must change a routing decision honestly: a candidate
// with a known high eval pass rate outranks an identical candidate whose
// eval quality is unknown (or low), and the flip is driven by the eval
// signal alone under ModeQuality. When NO eval signal exists, a candidate
// scores by the runtime quality fallback and is never presented a signal
// with no runs behind it (Eval.Known stays false).
func TestEvalSignalChangesRoutingDecisionUnderModeQuality(t *testing.T) {
	base := func(evalPass float64, known bool) Signals {
		s := Signals{LatencyMs: 100, SuccessRate: 0.9, CostUSDPer1M: 5, QuotaHint: 50}
		if known {
			s.Eval = EvalSignal{PassRate: evalPass, LatencyMs: 100, RunIDs: []string{"run-1"}, Runs: 1, Known: true}
		}
		return s
	}
	scorer := NewScorer(ModeQuality)
	scoreUnknown := scorer.Score(Candidate{ProviderID: "a", Model: "m"}, base(0, false))
	scoreHigh := scorer.Score(Candidate{ProviderID: "a", Model: "m"}, base(0.9, true))
	scoreLow := scorer.Score(Candidate{ProviderID: "a", Model: "m"}, base(0.3, true))

	if scoreHigh <= scoreUnknown {
		t.Fatalf("high eval score %v must exceed unknown %v (a completed run must be able to lift a model)", scoreHigh, scoreUnknown)
	}
	if scoreUnknown <= scoreLow {
		t.Fatalf("unknown eval score %v must exceed low eval %v (an honest low eval must be able to drop a model)", scoreUnknown, scoreLow)
	}

	// Routing-decision flip: a and b are identical except for the eval
	// signal. Under low eval b ranks last; under high eval b ranks
	// first. The eval signal alone moves the decision.
	rank := func(a Signals, b Signals) []string {
		return orderOf(Rank(
			[]Candidate{{ProviderID: "a", Model: "m"}, {ProviderID: "b", Model: "m"}},
			map[Candidate]Signals{
				{ProviderID: "a", Model: "m"}: a,
				{ProviderID: "b", Model: "m"}: b,
			},
			ModeQuality,
		))
	}
	lowB := rank(base(0.0, false), base(0.3, true)) // a unknown 0.45 beats b low 0.3
	if lowB[0] != "a" {
		t.Fatalf("low-eval order = %v, want a first", lowB)
	}
	highB := rank(base(0.0, false), base(0.9, true)) // b high 0.9 beats a unknown 0.45
	if highB[0] != "b" {
		t.Fatalf("high-eval order = %v, want b first (a completed eval run changes the routing decision)", highB)
	}
}

// The 16-factor path must also read the eval signal: a known eval pass
// rate becomes the quality input, and unknown stays the runtime quality
// fallback (never invented as a measured zero).
func TestInputs16FromSignalsReadsEvalSignal(t *testing.T) {
	rt := Signals{QualityScore: 0.7}
	got := Inputs16FromSignals(rt)
	if got.QualityScore != 0.7 {
		t.Fatalf("unknown eval quality = %v, want runtime 0.7", got.QualityScore)
	}

	rt.Eval = EvalSignal{PassRate: 0.95, RunIDs: []string{"run-1"}, Runs: 1, Known: true}
	got = Inputs16FromSignals(rt)
	if got.QualityScore != 0.95 {
		t.Fatalf("known eval quality = %v, want 0.95", got.QualityScore)
	}
}

// A candidate that carries ONLY a known eval signal (no latency/success/
// cost/quality) is not "empty": it must be scored, not dropped to
// quota-hint-onlyicket.
func TestEvalSignalAloneIsScored(t *testing.T) {
	s := Signals{Eval: EvalSignal{PassRate: 0.8, LatencyMs: 150, RunIDs: []string{"run-1"}, Runs: 1, Known: true}}
	if s.isEmpty() {
		t.Fatal("a Signals with a known eval signal must not be empty")
	}
	scorer := NewScorer(ModeQuality)
	score := scorer.Score(Candidate{ProviderID: "a", Model: "m"}, s)
	if score <= 0 {
		t.Fatalf("eval-only candidate score = %v, want > 0", score)
	}
	if len(s.Eval.RunIDs) != 1 || !s.Eval.Known {
		t.Fatalf("eval signal must carry its run IDs and Known flag: %+v", s.Eval)
	}
}

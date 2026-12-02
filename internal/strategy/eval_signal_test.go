// GAP-eval-signal: the auto-router's 16-factor tier ranking builds its
// inputs through SixteenInputsFromSignals, so it must read the per-model
// eval signal where a completed eval run exists and fall back to the
// runtime quality where it does not — never inventing a measured zero.
package strategy

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/scoring"
)

func TestSixteenInputsFromSignalsReadsEvalSignal(t *testing.T) {
	rt := scoring.Signals{QualityScore: 0.7}
	got := SixteenInputsFromSignals(rt)
	if got.QualityScore != 0.7 {
		t.Fatalf("unknown eval quality = %v, want runtime 0.7", got.QualityScore)
	}

	rt.Eval = scoring.EvalSignal{PassRate: 0.95, RunIDs: []string{"run-1"}, Runs: 1, Known: true}
	got = SixteenInputsFromSignals(rt)
	if got.QualityScore != 0.95 {
		t.Fatalf("known eval quality = %v, want 0.95 (the auto-router ranking must use the eval signal)", got.QualityScore)
	}
}

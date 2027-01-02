package evalharness

import "testing"

// TestMeasureModeTotalsPinned pins the A7.2 measured ratios of every
// named mode over the fixed corpus. These are MEASURED numbers (real
// tokencount BPE counts over Corpus(), committed with the corpus), not
// planning factors — if the pipeline changes what a mode actually does,
// this test fails and the published factor must be re-measured, never
// silently kept. Each row: mode -> output/input token ratio (1.0 = no
// saving), measured on 2026-12-02 (gpt-4o counts).
func TestMeasureModeTotalsPinned(t *testing.T) {
	results, err := MeasureMode("", Corpus())
	if err != nil {
		t.Fatalf("MeasureMode: %v", err)
	}
	totals := ModeTotalsFor(results)
	want := map[string]float64{
		"off":             1.000,
		"lite":            0.902,
		"codex-responses": 0.902,
		"standard":        0.631,
		"aggressive":      0.599,
		"ultra":           0.690,
		"rtk":             0.680,
		"stacked":         0.677,
		"context-image":   0.902,
		"lean-context":    0.353,
	}
	if len(totals) != len(want) {
		t.Fatalf("got %d modes, want %d", len(totals), len(want))
	}
	for _, tm := range totals {
		w, ok := want[tm.Mode]
		if !ok {
			t.Errorf("unexpected measured mode %q", tm.Mode)
			continue
		}
		got := float64(tm.OutputTokens) / float64(tm.InputTokens)
		if tm.InputTokens == 0 || absDiff(got, w) > 0.0005 {
			t.Errorf("mode %q measured factor = %.3f, want %.3f (re-measure: the pipeline changed)", tm.Mode, got, w)
		}
	}
}

func absDiff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}

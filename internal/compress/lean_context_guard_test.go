package compress

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// Package compress — G64 lane: the lean-context call-site guard.
//
// TestLeanContextDialGuard guards the wiring that carries the lean-context
// mode through the compression budget path: ParseMode/ResolveMode at the
// Apply call site (compress.go's mode switch), the budget dial
// (PickCheapestFitting / EstimateAfterTokens) and the measured factor.
//
// Bite proof: neutralise the lean-context dial wiring — flip
// DefaultAvailability().LeanContext to false — and this test FAILS:
// ResolveMode reports the mode unavailable, Apply records no
// StepLeanContext step, and the dial can no longer select lean-context.
// Restore the wiring and it PASSES again. Verified by toggle before
// commit (the toggle is not left in the tree).
func TestLeanContextDialGuard(t *testing.T) {
	avail := DefaultAvailability()

	// 1. The named mode resolves to a live pipeline that runs the engine,
	//    is lossy and requires the lossy opt-in.
	p, err := ResolveMode(ModeLeanContext, 200, avail)
	if err != nil {
		t.Fatalf("ResolveMode(lean-context): %v", err)
	}
	if !p.Available {
		t.Fatalf("lean-context pipeline unavailable: %v", p.Unavailable)
	}
	enginePresent := false
	for _, s := range p.Steps {
		if s.Engine == EngineLeanContext {
			enginePresent = true
		}
	}
	if !enginePresent {
		t.Fatalf("lean-context pipeline has no EngineLeanContext step: %v", p.Steps)
	}
	if !p.Lossy || !p.RequiresLossyOptIn {
		t.Fatalf("lean-context must be lossy and require the lossy opt-in: %+v", p)
	}

	// 2. The budget dial selects lean-context at its MEASURED factor
	//    (0.353 = 424/1200 tokens, pinned in compression_budget.json;
	//    target <= 0.48), with the measured estimate source.
	res, err := PickCheapestFitting(10000, 4000, avail)
	if err != nil {
		t.Fatalf("PickCheapestFitting: %v", err)
	}
	if res.SelectedMode != ModeLeanContext || !res.Fit {
		t.Fatalf("dial = %+v, want lean-context/fit at the measured factor", res)
	}
	if got := res.EstimatedAfterTokens; got != 3530 {
		t.Errorf("dial estimate = %d tokens, want 3530 (10000 x 0.353)", got)
	}
	if res.EstimateSource != EstimateMeasured {
		t.Errorf("dial estimate source = %q, want %q", res.EstimateSource, EstimateMeasured)
	}

	// 3. The Apply call site runs the engine on a tool-heavy prompt:
	//    StepLeanContext is recorded, nothing inflates, and the measured
	//    factor (exact BPE counts) is at or below the 0.48 target.
	msgs := leanToolMessages()
	out, cr := ApplyWithOptions("gpt-4o", msgs, &provider.CompressionRequest{
		Mode:                 "lean-context",
		LossyMaxPromptTokens: 200,
	}, nil, nil, ApplyOptions{})
	if !contains(cr.Steps, StepLeanContext) {
		t.Fatalf("Apply did not run the lean-context engine step: steps=%v", cr.Steps)
	}
	in := countTokens(t, msgs)
	outN := countTokens(t, out)
	if outN > in {
		t.Fatalf("lean-context inflated: in %d out %d", in, outN)
	}
	if factor := float64(outN) / float64(in); factor > 0.48 {
		t.Fatalf("lean-context measured factor = %.4f, want <= 0.48 (in %d -> out %d)", factor, in, outN)
	}
	t.Logf("lean-context dial guard: factor = %.4f (in %d -> out %d tokens), target <= 0.48",
		float64(outN)/float64(in), in, outN)
}

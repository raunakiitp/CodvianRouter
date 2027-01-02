package evalharness

import (
	"math"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// hasStepEngine reports whether one of the pipeline's steps names the
// given engine id.
func hasStepEngine(steps []compress.ModeStep, engine string) bool {
	for _, s := range steps {
		if s.Engine == engine {
			return true
		}
	}
	return false
}

// TestNamedCompressionModes proves the named compression modes resolve:
//
//   - ParseMode accepts the name (it is a known mode, never silently
//     coerced to off or lite).
//   - ResolveMode returns a pipeline for it.
//   - MeasureMode can run it over the fixed 13-case real-BPE corpus
//     (internal/compress/evalharness/corpus.go) without error.
//
// codex-responses lands in this PR on its dedicated engine (the codex
// Responses tool-output engine, B4-26: ANSI strip, duplicate-line
// collapse, head+tail truncation), not RTK — RTK is now unwired from
// the mode. Its factor is measured on the corpus and pinned in
// compression_budget.json.
// context-image resolves by name now (ParseMode accepts it) but its
// pipeline reports the G16 context-image engine unavailable until G16
// lands: nine named modes total once G16 is measured into the corpus.
func TestNamedCompressionModes(t *testing.T) {
	// Both G22 mode names must resolve as known modes.
	for _, name := range []string{"codex-responses", "context-image"} {
		m, err := compress.ParseMode(name)
		if err != nil {
			t.Fatalf("ParseMode(%q): %v", name, err)
		}
		if compress.Mode(name) != m {
			t.Fatalf("ParseMode(%q) = %q, want %q", name, m, name)
		}
	}

	// codex-responses runs on its dedicated codex engine: available and
	// measurable over the corpus, codex step present, RTK step absent,
	// factor matches the compression_budget.json pin.
	codex, err := compress.ResolveMode(compress.ModeCodexResponses, 0, compress.DefaultAvailability())
	if err != nil {
		t.Fatalf("ResolveMode(codex-responses): %v", err)
	}
	if !codex.Available {
		t.Fatalf("codex-responses pipeline unavailable: %v", codex.Unavailable)
	}
	if !hasStepEngine(codex.Steps, compress.EngineCodex) {
		t.Fatalf("codex-responses pipeline must run the codex engine, steps=%v", codex.Steps)
	}
	if hasStepEngine(codex.Steps, compress.EngineRTK) {
		t.Fatalf("codex-responses pipeline must NOT run RTK (codex engine is dedicated), steps=%v", codex.Steps)
	}

	// context-image resolves by name and is available: the G16
	// engine has landed, so the pipeline runs it (not a missing step).
	ci, err := compress.ResolveMode(compress.ModeContextImage, 0, compress.DefaultAvailability())
	if err != nil {
		t.Fatalf("ResolveMode(context-image): %v", err)
	}
	if !ci.Available {
		t.Fatalf("context-image pipeline unavailable (G16 landed): %v", ci.Unavailable)
	}
	if !hasStepEngine(ci.Steps, compress.EngineContextImage) {
		t.Fatalf("context-image pipeline must run the context-image engine, steps=%v", ci.Steps)
	}

	// MeasureMode iterates every measured mode over the corpus and
	// fails loudly on any error: a nil error here proves all measured
	// named modes resolve end to end.
	results, err := MeasureMode("", Corpus())
	if err != nil {
		t.Fatalf("MeasureMode: %v", err)
	}
	if len(results) != len(measuredModes)*len(Corpus()) {
		t.Fatalf("MeasureMode produced %d rows, want %d (%d modes x %d cases)",
			len(results), len(measuredModes)*len(Corpus()), len(measuredModes), len(Corpus()))
	}

	// codex-responses measured factor must match the ratchet pin.
	measured := ModeTotalsFor(results)
	wantFactor := 0.902
	for _, tm := range measured {
		if tm.Mode != "codex-responses" {
			continue
		}
		if tm.InputTokens == 0 || math.Abs(tm.Factor-wantFactor) > 0.0005 {
			t.Errorf("codex-responses measured factor = %.6f, want %.3f (re-measure: the pipeline changed)", tm.Factor, wantFactor)
		}
		if tm.Factor <= 0 || tm.Factor > 1 {
			t.Errorf("codex-responses factor = %.6f, want (0, 1]", tm.Factor)
		}
	}

	// lean-context (G64): available, measurable over the corpus, and its
	// measured factor is at or below the 0.48 target — measured here,
	// matching the compression_budget.json pin.
	lc, err := compress.ResolveMode(compress.ModeLeanContext, 0, compress.DefaultAvailability())
	if err != nil {
		t.Fatalf("ResolveMode(lean-context): %v", err)
	}
	if !lc.Available {
		t.Fatalf("lean-context pipeline unavailable: %v", lc.Unavailable)
	}
	if !hasStepEngine(lc.Steps, compress.EngineLeanContext) {
		t.Fatalf("lean-context pipeline must run the lean-context engine, steps=%v", lc.Steps)
	}
	for _, tm := range measured {
		if tm.Mode != "lean-context" {
			continue
		}
		if tm.InputTokens == 0 || tm.Factor > 0.48 {
			t.Errorf("lean-context measured factor = %.6f, want <= 0.48", tm.Factor)
		}
		if math.Abs(tm.Factor-0.353) > 0.0005 {
			t.Errorf("lean-context measured factor = %.6f, want 0.353 (re-measure: the pipeline changed)", tm.Factor)
		}
	}

	// Ten named modes are measurable: the seven sector-typical modes,
	// codex-responses, context-image (G16 engine landed) and
	// lean-context (G64 engine landed, measured into the G23 ratchet).
	if len(measuredModes) != 10 {
		t.Fatalf("measuredModes = %d, want 10", len(measuredModes))
	}
}

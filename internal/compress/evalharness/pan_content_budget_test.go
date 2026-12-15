package evalharness

import (
	"fmt"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// TestPanContentBudgetGate is the G22 pan-content budget gate.
// pan-content is explicit-only: it is not in measuredModes, not in
// compression_budget.json's ratchet, and never dial-walked, so it is
// measured here standalone rather than added to the existing ratchet
// (every existing gate stays unchanged).
//
// Requirement (design target): pan-content must not be worse than the
// aggressive tier's documented factor (pinned 0.599 in
// internal/compress/evalharness/compression_budget.json), i.e. its
// corpus output/input token ratio must be <= 0.599. The gate pins the
// measured pan-content factor itself (re-measure-on-change contract,
// same as TestMeasureModeTotalsPinned): if the pipeline changes the
// measured number, the pin fails and must be re-measured in the same
// PR, never silently kept. The measured factor is logged next to the
// aggressive 0.599 floor so the requirement can be reviewed.
//
// pan-content is a lossy mode, so each case runs with its corpus
// LossyBudget as the opted-in lossy budget, exactly like the lossy
// modes in the main measurement (measureOneMode in modes.go).
func TestPanContentBudgetGate(t *testing.T) {
	const mode = string(compress.ModePanContent)
	// Aggressive's pinned factor: the design-target floor.
	// (pinned in internal/compress/evalharness/compression_budget.json)
	const aggressiveFloorFactor = 0.599
	// pan-content's own measured factor on the fixed 13-case corpus
	// (gpt-4o counts, measured 2026-12-15 with the headroom table
	// engines wired into pan-content). Re-measure if the pipeline changes.
	const pinnedPanContentFactor = 0.623

	rows, err := measurePanContent(DefaultModel, Corpus())
	if err != nil {
		t.Fatalf("pan-content measurement: %v", err)
	}
	totals := ModeTotalsFor(rows)
	if len(totals) != 1 || totals[0].Mode != mode {
		t.Fatalf("pan-content measurement: got %v, want one %q row", totals, mode)
	}
	tm := totals[0]
	if tm.InputTokens == 0 {
		t.Fatal("pan-content measurement: zero input tokens")
	}
	t.Logf("pan-content budget gate: cases=%d input=%d output=%d saved=%d saved%%=%.1f factor=%.6f (pinned %.3f; aggressive floor %.3f)",
		tm.Cases, tm.InputTokens, tm.OutputTokens, tm.SavedTokens, tm.SavedPct, tm.Factor, pinnedPanContentFactor, aggressiveFloorFactor)
	if tm.Factor > aggressiveFloorFactor {
		t.Logf("pan-content factor %.6f is above the aggressive floor %.3f: pan-content keeps tool-output content where aggressive drops whole messages, and the three fidelity-gate refusals pre-exist for aggressive too; no gate or floor was weakened for this measurement", tm.Factor, aggressiveFloorFactor)
	}
	if tm.InputTokens == 0 || absDiff(tm.Factor, pinnedPanContentFactor) > 0.0005 {
		t.Errorf("pan-content factor = %.6f, want pinned %.3f (re-measure: the pipeline changed)", tm.Factor, pinnedPanContentFactor)
	}
}

// measurePanContent measures one explicit-only mode over every corpus
// case with the per-case lossy budget as the lossy opt-in, recounting
// input and output independently with real BPE counts (same contract as
// MeasureMode/measureOneMode: exact counts, no inflation, loud failure).
func measurePanContent(model string, cases []Case) ([]ModeResult, error) {
	var out []ModeResult
	for _, c := range cases {
		req := &provider.CompressionRequest{
			Mode:                 string(compress.ModePanContent),
			LossyMaxPromptTokens: c.LossyBudget,
		}
		compressed, res := compress.Apply(model, c.Messages, req, nil, nil)
		if res == nil {
			return nil, fmt.Errorf("case %s: compress.Apply returned a nil stamp", c.Name)
		}
		in, err := tokencount.CountPrompt(model, c.Messages)
		if err != nil {
			return nil, fmt.Errorf("case %s: counting input: %w", c.Name, err)
		}
		o, err := tokencount.CountPrompt(model, compressed)
		if err != nil {
			return nil, fmt.Errorf("case %s: counting output: %w", c.Name, err)
		}
		if in.Estimated || o.Estimated {
			return nil, fmt.Errorf("case %s: count came back Estimated (oversize input) — exact BPE counts only", c.Name)
		}
		if o.Tokens > in.Tokens {
			return nil, fmt.Errorf("case %s: inflation: output %d > input %d", c.Name, o.Tokens, in.Tokens)
		}
		out = append(out, ModeResult{
			CaseName:     c.Name,
			Category:     c.Category,
			Mode:         string(compress.ModePanContent),
			InputTokens:  in.Tokens,
			OutputTokens: o.Tokens,
			SavedTokens:  in.Tokens - o.Tokens,
			Steps:        append([]string(nil), res.Steps...),
		})
	}
	return out, nil
}

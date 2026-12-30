package evalharness

// Mode measurement (A7.2): the checker required measuring the token
// ratio of EVERY named mode (off/lite/standard/aggressive/ultra/rtk/
// stacked) over the fixed corpus, not just the lossless/lossy pair the
// older Run/RenderTable surface measures. Every number here is measured
// on the committed Corpus() with real tokencount BPE counts — never a
// published planning factor.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// ModeResult is one measured (mode, case) row.
type ModeResult struct {
	CaseName     string
	Category     string
	Mode         string
	InputTokens  int
	OutputTokens int
	SavedTokens  int
	SavedPct     float64
	Steps        []string
}

// ModeTotals aggregates one mode across the corpus.
type ModeTotals struct {
	Mode         string
	Cases        int
	InputTokens  int
	OutputTokens int
	SavedTokens  int
	SavedPct     float64
	// Factor is the output/input token ratio over the whole corpus:
	// the measured ratio the estimator should use (1.0 = no saving).
	Factor float64
}

// measuredModes is the fixed order of the nine named modes
// measurable on the fixed corpus: the seven sector-typical modes,
// codex-responses and context-image (G16 engine landed).
var measuredModes = []string{"off", "lite", "codex-responses", "standard", "aggressive", "ultra", "rtk", "stacked", "context-image"}

// MeasureMode runs every named mode over every corpus case and returns
// the measured rows; the harness recounts independently via
// tokencount and fails loudly if a case inflates or a count is
// estimated (exact BPE counts only). It is MeasureModeWithOptions with
// no options (the default, tier-free pipeline).
func MeasureMode(model string, cases []Case) ([]ModeResult, error) {
	// The harness measures the mode pipelines against a
	// vision-capable target: context-image rendering is part of
	// the measured context-image and stacked pipelines, and the
	// production vision gate (caller-supplied capability) is
	// covered by the compress guard tests, not by factor
	// measurement. MeasureModeWithOptions callers keep full
	// control of their own Apply options.
	return MeasureModeWithOptions(model, cases, MeasureModeOptions{Apply: compress.ApplyOptions{VisionCapable: true}})
}

// MeasureModeOptions carries caller-supplied compression options into
// the measurement — the seam the A7.3 SLM/LLM tier test uses to drive
// ultra through a stub tier endpoint. The zero value is byte-identical
// to the plain MeasureMode path.
type MeasureModeOptions struct {
	// Apply is passed to compress.ApplyWithOptions for every (mode,
	// case) run. A zero value means compress.Apply's behaviour.
	Apply compress.ApplyOptions
}

// MeasureModeWithOptions is MeasureMode with caller-supplied
// compression options. Every named mode still runs over every corpus
// case; only modes whose pipeline consults an option are affected.
func MeasureModeWithOptions(model string, cases []Case, opts MeasureModeOptions) ([]ModeResult, error) {
	if model == "" {
		model = DefaultModel
	}
	var out []ModeResult
	for _, c := range cases {
		for _, m := range measuredModes {
			r, err := measureOneMode(model, c, m, opts)
			if err != nil {
				return out, err
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// lossyBudgetModes are the modes whose named pipeline is lossy and
// therefore only runs under the lossy opt-in (a per-case budget). The
// lossless modes (off, lite) are measured with no budget so their ratio
// reflects the lossless pipeline alone — never a budget-driven trim.
var lossyBudgetModes = map[string]bool{
	"standard": true, "aggressive": true, "ultra": true, "rtk": true, "stacked": true,
}

func measureOneMode(model string, c Case, mode string, opts MeasureModeOptions) (ModeResult, error) {
	// off must genuinely do nothing — never hand it a lossy budget, or
	// Decide treats it as a lossy opt-in and runs the lossless steps
	// (which would make off look like lite). lite is lossless-only, so
	// it gets no budget either. The lossy modes get the case budget so
	// their named pipeline actually runs.
	req := &provider.CompressionRequest{Mode: mode}
	if lossyBudgetModes[mode] {
		req.LossyMaxPromptTokens = c.LossyBudget
	}
	compressed, res := compress.ApplyWithOptions(model, c.Messages, req, nil, nil, opts.Apply)
	if res == nil {
		return ModeResult{}, fmt.Errorf("case %s mode %s: compress.Apply returned a nil stamp", c.Name, mode)
	}
	in, err := tokencount.CountPrompt(model, c.Messages)
	if err != nil {
		return ModeResult{}, fmt.Errorf("case %s mode %s: counting input: %w", c.Name, mode, err)
	}
	o, err := tokencount.CountPrompt(model, compressed)
	if err != nil {
		return ModeResult{}, fmt.Errorf("case %s mode %s: counting output: %w", c.Name, mode, err)
	}
	if in.Estimated || o.Estimated {
		return ModeResult{}, fmt.Errorf("case %s mode %s: count came back Estimated (oversize) — exact BPE counts only", c.Name, mode)
	}
	if o.Tokens > in.Tokens {
		return ModeResult{}, fmt.Errorf("case %s mode %s: inflation: output %d > input %d", c.Name, mode, o.Tokens, in.Tokens)
	}
	r := ModeResult{
		CaseName: c.Name, Category: c.Category, Mode: mode,
		InputTokens: in.Tokens, OutputTokens: o.Tokens,
		SavedTokens: in.Tokens - o.Tokens,
		Steps:       append([]string(nil), res.Steps...),
	}
	if in.Tokens > 0 {
		r.SavedPct = 100 * float64(r.SavedTokens) / float64(in.Tokens)
	}
	return r, nil
}

// ModeTotalsFor aggregates rows into per-mode totals with the measured
// factor (output/input ratio over the whole corpus).
func ModeTotalsFor(results []ModeResult) []ModeTotals {
	agg := map[string]*ModeTotals{}
	var order []string
	for _, r := range results {
		t, ok := agg[r.Mode]
		if !ok {
			t = &ModeTotals{Mode: r.Mode}
			agg[r.Mode] = t
			order = append(order, r.Mode)
		}
		t.Cases++
		t.InputTokens += r.InputTokens
		t.OutputTokens += r.OutputTokens
		t.SavedTokens += r.SavedTokens
	}
	sort.Strings(order)
	out := make([]ModeTotals, 0, len(order))
	for _, m := range order {
		t := agg[m]
		if t.InputTokens > 0 {
			t.SavedPct = 100 * float64(t.SavedTokens) / float64(t.InputTokens)
			t.Factor = float64(t.OutputTokens) / float64(t.InputTokens)
		}
		out = append(out, *t)
	}
	return out
}

// RenderModeTable renders mode totals as a fixed-width plain-text
// table. Deterministic: no timestamps, sorted mode order, %.1f%% and
// %.3f widths.
func RenderModeTable(totals []ModeTotals) string {
	var sb strings.Builder
	sb.WriteString("mode         cases  input  output  saved   saved%   factor(out/in)\n")
	for _, t := range totals {
		fmt.Fprintf(&sb, "%-11s  %5d  %6d  %6d  %5d  %6.1f%%   %.3f\n",
			t.Mode, t.Cases, t.InputTokens, t.OutputTokens, t.SavedTokens, t.SavedPct, t.Factor)
	}
	return sb.String()
}

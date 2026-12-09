package evalharness

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// stubTierReq / stubTierResp mirror the tier wire protocol (tier.go).
type stubTierReq struct {
	Tier      string `json:"tier"`
	Model     string `json:"model"`
	Text      string `json:"text"`
	MaxTokens int    `json:"max_tokens"`
}

type stubTierResp struct {
	Text string `json:"text"`
}

// tierStub is a deterministic tier endpoint. When budgeted is false it
// returns the first frac of the message's runes (a weak SLM rewrite that
// cannot meet a tight per-message factor); when budgeted is true it
// returns roughly max_tokens*4 runes (a full-LLM compressor that honours
// the requested budget). calls, when non-nil, counts requests per tier.
func tierStub(frac float64, budgeted bool, calls map[string]int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req stubTierReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if calls != nil {
			calls[req.Tier]++
		}
		runes := []rune(req.Text)
		n := int(float64(len(runes)) * frac)
		if budgeted {
			n = req.MaxTokens * 4
		}
		if n < 1 {
			n = 1
		}
		if n > len(runes) {
			n = len(runes)
		}
		_ = json.NewEncoder(w).Encode(stubTierResp{Text: string(runes[:n])})
	}
}

func totalsByMode(rows []ModeResult) map[string]ModeTotals {
	m := map[string]ModeTotals{}
	for _, tm := range ModeTotalsFor(rows) {
		m[tm.Mode] = tm
	}
	return m
}

// TestCompressionFactors is the A7.3 acceptance check for the ultra
// SLM/LLM refine tier, measured on the same fixed 13-case real-BPE
// corpus the budget ratchet pins:
//
//   - With NO tier endpoint configured, ultra is heuristic-only and its
//     measured factor is EXACTLY the pinned 0.690 — the tier is opt-in
//     and must never change the default pipeline.
//   - With an operator tier endpoint configured (driven by a stub), ultra
//     is pushed BELOW the aggressive factor (0.599) while aggressive
//     itself stays at 0.599 and every other mode is untouched.
//   - The tier escalates: the weak SLM stub cannot meet the per-message
//     factor, so the full-LLM stub is used.
//   - The tier is deterministic and per-case never-worse than its
//     tier-free run.
func TestCompressionFactors(t *testing.T) {
	// Tier-free baseline: the published factors.
	base, err := MeasureMode("", Corpus())
	if err != nil {
		t.Fatalf("baseline MeasureMode: %v", err)
	}
	baseTot := totalsByMode(base)
	if got := baseTot["aggressive"].Factor; absDiff(got, 0.599) > 0.0005 {
		t.Fatalf("baseline aggressive factor = %.4f, want 0.599", got)
	}
	if got := baseTot["ultra"].Factor; absDiff(got, 0.690) > 0.0005 {
		t.Fatalf("tier-free ultra factor = %.4f, want 0.690 (the tier must be opt-in)", got)
	}

	// Tier-active measurement: SLM stub = weak 60%-rune rewrite (cannot
	// meet the 0.40 target); LLM stub = budget-honouring compressor.
	calls := map[string]int{}
	slm := httptest.NewServer(tierStub(0.60, false, calls))
	defer slm.Close()
	llm := httptest.NewServer(tierStub(0, true, calls))
	defer llm.Close()
	tier := compress.NewTierClient(compress.TierConfig{
		SLMURL:           slm.URL,
		LLMURL:           llm.URL,
		TargetRatio:      0.40,
		MinMessageTokens: 12,
	})

	measure := func() (map[string]ModeTotals, []ModeResult) {
		rows, err := MeasureModeWithOptions("", Corpus(), MeasureModeOptions{
			Apply: compress.ApplyOptions{Tier: tier},
		})
		if err != nil {
			t.Fatalf("tier-active MeasureMode: %v", err)
		}
		return totalsByMode(rows), rows
	}
	tot, rows := measure()

	for _, mode := range []string{"off", "lite", "standard", "aggressive", "rtk", "stacked"} {
		if got, want := tot[mode].Factor, baseTot[mode].Factor; absDiff(got, want) > 0.0005 {
			t.Errorf("%s factor moved with the tier active: %.4f -> %.4f", mode, want, got)
		}
	}
	if got := tot["aggressive"].Factor; absDiff(got, 0.599) > 0.0005 {
		t.Errorf("aggressive factor with tier active = %.4f, want 0.599", got)
	}
	if got := tot["ultra"].Factor; got >= 0.599 {
		t.Errorf("ultra factor with tier active = %.4f, want < 0.599 (it must beat aggressive)", got)
	}

	if calls["slm"] == 0 {
		t.Errorf("SLM endpoint was never called; the small-model tier must run first")
	}
	if calls["llm"] == 0 {
		t.Errorf("LLM endpoint was never called; SLM escalation to the full LLM was not exercised")
	}

	tierStamped := false
	for _, r := range rows {
		if r.Mode != "ultra" {
			continue
		}
		for _, s := range r.Steps {
			if s == compress.StepSLMTier {
				tierStamped = true
			}
		}
	}
	if !tierStamped {
		t.Errorf("no ultra row stamped %q; the tier step did not run", compress.StepSLMTier)
	}

	// Determinism: a fresh run over the same corpus yields the same factor.
	tot2, _ := measure()
	if tot["ultra"].Factor != tot2["ultra"].Factor {
		t.Errorf("tier not deterministic: ultra %.6f vs %.6f", tot["ultra"].Factor, tot2["ultra"].Factor)
	}

	// Per-case never-worse: every ultra case is at or below its tier-free size.
	baseUltra := map[string]int{}
	for _, r := range base {
		if r.Mode == "ultra" {
			baseUltra[r.CaseName] = r.OutputTokens
		}
	}
	for _, r := range rows {
		if r.Mode != "ultra" {
			continue
		}
		if r.OutputTokens > baseUltra[r.CaseName] {
			t.Errorf("ultra case %q grew with the tier: %d -> %d", r.CaseName, baseUltra[r.CaseName], r.OutputTokens)
		}
	}
}

package compress

import (
	"strings"
	"testing"
)

func stepEngines(t *testing.T, p ModePipeline) []string {
	t.Helper()
	var out []string
	for _, s := range p.Steps {
		out = append(out, s.Engine)
	}
	return out
}

func equalStrings(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestParseMode(t *testing.T) {
	for _, in := range []string{"off", "lite", "codex-responses", "standard", "aggressive", "ultra", "rtk", "stacked", "context-image"} {
		m, err := ParseMode(in)
		if err != nil {
			t.Fatalf("ParseMode(%q): %v", in, err)
		}
		if string(m) != in {
			t.Fatalf("ParseMode(%q) = %q", in, m)
		}
	}
	// Case-insensitive, whitespace-tolerant.
	m, err := ParseMode("  LiTe ")
	if err != nil || m != ModeLite {
		t.Fatalf("ParseMode(\"  LiTe \") = %q, %v; want lite, nil", m, err)
	}
	for _, bad := range []string{"", "medium", "caveman", "lite\nx"} {
		if _, err := ParseMode(bad); err == nil {
			t.Errorf("ParseMode(%q) accepted, want error", bad)
		}
	}
}

// TestResolveModeTable pins the exact step list of every mode under
// today's availability. If the mapping is removed or reordered,
// this test fails — that is the toggle: the table IS the contract.
func TestResolveModeTable(t *testing.T) {
	avail := DefaultAvailability()
	lossless := []string{StepWhitespace, StepDedupeSystem, StepToolResults}
	lossy := []string{StepLossyDropped, StepLossyTruncated}
	cases := []struct {
		mode      Mode
		steps     []string
		available bool
		lossy     bool
		unavail   []string
	}{
		{ModeOff, nil, true, false, nil},
		{ModeLite, lossless, true, false, nil},
		{ModeStandard, append(append([]string{}, lossless...), EngineSessionDedup, EngineHeadroom, EngineCaveman), true, false, nil},
		{ModeAggressive, append(append(append([]string{}, lossless...), lossy...), EngineSessionDedup, EngineHeadroom, EngineMessageAging, EngineSummarization), true, true, nil},
		{ModeUltra, append(append(append([]string{}, lossless...), lossy...), EngineSessionDedup, EngineHeadroom, EngineHeuristicPrune, EngineSLMTier), true, true, nil},
		{ModeRTK, []string{EngineRTK}, true, true, nil},
		{ModeStacked, append(append(append([]string{}, lossless...), lossy...), EngineSessionDedup, EngineRTK, EngineCaveman), true, true, nil},
		{ModeCodexResponses, append(append([]string{}, lossless...), EngineRTK), true, true, nil},
		{ModeContextImage, append(append([]string{}, lossless...), EngineContextImage), true, false, nil},
	}
	for _, c := range cases {
		p, err := ResolveMode(c.mode, 0, avail)
		if err != nil {
			t.Fatalf("ResolveMode(%q): %v", c.mode, err)
		}
		equalStrings(t, stepEngines(t, p), c.steps)
		if p.Available != c.available {
			t.Errorf("mode %q: Available=%v, want %v (unavailable=%v)", c.mode, p.Available, c.available, p.Unavailable)
		}
		if p.Lossy != c.lossy {
			t.Errorf("mode %q: Lossy=%v, want %v", c.mode, p.Lossy, c.lossy)
		}
		equalStrings(t, p.Unavailable, c.unavail)
		if p.Lossy && !p.RequiresLossyOptIn {
			t.Errorf("mode %q: lossy but RequiresLossyOptIn=false", c.mode)
		}
		if !p.Lossy && p.RequiresLossyOptIn {
			t.Errorf("mode %q: not lossy but RequiresLossyOptIn=true", c.mode)
		}
	}
	// Unknown mode and negative budget are errors, never a silent mode.
	if _, err := ResolveMode("medium", 0, avail); err == nil {
		t.Error("ResolveMode(\"medium\") accepted, want error")
	}
	if _, err := ResolveMode(ModeLite, -1, avail); err == nil {
		t.Error("ResolveMode(lite, -1) accepted, want error")
	}
}

// TestResolveModeBudgets pins per-step budgets: lossless steps are
// never capped; the lossy pair carries the caller's budget.
func TestResolveModeBudgets(t *testing.T) {
	avail := DefaultAvailability()
	p, err := ResolveMode(ModeAggressive, 1000, avail)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		switch s.Engine {
		case StepWhitespace, StepDedupeSystem, StepToolResults,
			EngineMessageAging, EngineSummarization:
			if s.BudgetTokens != 0 {
				t.Errorf("step %q: BudgetTokens=%d, want 0 (uncapped)", s.Engine, s.BudgetTokens)
			}
		case StepLossyDropped, StepLossyTruncated:
			if s.BudgetTokens != 1000 {
				t.Errorf("step %q: BudgetTokens=%d, want 1000", s.Engine, s.BudgetTokens)
			}
		}
	}
	// Zero budget = no target: lossy steps uncapped.
	p, err = ResolveMode(ModeAggressive, 0, avail)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		if (s.Engine == StepLossyDropped || s.Engine == StepLossyTruncated) && s.BudgetTokens != 0 {
			t.Errorf("step %q: BudgetTokens=%d with zero budget, want 0", s.Engine, s.BudgetTokens)
		}
	}
}

// TestResolveModeAvailabilityToggle proves the mapping keys off
// availability, not hardcoded truth: flip Caveman off and standard
// becomes unavailable (its Caveman step is the only unavailable
// one); flip lossless off and lite stops being available.
func TestResolveModeAvailabilityToggle(t *testing.T) {
	avail := DefaultAvailability()
	avail.Caveman = false
	p, err := ResolveMode(ModeStandard, 0, avail)
	if err != nil {
		t.Fatal(err)
	}
	if p.Available {
		t.Fatalf("standard with Caveman unavailable: Available=true, want false")
	}
	if len(p.Unavailable) != 1 || p.Unavailable[0] != EngineCaveman {
		t.Fatalf("standard with Caveman unavailable: Unavailable=%v, want [%q]", p.Unavailable, EngineCaveman)
	}
	equalStrings(t, stepEngines(t, p), []string{StepWhitespace, StepDedupeSystem, StepToolResults, EngineSessionDedup, EngineHeadroom, EngineCaveman})

	avail2 := DefaultAvailability()
	avail2.Lossless = false
	p, err = ResolveMode(ModeLite, 0, avail2)
	if err != nil {
		t.Fatal(err)
	}
	if p.Available {
		t.Fatal("lite with Lossless=false: Available=true, want false")
	}
	if len(p.Unavailable) != 3 {
		t.Fatalf("lite with Lossless=false: Unavailable=%v, want all 3 lossless steps", p.Unavailable)
	}

	// Every unavailable step carries a non-empty reason.
	avail3 := DefaultAvailability()
	for _, m := range []Mode{ModeStandard, ModeAggressive, ModeUltra, ModeRTK, ModeStacked} {
		p, err := ResolveMode(m, 0, avail3)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range p.Steps {
			if !s.Available && strings.TrimSpace(s.UnavailableReason) == "" {
				t.Errorf("mode %q step %q unavailable with empty reason", m, s.Engine)
			}
			if s.Available && s.UnavailableReason != "" {
				t.Errorf("mode %q step %q available but carries reason %q", m, s.Engine, s.UnavailableReason)
			}
		}
	}
	// Flip headroom off: standard's headroom step becomes the
	// only unavailable step.
	avail4 := DefaultAvailability()
	avail4.Headroom = false
	p, err = ResolveMode(ModeStandard, 0, avail4)
	if err != nil {
		t.Fatal(err)
	}
	if p.Available {
		t.Fatalf("standard with headroom unavailable: Available=true, want false")
	}
	if len(p.Unavailable) != 1 || p.Unavailable[0] != EngineHeadroom {
		t.Fatalf("standard with headroom unavailable: Unavailable=%v, want [%q]", p.Unavailable, EngineHeadroom)
	}
}

func TestAutoTrigger(t *testing.T) {
	cfg := DefaultAutoTriggerConfig() // threshold 8000
	cases := []struct {
		prompt, tool int
		want         Mode
	}{
		{0, 0, ModeOff},             // empty
		{-5, 0, ModeOff},            // negative
		{100, 0, ModeOff},           // small prompt -> none
		{7999, 0, ModeOff},          // just under threshold
		{8000, 0, ModeLite},         // at threshold
		{12000, 0, ModeLite},        // 1x-2x
		{15999, 0, ModeLite},        // just under 2x
		{16000, 0, ModeStandard},    // 2x
		{30000, 0, ModeStandard},    // 2x-4x
		{32000, 0, ModeAggressive},  // 4x
		{60000, 0, ModeAggressive},  // 4x-8x
		{64000, 0, ModeUltra},       // 8x
		{100000, 0, ModeUltra},      // large prompt -> strongest single mode
		{16000, 9000, ModeRTK},      // tool-heavy (>=50%) at 2x -> rtk
		{20000, 9999, ModeStandard}, // tool just under half -> size rule wins
		{64000, 40000, ModeStacked}, // tool-heavy at 8x -> stacked
		{100000, 60000, ModeStacked},
	}
	for _, c := range cases {
		got, reason := AutoTrigger(AutoTriggerInput{PromptTokens: c.prompt, ToolTokens: c.tool}, cfg)
		if got != c.want {
			t.Errorf("AutoTrigger(%d prompt, %d tool) = %q (%s), want %q", c.prompt, c.tool, got, reason, c.want)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("AutoTrigger(%d, %d): empty reason", c.prompt, c.tool)
		}
	}
	// Zero config takes the defaults (threshold 8000, not 0).
	got, _ := AutoTrigger(AutoTriggerInput{PromptTokens: 8000}, AutoTriggerConfig{})
	if got != ModeLite {
		t.Errorf("AutoTrigger with zero config at 8000 tokens = %q, want lite (default threshold)", got)
	}
	// Deterministic: same input, same output, twice.
	a, _ := AutoTrigger(AutoTriggerInput{PromptTokens: 50000, ToolTokens: 1000}, cfg)
	b, _ := AutoTrigger(AutoTriggerInput{PromptTokens: 50000, ToolTokens: 1000}, cfg)
	if a != b {
		t.Errorf("AutoTrigger not deterministic: %q vs %q", a, b)
	}
}

func TestEstimateAfterTokens(t *testing.T) {
	// Off is exact; lite uses the MEASURED M7.1 factor 0.902.
	after, src := EstimateAfterTokens(ModeOff, 10000)
	if after != 10000 || src != EstimateExact {
		t.Errorf("off estimate = (%d, %q), want (10000, exact)", after, src)
	}
	after, src = EstimateAfterTokens(ModeLite, 10000)
	if after != 9020 || src != EstimateMeasured {
		t.Errorf("lite estimate = (%d, %q), want (9020, measured-m7.1-corpus)", after, src)
	}
	// Every non-off factor is MEASURED on the A7.2 corpus (pinned by
	// TestMeasureModeTotalsPinned in evalharness): no published planning
	// factors remain.
	for _, tc := range []struct {
		mode Mode
		want int
	}{
		{ModeStandard, 6310}, {ModeAggressive, 5990}, {ModeUltra, 6899},
		{ModeRTK, 6800}, {ModeStacked, 6770},
	} {
		after, src = EstimateAfterTokens(tc.mode, 10000)
		if after != tc.want || src != EstimateMeasured {
			t.Errorf("%s estimate = (%d, %q), want (%d, measured)", tc.mode, after, src, tc.want)
		}
	}
	after, _ = EstimateAfterTokens(ModeLite, 0)
	if after != 0 {
		t.Errorf("lite estimate at 0 tokens = %d, want 0", after)
	}
}

// TestDialCheapestFitting checks the dial under TODAY's
// availability (off, lite, standard, rtk and stacked are live
// since the M7 merge wave; aggressive and ultra are not) and under
// a hypothetical all-available build (proving the escalation logic
// itself works and will engage as the remaining engines land).
func TestDialCheapestFitting(t *testing.T) {
	avail := DefaultAvailability()
	// Already fits: cheapest is off, no escalation, exact fit.
	res, err := PickCheapestFitting(5000, 8000, avail)
	if err != nil {
		t.Fatal(err)
	}
	if res.SelectedMode != ModeOff || !res.Fit || res.EstimatedAfterTokens != 5000 {
		t.Errorf("already-fits dial = %+v, want off/fit/5000", res)
	}
	// Needs lite: 10000 tokens, budget 9500. Lite estimates 9020
	// (fits); off estimates 10000 (does not).
	res, err = PickCheapestFitting(10000, 9500, avail)
	if err != nil {
		t.Fatal(err)
	}
	if res.SelectedMode != ModeLite || !res.Fit || res.EstimatedAfterTokens != 9020 {
		t.Errorf("needs-lite dial = %+v, want lite/fit/9020", res)
	}
	if res.EstimateSource != EstimateMeasured {
		t.Errorf("needs-lite estimate source = %q, want measured", res.EstimateSource)
	}
	// Needs standard: budget 8000, prompt 10000. Lite estimates
	// 9020 > 8000; standard estimates 6310 (MEASURED, fits) and is the
	// cheapest fitting mode. Aggressive and ultra are live now too,
	// but standard is the cheapest fitting — the dial stops there.
	res, err = PickCheapestFitting(10000, 8000, avail)
	if err != nil {
		t.Fatal(err)
	}
	if res.SelectedMode != ModeStandard || !res.Fit || res.EstimatedAfterTokens != 6310 {
		t.Errorf("needs-standard dial = %+v, want standard/fit/6310", res)
	}
	if res.EstimateSource != EstimateMeasured {
		t.Errorf("needs-standard estimate source = %q, want measured", res.EstimateSource)
	}
	if res.StrongestAvailable != ModeStacked {
		t.Errorf("StrongestAvailable = %q, want stacked", res.StrongestAvailable)
	}
	// Nothing available fits: budget 2000, prompt 10000. With the
	// full default availability every mode from lite up is live, so
	// use a LIMITED availability (aggressive + ultra engines off) to
	// keep the skip-recording intent: lite 9020 no, standard 6310 no,
	// stacked 6770 no — aggressive and ultra are unavailable and must
	// be NAMED in SkippedUnavailable, not silently skipped.
	limited := avail
	limited.Summarization = false
	limited.MessageAging = false
	limited.SLMTier = false
	limited.HeuristicPruning = false
	res, err = PickCheapestFitting(10000, 4000, limited)
	if err != nil {
		t.Fatal(err)
	}
	if res.SelectedMode != ModeStacked || res.Fit {
		t.Errorf("no-fit dial = %+v, want stacked/no-fit", res)
	}
	if res.EstimatedAfterTokens != 6770 {
		t.Errorf("no-fit dial estimate = %d, want 6770", res.EstimatedAfterTokens)
	}
	if res.StrongestAvailable != ModeStacked {
		t.Errorf("StrongestAvailable = %q, want stacked", res.StrongestAvailable)
	}
	skipped := map[Mode]bool{}
	for _, s := range res.SkippedUnavailable {
		skipped[s.Mode] = true
		if strings.TrimSpace(s.Reason) == "" {
			t.Errorf("skipped mode %q has empty reason", s.Mode)
		}
	}
	for _, m := range []Mode{ModeAggressive, ModeUltra} {
		if !skipped[m] {
			t.Errorf("no-fit dial did not record skipped unavailable mode %q: %v", m, res.SkippedUnavailable)
		}
	}
	for _, m := range []Mode{ModeLite, ModeStandard, ModeRTK, ModeStacked} {
		if skipped[m] {
			t.Errorf("no-fit dial wrongly recorded available mode %q as skipped: %v", m, res.SkippedUnavailable)
		}
	}
	// Errors: no budget, negative prompt.
	if _, err := PickCheapestFitting(10000, 0, avail); err == nil {
		t.Error("PickCheapestFitting with budget 0 accepted, want error")
	}
	if _, err := PickCheapestFitting(-1, 8000, avail); err == nil {
		t.Error("PickCheapestFitting with negative prompt accepted, want error")
	}

	// All-available build: the dial walks up EXACTLY as far as
	// needed. 10000 tokens, budget 6100: lite 9020 no, standard
	// 6310 no, aggressive 5990 yes -> aggressive.
	all := EngineAvailability{Lossless: true, LossyDropTruncate: true, RTK: true, Caveman: true, SessionDedup: true, Headroom: true, MessageAging: true, Summarization: true, HeuristicPruning: true, SLMTier: true}
	res, err = PickCheapestFitting(10000, 6100, all)
	if err != nil {
		t.Fatal(err)
	}
	if res.SelectedMode != ModeAggressive || !res.Fit || res.EstimatedAfterTokens != 5990 {
		t.Errorf("all-available dial = %+v, want aggressive/fit/5990", res)
	}
	if len(res.SkippedUnavailable) != 0 {
		t.Errorf("all-available dial skipped %v, want none", res.SkippedUnavailable)
	}
	// Same build, budget 4000: no measured mode's estimate fits
	// (standard 6310, aggressive 5990, ultra 6899, stacked 6770) —
	// the dial stops at the strongest available mode, honest miss.
	res, err = PickCheapestFitting(10000, 4000, all)
	if err != nil {
		t.Fatal(err)
	}
	if res.SelectedMode != ModeStacked || res.Fit {
		t.Errorf("no-fit all-available dial = %+v, want stacked/no-fit", res)
	}
}

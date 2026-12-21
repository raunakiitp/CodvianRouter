package evalharness

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

//go:embed compression_budget.json
var compressionBudgetPinJSON []byte

const compressionBudgetTolerance = 0.02

// TestCompressionBudgetGate is the G23 compression-budget ratchet.
//
// It measures every named mode over the fixed 13-case real-BPE corpus
// with exact BPE counts (MeasureMode/ModeTotalsFor) and compares the
// measured output/input factor against the checked-in
// compression_budget.json. A factor that drifts more than 2% from its
// pinned value fails the build, whether the pipeline lost compression
// (factor up) or gained it (factor down): a change that size is a
// behavioral change a reviewer must see.
//
// The gate is a ratchet, not a snapshot assertion. To move a pin
// deliberately, refresh the checked-in file in the same PR and state
// why:
//
//	COMPRESSION_BUDGET_UPDATE=1 COMPRESSION_BUDGET_REASON="explain the pipeline change" \
//		go test ./internal/compress/evalharness/ -run TestCompressionBudgetGate -count=1
//
// The command refuses to rewrite the file when factors change and no
// reason is supplied. The updated compression_budget.json and the
// reason must both be in the same PR.
func TestCompressionBudgetGate(t *testing.T) {
	const corpusID = "internal/compress/evalharness/corpus.go"

	pin, err := parseCompressionBudgetPin(compressionBudgetPinJSON)
	if err != nil {
		t.Fatalf("compression budget gate: %v", err)
	}
	if pin.Schema != 1 {
		t.Fatalf("compression budget gate: unsupported ratchet schema %d (want 1)", pin.Schema)
	}
	if pin.Model != DefaultModel {
		t.Fatalf("compression budget gate: ratchet model %q, harness model %q", pin.Model, DefaultModel)
	}
	if pin.Corpus != corpusID {
		t.Fatalf("compression budget gate: ratchet corpus %q, want %q", pin.Corpus, corpusID)
	}
	if pin.CorpusCases != len(Corpus()) {
		t.Fatalf("compression budget gate: ratchet records %d corpus cases, the corpus has %d; refresh the ratchet with a reason", pin.CorpusCases, len(Corpus()))
	}
	if len(pin.Modes) != len(measuredModes) {
		t.Fatalf("compression budget gate: ratchet has %d modes, harness measures %d", len(pin.Modes), len(measuredModes))
	}

	measuredTotals, err := MeasureMode("", Corpus())
	if err != nil {
		t.Fatalf("compression budget gate: measurement failed: %v", err)
	}
	measured := make(map[string]ModeTotals, len(measuredTotals))
	for _, tm := range ModeTotalsFor(measuredTotals) {
		measured[tm.Mode] = tm
	}
	pinned := make(map[string]compressionBudgetPinMode, len(pin.Modes))
	for _, m := range pin.Modes {
		if _, dup := pinned[m.Mode]; dup {
			t.Fatalf("compression budget gate: duplicate mode %q in ratchet", m.Mode)
		}
		pinned[m.Mode] = m
	}

	rows := make([]compressionBudgetRow, 0, len(measuredModes))
	var problems []string
	for _, name := range measuredModes {
		tm, ok := measured[name]
		if !ok {
			t.Fatalf("compression budget gate: harness did not measure mode %q", name)
		}
		p, ok := pinned[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: missing from the ratchet", name))
			continue
		}
		if p.Factor <= 0 {
			problems = append(problems, fmt.Sprintf("%s: pinned factor must be > 0, got %v", name, p.Factor))
			continue
		}
		drift := math.Abs(tm.Factor-float64(p.Factor)) / float64(p.Factor)
		rows = append(rows, compressionBudgetRow{
			Mode:         name,
			Factor:       tm.Factor,
			InputTokens:  tm.InputTokens,
			OutputTokens: tm.OutputTokens,
			Pinned:       float64(p.Factor),
			Drift:        drift,
		})
		if drift > compressionBudgetTolerance {
			problems = append(problems, fmt.Sprintf("%s: measured %.6f vs pinned %.3f, drift %.2f%% (limit %.0f%%)",
				name, tm.Factor, float64(p.Factor), drift*100, compressionBudgetTolerance*100))
		}
	}
	for name := range measured {
		if _, ok := pinned[name]; !ok {
			problems = append(problems, fmt.Sprintf("%s: measured mode is missing from the ratchet", name))
		}
	}

	t.Logf("compression budget gate: %d modes, fixed 13-case real-BPE corpus, exact BPE counts, %.0f%% tolerance",
		len(rows), compressionBudgetTolerance*100)
	t.Logf("%-11s %12s %10s %8s %8s %8s  %s", "mode", "measured", "pinned", "drift", "input", "output", "status")
	for _, r := range rows {
		status := "PASS"
		if r.Drift > compressionBudgetTolerance {
			status = "FAIL"
		}
		t.Logf("%-11s %12.6f %10.3f %7.2f%% %8d %8d  %s",
			r.Mode, r.Factor, r.Pinned, r.Drift*100, r.InputTokens, r.OutputTokens, status)
	}

	// G15: the tier-active ultra measurement is ratcheted here too.
	tierUltra, terr := measureTierUltraFactor()
	if terr != nil {
		t.Fatalf("compression budget gate: tier-active measurement failed: %v", terr)
	}
	agg := measured["aggressive"].Factor
	if tierUltra >= agg {
		problems = append(problems, fmt.Sprintf("tier-active ultra %.6f does not beat aggressive %.6f", tierUltra, agg))
	}
	tierDrift := 0.0
	if pin.TierUltraFactor <= 0 {
		problems = append(problems, "tier_ultra_factor: missing from the ratchet")
	} else {
		tierDrift = math.Abs(tierUltra-float64(pin.TierUltraFactor)) / float64(pin.TierUltraFactor)
		if tierDrift > compressionBudgetTolerance {
			problems = append(problems, fmt.Sprintf("tier-active ultra: measured %.6f vs pinned %.3f, drift %.2f%% (limit %.0f%%)",
				tierUltra, float64(pin.TierUltraFactor), tierDrift*100, compressionBudgetTolerance*100))
		}
	}

	t.Logf("%-11s %12.6f %10.3f %7.2f%% %8s %8s  %s", "ultra+tier", tierUltra, float64(pin.TierUltraFactor), tierDrift*100, "-", "-",
		map[bool]string{true: "PASS", false: "FAIL"}[pin.TierUltraFactor > 0 && tierDrift <= compressionBudgetTolerance])

	if os.Getenv("COMPRESSION_BUDGET_UPDATE") == "1" {
		updateCompressionBudgetTier(t, pin, tierUltra)
		updateCompressionBudget(t, pin, measured)
		return
	}

	if len(problems) > 0 {
		t.Fatalf("compression budget gate: FAIL — %d mode(s) drift more than %.0f%% from the checked-in ratchet:\n  %s\n\n"+
			"To ratchet a legitimate change, review the measurement and refresh the pin in the same PR with a reason:\n"+
			"  COMPRESSION_BUDGET_UPDATE=1 COMPRESSION_BUDGET_REASON=\"...\" go test ./internal/compress/evalharness/ -run TestCompressionBudgetGate -count=1\n"+
			"The updated compression_budget.json and the reason must both be in the PR.",
			len(problems), compressionBudgetTolerance*100, strings.Join(problems, "\n  "))
	}
	t.Logf("compression budget gate: PASS — all %d modes are within %.0f%% of the checked-in ratchet",
		len(rows), compressionBudgetTolerance*100)
}

// measureTierUltraFactor measures the ultra mode over the corpus with
// the documented SLM/LLM tier stub configured (the same stub the A7.3
// tier test drives) and returns the measured output/input factor. It
// is the ratcheted proof that the tier beats the heuristic-only ultra.
func measureTierUltraFactor() (float64, error) {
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
	rows, err := MeasureModeWithOptions("", Corpus(), MeasureModeOptions{
		Apply: compress.ApplyOptions{Tier: tier},
	})
	if err != nil {
		return 0, err
	}
	for _, tm := range ModeTotalsFor(rows) {
		if tm.Mode == "ultra" {
			if calls["slm"] == 0 {
				return 0, fmt.Errorf("the SLM tier endpoint was never called")
			}
			return tm.Factor, nil
		}
	}
	return 0, fmt.Errorf("the harness did not measure the ultra mode")
}

// updateCompressionBudgetTier records the measured tier-active ultra
// factor into the ratchet (inside the same reason-gated update path).
func updateCompressionBudgetTier(t *testing.T, pin compressionBudgetPin, tierUltra float64) {
	if pin.TierUltraFactor > 0 && math.Abs(tierUltra-float64(pin.TierUltraFactor))/float64(pin.TierUltraFactor) <= compressionBudgetTolerance {
		return
	}
	path := "compression_budget.json"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("compression budget gate: read %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("compression budget gate: parse %s: %v", path, err)
	}
	doc["tier_ultra_factor"] = budgetFactor(math.Round(tierUltra*1000) / 1000)
	doc["tier_ultra_note"] = "ultra with the documented SLM/LLM tier stub configured; must stay strictly below the pinned aggressive factor (G15)"
	out, err := json.MarshalIndent(doc, "", " ")
	if err != nil {
		t.Fatalf("compression budget gate: encode %s: %v", path, err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		t.Fatalf("compression budget gate: write %s: %v", path, err)
	}
	t.Logf("compression budget gate: recorded tier_ultra_factor %.3f", tierUltra)
}

type compressionBudgetRow struct {
	Mode         string
	Factor       float64
	InputTokens  int
	OutputTokens int
	Pinned       float64
	Drift        float64
}

// budgetFactor marshals with a fixed three decimals so the checked-in
// ratchet stays diff-friendly and matches the published factors.
type budgetFactor float64

func (f budgetFactor) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatFloat(float64(f), 'f', 3, 64)), nil
}

type compressionBudgetPinMode struct {
	Mode         string       `json:"mode"`
	Factor       budgetFactor `json:"factor"`
	InputTokens  int          `json:"input_tokens"`
	OutputTokens int          `json:"output_tokens"`
}

type compressionBudgetPin struct {
	Schema      int                        `json:"schema"`
	Model       string                     `json:"model"`
	Corpus      string                     `json:"corpus"`
	CorpusCases int                        `json:"corpus_cases"`
	MeasuredOn  string                     `json:"measured_on"`
	LastReason  string                     `json:"last_reason"`
	Modes       []compressionBudgetPinMode `json:"modes"`
	// TierUltraFactor is the G15 ratchet for the ultra mode WITH the
	// documented SLM/LLM tier stub configured (a weak 60%-rune SLM
	// escalating to a budget-honouring LLM — see tierStub). It is the
	// measured proof that the tier closes the gap the heuristic-only
	// ultra leaves: the value must stay strictly below the pinned
	// aggressive factor, and a drift beyond tolerance fails the build.
	TierUltraFactor float64 `json:"tier_ultra_factor,omitempty"`
	TierUltraNote   string  `json:"tier_ultra_note,omitempty"`
}

func parseCompressionBudgetPin(data []byte) (compressionBudgetPin, error) {
	var pin compressionBudgetPin
	if err := json.Unmarshal(data, &pin); err != nil {
		return compressionBudgetPin{}, fmt.Errorf("parse compression_budget.json: %w", err)
	}
	return pin, nil
}

func pinnedMode(pin compressionBudgetPin, name string) (compressionBudgetPinMode, bool) {
	for _, m := range pin.Modes {
		if m.Mode == name {
			return m, true
		}
	}
	return compressionBudgetPinMode{}, false
}

func updateCompressionBudget(t *testing.T, pin compressionBudgetPin, measured map[string]ModeTotals) {
	reason := strings.TrimSpace(os.Getenv("COMPRESSION_BUDGET_REASON"))
	updated := make([]compressionBudgetPinMode, 0, len(measuredModes))
	var changes []string
	for _, name := range measuredModes {
		tm, ok := measured[name]
		if !ok {
			t.Fatalf("compression budget gate: cannot update: mode %q not measured", name)
		}
		rounded := budgetFactor(math.Round(tm.Factor*1000) / 1000)
		mode := compressionBudgetPinMode{
			Mode:         name,
			Factor:       rounded,
			InputTokens:  tm.InputTokens,
			OutputTokens: tm.OutputTokens,
		}
		updated = append(updated, mode)
		p, ok := pinnedMode(pin, name)
		if !ok {
			changes = append(changes, fmt.Sprintf("%s: missing -> %.3f", name, float64(rounded)))
			continue
		}
		if p.Factor != rounded || p.InputTokens != tm.InputTokens || p.OutputTokens != tm.OutputTokens {
			changes = append(changes, fmt.Sprintf("%s: %.3f -> %.3f", name, float64(p.Factor), float64(rounded)))
		}
	}
	corpusChanged := pin.CorpusCases != len(Corpus())
	if len(changes) == 0 && !corpusChanged {
		t.Logf("compression budget gate: ratchet is current (%d modes); nothing to update", len(pin.Modes))
		return
	}
	if reason == "" {
		t.Fatalf("compression budget gate: refusing to rewrite compression_budget.json: the ratchet would change (%s) and COMPRESSION_BUDGET_REASON is empty. Set the reason and include it in the PR.",
			strings.Join(changes, "; "))
	}
	// Re-measure the tier-active ultra factor so the ratchet keeps a
	// current proof that the tier beats aggressive offline (G15).
	tierUltra, tierErr := measureTierUltraFactor()
	tierUltraFactor := 0.0
	tierUltraNote := "ultra with the documented SLM/LLM tier stub configured; must stay strictly below the pinned aggressive factor (G15)"
	if tierErr != nil {
		t.Logf("compression budget gate: could not re-measure tier-active ultra: %v; preserving prior pin", tierErr)
		tierUltraFactor = pin.TierUltraFactor
		tierUltraNote = pin.TierUltraNote
	} else {
		tierUltraFactor = tierUltra
		tierUltraNote = "ultra with the documented SLM/LLM tier stub configured; must stay strictly below the pinned aggressive factor (G15)"
	}
	newPin := compressionBudgetPin{
		Schema:          pin.Schema,
		Model:           pin.Model,
		Corpus:          pin.Corpus,
		CorpusCases:     len(Corpus()),
		MeasuredOn:      time.Now().UTC().Format("2006-01-02"),
		LastReason:      reason,
		Modes:           updated,
		TierUltraFactor: tierUltraFactor,
		TierUltraNote:   tierUltraNote,
	}
	data, err := json.MarshalIndent(newPin, "", "  ")
	if err != nil {
		t.Fatalf("compression budget gate: marshal ratchet: %v", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile("compression_budget.json", data, 0o644); err != nil {
		t.Fatalf("compression budget gate: write compression_budget.json: %v", err)
	}
	t.Logf("compression budget gate: updated compression_budget.json (%d change(s), reason: %s)", len(changes)+boolToInt(corpusChanged), reason)
	for _, c := range changes {
		t.Logf("  %s", c)
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

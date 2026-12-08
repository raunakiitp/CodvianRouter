package evalharness

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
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

	if os.Getenv("COMPRESSION_BUDGET_UPDATE") == "1" {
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
	newPin := compressionBudgetPin{
		Schema:      pin.Schema,
		Model:       pin.Model,
		Corpus:      pin.Corpus,
		CorpusCases: len(Corpus()),
		MeasuredOn:  time.Now().UTC().Format("2006-01-02"),
		LastReason:  reason,
		Modes:       updated,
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

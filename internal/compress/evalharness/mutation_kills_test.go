package evalharness

// Boundary-exact tests for the harness arithmetic: totals, the
// saved-token identity, and the rendered table. Each assertion
// pins an exact number so a changed comparison or operator in
// Measure/Total/RenderTable fails here.

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

func TestTotalExactSumsAndPct(t *testing.T) {
	results := []Result{
		{Engine: EngineLossless, InputTokens: 200, OutputTokens: 150, SavedTokens: 50},
		{Engine: EngineLossy, InputTokens: 999, OutputTokens: 1, SavedTokens: 998},
		{Engine: EngineLossless, InputTokens: 100, OutputTokens: 100, SavedTokens: 0},
	}
	tot := Total(results, EngineLossless)
	if tot.Cases != 2 || tot.InputTokens != 300 || tot.SavedTokens != 50 {
		t.Fatalf("Total = %+v, want Cases 2 Input 300 Saved 50", tot)
	}
	if tot.SavedPct != 100.0*50.0/300.0 {
		t.Fatalf("Total SavedPct = %v, want %v", tot.SavedPct, 100.0*50.0/300.0)
	}
	// Zero-input total: SavedPct stays 0, never NaN from 0/0.
	zero := Total([]Result{{Engine: EngineLossy}}, EngineLossy)
	if zero.SavedPct != 0 || zero.Cases != 1 {
		t.Fatalf("Total zero = %+v, want SavedPct 0 Cases 1", zero)
	}
	none := Total(results, EngineLossy)
	if none.Cases != 1 || none.InputTokens != 999 {
		t.Fatalf("Total lossy = %+v, want Cases 1 Input 999", none)
	}
}

func TestMeasureExactIdentityAndInflation(t *testing.T) {
	model := DefaultModel
	original := []provider.Message{{Role: "user", Content: "hello world this is a prompt with several words in it"}}
	same := []provider.Message{{Role: "user", Content: "hello world this is a prompt with several words in it"}}
	c := Case{Name: "identity", Category: "test"}

	in, err := tokencount.CountPrompt(model, original)
	if err != nil {
		t.Fatal(err)
	}
	// Identical output: SavedTokens is exactly 0 and that is not
	// inflation.
	r, err := Measure(model, c, EngineLossless, original, same)
	if err != nil {
		t.Fatalf("Measure identity: %v", err)
	}
	if r.InputTokens != in.Tokens || r.OutputTokens != in.Tokens || r.SavedTokens != 0 || r.SavedPct != 0 {
		t.Fatalf("Measure identity = %+v, want in=out=%d saved=0 pct=0", r, in.Tokens)
	}
	// Shorter output: SavedTokens is exactly in-out, SavedPct the
	// exact percentage.
	shorter := []provider.Message{{Role: "user", Content: "hello"}}
	out, err := tokencount.CountPrompt(model, shorter)
	if err != nil {
		t.Fatal(err)
	}
	r, err = Measure(model, c, EngineLossless, original, shorter)
	if err != nil {
		t.Fatalf("Measure shorter: %v", err)
	}
	wantSaved := in.Tokens - out.Tokens
	if r.SavedTokens != wantSaved {
		t.Fatalf("SavedTokens = %d, want %d", r.SavedTokens, wantSaved)
	}
	if wantPct := 100 * float64(wantSaved) / float64(in.Tokens); r.SavedPct != wantPct {
		t.Fatalf("SavedPct = %v, want %v", r.SavedPct, wantPct)
	}
	// Longer output is inflation and must error.
	if _, err := Measure(model, c, EngineLossless, shorter, original); err == nil {
		t.Fatal("Measure inflation must error")
	}
}

func TestRenderTableExactRows(t *testing.T) {
	results := []Result{
		{CaseName: "alpha", Engine: EngineLossless, InputTokens: 200, OutputTokens: 150, SavedTokens: 50, SavedPct: 25, LosslessVerified: true},
		{CaseName: "alpha", Engine: EngineLossy, InputTokens: 200, OutputTokens: 120, SavedTokens: 80, SavedPct: 40, LossyApplied: true},
		{CaseName: "beta", Engine: EngineLossless, InputTokens: 100, OutputTokens: 100, SavedTokens: 0, SavedPct: 0, LosslessVerified: false},
	}
	table := RenderTable(results)
	for _, want := range []string{
		"verified",
		"lossy-applied",
		"NOT-VERIFIED",
	} {
		if !strings.Contains(table, want) {
			t.Fatalf("table missing %q:\n%s", want, table)
		}
	}
	// TOTAL rows: lossless in=300 out=250 saved=50; lossy in=200
	// out=120 saved=80. The out column is input-saved, exactly.
	lines := strings.Split(strings.TrimRight(table, "\n"), "\n")
	var totals []string
	for _, ln := range lines {
		if strings.HasPrefix(ln, "TOTAL") {
			totals = append(totals, ln)
		}
	}
	if len(totals) != 2 {
		t.Fatalf("want 2 TOTAL rows, got %d:\n%s", len(totals), table)
	}
	if !strings.Contains(totals[0], "300") || !strings.Contains(totals[0], "250") || !strings.Contains(totals[0], "50") {
		t.Fatalf("lossless TOTAL row wrong: %q", totals[0])
	}
	if !strings.Contains(totals[1], "200") || !strings.Contains(totals[1], "120") || !strings.Contains(totals[1], "80") {
		t.Fatalf("lossy TOTAL row wrong: %q", totals[1])
	}
	// Deterministic: rendering twice is byte-identical.
	if RenderTable(results) != table {
		t.Fatal("RenderTable is not deterministic")
	}
}

func TestMedianExact(t *testing.T) {
	if got := median(nil); got != 0 {
		t.Fatalf("median(nil) = %v, want 0", got)
	}
	if got := median([]float64{1, 3, 5}); got != 3 {
		t.Fatalf("median odd = %v, want 3", got)
	}
	if got := median([]float64{1, 3, 5, 9}); got != 4 {
		t.Fatalf("median even = %v, want 4", got)
	}
	if got := median([]float64{7}); got != 7 {
		t.Fatalf("median single = %v, want 7", got)
	}
}

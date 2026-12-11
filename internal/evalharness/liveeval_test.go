// Tests for the live-provider eval harness's hard cost cap.
//
// The proofs here run against a REAL ledger (sqlite in a temp dir) and
// REAL pricing entries: the engine is a counting engine that returns a
// real-shaped response with a real token split, so every recorded row
// prices from the price map exactly like a real provider call would.
// What is proven is the cap mechanics — that no provider call is made
// once the ledger's recorded KindEval spend for the run reaches the
// cap — not that any real upstream was contacted (unit tests never
// spend credits).
package evalharness

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// capTestPrices prices cap-test-model so one engine call with the
// countedEngine's fixed usage costs exactly $3.00: 1,000,000 prompt
// tokens at $2.00 per 1M + 500,000 completion tokens at $2.00 per 1M.
var capTestPrices = ledger.Prices{
	ledger.PriceKey{Model: "cap-test-model"}: ledger.ModelPrice{
		PromptPerToken:     2.0 / 1e6,
		CompletionPerToken: 2.0 / 1e6,
	},
}

// countedEngine counts Chat calls and answers with a fixed real-shaped
// response and usage. It is a test double for the WIRE, not for the
// ledger or the prices: spend is recorded into a real ledger and
// priced from real entries, which is the whole point — the cap proves
// itself against recorded spend.
type countedEngine struct {
	mu    sync.Mutex
	calls int
}

func (e *countedEngine) callsMade() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

func (e *countedEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	e.mu.Lock()
	e.calls++
	e.mu.Unlock()
	return &provider.ChatResponse{
		Content: "ok",
		Model:   req.Model,
		Usage: provider.Usage{
			PromptTokens:     1_000_000,
			CompletionTokens: 500_000,
			TotalTokens:      1_500_000,
		},
	}, nil
}

func capTestCases(n int) []eval.Case {
	cases := make([]eval.Case, n)
	for i := range cases {
		cases[i] = eval.Case{
			ID:          fmt.Sprintf("cap-case-%03d", i+1),
			Prompt:      "say ok",
			ExpectExact: "ok",
			Strategy:    "exact",
		}
	}
	return cases
}

func openRunLedger(t *testing.T) *ledger.Ledger {
	t.Helper()
	l, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestLiveEvalCostCap(t *testing.T) {
	ctx := context.Background()

	t.Run("aborts before the first call whose recorded spend reached the cap", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		cfg := &Config{
			Engine:   eng,
			Ledger:   l,
			Prices:   capTestPrices,
			Model:    "cap-test-model",
			CapUSD:   7.0, // $3.00 per call: 0 → 3 → 6 → 9; the 4th call must never happen
			MaxCases: 10,
		}
		summary, err := cfg.Run(ctx, capTestCases(10))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got := eng.callsMade(); got != 3 {
			t.Errorf("provider calls = %d, want 3 (cap $7, $3/call: 4th call must be refused)", got)
		}
		if !summary.AbortedByCap {
			t.Errorf("AbortedByCap = false, want true")
		}
		if summary.CasesRun != 3 {
			t.Errorf("CasesRun = %d, want 3", summary.CasesRun)
		}
		if summary.CasesRequested != 10 {
			t.Errorf("CasesRequested = %d, want 10", summary.CasesRequested)
		}
		if !summary.SpendKnown || summary.SpendUSD < 7.0 {
			t.Errorf("recorded spend = $%.4f (known=%v), want >= $7.00 known", summary.SpendUSD, summary.SpendKnown)
		}
		// The recorded KindEval spend is real ledger state, not a
		// summary field: read it back independently.
		spend, err := l.EvalSpend(ctx, summary.StartedAt, time.Time{})
		if err != nil {
			t.Fatalf("EvalSpend: %v", err)
		}
		if spend.Requests != 3 {
			t.Errorf("ledger KindEval rows = %d, want 3", spend.Requests)
		}
		if spend.CostUSD < 7.0 {
			t.Errorf("ledger KindEval spend = $%.4f, want >= $7.00", spend.CostUSD)
		}
	})

	t.Run("aborts when spend reaches the cap exactly, not only when it exceeds", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		cfg := &Config{
			Engine:   eng,
			Ledger:   l,
			Prices:   capTestPrices,
			Model:    "cap-test-model",
			CapUSD:   9.0, // after 3 calls recorded spend is exactly $9.00
			MaxCases: 10,
		}
		summary, err := cfg.Run(ctx, capTestCases(10))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got := eng.callsMade(); got != 3 {
			t.Errorf("provider calls = %d, want 3 (spend $9.00 has REACHED the $9.00 cap)", got)
		}
		if !summary.AbortedByCap {
			t.Errorf("AbortedByCap = false, want true")
		}
	})

	t.Run("run under the cap completes without aborting", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		cfg := &Config{
			Engine:   eng,
			Ledger:   l,
			Prices:   capTestPrices,
			Model:    "cap-test-model",
			CapUSD:   30.0, // 5 calls × $3.00 = $15.00, under the cap
			MaxCases: 5,
		}
		summary, err := cfg.Run(ctx, capTestCases(5))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got := eng.callsMade(); got != 5 {
			t.Errorf("provider calls = %d, want 5", got)
		}
		if summary.AbortedByCap {
			t.Errorf("AbortedByCap = true, want false")
		}
		if summary.CasesRun != 5 || summary.Passed != 5 {
			t.Errorf("CasesRun/Passed = %d/%d, want 5/5", summary.CasesRun, summary.Passed)
		}
		if summary.PassRate != 1.0 {
			t.Errorf("PassRate = %v, want 1", summary.PassRate)
		}
	})

	t.Run("unset cap env means the default of five dollars", func(t *testing.T) {
		got, err := CapFromEnv(func(string) string { return "" })
		if err != nil {
			t.Fatalf("CapFromEnv: %v", err)
		}
		if got != DefaultMaxSpendUSD {
			t.Errorf("default cap = %v, want %v", got, DefaultMaxSpendUSD)
		}
		if got != 5.0 {
			t.Errorf("default cap = %v, want the documented 5 US dollars", got)
		}
	})

	t.Run("invalid cap values are errors, never unlimited runs", func(t *testing.T) {
		for _, raw := range []string{"abc", "0", "-5", "-0.01"} {
			if _, err := ParseCapUSD(raw); err == nil {
				t.Errorf("ParseCapUSD(%q) = nil error, want error", raw)
			}
		}
		if got, err := ParseCapUSD("12.5"); err != nil || got != 12.5 {
			t.Errorf("ParseCapUSD(\"12.5\") = %v, %v, want 12.5, nil", got, err)
		}
	})

	t.Run("zero cap refuses the run with zero provider calls", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		cfg := &Config{Engine: eng, Ledger: l, Prices: capTestPrices, Model: "cap-test-model", CapUSD: 0}
		if _, err := cfg.Run(ctx, capTestCases(3)); err == nil {
			t.Fatal("Run with CapUSD=0 = nil error, want error")
		}
		if got := eng.callsMade(); got != 0 {
			t.Errorf("provider calls = %d, want 0", got)
		}
	})

	t.Run("unpriced model refuses the run with zero provider calls", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		cfg := &Config{
			Engine: eng, Ledger: l,
			Prices:   ledger.Prices{}, // no entry for the model: spend would be invisible to the cap
			Model:    "cap-test-model",
			CapUSD:   5.0,
			MaxCases: 5,
		}
		if _, err := cfg.Run(ctx, capTestCases(3)); err == nil {
			t.Fatal("Run with unpriced model = nil error, want error")
		}
		if got := eng.callsMade(); got != 0 {
			t.Errorf("provider calls = %d, want 0", got)
		}
	})

	t.Run("unreadable recorded spend refuses further provider calls", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		cfg := &Config{
			Engine: eng, Ledger: l, Prices: capTestPrices, Model: "cap-test-model",
			CapUSD: 30.0, MaxCases: 5,
		}
		if _, err := cfg.Run(ctx, capTestCases(1)); err != nil {
			t.Fatalf("warm-up Run: %v", err)
		}
		// Closing the ledger makes the spend gate unreadable: the run
		// must refuse to call before its first case rather than spend
		// spend it cannot see.
		if err := l.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		summary, err := cfg.Run(ctx, capTestCases(3))
		if err == nil {
			t.Fatal("Run over a closed ledger = nil error, want error")
		}
		if got := eng.callsMade(); got != 1 {
			t.Errorf("provider calls = %d, want 1 (only the warm-up; capped run must refuse)", got)
		}
		if summary.CasesRun != 0 {
			t.Errorf("CasesRun = %d, want 0", summary.CasesRun)
		}
	})

	t.Run("errors are setup refusals, not silent no-ops", func(t *testing.T) {
		l := openRunLedger(t)
		eng := &countedEngine{}
		if _, err := (&Config{Ledger: l, Prices: capTestPrices, Model: "cap-test-model", CapUSD: 5}).Run(ctx, capTestCases(1)); err == nil {
			t.Error("Run without engine = nil error, want error")
		}
		if _, err := (&Config{Engine: eng, Prices: capTestPrices, Model: "cap-test-model", CapUSD: 5}).Run(ctx, capTestCases(1)); err == nil {
			t.Error("Run without ledger = nil error, want error")
		}
		if _, err := (&Config{Engine: eng, Ledger: l, Model: "cap-test-model", CapUSD: 5}).Run(ctx, capTestCases(1)); err == nil {
			t.Error("Run without prices = nil error, want error")
		}
		if got := eng.callsMade(); got != 0 {
			t.Errorf("provider calls after refusals = %d, want 0", got)
		}
	})
}

func TestLiveEvalHardTwentyCaseMaximum(t *testing.T) {
	ctx := context.Background()
	l := openRunLedger(t)
	eng := &countedEngine{}
	cfg := &Config{
		Engine:   eng,
		Ledger:   l,
		Prices:   capTestPrices,
		Model:    "cap-test-model",
		CapUSD:   1000.0, // cap is no constraint here; the case ceiling is
		MaxCases: 0,      // caller passed nothing: the hard ceiling must still apply
	}
	summary, err := cfg.Run(ctx, capTestCases(25))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := eng.callsMade(); got != MaxCasesPerRun {
		t.Errorf("provider calls = %d, want %d (hard maximum)", got, MaxCasesPerRun)
	}
	if summary.CasesRun != MaxCasesPerRun {
		t.Errorf("CasesRun = %d, want %d", summary.CasesRun, MaxCasesPerRun)
	}
	if summary.CasesRequested != 25 {
		t.Errorf("CasesRequested = %d, want 25", summary.CasesRequested)
	}
	if summary.AbortedByCap {
		t.Error("AbortedByCap = true, want false (the dollar cap never tripped)")
	}
}

func TestLiveEvalClampsOverlargeMaxCases(t *testing.T) {
	ctx := context.Background()
	l := openRunLedger(t)
	eng := &countedEngine{}
	cfg := &Config{
		Engine:   eng,
		Ledger:   l,
		Prices:   capTestPrices,
		Model:    "cap-test-model",
		CapUSD:   1000.0,
		MaxCases: 500, // above the ceiling: must clamp to 20, never run 500 calls
	}
	summary, err := cfg.Run(ctx, capTestCases(500))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if summary.CasesRun != MaxCasesPerRun {
		t.Errorf("CasesRun = %d, want %d", summary.CasesRun, MaxCasesPerRun)
	}
}

// Compile-time proof the counted engine satisfies the eval Engine
// interface the live run drives.
var _ eval.Engine = (*countedEngine)(nil)

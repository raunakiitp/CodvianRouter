// Command codvian-liveeval runs the GATED live-provider evaluation.
//
// THIS COMMAND SPENDS REAL PROVIDER CREDITS BY DESIGN when the
// operator gate is open. The spend is CAPPED IN CODE (see
// internal/evalharness): the run aborts before any further provider
// call once the ledger's recorded KindEval spend for the run reaches
// the cap (LIVE_EVAL_MAX_SPEND_USD, default 5 US dollars), and no run
// ever exceeds 20 cases. The operator enables it ONLY by setting
// LIVE_EVAL_ENABLED=true AND providing LIVE_EVAL_API_KEY — in every
// other case the command exits successfully with
// "live eval disabled: operator gate closed" and makes NO provider
// call. It is the exact binary the live-eval workflow invokes; an
// operator can also run it by hand against their own ledger.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/evalharness"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// priceEntry is one operator-supplied price line in
// LIVE_EVAL_PRICES_FILE: a real US-dollar-per-1M-token rate for the
// model under test. A run without a price for its model is refused by
// the harness: spend the ledger cannot price is spend the cap cannot
// see.
type priceEntry struct {
	Provider           string  `json:"provider"`
	Model              string  `json:"model"`
	PromptUSDPer1M     float64 `json:"prompt_usd_per_1m"`
	CompletionUSDPer1M float64 `json:"completion_usd_per_1m"`
}

const gateClosedMessage = "live eval disabled: operator gate closed"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "live-eval:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()

	// Operator gate, in code, not just in the workflow: the run needs
	// LIVE_EVAL_ENABLED exactly "true" AND a present
	// LIVE_EVAL_API_KEY. Anything else is a clean, successful no-op.
	if os.Getenv("LIVE_EVAL_ENABLED") != "true" || os.Getenv("LIVE_EVAL_API_KEY") == "" {
		fmt.Println(gateClosedMessage)
		return nil
	}

	// With the gate open, every piece of wiring is required: this is
	// a real run and a misconfiguration must fail loudly, never run
	// half-wired.
	baseURL := requireEnv("LIVE_EVAL_BASE_URL")
	model := requireEnv("LIVE_EVAL_MODEL")
	wire := os.Getenv("LIVE_EVAL_PROVIDER")
	if wire == "" {
		wire = provider.WireFormatOpenAI
	}
	capUSD, err := evalharness.CapFromEnv(os.Getenv)
	if err != nil {
		return err
	}

	client, err := provider.NewClient(baseURL, os.Getenv("LIVE_EVAL_API_KEY"), provider.WithWireFormat(wire))
	if err != nil {
		return fmt.Errorf("provider client: %w", err)
	}

	dbPath := requireEnv("LIVE_EVAL_LEDGER_DB")
	lg, err := ledger.Open(dbPath)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	defer lg.Close()

	prices, err := loadPrices(requireEnv("LIVE_EVAL_PRICES_FILE"))
	if err != nil {
		return err
	}
	cases, err := loadCases(requireEnv("LIVE_EVAL_CASES_FILE"))
	if err != nil {
		return err
	}

	scorecardPath := os.Getenv("LIVE_EVAL_SCORECARD")
	if scorecardPath == "" {
		scorecardPath = "live-eval-scorecard.json"
	}
	runsMD := os.Getenv("LIVE_EVAL_RUNS_MD")
	if runsMD == "" {
		runsMD = "docs/live-eval-runs.md"
	}

	cfg := &evalharness.Config{
		Engine:   client,
		Ledger:   lg,
		Prices:   prices,
		Model:    model,
		CapUSD:   capUSD,
		MaxCases: evalharness.MaxCasesPerRun,
		Logf:     func(f string, a ...any) { fmt.Println("live-eval:", fmt.Sprintf(f, a...)) },
	}
	summary, runErr := cfg.Run(ctx, cases)

	// The scorecard is the run's honest record — written even when the
	// run aborted (cap hit, spend unrecordable), because WHAT RAN and
	// WHAT IT COST is exactly what the operator needs to see.
	payload, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return fmt.Errorf("scorecard marshal: %w", err)
	}
	if err := os.WriteFile(scorecardPath, append(payload, '\n'), 0o644); err != nil {
		return fmt.Errorf("scorecard write: %w", err)
	}
	if err := appendRunsLine(runsMD, summary); err != nil {
		return fmt.Errorf("runs ledger append: %w", err)
	}

	fmt.Printf("live eval run %s: %d/%d cases, %d passed, pass rate %.1f%%, capped spend $%.4f (known: %v), aborted by cap: %v\n",
		summary.RunID, summary.CasesRun, summary.CasesRequested, summary.Passed,
		summary.PassRate*100, summary.SpendUSD, summary.SpendKnown, summary.AbortedByCap)
	if runErr != nil {
		return fmt.Errorf("run aborted: %w", runErr)
	}
	return nil
}

func requireEnv(name string) string {
	v := os.Getenv(name)
	if v == "" {
		fmt.Fprintf(os.Stderr, "live-eval: %s is required when the operator gate is open\n", name)
		os.Exit(1)
	}
	return v
}

func loadPrices(path string) (ledger.Prices, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("prices file %s: %w", path, err)
	}
	var entries []priceEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("prices file %s: %w", path, err)
	}
	prices := ledger.Prices{}
	for _, e := range entries {
		if e.Model == "" {
			return nil, errors.New("prices file: an entry names no model")
		}
		if e.PromptUSDPer1M < 0 || e.CompletionUSDPer1M < 0 {
			return nil, fmt.Errorf("prices file: entry for %q has a negative rate", e.Model)
		}
		key := ledger.PriceKey{Provider: e.Provider, Model: e.Model}
		prices[key] = ledger.ModelPrice{
			PromptPerToken:     e.PromptUSDPer1M / 1e6,
			CompletionPerToken: e.CompletionUSDPer1M / 1e6,
		}
	}
	return prices, nil
}

func loadCases(path string) ([]eval.Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cases file %s: %w", path, err)
	}
	var cases []eval.Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, fmt.Errorf("cases file %s: %w", path, err)
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("cases file %s: no cases", path)
	}
	for _, c := range cases {
		// A live case with no expectation spends real credits and
		// returns no verdict: refuse it. (A "none" strategy is only
		// legitimate for wiring checks against a mock, never here.)
		if strings.EqualFold(c.Strategy, "none") {
			return nil, fmt.Errorf("cases file %s: case %q uses strategy none: a live run refuses expectation-less spend", path, c.ID)
		}
	}
	return cases, nil
}

// appendRunsLine appends ONE line per run to docs/live-eval-runs.md:
// date, run id, cases run, capped spend, pass rate. The file exists in
// the repository with the table header; this appends a real row for a
// real run and never invents one.
func appendRunsLine(path string, s evalharness.RunSummary) error {
	line := fmt.Sprintf("| %s | %s | %d | $%.4f | %.1f%% |\n",
		s.StartedAt.UTC().Format("2006-01-02"), s.RunID, s.CasesRun, s.SpendUSD, s.PassRate*100)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		return err
	}
	return nil
}

// Compile-time proof the provider client satisfies the engine
// interface the capped harness drives.
var _ eval.Engine = provider.Client(nil)

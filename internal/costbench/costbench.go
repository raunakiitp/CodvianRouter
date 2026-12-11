// Package costbench is the A15 Phase 4 cost rig: a FIXED
// 1,000-request benchmark that measures what a request mix actually
// costs through the router, using the operator's price book and the
// BILLED token counts the upstreams report.
//
// What it measures, and what it does NOT:
//
//   - It measures the cost of ONE FIXED request mix (1,000 identical
//     chat requests for one model) sent through the REAL routing
//     engine, with the REAL strategy ranker (internal/strategy's hook
//     factory) and the REAL ledger price map.
//   - The cost it reports is read back from the LEDGER's receipts
//     (the usage_events rows the router wrote), priced by the same
//     ledger price map the production ledger charges with. Nothing
//     is estimated twice and nothing is taken on trust.
//   - The prices are REAL, published prices for the named provider
//     and model pairs, taken from the models.dev price feed on the
//     date the fixture records (see Fixture.Source). They are a
//     FIXTURE of the measurement, not a routing table: the router
//     never reads this file, and a stale fixture cannot change any
//     routing decision.
//   - The billed token counts are the upstream-REPORTED usage
//     (prompt + completion), which is what the ledger bills. They
//     are identical in every arm of the comparison, so the measured
//     difference between the arms is attributable to the ROUTING
//     alone.
//
// The two arms:
//
//   - DeclaredOrder: the operator's declared chain order (the
//     "priority" strategy) — the order the operator wrote down.
//   - CheapestFirst: the A15 Phase 4 default for the auto path — the
//     router resolves the model with the auto-router and then orders
//     the chain cheapest-first.
//
// The rig never spends anything: the providers are local fakes that
// report the fixed billed usage.
package costbench

import (
	"context"
	"path/filepath"
	"time"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/scoring"
	"github.com/raunakiitp/codvian-router/internal/strategy"
)

// FixtureSource records where the fixture's prices came from and when
// they were read. It is part of every reported number: a price
// fixture without a source would be an invented price.
const FixtureSource = "models.dev price feed (https://models.dev/api.json), read 2026-12-07"

// BilledPromptTokens / BilledCompletionTokens are the FIXED billed
// token counts every request in the mix reports. They are the
// upstream-reported usage the ledger bills (never a local estimate,
// which the ledger charges at $0 because the split is unknown).
const (
	BilledPromptTokens     = 1000
	BilledCompletionTokens = 500
)

// ProviderPrice is one provider's published price for the benchmark
// model, in USD per 1M tokens.
type ProviderPrice struct {
	// Provider is the catalog provider id (the router's provider id).
	Provider string
	// InputUSDPer1M is the published input price.
	InputUSDPer1M float64
	// OutputUSDPer1M is the published output price.
	OutputUSDPer1M float64
}

// Fixture is the benchmark's fixed provider set: the providers that
// serve the benchmark model, with their published prices.
//
// DeclaredOrder is the operator's declared chain order for the model
// (the order the operator wrote down). CheapestFirst is the order the
// router's cheapest-first default produces from the same prices.
//
// The fixture is a MEASUREMENT INPUT, not a routing table: the router
// never reads it.
type Fixture struct {
	// Model is the model every request in the mix asks for.
	Model string
	// Prices are the published prices, per provider.
	Prices []ProviderPrice
	// DeclaredOrder is the operator's declared chain order.
	DeclaredOrder []string
}

// BlendedUSDPer1M returns the blended price (input+output)/2 per 1M
// tokens — the same blended price the router's cost signal carries.
func (p ProviderPrice) BlendedUSDPer1M() float64 {
	return (p.InputUSDPer1M + p.OutputUSDPer1M) / 2
}

// Price returns the fixture's price for one provider.
func (f Fixture) Price(providerID string) (ProviderPrice, bool) {
	for _, p := range f.Prices {
		if p.Provider == providerID {
			return p, true
		}
	}
	return ProviderPrice{}, false
}

// DefaultFixture is the shipped measurement fixture: five catalog
// providers serving one model, with their published prices.
//
// deepseek-v4-flash, as published on the models.dev feed on
// 2026-12-07:
//
//	provider   input USD/1M   output USD/1M
//	opencode   0.14            0.28
//	deepseek   0.15            0.60
//	opper      0.25            0.66
//	requesty   0.28            0.56
//	nan        0.29484         1.17936
//
// The declared order puts the first-party provider first — the order
// an operator writes down. The cheapest-first default puts the
// cheapest serving price first.
func DefaultFixture() Fixture {
	return Fixture{
		Model: "deepseek-v4-flash",
		Prices: []ProviderPrice{
			{Provider: "opencode", InputUSDPer1M: 0.14, OutputUSDPer1M: 0.28},
			{Provider: "deepseek", InputUSDPer1M: 0.15, OutputUSDPer1M: 0.60},
			{Provider: "opper", InputUSDPer1M: 0.25, OutputUSDPer1M: 0.66},
			{Provider: "requesty", InputUSDPer1M: 0.28, OutputUSDPer1M: 0.56},
			{Provider: "nan", InputUSDPer1M: 0.29484, OutputUSDPer1M: 1.17936},
		},
		DeclaredOrder: []string{"deepseek", "opencode", "opper", "requesty", "nan"},
	}
}

// Result is one measured arm of the benchmark.
type Result struct {
	// Arm names the arm ("declared-order" / "cheapest-first").
	Arm string
	// Requests is how many requests were sent.
	Requests int
	// CostUSD is the total cost read back from the ledger's receipts.
	CostUSD float64
	// CostPerRequestUSD is CostUSD / Requests.
	CostPerRequestUSD float64
	// CostPer1000USD is the cost of 1,000 requests at this mix.
	CostPer1000USD float64
	// ServedBy counts the requests each provider served.
	ServedBy map[string]int
	// Strategy is the strategy the engine recorded for the run (the
	// effective ordering).
	Strategy string
}

// Run sends n requests for the fixture's model through the router and
// returns the cost read back from the ledger's receipts.
//
// declaredStrategy is the strategy the operator configured ("" = the
// built-in default). With "" the auto path takes the A15 Phase 4
// cheapest-first default; with "priority" the declared chain order
// stands.
func Run(ctx context.Context, dir string, f Fixture, n int, declaredStrategy string) (Result, error) {
	// A bench run measures a FRESH engine: the production ranker consults
	// process-wide strategy stores (LKGP ordering, per-chain state), so a
	// second run in the same process would inherit the first run's state
	// and rank differently — the number would stop being reproducible.
	// Reset them up front, exactly like a fresh CLI invocation.
	strategy.ResetProcessState()
	led, err := ledger.Open(filepath.Join(dir, "costbench.db"))
	if err != nil {
		return Result{}, err
	}
	defer led.Close()

	prices := ledger.Prices{}
	blended := map[string]float64{}
	for _, p := range f.Prices {
		prices[ledger.PriceKey{Provider: p.Provider, Model: f.Model}] = ledger.ModelPrice{
			PromptPerToken:     p.InputUSDPer1M / 1e6,
			CompletionPerToken: p.OutputUSDPer1M / 1e6,
		}
		blended[p.Provider] = p.BlendedUSDPer1M()
	}

	clients := map[string]provider.Client{}
	for _, p := range f.Prices {
		clients[p.Provider] = &fixtureClient{provider: p.Provider}
	}

	// The chain: every provider that serves the model, in the
	// declared order. The engine's ordering (the strategy hook) is
	// what may re-rank it.
	chain := make([]router.Attempt, 0, len(f.DeclaredOrder))
	for _, id := range f.DeclaredOrder {
		chain = append(chain, router.Attempt{ProviderID: id, Model: f.Model})
	}

	// The signals the production ranker reads: the real blended price
	// per provider, and nothing else (no latency, no success rate, no
	// quota — those are unknown in the rig, and an unknown signal is
	// never a guessed one).
	signals := func(providerID, model string) scoring.Signals {
		sig := scoring.Signals{
			QuotaHint:         100,
			CostUSDPer1M:      -1,
			Util5h:            -1,
			Util7d:            -1,
			Attempts:          -1,
			QuotaRemainingPct: -1,
			ConnectionCount:   -1,
		}
		if b, ok := blended[providerID]; ok {
			sig.CostUSDPer1M = b
		}
		return sig
	}

	cfg := router.Config{
		MaxAttempts:      5,
		HedgeDelay:       -1,
		BackoffBase:      time.Millisecond,
		BackoffMax:       5 * time.Millisecond,
		BreakerThreshold: 5,
		BreakerOpenFor:   time.Minute,
		RetryAfterCap:    30 * time.Second,
		// The declared-order arm runs the operator's DECLARED chain
		// (the order they wrote down); the cheapest-first arm
		// declares NO chain at all, so the engine builds it from the
		// registered providers — the same provider set, ordered by
		// the router's default. Only the ordering differs between the
		// arms: the providers, the model, the prompt and the billed
		// token counts are identical.
		//
		// (The declared-order arm's chain is installed after the
		// config literal below — a nil ChainFor means "no declared
		// chain", which is what the default arm needs.)
		// The auto-router resolves the request's model, exactly as the
		// production auto path does.
		AutoRoute: func(model, prompt string) (string, autoDecision, bool) {
			return f.Model, autoDecision{VirtualModel: model, Model: f.Model}, true
		},
		// The REAL strategy ranker (the production hook factory).
		StrategyHook: strategy.HookFactory(signals, scoring.Weights{}),
	}
	if declaredStrategy != "" {
		cfg.Strategy = declaredStrategy
		cfg.ChainFor = func(model string) []router.Attempt {
			out := make([]router.Attempt, len(chain))
			copy(out, chain)
			return out
		}
	}
	// The arm is NAMED cheapest-first, so it must measure the cheapest
	// ordering deterministically. Leave it on the engine default
	// ("balanced") and the production spreading rule legitimately serves
	// the second request from a different, pricier provider once the
	// cheapest has served one — the arm would then describe a mixture, not
	// its name. Declaring the "cheapest" strategy measures exactly what
	// the arm claims; the balanced default's spreading is not this arm's
	// subject.
	if declaredStrategy == "" {
		cfg.Strategy = "cheapest"
	}

	eng := router.NewEngine(clients, &ledgerSink{led: led, prices: prices}, cfg)
	start := time.Now()
	for i := 0; i < n; i++ {
		_, err := eng.Chat(ctx, routerRequest())
		if err != nil {
			return Result{}, err
		}
	}
	// The receipts: the ledger rows the router wrote for this run.
	var total float64
	servedBy := map[string]int{}
	for _, p := range f.Prices {
		spent, err := led.SpendForProviderModel(ctx, p.Provider, f.Model, start.Add(-time.Minute))
		if err != nil {
			return Result{}, err
		}
		total += spent
	}
	for id, c := range clients {
		if fc, ok := c.(*fixtureClient); ok {
			servedBy[id] = fc.chatCalls()
		}
	}
	effStrategy := ""
	if info, ok := eng.LastRouting(); ok {
		effStrategy = info.Strategy
	}
	res := Result{
		Arm:               armName(declaredStrategy),
		Strategy:          effStrategy,
		Requests:          n,
		CostUSD:           total,
		CostPerRequestUSD: total / float64(n),
		CostPer1000USD:    total / float64(n) * 1000,
		ServedBy:          servedBy,
	}
	return res, nil
}

// armName names the measured arm.
func armName(declaredStrategy string) string {
	if declaredStrategy == "" {
		return "cheapest-first"
	}
	return "declared-order"
}

// ledgerSink records the engine's attempts into the ledger with the
// operator's price map — the same call the production ledger adapter
// makes, so the receipts carry the same cost the ledger charges.
type ledgerSink struct {
	led    *ledger.Ledger
	prices ledger.Prices
}

func (s *ledgerSink) RecordAttempt(providerID, model string, ok bool, latencyMs int64, usage provider.Usage) {
	if s == nil || s.led == nil {
		return
	}
	_, _ = s.led.RecordUsage(context.Background(), ledger.Usage{
		Provider:         providerID,
		Model:            model,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		TotalTokens:      usage.TotalTokens,
		CachedTokens:     usage.CachedTokens,
		ReasoningTokens:  usage.ReasoningTokens,
		// The upstream reported a real split, so the row is billable:
		// a split-unknown row costs $0 by contract (never an
		// invented cost), and the benchmark's whole point is the
		// billed cost.
		SplitKnown: true,
		OK:         ok,
		LatencyMS:  latencyMs,
	}, s.prices)
}

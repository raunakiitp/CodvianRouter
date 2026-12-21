package router

import (
	"context"
	"errors"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/autorouter"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// A15 Phase 4 — the by-default cost story:
//
//   - the zero-spend guarantee mode (curated hard-stop facts + LIVE
//     quota checks, fail-closed exclusion),
//   - the auto path's cheapest-first default,
//   - the per-request budget cap's degrade-to-the-globally-cheapest
//     path (the strict default is untouched).
//
// Every test here fails when the production code it covers is
// removed.

// ---------------------------------------------------------------------------
// The zero-spend guarantee mode.
// ---------------------------------------------------------------------------

// zeroSpendVerifier returns a verifier that marks the providers named
// in free as verified free and everything else as unverified.
func zeroSpendVerifier(free map[string]bool) func(context.Context, string, string) (quota.Verified, error) {
	return func(ctx context.Context, providerID, model string) (quota.Verified, error) {
		if free[providerID] {
			return quota.Verified{Free: true, HasQuota: true, Remaining: 0.5, Reason: "free allowance verified live"}, nil
		}
		return quota.Verified{Reason: "the live endpoint reports no free allowance"}, nil
	}
}

func zeroSpendChainConfig(verifier func(context.Context, string, string) (quota.Verified, error)) Config {
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{
			{ProviderID: "paid", Model: model},
			{ProviderID: "free", Model: model},
		}
	}
	cfg.ZeroSpendVerifier = verifier
	return cfg
}

func TestZeroSpendExcludesUnverifiedCandidate(t *testing.T) {
	paid := okClient("paid-served")
	free := okClient("free-served")
	cfg := zeroSpendChainConfig(zeroSpendVerifier(map[string]bool{"free": true}))
	eng := NewEngine(map[string]provider.Client{"paid": paid, "free": free}, nil, cfg)
	resp, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:    "m",
		Strategy: ZeroSpendStrategy,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "free-served" {
		t.Fatalf("content = %q, want the verified-free candidate to serve", resp.Content)
	}
	if n := paid.chatCalls(); n != 0 {
		t.Fatalf("the unverified candidate was dialled %d time(s); the zero-spend mode must exclude it before any dial", n)
	}
	if n := free.chatCalls(); n != 1 {
		t.Fatalf("the verified-free candidate was dialled %d time(s), want 1", n)
	}
}

func TestZeroSpendFailsClosedWithNoVerifiedCandidate(t *testing.T) {
	paid := okClient("paid-served")
	cfg := zeroSpendChainConfig(zeroSpendVerifier(nil))
	eng := NewEngine(map[string]provider.Client{"paid": paid, "free": okClient("free-served")}, nil, cfg)
	_, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:    "m",
		Strategy: ZeroSpendStrategy,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("Chat returned no error; the zero-spend mode must refuse when no candidate is verified free")
	}
	var ze *ZeroSpendNoVerifiedCandidateError
	if !errors.As(err, &ze) {
		t.Fatalf("error = %v, want a ZeroSpendNoVerifiedCandidateError", err)
	}
	if n := paid.chatCalls(); n != 0 {
		t.Fatalf("a paid candidate was dialled %d time(s) after the guarantee refused the request", n)
	}
}

func TestZeroSpendExcludesUnknownQuota(t *testing.T) {
	paid := okClient("paid-served")
	cfg := zeroSpendChainConfig(func(ctx context.Context, providerID, model string) (quota.Verified, error) {
		// Free is claimed, but the remaining quota is UNKNOWN: an
		// unknown quota is never read as full.
		return quota.Verified{Free: true, HasQuota: false, Reason: "the live endpoint reports no limit"}, nil
	})
	eng := NewEngine(map[string]provider.Client{"paid": paid, "free": okClient("free-served")}, nil, cfg)
	_, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:    "m",
		Strategy: ZeroSpendStrategy,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	var ze *ZeroSpendNoVerifiedCandidateError
	if !errors.As(err, &ze) {
		t.Fatalf("error = %v, want a refusal (an unknown quota must be excluded)", err)
	}
	if n := paid.chatCalls(); n != 0 {
		t.Fatalf("a candidate was dialled %d time(s) with an unknown quota", n)
	}
}

func TestZeroSpendExcludesWhenLiveCheckFails(t *testing.T) {
	paid := okClient("paid-served")
	cfg := zeroSpendChainConfig(func(ctx context.Context, providerID, model string) (quota.Verified, error) {
		return quota.Verified{}, errors.New("usage endpoint unreachable")
	})
	eng := NewEngine(map[string]provider.Client{"paid": paid, "free": okClient("free-served")}, nil, cfg)
	_, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:    "m",
		Strategy: ZeroSpendStrategy,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	var ze *ZeroSpendNoVerifiedCandidateError
	if !errors.As(err, &ze) {
		t.Fatalf("error = %v, want a refusal (a failed live check is not evidence)", err)
	}
	if n := paid.chatCalls(); n != 0 {
		t.Fatalf("a candidate was dialled %d time(s) after a failed live check", n)
	}
}

func TestZeroSpendExcludesWhenNoVerifierIsInstalled(t *testing.T) {
	paid := okClient("paid-served")
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "paid", Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"paid": paid}, nil, cfg)
	_, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:    "m",
		Strategy: ZeroSpendStrategy,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	var ze *ZeroSpendNoVerifiedCandidateError
	if !errors.As(err, &ze) {
		t.Fatalf("error = %v, want a refusal (with no verifier nothing can be verified free)", err)
	}
	if n := paid.chatCalls(); n != 0 {
		t.Fatalf("a candidate was dialled %d time(s) with no verifier installed", n)
	}
}

// ---------------------------------------------------------------------------
// The auto path's cheapest-first default.
// ---------------------------------------------------------------------------

// autoRouteEngine builds an engine whose auto-router resolves every
// auto request to "resolved-model".
func autoRouteEngine(cfg Config) *Engine {
	cfg.AutoRoute = func(model, prompt string) (string, autorouter.Decision, bool) {
		return "resolved-model", autorouter.Decision{VirtualModel: model, Model: "resolved-model"}, true
	}
	return NewEngine(nil, nil, cfg)
}

func TestAutoDefaultRoutesCheapestFirst(t *testing.T) {
	eng := autoRouteEngine(testConfig())
	strategy, req, _, disp := eng.resolveAutoRequest(context.Background(), provider.ChatRequest{
		Model:    "auto",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if !disp.Routed {
		t.Fatal("the dispatch is not marked as routed; the auto-router resolved this request")
	}
	if req.Model != "resolved-model" {
		t.Fatalf("model = %q, want resolved-model", req.Model)
	}
	if strategy != "cheapest" {
		t.Fatalf("strategy = %q, want cheapest (the auto path's default ordering)", strategy)
	}
}

func TestAutoDefaultKeepsTheOperatorsConfiguredStrategy(t *testing.T) {
	cfg := testConfig()
	cfg.Strategy = "balanced"
	eng := autoRouteEngine(cfg)
	strategy, _, _, _ := eng.resolveAutoRequest(context.Background(), provider.ChatRequest{
		Model:    "auto",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if strategy != "" {
		t.Fatalf("strategy = %q, want the operator's configured strategy to stand", strategy)
	}
	if got := eng.effectiveStrategy(strategy, "resolved-model"); got != "balanced" {
		t.Fatalf("effective strategy = %q, want balanced", got)
	}
}

func TestAutoDefaultKeepsTheOperatorsChainStrategy(t *testing.T) {
	cfg := testConfig()
	cfg.ChainStrategy = func(model string) string {
		if model == "resolved-model" {
			return "priority"
		}
		return ""
	}
	eng := autoRouteEngine(cfg)
	strategy, _, _, _ := eng.resolveAutoRequest(context.Background(), provider.ChatRequest{
		Model:    "auto",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if strategy != "" {
		t.Fatalf("strategy = %q, want the operator's per-chain strategy to stand", strategy)
	}
	if got := eng.effectiveStrategy(strategy, "resolved-model"); got != "priority" {
		t.Fatalf("effective strategy = %q, want priority", got)
	}
}

func TestAutoDefaultDoesNotOverrideADeclaredChain(t *testing.T) {
	eng := autoRouteEngine(testConfig())
	if err := eng.SetFallbackChain("resolved-model", []FallbackEntry{
		{Provider: "first", Priority: 0, Enabled: true},
		{Provider: "second", Priority: 1, Enabled: true},
	}); err != nil {
		t.Fatalf("SetFallbackChain: %v", err)
	}
	strategy, _, _, _ := eng.resolveAutoRequest(context.Background(), provider.ChatRequest{
		Model:    "auto",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if strategy != "" {
		t.Fatalf("strategy = %q, want the declared chain's order to stand", strategy)
	}
	chain := eng.chainFor("resolved-model")
	if len(chain) != 2 || chain[0].ProviderID != "first" || chain[1].ProviderID != "second" {
		t.Fatalf("chain = %+v, want the declared order", chain)
	}
}

func TestExplicitModelRequestIsNotAutoRouted(t *testing.T) {
	eng := autoRouteEngine(testConfig())
	strategy, req, _, disp := eng.resolveAutoRequest(context.Background(), provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if disp.Routed {
		t.Fatal("a concrete-model request was marked as auto-routed")
	}
	if req.Model != "gpt-4o" {
		t.Fatalf("model = %q, want gpt-4o (an explicit model request does exactly what the user asked)", req.Model)
	}
	if strategy != "" {
		t.Fatalf("strategy = %q, want the built-in default for an explicit model request", strategy)
	}
	if got := eng.effectiveStrategy(strategy, "gpt-4o"); got != "priority" {
		t.Fatalf("effective strategy = %q, want priority", got)
	}
}

// ---------------------------------------------------------------------------
// The per-request budget cap's degrade path.
// ---------------------------------------------------------------------------

// budgetPhase4PriceFunc prices the chain's model at $1000/1M in and
// the catalog's "cheap-model" at $1/1M in. Every other model (the
// "pricey-model" of the nothing-fits case) is priced at $1000/1M.
func budgetPhase4PriceFunc(providerID, model string, promptTokens, completionTokens int) float64 {
	rate := 1000.0
	if model == "cheap-model" {
		rate = 1
	}
	return float64(promptTokens) * rate / 1e6
}

func TestBudgetDegradesToTheGloballyCheapestCandidate(t *testing.T) {
	previous := autoCatalogFn
	SetAutoCatalog(func() []autorouter.CatalogModel {
		return []autorouter.CatalogModel{
			{Provider: "cheap", Model: "cheap-model", PriceUSDPerMTok: 1, HasPrice: true},
		}
	})
	defer SetAutoCatalog(previous)

	expensive := okClient("expensive-served")
	cheap := okClient("cheap-served")
	cfg := testConfig()
	cfg.PriceFunc = budgetPhase4PriceFunc
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "expensive", Model: "m"}}
	}
	eng := NewEngine(map[string]provider.Client{"expensive": expensive, "cheap": cheap}, nil, cfg)
	budget := 0.00001
	resp, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:        "m",
		Messages:     []provider.Message{{Role: "user", Content: "hello world"}},
		BudgetUSD:    &budget,
		BudgetStrict: true,
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "cheap-served" {
		t.Fatalf("content = %q, want the globally cheapest candidate to serve", resp.Content)
	}
	if n := expensive.chatCalls(); n != 0 {
		t.Fatalf("the over-budget candidate was dialled %d time(s)", n)
	}
	if n := cheap.chatCalls(); n != 1 {
		t.Fatalf("the cheapest candidate was dialled %d time(s), want 1", n)
	}
}

func TestBudgetRefusesWhenNothingFits(t *testing.T) {
	previous := autoCatalogFn
	SetAutoCatalog(func() []autorouter.CatalogModel {
		return []autorouter.CatalogModel{
			{Provider: "cheap", Model: "pricey-model", PriceUSDPerMTok: 1000, HasPrice: true},
		}
	})
	defer SetAutoCatalog(previous)

	expensive := okClient("expensive-served")
	cheap := okClient("cheap-served")
	cfg := testConfig()
	cfg.PriceFunc = budgetPhase4PriceFunc
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "expensive", Model: "m"}}
	}
	eng := NewEngine(map[string]provider.Client{"expensive": expensive, "cheap": cheap}, nil, cfg)
	budget := 0.00001
	_, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:        "m",
		Messages:     []provider.Message{{Role: "user", Content: "hello world"}},
		BudgetUSD:    &budget,
		BudgetStrict: true,
	})
	if err == nil {
		t.Fatal("Chat returned no error; nothing fits the cap, so the strict refusal must stand")
	}
	if !IsRequestBudgetExceeded(err) {
		t.Fatalf("error = %v, want a RequestBudgetExceededError", err)
	}
	if n := expensive.chatCalls(); n != 0 {
		t.Fatalf("the over-budget candidate was dialled %d time(s)", n)
	}
	if n := cheap.chatCalls(); n != 0 {
		t.Fatalf("the too-expensive candidate was dialled %d time(s)", n)
	}
}

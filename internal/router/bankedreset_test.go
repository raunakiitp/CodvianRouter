package router

// A10 — banked-reset redemption.
//
// The e2e tests drive the REAL path: an upstream limit response names
// a subscription session-limit reset, the reset passes, and the banked
// reset is redeemed — the account's rolling 5-hour budget actually
// changes. They are EXECUTION guards: neutralising the production call
// (the bank, the redemption, the credit) makes them fail, because
// nothing else is asserted than what the running code does.

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/oauth"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// bankedResetStack builds the engine, the real ledger and the stub
// upstream the banked-reset tests share: the first upstream call
// answers with the session-limit response (naming a reset that has
// already passed), every later call succeeds.
//
// The account's budget is spent to its cap, so the reset's effect is
// observable: before the redemption the account is refused by the
// budget gate, after it the account is admitted again.
func bankedResetStack(t *testing.T) (*Engine, *ledger.Ledger, string, Config) {
	t.Helper()
	ctx := context.Background()
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })

	const gwKey = "gk-banked"
	if err := led.SetKeyBudget(ctx, gwKey, 2, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	// Priced spend inside the window, up to the cap: the account's
	// window is spent, so the reset has something to restore.
	prices := ledger.Prices{
		{Provider: "claude", Model: "m"}: {PromptPerToken: 0.001, CompletionPerToken: 0.002},
	}
	if _, err := led.RecordUsage(ctx, ledger.Usage{
		GatewayKeyID: gwKey, Provider: "claude", Model: "m",
		PromptTokens: 1000, CompletionTokens: 500, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	resetAt := time.Now().Add(-time.Minute)
	var calls atomic.Int32
	// The first upstream call of either kind answers with the
	// session-limit response, every later call succeeds.
	failWithLimit := func() error {
		if calls.Add(1) == 1 {
			return &provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
				SessionLimitResetAt: &resetAt,
				SessionLimitStatus:  "rejected",
				SessionLimitClaim:   "5h",
			}}
		}
		return nil
	}
	client := &fakeClient{
		chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
			if err := failWithLimit(); err != nil {
				return nil, err
			}
			return &provider.ChatResponse{Content: "served"}, nil
		},
		streamFn: func(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
			if err := failWithLimit(); err != nil {
				return nil, err
			}
			if onDelta != nil {
				if err := onDelta("served"); err != nil {
					return nil, err
				}
			}
			return &provider.ChatResponse{Content: "served"}, nil
		},
	}
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "claude", Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"claude": client}, led, cfg)
	eng.SetSessionLimits(oauth.NewSessionLimitTracker())
	return eng, led, gwKey, cfg
}

// bankedResetRequest is the request the banked-reset tests send: the
// account (CallerID) is the gateway key whose budget is at stake.
func bankedResetRequest(gwKey string) provider.ChatRequest {
	return provider.ChatRequest{
		Model:    "m",
		CallerID: gwKey,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	}
}

// A banked reset redeems: the session-limit reset is observed, the
// reset passes, and the ACCOUNT's budget changes — the claim is
// recorded and the account's rolling 5-hour cap is restored, so an
// account the cap refused is admitted again.
//
// This is the execution guard for the production call site: neutralise
// e.redeemBankedResets (router.go) or the ledger's credit and this
// test FAILS.
func TestBankedResetProductionPathCreditsTheAccountBudget(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	req := bankedResetRequest(gwKey)
	priced := func(string) bool { return true }

	// Before the redemption the account's window is spent: the budget
	// gate refuses it.
	if err := led.CheckKeyBudget(ctx, gwKey, []string{"m"}, priced, time.Now()); err == nil {
		t.Fatal("the account at its cap was admitted before the reset")
	}

	// First request: the upstream refuses with the session-limit
	// response, so the reset it named is banked (the engine may then
	// retry the target — the banked reset is recorded either way).
	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err != nil {
		t.Logf("first Chat failed (the limit response was not retried): %v", err)
	}

	// Second request: the reset has passed, so the banked reset is
	// redeemed and the account's budget changes.
	resp, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req)
	if err != nil {
		t.Fatalf("second Chat: %v", err)
	}
	if resp.Content != "served" {
		t.Fatalf("content = %q, want the upstream to serve after the reset", resp.Content)
	}

	// The claim is durable and readable back.
	claimed, found, err := led.BankedResetClaim(ctx, "claude", gwKey)
	if err != nil {
		t.Fatalf("read banked reset: %v", err)
	}
	if !found {
		t.Fatal("the banked reset was never redeemed: the ledger carries no banked-reset claim")
	}
	if claimed < 1.9 || claimed > 2.1 {
		t.Fatalf("claimed = %g, want the spend the reset gave back (2)", claimed)
	}

	// The account's budget actually changed: the allowance is on the
	// account and the remaining budget is back to the full cap.
	allowance, err := led.BankedAllowanceUSD(ctx, gwKey, time.Now())
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance < 1.9 || allowance > 2.1 {
		t.Fatalf("allowance = %g, want 2: the redemption changed no budget", allowance)
	}
	st, err := led.KeyBudgetStatus(ctx, gwKey, time.Now())
	if err != nil {
		t.Fatalf("key budget status: %v", err)
	}
	if st.RemainingUSD == nil || *st.RemainingUSD < 1.9 || *st.RemainingUSD > 2.1 {
		t.Fatalf("remaining = %v, want the full cap back (2)", st.RemainingUSD)
	}

	// The routing effect: the account the cap refused is admitted.
	if err := led.CheckKeyBudget(ctx, gwKey, []string{"m"}, priced, time.Now()); err != nil {
		t.Fatalf("the account is still refused after the reset: %v", err)
	}
}

// The pending bank is DURABLE: a restart between the reset and the
// redemption loses nothing. The second engine is built over the same
// ledger database and redeems the bank the first one left behind.
func TestBankedResetSurvivesARestart(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	req := bankedResetRequest(gwKey)

	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err != nil {
		t.Logf("first Chat failed (the limit response was not retried): %v", err)
	}

	// A fresh engine over the SAME ledger: the bank is still pending
	// (it lives in the ledger database, not in the engine's memory).
	restarted := NewEngine(map[string]provider.Client{"claude": &fakeClient{chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
		return &provider.ChatResponse{Content: "served"}, nil
	}}}, led, cfg)
	restarted.SetSessionLimits(oauth.NewSessionLimitTracker())

	if _, _, err := restarted.ChatWithChain(ctx, cfg.ChainFor("m"), req); err != nil {
		t.Fatalf("Chat after the restart: %v", err)
	}
	allowance, err := led.BankedAllowanceUSD(ctx, gwKey, time.Now())
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance < 1.9 || allowance > 2.1 {
		t.Fatalf("allowance after the restart = %g, want 2: the pending bank did not survive the restart", allowance)
	}
}

// The STREAMING path redeems too: a banked reset is credited back to
// the account on the streaming request path exactly like it is on the
// non-streaming one.
func TestBankedResetRedeemsOnTheStreamingPath(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	req := bankedResetRequest(gwKey)

	// Bank the reset on the streaming path: the upstream refuses with
	// the session-limit response.
	stream, err := eng.ChatStreamWithChain(ctx, cfg.ChainFor("m"), req)
	if err != nil {
		t.Fatalf("ChatStreamWithChain: %v", err)
	}
	for ev := range stream {
		_ = ev
	}

	// The next streaming request redeems it.
	stream, err = eng.ChatStreamWithChain(ctx, cfg.ChainFor("m"), req)
	if err != nil {
		t.Fatalf("second ChatStreamWithChain: %v", err)
	}
	served := false
	for ev := range stream {
		if ev.Done {
			served = true
		}
	}
	if !served {
		t.Fatal("the stream did not finish")
	}

	allowance, err := led.BankedAllowanceUSD(ctx, gwKey, time.Now())
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance < 1.9 || allowance > 2.1 {
		t.Fatalf("allowance after the streaming redemption = %g, want 2: the streaming path redeemed nothing", allowance)
	}
}

// The redemption is per creds: another key cannot read the claim.
func TestBankedResetClaimIsNotReadableByAnotherKey(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	req := bankedResetRequest(gwKey)
	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err != nil {
		t.Logf("first Chat failed (the limit response was not retried): %v", err)
	}
	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err != nil {
		t.Fatalf("second Chat: %v", err)
	}
	if _, found, err := led.BankedResetClaim(ctx, "claude", "gk-other"); err != nil {
		t.Fatalf("read banked reset: %v", err)
	} else if found {
		t.Fatal("another key can read the banked-reset claim")
	}
	if _, found, err := led.BankedResetClaim(ctx, "other", gwKey); err != nil {
		t.Fatalf("read banked reset: %v", err)
	} else if found {
		t.Fatal("another provider can read the banked-reset claim")
	}
}

// A provider whose own documentation does not support the rollover
// never gets a banked amount: the claim is refused, so nothing is
// recorded for it.
func TestBankedResetNotClaimedForAnUndocumentedProvider(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	// The same upstream, but under a provider with no documented
	// rollover rule.
	resetAt := time.Now().Add(-time.Minute)
	client := &fakeClient{chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
		return nil, &provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
			SessionLimitResetAt: &resetAt,
			SessionLimitStatus:  "rejected",
		}}
	}}
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "openrouter", Model: model}}
	}
	eng = NewEngine(map[string]provider.Client{"openrouter": client}, led, cfg)
	req := bankedResetRequest(gwKey)
	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err == nil {
		t.Fatal("the request should have failed with the limit response")
	}
	if _, found, err := led.BankedResetClaim(ctx, "openrouter", gwKey); err != nil {
		t.Fatalf("read banked reset: %v", err)
	} else if found {
		t.Fatal("a provider without a documented rollover rule got a banked-reset claim")
	}
	allowance, err := led.BankedAllowanceUSD(ctx, gwKey, time.Now())
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance != 0 {
		t.Fatalf("allowance = %g, want 0: an undocumented provider was credited", allowance)
	}
}

package router

// A10 — banked-reset redemption.
//
// The e2e test drives the real path: an upstream limit response names
// a subscription session-limit reset, the reset passes, and the banked
// reset is redeemed — the ledger carries the claim. The guard test
// pins the production call site, so neutralising the claim fails the
// guard (the bite proof).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
func bankedResetStack(t *testing.T) (*Engine, *ledger.Ledger, string, Config) {
	t.Helper()
	ctx := context.Background()
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })

	const gwKey = "gk-banked"
	if err := led.SetKeyBudget(ctx, gwKey, 100, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	// Some priced spend inside the window, so the banked remainder is
	// the window's UNUSED part and not the whole cap.
	prices := ledger.Prices{
		{Provider: "claude", Model: "m"}: {PromptPerToken: 0.001, CompletionPerToken: 0.002},
	}
	if _, err := led.RecordUsage(ctx, ledger.Usage{
		GatewayKeyID: gwKey, Provider: "claude", Model: "m",
		PromptTokens: 100, CompletionTokens: 50, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	resetAt := time.Now().Add(-time.Minute)
	var calls atomic.Int32
	client := &fakeClient{chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
		if calls.Add(1) == 1 {
			return nil, &provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
				SessionLimitResetAt: &resetAt,
				SessionLimitStatus:  "rejected",
				SessionLimitClaim:   "5h",
			}}
		}
		return &provider.ChatResponse{Content: "served"}, nil
	}}
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "claude", Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"claude": client}, led, cfg)
	eng.SetSessionLimits(oauth.NewSessionLimitTracker())
	return eng, led, gwKey, cfg
}

// A banked reset redeems: the session-limit reset is observed, the
// reset passes, and the ledger carries the banked-reset claim for the
// old window's unused remainder.
func TestBankedResetRedeemsWhenTheSessionLimitResets(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	req := provider.ChatRequest{
		Model:    "m",
		CallerID: gwKey,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	}

	// First request: the upstream refuses with the session-limit
	// response, so the reset it named is banked (the engine may then
	// retry the target — the banked reset is recorded either way).
	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err != nil {
		t.Logf("first Chat failed (the limit response was not retried): %v", err)
	}

	// Second request: the reset has passed, so the banked reset is
	// redeemed and the claim is recorded in the ledger.
	resp, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req)
	if err != nil {
		t.Fatalf("second Chat: %v", err)
	}
	if resp.Content != "served" {
		t.Fatalf("content = %q, want the upstream to serve after the reset", resp.Content)
	}
	claimed, found, err := led.BankedResetClaim(ctx, "claude", gwKey)
	if err != nil {
		t.Fatalf("read banked reset: %v", err)
	}
	if !found {
		t.Fatal("the banked reset was never redeemed: the ledger carries no banked-reset claim")
	}
	// The window's cap was 100 and 0.2 was spent inside it, so the
	// banked remainder is 99.8.
	if claimed < 99.7 || claimed > 99.9 {
		t.Fatalf("claimed = %g, want the window's unused remainder (99.8)", claimed)
	}
}

// The redemption is per creds: another key cannot read the claim.
func TestBankedResetClaimIsNotReadableByAnotherKey(t *testing.T) {
	ctx := context.Background()
	eng, led, gwKey, cfg := bankedResetStack(t)
	req := provider.ChatRequest{
		Model:    "m",
		CallerID: gwKey,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	}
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
	req := provider.ChatRequest{
		Model:    "m",
		CallerID: gwKey,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	}
	if _, _, err := eng.ChatWithChain(ctx, cfg.ChainFor("m"), req); err == nil {
		t.Fatal("the request should have failed with the limit response")
	}
	if _, found, err := led.BankedResetClaim(ctx, "openrouter", gwKey); err != nil {
		t.Fatalf("read banked reset: %v", err)
	} else if found {
		t.Fatal("a provider without a documented rollover rule got a banked-reset claim")
	}
}

// The call-site guard: the production path must actually call the
// ledger's banked-reset claim, and the record/redeem hooks must stay
// wired. Neutralise the claim call and this test FAILS.
func TestBankedResetProductionPathCallsTheLedgerClaim(t *testing.T) {
	claimSrc, err := os.ReadFile("bankedreset.go")
	if err != nil {
		t.Fatalf("read bankedreset.go: %v", err)
	}
	if !strings.Contains(string(claimSrc), "claimer.ClaimBankedReset(ctx") {
		t.Fatal("the production banked-reset path no longer calls the ledger's banked-reset claim")
	}
	if strings.Contains(string(claimSrc), "func Test") {
		t.Fatal("bankedreset.go carries a test function; the claim call must live in the production path")
	}
	recordSrc, err := os.ReadFile("ratelimit.go")
	if err != nil {
		t.Fatalf("read ratelimit.go: %v", err)
	}
	if !strings.Contains(string(recordSrc), "e.recordBankedReset(") {
		t.Fatal("the limit-response path no longer records the banked reset")
	}
	pathSrc, err := os.ReadFile("router.go")
	if err != nil {
		t.Fatalf("read router.go: %v", err)
	}
	if !strings.Contains(string(pathSrc), "e.redeemBankedResets(") {
		t.Fatal("the request path no longer redeems the banked reset")
	}
}

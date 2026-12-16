package main

// A10 wiring: the SHIPPED stack must carry the banked-reset path.
//
// Before this, the ledger's banked-reset claim had no production
// caller at all, so the redemption path was closed in the binary even
// though it worked in tests.
//
// This is an EXECUTION guard, not a source-text grep: it builds the
// production stack (openStack — the very call site serve uses) and
// drives a request through the production engine, so removing the
// production ledger wiring in main.go (the ledger handed to the
// engine's adapter) makes this test FAIL.

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// bankedResetStackClient is the stub upstream the wiring guard drives:
// the first call answers with the session-limit response (naming a
// reset that has already passed), every later call succeeds.
type bankedResetStackClient struct {
	calls    atomic.Int32
	resetAt  time.Time
	sessions bool
}

func (c *bankedResetStackClient) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	if c.calls.Add(1) == 1 {
		return nil, &provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
			SessionLimitResetAt: &c.resetAt,
			SessionLimitStatus:  "rejected",
			SessionLimitClaim:   "5h",
		}}
	}
	return &provider.ChatResponse{Content: "served"}, nil
}

func (c *bankedResetStackClient) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return c.Chat(ctx, req)
}

func (c *bankedResetStackClient) ListModels(ctx context.Context) ([]string, error) { return nil, nil }
func (c *bankedResetStackClient) TestKey(ctx context.Context) error                { return nil }

// TestServeStackRedeemsABankedResetIntoTheAccountBudget exercises the
// production stack: the session-limit reset is banked through the
// shipped ledger adapter and redeemed on the next request, and the
// account's rolling 5-hour budget actually changes.
func TestServeStackRedeemsABankedResetIntoTheAccountBudget(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	// A config with its own data dir, so the test never touches the
	// operator's real ledger.
	cfg, err := config.LoadOrCreate(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.DataDir = dir
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("save config: %v", err)
	}

	st, err := openStack(options{configPath: cfgPath})
	if err != nil {
		t.Fatalf("openStack: %v", err)
	}
	// Close the stack's SQLite stores before the test ends: on
	// Windows an open DB file blocks t.TempDir cleanup and fails the
	// test (the serve paths defer these same closes).
	t.Cleanup(func() {
		st.syncCachesOnShutdown(context.Background())
		if st.asyncLed != nil {
			st.asyncLed.Close()
		}
		if st.led != nil {
			_ = st.led.Close()
		}
		if st.feedback != nil {
			_ = st.feedback.Close()
		}
	})
	if st.engine == nil {
		t.Fatal("the stack has no engine")
	}
	if st.led == nil {
		t.Fatal("the stack has no ledger")
	}

	const gwKey = "gk-stack"
	if err := st.led.SetKeyBudget(ctx, gwKey, 2, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	prices := ledger.Prices{
		{Provider: "claude", Model: "m"}: {PromptPerToken: 0.001, CompletionPerToken: 0.002},
	}
	if _, err := st.led.RecordUsage(ctx, ledger.Usage{
		GatewayKeyID: gwKey, Provider: "claude", Model: "m",
		PromptTokens: 1000, CompletionTokens: 500, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	client := &bankedResetStackClient{resetAt: time.Now().Add(-time.Minute)}
	st.engine.AddClient("claude", client)
	req := provider.ChatRequest{
		Model:    "m",
		CallerID: gwKey,
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	}
	chain := []router.Attempt{{ProviderID: "claude", Model: "m"}}

	// The first request banks the reset the upstream named.
	if _, _, err := st.engine.ChatWithChain(ctx, chain, req); err != nil {
		t.Logf("first Chat failed (the limit response was not retried): %v", err)
	}
	// The second request redeems it.
	if _, _, err := st.engine.ChatWithChain(ctx, chain, req); err != nil {
		t.Fatalf("second Chat: %v", err)
	}

	allowance, err := st.led.BankedAllowanceUSD(ctx, gwKey, time.Now())
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance < 1.9 || allowance > 2.1 {
		t.Fatalf("allowance = %g, want 2: the shipped stack did not redeem the banked reset (the production ledger wiring is missing)", allowance)
	}
	claimed, found, err := st.led.BankedResetClaim(ctx, "claude", gwKey)
	if err != nil {
		t.Fatalf("read banked reset: %v", err)
	}
	if !found || claimed < 1.9 || claimed > 2.1 {
		t.Fatalf("claim = %g found=%v, want 2/true", claimed, found)
	}
}

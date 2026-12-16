package server

// A10 — the budget gate must redeem a due banked reset before it
// enforces the cap.
//
// The gate runs BEFORE the engine. The engine redeems a due bank before
// its dial, but when the account is at its cap the gate answers 402
// first and the engine never runs — the account stays capped with a
// bank it is owed sitting unredeemed. These tests drive the real
// Server + real ledger + real engine: an account at its rolling cap
// with a session-limit reset that has already passed must be admitted
// (200) with the due bank redeemed by the gate and consumed exactly
// once, and the upstream must actually be dialled.
//
// They are execution guards: neutering the pre-enforcement redemption
// (the gate answering 402 before redeeming) makes them fail, because
// the only thing asserted is what the running code does.

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/oauth"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// bankedAtCapUpstream is the stub upstream: the first call answers with
// a session-limit response naming a reset that has already passed (so
// the request banks the old window's remainder), every later call
// serves. The call count is how the probe proves the upstream was
// dialled.
type bankedAtCapUpstream struct {
	calls   atomic.Int32
	resetAt time.Time
}

func (c *bankedAtCapUpstream) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	if c.calls.Add(1) == 1 {
		return nil, &provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
			SessionLimitResetAt: &c.resetAt,
			SessionLimitStatus:  "rejected",
			SessionLimitClaim:   "5h",
		}}
	}
	return &provider.ChatResponse{Content: "served"}, nil
}

func (c *bankedAtCapUpstream) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	if _, err := c.Chat(ctx, req); err != nil {
		return nil, err
	}
	if onDelta != nil {
		if err := onDelta("served"); err != nil {
			return nil, err
		}
	}
	return &provider.ChatResponse{Content: "served"}, nil
}

func (c *bankedAtCapUpstream) ListModels(ctx context.Context) ([]string, error) { return nil, nil }
func (c *bankedAtCapUpstream) TestKey(ctx context.Context) error                { return nil }

// bankedAtCapStack builds a real ledger with the account at its cap
// ($2.00 spent of a $2.00 cap), a real engine whose first upstream call
// banks a due session-limit reset (when bank), and a real Server whose
// gate enforces the same ledger.
type bankedAtCapStack struct {
	srv   *Server
	eng   *router.Engine
	led   *ledger.Ledger
	gwKey string
	raw   string
	up    *bankedAtCapUpstream
}

func newBankedAtCapStack(t *testing.T, bank bool) *bankedAtCapStack {
	t.Helper()
	ctx := context.Background()

	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue key: %v", err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatalf("add gateway key: %v", err)
	}
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })

	gwKey := key.ID
	// The cap is exactly the spend, so the account is at its cap and
	// the gate would 402 without a bank. The spend is what the old
	// window had charged, so the bank restores the full cap.
	if err := led.SetKeyBudget(ctx, gwKey, 2, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	prices := ledger.Prices{
		{Provider: "claude", Model: "priced-model"}: {PromptPerToken: 0.001, CompletionPerToken: 0.002},
	}
	if _, err := led.RecordUsage(ctx, ledger.Usage{
		GatewayKeyID: gwKey, Provider: "claude", Model: "priced-model",
		PromptTokens: 1000, CompletionTokens: 500, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("seed spend: %v", err)
	}

	book := config.NewPriceBook()
	in, out := 1000.0, 2000.0
	book.Entries["priced-model"] = config.ModelPrice{InputUSDPer1M: &in, OutputUSDPer1M: &out}

	up := &bankedAtCapUpstream{resetAt: time.Now().Add(-2 * time.Minute)}
	eng := router.NewEngine(map[string]provider.Client{"claude": up}, led, router.Config{
		MaxAttempts:      5,
		HedgeDelay:       -1, // deterministic attempt order
		BackoffBase:      time.Millisecond,
		BackoffMax:       5 * time.Millisecond,
		BreakerThreshold: 5,
		BreakerOpenFor:   time.Minute,
		RetryAfterCap:    30 * time.Second,
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "claude", Model: model}}
		},
	})
	eng.SetSessionLimits(oauth.NewSessionLimitTracker())

	s := &bankedAtCapStack{
		srv: newTestServer(t, eng, WithConfig(cfg), WithLedger(led), WithPriceBook(book),
			WithLedgerPrices(prices), WithTimeout(10*time.Second)),
		eng:   eng,
		led:   led,
		gwKey: gwKey,
		raw:   raw,
		up:    up,
	}

	if bank {
		// Bank the reset through the production engine path: the
		// upstream named a session-limit reset that has already passed,
		// so the engine records the old window's remainder as a pending
		// bank. The engine does not enforce the key budget, so this
		// request is not gated.
		req := provider.ChatRequest{
			Model:    "priced-model",
			CallerID: gwKey,
			Messages: []provider.Message{{Role: "user", Content: "bank the reset"}},
		}
		if _, _, err := eng.ChatWithChain(ctx, []router.Attempt{{ProviderID: "claude", Model: "priced-model"}}, req); err != nil {
			t.Logf("banking request returned an error (the upstream limit): %v", err)
		}
		due, err := led.DueBankedResetsForAccount(ctx, gwKey, time.Now())
		if err != nil {
			t.Fatalf("due banks: %v", err)
		}
		if len(due) != 1 {
			t.Fatalf("setup: pending due banks = %d, want 1 (the reset was not banked, so the probe would not test the gate)", len(due))
		}
		allowance, err := led.BankedAllowanceUSD(ctx, gwKey, time.Now())
		if err != nil {
			t.Fatalf("allowance before the gate: %v", err)
		}
		if allowance != 0 {
			t.Fatalf("setup: allowance = %g before the gate, want 0: the bank must still be pending (unredeemed) for the probe to mean anything", allowance)
		}
	}
	return s
}

func (s *bankedAtCapStack) chatBody(stream bool) string {
	if stream {
		return `{"model":"priced-model","messages":[{"role":"user","content":"hello"}],"stream":true}`
	}
	return `{"model":"priced-model","messages":[{"role":"user","content":"hello"}]}`
}

// assertBankConsumedOnce proves the due bank was redeemed exactly once:
// no bank is pending, the account carries exactly one bank's worth of
// allowance ($2), and the upstream was dialled by the request.
func (s *bankedAtCapStack) assertBankConsumedOnce(t *testing.T, before int32) {
	t.Helper()
	ctx := context.Background()
	if after := s.up.calls.Load(); after <= before {
		t.Fatalf("upstream was not dialled: calls stayed at %d (before the capped request), want at least one more call", before)
	}
	due, err := s.led.DueBankedResetsForAccount(ctx, s.gwKey, time.Now())
	if err != nil {
		t.Fatalf("due banks after the request: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("the due bank was not consumed: %d bank(s) still pending, want 0", len(due))
	}
	allowance, err := s.led.BankedAllowanceUSD(ctx, s.gwKey, time.Now())
	if err != nil {
		t.Fatalf("allowance after the request: %v", err)
	}
	// Exactly once: one bank of $2 credited, not two ($4) and not none
	// ($0). A second redemption would double the credit.
	if allowance < 1.999 || allowance > 2.001 {
		t.Fatalf("allowance after the request = %g, want 2 (the bank credited exactly once)", allowance)
	}
}

// TestKeyBudgetAtCapWithDueBankIsAdmittedNonStreaming drives the real
// gate: an account at its rolling cap with a due banked reset must be
// admitted (200), the upstream dialled, and the bank consumed exactly
// once. With the gate-first order (402 before any redemption) this test
// fails: the capped account is refused before the engine can redeem.
func TestKeyBudgetAtCapWithDueBankIsAdmittedNonStreaming(t *testing.T) {
	s := newBankedAtCapStack(t, true)
	before := s.up.calls.Load()
	rec := doReq(t, s.srv, "POST", "/v1/chat/completions", s.chatBody(false), s.raw)
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200: the due bank must be redeemed before the cap is enforced, not refused after it: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "served") {
		t.Fatalf("body = %s, want the upstream's served content (the upstream must be dialled)", rec.Body.String())
	}
	s.assertBankConsumedOnce(t, before)
}

// TestKeyBudgetAtCapWithDueBankIsAdmittedStreaming is the streaming
// twin: the same at-cap account with a due bank must be admitted on
// the streaming path (which uses the same pre-send reservation gate).
func TestKeyBudgetAtCapWithDueBankIsAdmittedStreaming(t *testing.T) {
	s := newBankedAtCapStack(t, true)
	before := s.up.calls.Load()
	rec := doReq(t, s.srv, "POST", "/v1/chat/completions", s.chatBody(true), s.raw)
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200 on the streaming path: %s", rec.Code, rec.Body.String())
	}
	s.assertBankConsumedOnce(t, before)
}

// TestKeyBudgetCapRefusalWithoutDueBankStill402 keeps the existing
// refusal intact: an account at its cap with NO due bank and NO
// credit must still be refused 402 and must not dial upstream. The
// pre-enforcement redemption must not weaken the cap.
func TestKeyBudgetCapRefusalWithoutDueBankStill402(t *testing.T) {
	s := newBankedAtCapStack(t, false)
	before := s.up.calls.Load()
	rec := doReq(t, s.srv, "POST", "/v1/chat/completions", s.chatBody(false), s.raw)
	if rec.Code != 402 {
		t.Fatalf("status = %d, want 402 with no due bank: the cap must still refuse an account that is at its cap", rec.Code)
	}
	if s.up.calls.Load() != before {
		t.Fatalf("upstream was dialled (%d -> %d) on a 402: a capped account with no bank must not reach a provider", before, s.up.calls.Load())
	}
}

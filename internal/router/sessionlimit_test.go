package router

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/oauth"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// G11 — subscription session-limit exclusion, end to end through the
// engine with stub upstreams. Every test fails when the production
// wiring it covers is removed.

func sessionLimitChainConfig() Config {
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{
			{ProviderID: "limited", Model: model},
			{ProviderID: "healthy", Model: model},
		}
	}
	return cfg
}

// A credential inside its session limit is filtered out BEFORE any
// dial: the healthy candidate serves, the limited one is never called,
// and the trace names the exclusion.
func TestSessionLimitExcludesCredentialBeforeAnyDial(t *testing.T) {
	limited := okClient("limited-served")
	healthy := okClient("healthy-served")
	eng := NewEngine(map[string]provider.Client{"limited": limited, "healthy": healthy}, nil, sessionLimitChainConfig())
	tr := oauth.NewSessionLimitTracker()
	eng.SetSessionLimits(tr)
	reset := time.Now().Add(10 * time.Minute)
	tr.RecordLimit("limited", "", reset)

	resp, trace, err := eng.ChatWithChain(context.Background(), sessionLimitChainConfig().ChainFor("m"), provider.ChatRequest{
		Model:    "m",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "healthy-served" {
		t.Fatalf("content = %q, want the healthy candidate to serve", resp.Content)
	}
	if n := limited.chatCalls(); n != 0 {
		t.Fatalf("the session-limited credential was dialled %d time(s); it must be filtered out before any dial", n)
	}
	found := false
	if trace != nil {
		for _, att := range trace.Attempts {
			if att.Outcome == "skipped_session_limit" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("the trace carries no skipped_session_limit entry: %+v", trace)
	}
}

// With every credential inside its session limit the engine refuses
// with the earliest reset named instead of dialing one that cannot
// answer.
func TestSessionLimitRefusesWhenNoCandidateRemains(t *testing.T) {
	limited := okClient("limited-served")
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt { return []Attempt{{ProviderID: "limited", Model: model}} }
	eng := NewEngine(map[string]provider.Client{"limited": limited}, nil, cfg)
	tr := oauth.NewSessionLimitTracker()
	eng.SetSessionLimits(tr)
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	tr.RecordLimit("limited", "", reset)

	_, _, err := eng.ChatWithChain(context.Background(), cfg.ChainFor("m"), provider.ChatRequest{
		Model:    "m",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	var serr *SessionLimitNoCandidateError
	if !errors.As(err, &serr) {
		t.Fatalf("error = %v, want a SessionLimitNoCandidateError", err)
	}
	if serr.Earliest.UTC() != reset.UTC() {
		t.Fatalf("earliest reset = %s, want %s", serr.Earliest.UTC(), reset.UTC())
	}
	if n := limited.chatCalls(); n != 0 {
		t.Fatalf("the session-limited credential was dialled %d time(s) after the refusal", n)
	}
}

// The production record path: a stub upstream answers with a limit
// response carrying the subscription session-limit header family, and
// the engine records the reset it named — so the next request filters
// that credential out until the reset passes.
func TestSessionLimitRecordedFromUpstreamLimitResponse(t *testing.T) {
	resetAt := time.Now().Add(30 * time.Minute).Truncate(time.Second)
	limited := errClient(&provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
		SessionLimitResetAt: &resetAt,
		SessionLimitStatus:  "rejected",
		SessionLimitClaim:   "5h",
	}})
	healthy := okClient("healthy-served")
	eng := NewEngine(map[string]provider.Client{"limited": limited, "healthy": healthy}, nil, sessionLimitChainConfig())
	tr := oauth.NewSessionLimitTracker()
	eng.SetSessionLimits(tr)

	resp, _, err := eng.ChatWithChain(context.Background(), sessionLimitChainConfig().ChainFor("m"), provider.ChatRequest{
		Model:    "m",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "healthy-served" {
		t.Fatalf("content = %q, want the healthy candidate to serve after the limit response", resp.Content)
	}
	got, excluded := tr.ResetTime("limited", "", time.Now())
	if !excluded {
		t.Fatal("the limit response's session-limit reset was not recorded; the credential stays eligible")
	}
	if got.UTC() != resetAt.UTC() {
		t.Fatalf("recorded reset = %s, want the upstream-named %s", got.UTC(), resetAt.UTC())
	}

	// The recorded exclusion now keeps the credential out of a second
	// request without a further upstream call.
	before := limited.chatCalls()
	if _, _, err := eng.ChatWithChain(context.Background(), sessionLimitChainConfig().ChainFor("m"), provider.ChatRequest{
		Model:    "m",
		Messages: []provider.Message{{Role: "user", Content: "again"}},
	}); err != nil {
		t.Fatalf("second Chat: %v", err)
	}
	if n := limited.chatCalls(); n != before {
		t.Fatalf("the session-limited credential was dialled again (%d -> %d) after its reset was recorded", before, n)
	}
}

// A limit response that names NO reset earns only the transient
// cooldown: the credential is excluded briefly, and no reset instant
// is invented.
func TestSessionLimitWithoutResetEarnsOnlyTransientCooldown(t *testing.T) {
	limited := errClient(&provider.RateLimitError{Body: "limit", Signals: &adaptive.RateLimitSignals{
		SessionLimitStatus: "rejected",
	}})
	healthy := okClient("healthy-served")
	eng := NewEngine(map[string]provider.Client{"limited": limited, "healthy": healthy}, nil, sessionLimitChainConfig())
	tr := oauth.NewSessionLimitTracker()
	eng.SetSessionLimits(tr)

	if _, _, err := eng.ChatWithChain(context.Background(), sessionLimitChainConfig().ChainFor("m"), provider.ChatRequest{
		Model:    "m",
		Messages: []provider.Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, excluded := tr.ResetTime("limited", "", time.Now()); excluded {
		t.Fatal("a reset instant was invented for a limit response that named none")
	}
	if _, cooling := tr.CooldownUntil("limited", "", time.Now()); !cooling {
		t.Fatal("no transient cooldown was applied for a limit response that named no reset")
	}
}

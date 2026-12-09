// Lane G8 — persistent terminal credential states: classification,
// persistence across a restart and past cooldown expiry, exclusion for
// every model, and clearing on a credential change.
package router

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestTerminalStateClassification pins the classification rules at the
// attempt-failure site: 402/quota -> credits_exhausted; a 401/403 whose
// body says revoked/banned -> banned; an expired key/token -> expired;
// a PLAIN 401/403 with no such signal is NOT terminal; rate limits,
// 5xx, content refusals and transport errors are never terminal.
func TestTerminalStateClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"402 quota", &provider.QuotaError{StatusCode: 402, Body: "payment required"}, TerminalStateCreditsExhausted},
		{"insufficient_quota typed", &provider.QuotaError{StatusCode: 400, Message: "insufficient_quota"}, TerminalStateCreditsExhausted},
		{"403 key revoked", &provider.UpstreamError{StatusCode: 403, Body: "this API key has been revoked"}, TerminalStateBanned},
		{"401 account banned", &provider.UpstreamError{StatusCode: 401, Body: "account banned"}, TerminalStateBanned},
		{"403 account suspended", &provider.UpstreamError{StatusCode: 403, Body: "account suspended"}, TerminalStateBanned},
		{"401 expired key", &provider.UpstreamError{StatusCode: 401, Body: "the API key has expired"}, TerminalStateExpired},
		{"403 token expired", &provider.UpstreamError{StatusCode: 403, Body: "session token expired"}, TerminalStateExpired},
		{"plain 401 not terminal", &provider.UpstreamError{StatusCode: 401, Body: "invalid api key"}, ""},
		{"plain 403 not terminal", &provider.UpstreamError{StatusCode: 403, Body: "permission denied"}, ""},
		{"403 forbidden not terminal", &provider.UpstreamError{StatusCode: 403, Body: "forbidden"}, ""},
		{"429 rate limit", &provider.RateLimitError{Body: "slow down"}, ""},
		{"500 upstream", &provider.UpstreamError{StatusCode: 500, Body: "boom"}, ""},
		{"content refusal", &provider.ContentRefusalError{StatusCode: 403, Message: "content policy"}, ""},
		{"cancelled", context.Canceled, ""},
	}
	for _, tc := range cases {
		if got := terminalStateOf(tc.err); got != tc.want {
			t.Errorf("%s: terminalStateOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestTerminalCredentialStatePersists: a dead credential is marked
// terminal, the lockout cooldown is allowed to EXPIRED (the clock is
// advanced past it), and the engine still never selects the credential
// on the next request — and a fresh engine built from the persisted
// store file also excludes it without dialling it. This is the whole
// point of the lane: terminal outlives both cooldown expiry and a
// restart.
func TestTerminalCredentialStatePersists(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "terminal_credential_state.json")
	dead := &provider.QuotaError{StatusCode: 402, Body: "insufficient_quota"}
	a := errClient(dead)
	b := okClient("bee")
	cfg := Config{
		HedgeDelay: -1,
		// A tiny, enabled lockout proves the contrast: the lockout
		// cooldown expires, but the terminal state does not.
		ModelLockout:           LockoutConfig{Enabled: true, BaseCooldown: 20 * time.Millisecond},
		TerminalStateStorePath: storePath,
	}
	eng := NewEngine(map[string]provider.Client{"a": a, "b": b}, nil, cfg)
	defer eng.Stop()
	chain := chainFor("a", "b")

	// Request 1: A fails 402, B serves; A is marked terminal.
	if resp, _, err := eng.ChatWithChain(ctx, chain, coolReq("m")); err != nil || resp.Content != "bee" {
		t.Fatalf("req1 = %v, %v, want bee + nil", resp, err)
	}
	if got := eng.TerminalCredentialStates(); len(got) != 1 || got[0].ProviderID != "a" || got[0].State != TerminalStateCreditsExhausted {
		t.Fatalf("TerminalCredentialStates() = %+v, want one credits_exhausted state on a", got)
	}
	// Advance the clock past the lockout cooldown: it must expire,
	// proving the exclusion below is the terminal state, not the lock.
	time.Sleep(60 * time.Millisecond)
	if locks := eng.ModelLockouts(); len(locks) != 0 {
		t.Fatalf("lockouts after cooldown expiry = %+v, want empty (the terminal state must carry the exclusion)", locks)
	}

	// Request 2: the terminal state excludes A for the model — A is
	// never dialled again.
	before := a.chatCalls()
	resp, trace, err := eng.ChatWithChain(ctx, chain, coolReq("m"))
	if err != nil || resp.Content != "bee" {
		t.Fatalf("req2 = %v, %v, want bee + nil", resp, err)
	}
	if got := traceOutcome(trace, "skipped_terminal_credential"); got != 1 {
		t.Fatalf("req2 skipped_terminal_credential = %d, want 1 (trace %v)", got, traceOutcomes(trace))
	}
	if got := a.chatCalls(); got != before {
		t.Fatalf("terminal credential dialled %d times on req2, want %d (0 new)", got, before)
	}

	// A fresh engine from the persisted file also excludes A: the
	// state survived a restart, not just the same process.
	a2 := errClient(dead)
	b2 := okClient("bee")
	eng2 := NewEngine(map[string]provider.Client{"a": a2, "b": b2}, nil, cfg)
	defer eng2.Stop()
	if got := eng2.TerminalCredentialStates(); len(got) != 1 || got[0].ProviderID != "a" {
		t.Fatalf("restarted engine TerminalCredentialStates() = %+v, want the persisted state on a", got)
	}
	resp2, trace2, err := eng2.ChatWithChain(ctx, chain, coolReq("m"))
	if err != nil || resp2.Content != "bee" {
		t.Fatalf("restart req = %v, %v, want bee + nil", resp2, err)
	}
	if got := a2.chatCalls(); got != 0 {
		t.Fatalf("restarted engine dialled the dead credential %d times, want 0 (persisted terminal state)", got)
	}
	if got := traceOutcome(trace2, "skipped_terminal_credential"); got != 1 {
		t.Fatalf("restart skipped_terminal_credential = %d, want 1", got)
	}
}

// TestTerminalStateExcludesAllModels: the terminal state is keyed by
// credential, so it excludes that credential for EVERY model — the same
// (provider, key) dead key never serves m1, m2 or any other model.
func TestTerminalStateExcludesAllModels(t *testing.T) {
	ctx := context.Background()
	dead := &provider.QuotaError{StatusCode: 402, Body: "insufficient_quota"}
	a := errClient(dead)
	b := okClient("bee")
	eng := NewEngine(map[string]provider.Client{"a": a, "b": b}, nil, Config{HedgeDelay: -1})
	defer eng.Stop()

	// First death on model m1 marks the credential terminal.
	if _, _, err := eng.ChatWithChain(ctx, []Attempt{{ProviderID: "a", Model: "m1"}, {ProviderID: "b", Model: "m1"}}, coolReq("m1")); err != nil {
		t.Fatalf("m1 req: %v", err)
	}
	before := a.chatCalls()
	// Every later model excludes the same dead credential: A is never
	// dialled again, and the trace names the terminal skip each time.
	for _, model := range []string{"m1", "m2", "gpt-4o", "claude-opus-4"} {
		chain := []Attempt{{ProviderID: "a", Model: model}, {ProviderID: "b", Model: model}}
		resp, trace, err := eng.ChatWithChain(ctx, chain, coolReq(model))
		if err != nil || resp.Content != "bee" {
			t.Fatalf("%s req = %v, %v, want bee + nil", model, resp, err)
		}
		if got := traceOutcome(trace, "skipped_terminal_credential"); got != 1 {
			t.Fatalf("%s skipped_terminal_credential = %d, want 1", model, got)
		}
	}
	if got := a.chatCalls(); got != before {
		t.Fatalf("dead credential dialled %d extra times across models, want 0 (terminal excludes all models)", got-before)
	}
}

// TestTerminalStateClearsOnCredentialChange: a credential change (key
// rotation / re-add) or an explicit operator clear lifts the terminal
// state, and only then may the credential be dialled again. A success
// never clears it; only the two explicit paths do.
func TestTerminalStateClearsOnCredentialChange(t *testing.T) {
	ctx := context.Background()
	dead := &provider.QuotaError{StatusCode: 402, Body: "insufficient_quota"}
	a := errClient(dead)
	b := okClient("bee")
	eng := NewEngine(map[string]provider.Client{"a": a, "b": b}, nil, Config{HedgeDelay: -1})
	defer eng.Stop()
	chain := chainFor("a", "b")

	// Mark the credential terminal.
	if _, _, err := eng.ChatWithChain(ctx, chain, coolReq("m")); err != nil {
		t.Fatalf("mark req: %v", err)
	}
	if len(eng.TerminalCredentialStates()) != 1 {
		t.Fatalf("want one terminal state after the first death")
	}

	// A credential change (rotation / re-add) clears the provider's
	// terminal state; the credential is eligible again.
	if n := eng.ClearTerminalCredentialsForProvider("a"); n != 1 {
		t.Fatalf("ClearTerminalCredentialsForProvider(a) = %d, want 1", n)
	}
	if got := eng.TerminalCredentialStates(); len(got) != 0 {
		t.Fatalf("terminal states after credential change = %+v, want empty", got)
	}
	before := a.chatCalls()
	if _, _, err := eng.ChatWithChain(ctx, chain, coolReq("m")); err != nil {
		t.Fatalf("post-clear req: %v", err)
	}
	if got := a.chatCalls(); got != before+1 {
		t.Fatalf("cleared credential dialled %d times, want %d (eligible again)", got, before+1)
	}

	// Re-mark, then the operator's explicit single clear lifts it too.
	if _, _, err := eng.ChatWithChain(ctx, chain, coolReq("m")); err != nil {
		t.Fatalf("re-mark req: %v", err)
	}
	if !eng.ClearTerminalCredential("a", "") {
		t.Fatalf("ClearTerminalCredential(a, \"\") = false, want true")
	}
	if eng.ClearTerminalCredential("a", "") {
		t.Fatalf("ClearTerminalCredential on a cleared credential = true, want false")
	}

	// Clear-all empties the table.
	if _, _, err := eng.ChatWithChain(ctx, chain, coolReq("m")); err != nil {
		t.Fatalf("re-mark req 2: %v", err)
	}
	if n := eng.ClearAllTerminalCredentials(); n != 1 {
		t.Fatalf("ClearAllTerminalCredentials() = %d, want 1", n)
	}
	if got := eng.TerminalCredentialStates(); len(got) != 0 {
		t.Fatalf("terminal states after clear-all = %+v, want empty", got)
	}
}

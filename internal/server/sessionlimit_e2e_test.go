package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/oauth"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// G11 end to end through the running server: a real Anthropic-wire
// client pointed at a stub upstream that answers a plan-limit 429 with
// the subscription session-limit headers. The engine records the reset
// the upstream named, and the credential is filtered out of the chain
// before any further dial — the stub sees exactly ONE request.
func TestServerSessionLimitExcludesCredentialEndToEnd(t *testing.T) {
	reset := time.Now().Add(30 * time.Minute).Truncate(time.Second)
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("anthropic-ratelimit-unified-status", "rejected")
		w.Header().Set("anthropic-ratelimit-unified-reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"session limit reached"}}`))
	}))
	defer upstream.Close()

	// The stub upstream is loopback: the SSRF guard only permits a
	// private destination when the caller opts in, exactly as the
	// shipped binary does for an operator who runs a local model.
	client, err := provider.NewClient(upstream.URL, "k",
		provider.WithWireFormat(provider.WireFormatAnthropic),
		provider.WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("provider client: %v", err)
	}
	cfg := router.Config{
		// One attempt: the stub must see exactly one dial for the first
		// request, so a retry cannot mask whether the exclusion works.
		MaxAttempts: 1, HedgeDelay: -1,
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "p", Model: model, KeyID: "k1"}}
		},
	}
	// The client is registered under the (provider, key) identity the
	// attempt names: the engine resolves attempts through
	// ClientKey(providerID, keyID), so a keyed attempt needs a keyed
	// client.
	eng := router.NewEngine(map[string]provider.Client{router.ClientKey("p", "k1"): client}, nil, cfg)
	// Same installation the shipped binary performs (installSessionLimits).
	tracker := oauth.NewSessionLimitTracker()
	eng.SetSessionLimits(tracker)
	srv := newTestServer(t, eng)

	body := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, "test-key-123")
	if rec.Code == http.StatusOK {
		t.Fatalf("the stub upstream refused the request, yet the server answered 200: %s", rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("the stub upstream was dialled %d time(s), want exactly 1; server said %d: %s", calls, rec.Code, rec.Body.String())
	}
	got, excluded := tracker.ResetTime("p", "k1", time.Now())
	if !excluded {
		t.Fatal("the plan-limit 429's reset was not recorded; the credential stays eligible")
	}
	if got.UTC() != reset.UTC() {
		t.Fatalf("recorded reset = %s, want the upstream-named %s", got.UTC(), reset.UTC())
	}

	// The next request never dials the limited credential again.
	if rec2 := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, "test-key-123"); rec2.Code == http.StatusOK {
		t.Fatalf("a session-limited credential served a request: %s", rec2.Body.String())
	}
	if calls != 1 {
		t.Fatalf("the session-limited credential was dialled again (%d calls); it must be filtered before any dial", calls)
	}
}

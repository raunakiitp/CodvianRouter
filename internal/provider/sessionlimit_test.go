package provider

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// A plan-limit 429 becomes a RateLimitError whose Signals carry the
// session-limit reset the upstream named, so the router can exclude
// the credential until then (G11).
func TestMapAnthropicErrorBuildsSessionLimitSignals(t *testing.T) {
	h := http.Header{}
	h.Set("anthropic-ratelimit-unified-reset", "1764554400")
	h.Set("anthropic-ratelimit-unified-status", "rejected")
	typed := wire.MapError(http.StatusTooManyRequests, h, []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"limit"}}`))
	err := mapAnthropicError(typed)
	var rl *RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("error = %T, want *RateLimitError", err)
	}
	if rl.Signals == nil || rl.Signals.SessionLimitResetAt == nil {
		t.Fatalf("signals = %+v, want the session-limit reset", rl.Signals)
	}
	if want := time.Unix(1_764_554_400, 0).UTC(); !rl.Signals.SessionLimitResetAt.Equal(want) {
		t.Fatalf("reset = %s, want %s", rl.Signals.SessionLimitResetAt.UTC(), want)
	}
	if rl.Signals.SessionLimitStatus != "rejected" {
		t.Fatalf("status = %q, want rejected", rl.Signals.SessionLimitStatus)
	}

	// A plain 429 (no session-limit family) stays exactly as before:
	// no signals.
	plain := mapAnthropicError(wire.MapError(http.StatusTooManyRequests, http.Header{}, []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"limit"}}`)))
	if prl := plain.(*RateLimitError); prl.Signals != nil {
		t.Fatalf("a plain 429 gained invented signals: %+v", prl.Signals)
	}
}

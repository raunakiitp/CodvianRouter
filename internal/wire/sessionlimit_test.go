package wire

import (
	"net/http"
	"testing"
)

// A 429 that carries the subscription session-limit family keeps its
// raw values on the typed error, so the layer that owns the
// rate-limit signal parses them (G11). A response without them leaves
// the fields empty — nothing is invented here.
func TestMapErrorCapturesSessionLimitHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("anthropic-ratelimit-unified-reset", "1764554400")
	h.Set("anthropic-ratelimit-unified-status", "rejected")
	h.Set("anthropic-ratelimit-unified-representative-claim", "5h")
	err := MapError(http.StatusTooManyRequests, h, []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"limit"}}`))
	ae, ok := err.(*AnthropicError)
	if !ok {
		t.Fatalf("error type = %T, want *AnthropicError", err)
	}
	if ae.SessionLimitResetRaw != "1764554400" || ae.SessionLimitStatus != "rejected" || ae.SessionLimitClaim != "5h" {
		t.Fatalf("captured %q/%q/%q, want the three raw header values", ae.SessionLimitResetRaw, ae.SessionLimitStatus, ae.SessionLimitClaim)
	}

	plain := MapError(http.StatusTooManyRequests, http.Header{}, []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"limit"}}`))
	if pae := plain.(*AnthropicError); pae.SessionLimitResetRaw != "" || pae.SessionLimitStatus != "" || pae.SessionLimitClaim != "" {
		t.Fatalf("a plain 429 invented session-limit values: %+v", pae)
	}
}

package adaptive

import (
	"net/http"
	"testing"
	"time"
)

// The subscription session-limit header family (G11): the reset is
// Unix epoch seconds, so it must be read as an absolute instant —
// reading it as an offset would push the reset decades out and the
// credential would never come back.
func TestParseUnifiedSessionLimitHeaders(t *testing.T) {
	now := time.Unix(1_764_000_000, 0).UTC()
	h := http.Header{}
	h.Set("anthropic-ratelimit-unified-reset", "1764554400")
	h.Set("anthropic-ratelimit-unified-status", "rejected")
	h.Set("anthropic-ratelimit-unified-representative-claim", "5h")
	sig := ParseRateLimitHeaders(h, now)
	if sig.SessionLimitResetAt == nil {
		t.Fatal("the unified reset header was not parsed")
	}
	want := time.Unix(1_764_554_400, 0).UTC()
	if !sig.SessionLimitResetAt.Equal(want) {
		t.Fatalf("reset = %s, want the epoch instant %s (not an offset from now)", sig.SessionLimitResetAt.UTC(), want)
	}
	if sig.SessionLimitStatus != "rejected" {
		t.Fatalf("status = %q, want rejected", sig.SessionLimitStatus)
	}
	if sig.SessionLimitClaim != "5h" {
		t.Fatalf("claim = %q, want 5h", sig.SessionLimitClaim)
	}
}

// The 5-hour reset is the fallback when the generic reset is absent,
// and the overage status is the fallback for the status; a response
// with none of them records nothing at all.
func TestParseUnifiedSessionLimitFallbacks(t *testing.T) {
	now := time.Now()
	h := http.Header{}
	h.Set("anthropic-ratelimit-unified-5h-reset", "1764554400")
	h.Set("anthropic-ratelimit-unified-overage-status", "allowed_warning")
	sig := ParseRateLimitHeaders(h, now)
	if sig.SessionLimitResetAt == nil || !sig.SessionLimitResetAt.Equal(time.Unix(1_764_554_400, 0).UTC()) {
		t.Fatalf("5h reset fallback = %v, want the epoch instant", sig.SessionLimitResetAt)
	}
	if sig.SessionLimitStatus != "allowed_warning" {
		t.Fatalf("status fallback = %q, want allowed_warning", sig.SessionLimitStatus)
	}

	empty := ParseRateLimitHeaders(http.Header{}, now)
	if empty.SessionLimitResetAt != nil || empty.SessionLimitStatus != "" || empty.SessionLimitClaim != "" {
		t.Fatalf("a response with no session-limit headers recorded something: %+v", empty)
	}
}

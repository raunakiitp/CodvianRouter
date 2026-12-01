package ledger

import (
	"context"
	"testing"
	"time"
)

// TestCompressionByProviderInclusiveWindow pins the boundary-ms
// behavior of the two compression-totals queries. A row stamped at
// exactly now ms is routine under Windows coarse clock granularity.
// The exclusive [start,end) form belongs to calendar windows and must
// drop it; the inclusive form is what the live MCP callers use and must
// count it. Fails when the inclusive upper bound is removed.
func TestCompressionByProviderInclusiveWindow(t *testing.T) {
	l := openTestLedger(t)
	ctx := context.Background()
	now := time.Now()
	nowMs := now.UnixMilli()
	_, err := l.db.ExecContext(ctx,
		"INSERT INTO usage_events (ts, gateway_key_id, provider, model, prompt_tokens, completion_tokens, total_tokens, prompt_before_compression_tokens, compression_saved_tokens, tokens_split_known, ok) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		nowMs, "key-c", "p", "m", 14, 3, 17, 25, 11, 1, 1)
	if err != nil {
		t.Fatalf("seed boundary row: %v", err)
	}
	since := now.Add(-time.Hour)

	inc, err := l.CompressionByProviderInclusive(ctx, since, now)
	if err != nil {
		t.Fatalf("CompressionByProviderInclusive: %v", err)
	}
	if len(inc) != 1 || inc[0].Requests != 1 ||
		inc[0].PromptBeforeTokens != 25 || inc[0].TokensSaved != 11 {
		t.Fatalf("inclusive = %+v, want 1 provider reqs=1 before=25 saved=11", inc)
	}

	exc, err := l.CompressionByProvider(ctx, since, now)
	if err != nil {
		t.Fatalf("CompressionByProvider: %v", err)
	}
	if len(exc) != 0 {
		t.Fatalf("exclusive = %+v, want 0 rows at the boundary", exc)
	}
}

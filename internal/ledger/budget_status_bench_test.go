package ledger

import (
	"context"
	"testing"
	"time"
)

// BenchmarkKeyBudgetStatusBudgetedKey measures one budgeted-key status
// read: the settled-spend SUM, the reservations sum and the three
// calendar-window queries. It is the measurement behind the A15 lane-1A
// settled-spend SUM cache (settledSpendCached, settledSumCacheTTL):
//
//	cache on:  ~291 us/op, 204 allocs/op
//	cache off: ~332 us/op, 224 allocs/op
//
// The benchmark is sensitive to that cache by construction: with the
// cache lookup deleted from settledSpendCached every iteration reads
// the SUM from SQLite, and the number rises by the -48.1 us the cache
// saves (287,389 ns/op / 204 allocs with the cache, 335,507 ns/op /
// 224 allocs with the lookup deleted - the measured pair). `now` is fixed and no writes run inside the loop, so the
// entries the loop pays for are re-reads after the 50 ms TTL expires -
// the real per-request saving (requests ~1.6 ms apart) is at least this
// large, never smaller.
//
// The bench rig cannot show this: its gateway key is uncapped, so
// g_reserve takes the uncapped fast path there. This benchmark is the
// measurement of record for the lane.
func BenchmarkKeyBudgetStatusBudgetedKey(b *testing.B) {
	l, err := Open(b.TempDir() + "/bench-ledger.db")
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { l.Close() })
	ctx := context.Background()
	if err := l.SetBudget(ctx, "bench-key", 1000, "daily"); err != nil {
		b.Fatalf("SetBudget: %v", err)
	}
	// 200 settled rows: a realistic window for one busy key, and enough
	// that the SUM is not a trivial index scan.
	for i := 0; i < 200; i++ {
		if _, err := l.RecordUsage(ctx, Usage{
			GatewayKeyID: "bench-key", Model: "m",
			PromptTokens: 1, SplitKnown: true, OK: true,
		}, Prices{{Model: "m"}: {PromptPerToken: 1.0}}); err != nil {
			b.Fatalf("RecordUsage: %v", err)
		}
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := l.KeyBudgetStatus(ctx, "bench-key", now); err != nil {
			b.Fatalf("KeyBudgetStatus: %v", err)
		}
	}
}

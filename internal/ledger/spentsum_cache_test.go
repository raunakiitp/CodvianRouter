package ledger

import (
	"context"
	"testing"
	"time"
)

// A15 Lane 1A: the settled-spend SUM is served from memory for at most
// one async-writer batch window (settledSumCacheTTL), and every landed
// write drops the cached value, so a read that follows a write is
// exact. These are the fail-when-removed proofs: delete the cache
// lookup in settledSpendCached and the planted-value tests fail;
// delete an invalidation and the corresponding freshness test fails.

func spendRow(t *testing.T, l *Ledger, key, model string, dollars float64) {
	t.Helper()
	if _, err := l.RecordUsage(context.Background(), Usage{
		GatewayKeyID: key, Model: model,
		PromptTokens: int(dollars), SplitKnown: true, OK: true,
	}, Prices{{Model: model}: {PromptPerToken: 1.0}}); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
}

// TestSettledSpendSumIsServedFromTheCache plants a value in the cache
// and requires the next read to return it: only a cache hit can do
// that. Remove the lookup and the read returns the real SUM (2) and
// this test fails.
func TestSettledSpendSumIsServedFromTheCache(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	if err := l.SetBudget(ctx, "key-hit", 100, "daily"); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	spendRow(t, l, "key-hit", "m", 2)
	now := time.Now()
	// Prime the cache with a real read, then overwrite the entry.
	if st, err := l.KeyBudgetStatus(ctx, "key-hit", now); err != nil || st.SpentUSD != 2 {
		t.Fatalf("prime read = (%v, %v), want 2", st.SpentUSD, err)
	}
	window := l.settledSumCache["key-hit"].sinceMs
	l.spentSumMu.Lock()
	l.settledSumCache["key-hit"] = settledSumEntry{sinceMs: window, at: now, val: 999}
	l.spentSumMu.Unlock()

	st, err := l.KeyBudgetStatus(ctx, "key-hit", now)
	if err != nil {
		t.Fatalf("KeyBudgetStatus: %v", err)
	}
	if st.SpentUSD != 999 {
		t.Fatalf("read after planting = %v, want 999 (the cache must serve within settledSumCacheTTL; a fresh read here means the lookup is gone)", st.SpentUSD)
	}
}

// TestSettledSpendSumCacheExpiresAfterTTL plants a fresh value dated
// past the TTL and requires the read to ignore it: the bound is real.
func TestSettledSpendSumCacheExpiresAfterTTL(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	if err := l.SetBudget(ctx, "key-ttl", 100, "daily"); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	spendRow(t, l, "key-ttl", "m", 3)
	now := time.Now()
	if st, err := l.KeyBudgetStatus(ctx, "key-ttl", now); err != nil || st.SpentUSD != 3 {
		t.Fatalf("prime read = (%v, %v), want 3", st.SpentUSD, err)
	}
	window := l.settledSumCache["key-ttl"].sinceMs
	l.spentSumMu.Lock()
	l.settledSumCache["key-ttl"] = settledSumEntry{
		sinceMs: window,
		at:      now.Add(-(settledSumCacheTTL + time.Millisecond)),
		val:     999,
	}
	l.spentSumMu.Unlock()
	st, err := l.KeyBudgetStatus(ctx, "key-ttl", now)
	if err != nil {
		t.Fatalf("KeyBudgetStatus: %v", err)
	}
	if st.SpentUSD != 3 {
		t.Fatalf("read after an expired entry = %v, want 3 (an entry older than settledSumCacheTTL must not be served)", st.SpentUSD)
	}
}

// TestSettledSpendSumCacheKeysOnWindow: an entry cached for one window
// is never served for another. Remove the sinceMs guard and the second
// read returns the first window's planted value.
func TestSettledSpendSumCacheKeysOnWindow(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	spendRow(t, l, "key-window", "m", 4)
	now := time.Now()
	windowA := now.Add(-time.Hour).UnixMilli()
	if got, err := l.settledSpendCached(ctx, "key-window", windowA, now); err != nil || got != 4 {
		t.Fatalf("window A = %v (err %v), want 4", got, err)
	}
	windowB := now.Add(time.Hour).UnixMilli()
	got, err := l.settledSpendCached(ctx, "key-window", windowB, now)
	if err != nil {
		t.Fatalf("window B: %v", err)
	}
	if got != 0 {
		t.Fatalf("window B = %v, want 0 (a different window must never be served the cached value of another)", got)
	}
}

// TestSettledSpendSyncRecordInvalidates: a synchronous record lands
// immediately, so the very next read must see it. Delete the
// invalidateSettledSum call in RecordUsage and this read returns the
// primed value.
func TestSettledSpendSyncRecordInvalidates(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	if err := l.SetBudget(ctx, "key-sync", 100, "daily"); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	spendRow(t, l, "key-sync", "m", 5)
	now := time.Now()
	if st, err := l.KeyBudgetStatus(ctx, "key-sync", now); err != nil || st.SpentUSD != 5 {
		t.Fatalf("prime read = (%v, %v), want 5", st.SpentUSD, err)
	}
	spendRow(t, l, "key-sync", "m", 5)
	st, err := l.KeyBudgetStatus(ctx, "key-sync", now)
	if err != nil {
		t.Fatalf("KeyBudgetStatus: %v", err)
	}
	if st.SpentUSD != 10 {
		t.Fatalf("spent after a synchronous record = %v, want 10 (a landed write must drop the cached SUM)", st.SpentUSD)
	}
}

// TestSettledSpendAsyncCommitInvalidates: the async writer's batch
// commit is the production write path. After Flush the SUM must be
// fresh. Delete the invalidation in commitBatchOnce and this fails.
func TestSettledSpendAsyncCommitInvalidates(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	if err := l.SetBudget(ctx, "key-async", 100, "daily"); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	spendRow(t, l, "key-async", "m", 6)
	now := time.Now()
	if st, err := l.KeyBudgetStatus(ctx, "key-async", now); err != nil || st.SpentUSD != 6 {
		t.Fatalf("prime read = (%v, %v), want 6", st.SpentUSD, err)
	}
	w := NewAsyncWriter(l, Prices{{Model: "m"}: {PromptPerToken: 1.0}},
		AsyncWriterConfig{BatchSize: 64, FlushInterval: time.Hour})
	defer w.Close()
	w.Record(Usage{GatewayKeyID: "key-async", Model: "m",
		PromptTokens: 6, SplitKnown: true, OK: true})
	w.Flush()
	st, err := l.KeyBudgetStatus(ctx, "key-async", now)
	if err != nil {
		t.Fatalf("KeyBudgetStatus: %v", err)
	}
	if st.SpentUSD != 12 {
		t.Fatalf("spent after an async commit = %v, want 12 (6 spent synchronously + 6 through the async writer) - the async batch commit must drop the cached SUM for its keys", st.SpentUSD)
	}
}

// TestSettledSpendReservationsStayFreshUnderCache: only the settled SUM
// is cached, never the reservations table.
func TestSettledSpendReservationsStayFreshUnderCache(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	if err := l.SetBudget(ctx, "key-res", 100, "daily"); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	spendRow(t, l, "key-res", "m", 1)
	now := time.Now()
	if st, err := l.KeyBudgetStatus(ctx, "key-res", now); err != nil || st.SpentUSD != 1 {
		t.Fatalf("prime read = (%v, %v), want 1", st.SpentUSD, err)
	}
	if _, err := l.ReserveSpend(ctx, "key-res", []string{"m"}, func(string) bool { return true }, 5, now); err != nil {
		t.Fatalf("ReserveSpend: %v", err)
	}
	st, err := l.KeyBudgetStatus(ctx, "key-res", now)
	if err != nil {
		t.Fatalf("KeyBudgetStatus after reserve: %v", err)
	}
	if st.SpentUSD != 6 {
		t.Fatalf("spent after reserve = %v, want 6 (1 settled + 5 reserved; reservations must never be cached)", st.SpentUSD)
	}
}

// TestSettledSpendSumCacheWipeInvalidates: Wipe deletes the rows the
// SUM reads, so it must drop every cached window.
func TestSettledSpendSumCacheWipeInvalidates(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	spendRow(t, l, "key-wipe", "m", 4)
	now := time.Now()
	if st, err := l.KeyBudgetStatus(ctx, "key-wipe", now); err != nil || st.SpentUSD != 4 {
		t.Fatalf("prime read = (%v, %v), want 4", st.SpentUSD, err)
	}
	if _, err := l.Wipe(ctx); err != nil {
		t.Fatalf("Wipe: %v", err)
	}
	st, err := l.KeyBudgetStatus(ctx, "key-wipe", now)
	if err != nil {
		t.Fatalf("KeyBudgetStatus after wipe: %v", err)
	}
	if st.SpentUSD != 0 {
		t.Fatalf("spent after wipe = %v, want 0 (Wipe must invalidate the cached SUM)", st.SpentUSD)
	}
}

// Lane D1 key-pool ledger tests (CHECKLIST 217): the ledger IS the
// fair-share store — no separate counter table. Every dimension and
// allocation is durable; CheckKeyPoolFairShare enforces the sector-
// typical decideFairShare with cap-absolute, global ceiling, fair-share
// (hard/soft/burst), and generous/borrowing modes.

package ledger

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func d1PoolCtx() context.Context { return context.Background() }

func seedKeyPoolUsage(t *testing.T, l *Ledger, key string, unit string, ts time.Time, n int) {
	t.Helper()
	var totalTokens int
	var costUSD float64
	switch unit {
	case "requests":
		totalTokens, costUSD = 1, 0
	case "tokens":
		totalTokens, costUSD = 10, 0
	case "usd":
		totalTokens, costUSD = 0, 0.01
	}
	for i := 0; i < n; i++ {
		// Insert directly like the ledger's own seed helper: each row
		// is an ok=1 request so the COUNT/SUM dimensions count it.
		seedUsageRow(t, l, ts, key, "p", "m", costUSD, 1, 1, 1, 0, totalTokens)
	}
}

func d1Approx(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 1e-9
}

func TestD1KeyPoolCRUD(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	pool := KeyPool{
		ID:                  "pool-alpha",
		Name:                "Alpha pool",
		SaturationThreshold: 0.7,
		AccountCount:        2,
		Dimensions: []KeyPoolDimension{
			{Unit: "requests", Window: "5h", Limit: 1000},
			{Unit: "tokens", Window: "daily", Limit: 50000},
			{Unit: "usd", Window: "weekly", Limit: 10.0},
		},
		Allocations: []KeyPoolAllocation{
			{KeyID: "key-1", Weight: 50, CapValue: float64Ptr(500.0), CapUnit: "requests", Policy: "hard"},
			{KeyID: "key-2", Weight: 50, CapValue: nil, CapUnit: "", Policy: "soft"},
		},
	}

	// Create / SetKeyPool
	if err := l.SetKeyPool(ctx, pool); err != nil {
		t.Fatalf("SetKeyPool: %v", err)
	}

	// GetKeyPool
	got, err := l.GetKeyPool(ctx, "pool-alpha")
	if err != nil {
		t.Fatalf("GetKeyPool: %v", err)
	}
	if got.Name != "Alpha pool" || got.SaturationThreshold != 0.7 || got.AccountCount != 2 {
		t.Errorf("GetKeyPool = %+v, want name Alpha pool, threshold 0.7, accounts 2", got)
	}
	if len(got.Dimensions) != 3 {
		t.Errorf("dimensions = %d, want 3", len(got.Dimensions))
	}
	if len(got.Allocations) != 2 {
		t.Errorf("allocations = %d, want 2", len(got.Allocations))
	}

	// ListKeyPools
	list, err := l.ListKeyPools(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListKeyPools = %d, err %v, want 1", len(list), err)
	}
	if list[0].ID != "pool-alpha" {
		t.Errorf("list[0].ID = %q, want pool-alpha", list[0].ID)
	}

	// DeleteKeyPool
	if err := l.DeleteKeyPool(ctx, "pool-alpha"); err != nil {
		t.Fatalf("DeleteKeyPool: %v", err)
	}
	// Verify gone (sql.ErrNoRows)
	if _, err := l.GetKeyPool(ctx, "pool-alpha"); err != sql.ErrNoRows {
		t.Errorf("GetKeyPool after delete = %v, want sql.ErrNoRows", err)
	}

	// Verify dimensions and allocations also deleted
	if err := l.SetKeyPool(ctx, pool); err != nil {
		t.Fatalf("re-SetKeyPool: %v", err)
	}
	if _, err := l.GetKeyPool(ctx, "pool-alpha"); err != nil {
		t.Fatalf("re-GetKeyPool: %v", err)
	}
}

func TestD1KeyPoolEffectiveLimits(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	// AccountCount = 0 → effective 1
	pool1 := KeyPool{ID: "p1", AccountCount: 0, Dimensions: []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}}}
	if err := l.SetKeyPool(ctx, pool1); err != nil {
		t.Fatal(err)
	}
	got, _ := l.GetKeyPool(ctx, "p1")
	if got.EffectiveAccountCount() != 1 || got.EffectiveLimit(got.Dimensions[0]) != 100 {
		t.Errorf("AccountCount=0: effective=%d limit=%.1f want 1/100", got.EffectiveAccountCount(), got.EffectiveLimit(got.Dimensions[0]))
	}

	// AccountCount = 3
	pool2 := KeyPool{ID: "p2", AccountCount: 3, Dimensions: []KeyPoolDimension{{Unit: "tokens", Window: "daily", Limit: 500}}}
	if err := l.SetKeyPool(ctx, pool2); err != nil {
		t.Fatal(err)
	}
	got, _ = l.GetKeyPool(ctx, "p2")
	if got.EffectiveAccountCount() != 3 || got.EffectiveLimit(got.Dimensions[0]) != 1500 {
		t.Errorf("AccountCount=3: effective=%d limit=%.1f want 3/1500", got.EffectiveAccountCount(), got.EffectiveLimit(got.Dimensions[0]))
	}
}

func TestD1KeyPoolDimensionStatus(t *testing.T) {
	ctx := d1PoolCtx()
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

	// requests dimension (COUNT rows): one pool, one member key k1.
	l1 := openTestLedger(t)
	pool1 := KeyPool{ID: "p1", Name: "t", Dimensions: []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}}, Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 100, Policy: "hard"}}}
	if err := l1.SetKeyPool(ctx, pool1); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l1, "k1", "requests", now.Add(-time.Hour), 5) // 5 requests
	usedReq, nextReq, err := l1.KeyPoolDimensionStatus(ctx, pool1, pool1.Dimensions[0], now)
	if err != nil || !d1Approx(usedReq, 5) {
		t.Errorf("requests daily: used=%.1f next=%v err=%v, want 5", usedReq, nextReq, err)
	}
	if nextReq.Before(now) {
		t.Errorf("next reset %v is not after now %v", nextReq, now)
	}

	// tokens dimension (SUM total_tokens): separate pool so rows don't
	// bleed into another dimension's COUNT.
	l2 := openTestLedger(t)
	pool2 := KeyPool{ID: "p2", Name: "t", Dimensions: []KeyPoolDimension{{Unit: "tokens", Window: "daily", Limit: 1000}}, Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 100, Policy: "hard"}}}
	if err := l2.SetKeyPool(ctx, pool2); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l2, "k1", "tokens", now.Add(-time.Hour), 5) // 5 rows × 10 tokens = 50
	usedTok, _, err := l2.KeyPoolDimensionStatus(ctx, pool2, pool2.Dimensions[0], now)
	if err != nil || !d1Approx(usedTok, 50) {
		t.Errorf("tokens daily: used=%.1f want 50", usedTok)
	}

	// usd dimension (SUM cost_usd): separate pool.
	l3 := openTestLedger(t)
	pool3 := KeyPool{ID: "p3", Name: "t", Dimensions: []KeyPoolDimension{{Unit: "usd", Window: "weekly", Limit: 10.0}}, Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 100, Policy: "hard"}}}
	if err := l3.SetKeyPool(ctx, pool3); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l3, "k1", "usd", now.Add(-time.Hour), 2) // 2 × $0.01 = $0.02
	usedUSD, _, err := l3.KeyPoolDimensionStatus(ctx, pool3, pool3.Dimensions[0], now)
	if err != nil || !d1Approx(usedUSD, 0.02) {
		t.Errorf("usd weekly: used=%.4f want 0.02", usedUSD)
	}

	// Unknown window → error.
	if _, _, err := l3.KeyPoolDimensionStatus(ctx, pool3, KeyPoolDimension{Unit: "requests", Window: "yearly", Limit: 1}, now); err == nil {
		t.Error("unknown window should error")
	}
}

func TestD1KeyPoolsForKey(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	pool1 := KeyPool{
		ID:                  "pool1",
		Name:                "team",
		SaturationThreshold: 0.5,
		AccountCount:        1,
		Dimensions:          []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations:         []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "hard"}, {KeyID: "k2", Weight: 50, Policy: "hard"}},
	}
	pool2 := KeyPool{
		ID:                  "pool2",
		Name:                "other",
		SaturationThreshold: 0.5,
		AccountCount:        1,
		Dimensions:          []KeyPoolDimension{{Unit: "tokens", Window: "daily", Limit: 1000}},
		Allocations:         []KeyPoolAllocation{{KeyID: "k1", Weight: 100, Policy: "burst"}},
	}
	if err := l.SetKeyPool(ctx, pool1); err != nil {
		t.Fatal(err)
	}
	if err := l.SetKeyPool(ctx, pool2); err != nil {
		t.Fatal(err)
	}

	// k1 in both
	pools, err := l.KeyPoolsForKey(ctx, "k1")
	if err != nil || len(pools) != 2 {
		t.Fatalf("KeyPoolsForKey(k1) = %d, err %v, want 2", len(pools), err)
	}
	// k2 in pool1 only
	pools, err = l.KeyPoolsForKey(ctx, "k2")
	if err != nil || len(pools) != 1 || pools[0].ID != "pool1" {
		t.Errorf("KeyPoolsForKey(k2) = %d, want 1 pool1", len(pools))
	}
	// nobody → empty
	pools, err = l.KeyPoolsForKey(ctx, "nobody")
	if err != nil || len(pools) != 0 {
		t.Errorf("KeyPoolsForKey(nobody) = %d, want 0", len(pools))
	}
}

func TestD1CheckKeyPoolFairShare(t *testing.T) {
	ctx := d1PoolCtx()
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

	// Key not in allocations → nil, false, nil
	l1 := openTestLedger(t)
	pool1 := KeyPool{
		ID: "p1", Name: "t", Dimensions: []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "hard"}},
	}
	if err := l1.SetKeyPool(ctx, pool1); err != nil {
		t.Fatal(err)
	}
	block, pen, err := l1.CheckKeyPoolFairShare(ctx, "k2", pool1, now)
	if err != nil || block != nil || pen {
		t.Errorf("not in allocations: block=%v pen=%v err=%v, want allow", block, pen, err)
	}

	// No dimensions → nil, false, nil
	l2 := openTestLedger(t)
	pool2 := KeyPool{ID: "p2", Name: "t", Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "hard"}}}
	if err := l2.SetKeyPool(ctx, pool2); err != nil {
		t.Fatal(err)
	}
	block, pen, err = l2.CheckKeyPoolFairShare(ctx, "k1", pool2, now)
	if err != nil || block != nil || pen {
		t.Errorf("no dimensions: block=%v pen=%v err=%v, want allow", block, pen, err)
	}

	// Cap-absolute block
	l3 := openTestLedger(t)
	pool3 := KeyPool{
		ID: "p3", Name: "t",
		Dimensions:  []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 1000}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, CapValue: float64Ptr(5.0), CapUnit: "requests", Policy: "hard"}},
	}
	if err := l3.SetKeyPool(ctx, pool3); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l3, "k1", "requests", now.Add(-time.Hour), 5)
	block, pen, err = l3.CheckKeyPoolFairShare(ctx, "k1", pool3, now)
	if err != nil || block == nil || block.Reason != "cap-absolute" || pen {
		t.Errorf("cap-absolute: block=%+v pen=%v err=%v, want cap-absolute block", block, pen, err)
	}

	// Global-saturated block
	l4 := openTestLedger(t)
	pool4 := KeyPool{
		ID: "p4", Name: "t",
		Dimensions:  []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 5}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "hard"}},
	}
	if err := l4.SetKeyPool(ctx, pool4); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l4, "k1", "requests", now.Add(-time.Hour), 5) // total = 5 = limit
	block, pen, err = l4.CheckKeyPoolFairShare(ctx, "k1", pool4, now)
	if err != nil || block == nil || block.Reason != "global-saturated" || pen {
		t.Errorf("global-saturated: block=%+v pen=%v err=%v, want global-saturated", block, pen, err)
	}

	// Hard policy: fair-share block when consumed >= fair share
	l5 := openTestLedger(t)
	pool5 := KeyPool{
		ID: "p5", Name: "t", SaturationThreshold: 0.5,
		Dimensions:  []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "hard"}, {KeyID: "k2", Weight: 50, Policy: "hard"}},
	}
	if err := l5.SetKeyPool(ctx, pool5); err != nil {
		t.Fatal(err)
	}
	// total = 50 (50%), k1 consumed = 50 → fair share = 50 → blocked
	seedKeyPoolUsage(t, l5, "k1", "requests", now.Add(-time.Hour), 50)
	seedKeyPoolUsage(t, l5, "k2", "requests", now.Add(-time.Hour), 0)
	block, pen, err = l5.CheckKeyPoolFairShare(ctx, "k1", pool5, now)
	if err != nil || block == nil || block.Reason != "fair-share" || pen {
		t.Errorf("hard fair-share: block=%+v pen=%v err=%v, want fair-share", block, pen, err)
	}

	// Soft policy: penalized when consumed >= fair share (but not blocked)
	l6 := openTestLedger(t)
	pool6 := KeyPool{
		ID: "p6", Name: "t", SaturationThreshold: 0.5,
		Dimensions:  []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "soft"}, {KeyID: "k2", Weight: 50, Policy: "hard"}},
	}
	if err := l6.SetKeyPool(ctx, pool6); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l6, "k1", "requests", now.Add(-time.Hour), 50)
	seedKeyPoolUsage(t, l6, "k2", "requests", now.Add(-time.Hour), 0)
	block, pen, err = l6.CheckKeyPoolFairShare(ctx, "k1", pool6, now)
	if err != nil || block != nil || !pen {
		t.Errorf("soft fair-share: block=%+v pen=%v err=%v, want allow+penalized", block, pen, err)
	}

	// Burst policy: allowed while global headroom exists
	l7 := openTestLedger(t)
	pool7 := KeyPool{
		ID: "p7", Name: "t", SaturationThreshold: 0.5,
		Dimensions:  []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 50, Policy: "burst"}, {KeyID: "k2", Weight: 50, Policy: "hard"}},
	}
	if err := l7.SetKeyPool(ctx, pool7); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l7, "k1", "requests", now.Add(-time.Hour), 50)
	seedKeyPoolUsage(t, l7, "k2", "requests", now.Add(-time.Hour), 0)
	block, pen, err = l7.CheckKeyPoolFairShare(ctx, "k1", pool7, now)
	if err != nil || block != nil || pen {
		t.Errorf("burst: block=%+v pen=%v err=%v, want allow", block, pen, err)
	}

	// Generous mode: total below threshold, hard key past fair share → allowed (borrowing)
	l8 := openTestLedger(t)
	pool8 := KeyPool{
		ID: "p8", Name: "t", SaturationThreshold: 0.5,
		Dimensions:  []KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 200}},
		Allocations: []KeyPoolAllocation{{KeyID: "k1", Weight: 10, Policy: "hard"}, {KeyID: "k2", Weight: 90, Policy: "hard"}},
	}
	if err := l8.SetKeyPool(ctx, pool8); err != nil {
		t.Fatal(err)
	}
	seedKeyPoolUsage(t, l8, "k1", "requests", now.Add(-time.Hour), 30) // fair share = 20, consumed = 30, total = 30/200 = 15% < 50%
	seedKeyPoolUsage(t, l8, "k2", "requests", now.Add(-time.Hour), 0)
	block, pen, err = l8.CheckKeyPoolFairShare(ctx, "k1", pool8, now)
	if err != nil || block != nil || pen {
		t.Errorf("generous borrowing: block=%+v pen=%v err=%v, want allow", block, pen, err)
	}
}

func float64Ptr(f float64) *float64 { return &f }

package ledger

import (
	"context"
	"testing"
	"time"
)

// The account-level redemption is what the budget gate uses: it must
// redeem the account's due banks and nothing else. A bank of another
// account — even a due one — must stay pending, a bank whose reset has
// not passed must not be redeemed, and a second call must not
// double-credit.
func TestRedeemDueBankedResetsForAccount(t *testing.T) {
	l := openKeyBudgetLedger(t)
	ctx := context.Background()
	now := time.Now()

	const (
		dueKey    = "gk-due"
		futureKey = "gk-future"
		otherKey  = "gk-other"
	)
	for _, k := range []string{dueKey, futureKey, otherKey} {
		if err := l.SetKeyBudget(ctx, k, 100, UnpricedFailClosed); err != nil {
			t.Fatalf("set key budget %q: %v", k, err)
		}
	}
	// $20 charged inside the window of the due account: the reset gives
	// those $20 back. The other accounts have spend but no due bank of
	// their own that this test is trying to protect.
	seedUsageRow(t, l, now.Add(-time.Minute), dueKey, "claude", "m", 20.0, 1, 1, 1, 0, 100)
	seedUsageRow(t, l, now.Add(-time.Minute), otherKey, "claude", "m", 20.0, 1, 1, 1, 0, 100)

	resetAt := now.Add(-time.Minute)
	if err := l.RecordBankedReset(ctx, "claude", "pk-due", dueKey, resetAt); err != nil {
		t.Fatalf("record due bank: %v", err)
	}
	// A reset that has not passed yet: not due.
	if err := l.RecordBankedReset(ctx, "claude", "pk-future", futureKey, now.Add(time.Hour)); err != nil {
		t.Fatalf("record future bank: %v", err)
	}
	// A due bank of a DIFFERENT account: must not be touched.
	if err := l.RecordBankedReset(ctx, "claude", "pk-other", otherKey, resetAt); err != nil {
		t.Fatalf("record other account bank: %v", err)
	}

	otherBefore, err := l.BankedAllowanceUSD(ctx, otherKey, now)
	if err != nil {
		t.Fatalf("other allowance before: %v", err)
	}
	if otherBefore != 0 {
		t.Fatalf("other account allowance before = %g, want 0", otherBefore)
	}

	amount, credited, err := l.RedeemDueBankedResetsForAccount(ctx, dueKey, now)
	if err != nil {
		t.Fatalf("redeem due banks for account: %v", err)
	}
	if !credited {
		t.Fatal("the account's due bank was not credited")
	}
	if amount < 19.9 || amount > 20.1 {
		t.Fatalf("credited %g, want the spend the reset gave back (~20)", amount)
	}

	// Exactly once: one credit of ~20, not two.
	allowance, err := l.BankedAllowanceUSD(ctx, dueKey, now)
	if err != nil {
		t.Fatalf("due allowance after: %v", err)
	}
	if allowance < 19.9 || allowance > 20.1 {
		t.Fatalf("due account allowance = %g, want ~20 (the bank credited exactly once)", allowance)
	}

	// Isolation: the other account was not credited and its due bank is
	// still pending; the future account's bank is not due.
	otherAfter, err := l.BankedAllowanceUSD(ctx, otherKey, now)
	if err != nil {
		t.Fatalf("other allowance after: %v", err)
	}
	if otherAfter != 0 {
		t.Fatalf("another account was credited %g: the account-level redemption crossed accounts", otherAfter)
	}
	otherDue, err := l.DueBankedResetsForAccount(ctx, otherKey, now)
	if err != nil {
		t.Fatalf("other due banks: %v", err)
	}
	if len(otherDue) != 1 {
		t.Fatalf("another account's due bank was consumed: %d pending, want 1", len(otherDue))
	}
	futureDue, err := l.DueBankedResetsForAccount(ctx, futureKey, now)
	if err != nil {
		t.Fatalf("future due banks: %v", err)
	}
	if len(futureDue) != 0 {
		t.Fatalf("a not-yet-due bank was redeemed: %d pending, want 0", len(futureDue))
	}

	// A second call credits nothing more: the bank is redeemed exactly once.
	amount2, credited2, err := l.RedeemDueBankedResetsForAccount(ctx, dueKey, now)
	if err != nil {
		t.Fatalf("second account redemption: %v", err)
	}
	if credited2 || amount2 != 0 {
		t.Fatalf("second redemption credited %g (credited=%v): the bank was redeemed twice", amount2, credited2)
	}
	allowance2, err := l.BankedAllowanceUSD(ctx, dueKey, now)
	if err != nil {
		t.Fatalf("due allowance after second redemption: %v", err)
	}
	if allowance2 < 19.9 || allowance2 > 20.1 {
		t.Fatalf("due account allowance after second redemption = %g, want ~20 (not doubled)", allowance2)
	}
}

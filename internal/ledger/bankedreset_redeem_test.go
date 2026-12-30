package ledger

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A banked reset is DURABLE: the pending bank lives in the ledger
// database, so a restart between the reset and the redemption loses
// nothing. The engine keeps no copy of it in memory.
func TestBankedResetSurvivesALedgerReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	l, err := Open(path)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	resetAt := time.Now().Add(-time.Minute)
	if err := l.RecordBankedReset(ctx, "claude", "pk-1", "gk-1", resetAt); err != nil {
		t.Fatalf("record banked reset: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("close ledger: %v", err)
	}

	// A fresh ledger over the same file: the bank is still pending.
	l2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen ledger: %v", err)
	}
	defer l2.Close()
	due, err := l2.DueBankedResets(ctx, "claude", "pk-1", "gk-1", time.Now())
	if err != nil {
		t.Fatalf("due banked resets: %v", err)
	}
	if len(due) != 1 {
		t.Fatalf("due banks = %d, want 1: the bank did not survive the reopen", len(due))
	}
	if !due[0].ResetAt.Equal(resetAt.UTC().Truncate(time.Millisecond)) {
		t.Fatalf("reset at = %s, want %s", due[0].ResetAt, resetAt)
	}
}

// The redemption CREDITS the account: what the reset gave the account
// back is claimed and the account's rolling 5-hour budget actually
// changes. A second redemption credits nothing more.
func TestRedeemBankedResetCreditsTheAccountBudget(t *testing.T) {
	l := openKeyBudgetLedger(t)
	ctx := context.Background()
	now := time.Now()
	const key = "gk-credit"
	if err := l.SetKeyBudget(ctx, key, 100, UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	// $20 spent inside the window: the reset gives those $20 back.
	seedUsageRow(t, l, now.Add(-time.Minute), key, "claude", "m", 20.0, 1, 1, 1, 0, 100)

	before, err := l.KeyBudgetStatus(ctx, key, now)
	if err != nil {
		t.Fatalf("status before: %v", err)
	}
	if before.RemainingUSD == nil || *before.RemainingUSD < 79.9 || *before.RemainingUSD > 80.1 {
		t.Fatalf("remaining before = %v, want 80", before.RemainingUSD)
	}

	resetAt := now.Add(-time.Minute)
	if err := l.RecordBankedReset(ctx, "claude", "pk-1", key, resetAt); err != nil {
		t.Fatalf("record banked reset: %v", err)
	}
	claimed, credited, err := l.RedeemBankedReset(ctx, "claude", "pk-1", key, now)
	if err != nil {
		t.Fatalf("redeem banked reset: %v", err)
	}
	if !credited {
		t.Fatal("the redemption credited nothing: the banked reset changed no budget")
	}
	if claimed < 19.9 || claimed > 20.1 {
		t.Fatalf("claimed = %g, want the spend the reset gave back (20)", claimed)
	}

	// The claim is durable and readable back.
	got, found, err := l.BankedResetClaim(ctx, "claude", key)
	if err != nil {
		t.Fatalf("read claim: %v", err)
	}
	if !found || got < 19.9 || got > 20.1 {
		t.Fatalf("claim = %g found=%v, want 20/true", got, found)
	}

	// The account's budget actually changed: the allowance is the
	// claimed amount and the remaining budget grew by it — the
	// account's window started fresh, so its full cap is back.
	allowance, err := l.BankedAllowanceUSD(ctx, key, now)
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance < 19.9 || allowance > 20.1 {
		t.Fatalf("allowance = %g, want 20", allowance)
	}
	after, err := l.KeyBudgetStatus(ctx, key, now)
	if err != nil {
		t.Fatalf("status after: %v", err)
	}
	if after.BankedAllowanceUSD < 19.9 || after.BankedAllowanceUSD > 20.1 {
		t.Fatalf("banked allowance in status = %g, want 20", after.BankedAllowanceUSD)
	}
	if after.RemainingUSD == nil || *after.RemainingUSD < 99.9 || *after.RemainingUSD > 100.1 {
		t.Fatalf("remaining after = %v, want 100 (the window started fresh: the full cap is back)", after.RemainingUSD)
	}

	// Redeemed exactly once: the second redemption credits nothing.
	claimed2, credited2, err := l.RedeemBankedReset(ctx, "claude", "pk-1", key, now)
	if err != nil {
		t.Fatalf("second redeem: %v", err)
	}
	if credited2 || claimed2 != 0 {
		t.Fatalf("second redeem credited %g (credited=%v): the bank was redeemed twice", claimed2, credited2)
	}
	allowance2, err := l.BankedAllowanceUSD(ctx, key, now)
	if err != nil {
		t.Fatalf("banked allowance after: %v", err)
	}
	if allowance2 < 19.9 || allowance2 > 20.1 {
		t.Fatalf("allowance after a second redeem = %g, want 20 (the credit is not doubled)", allowance2)
	}
}

// The redemption changes the ROUTING, not just a number: an account
// the cap refused is admitted again once its session limit reset.
func TestRedeemedBankedResetAdmitsAnAccountTheCapRefused(t *testing.T) {
	l := openKeyBudgetLedger(t)
	ctx := context.Background()
	now := time.Now()
	const key = "gk-refused"
	if err := l.SetKeyBudget(ctx, key, 100, UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	seedUsageRow(t, l, now.Add(-time.Minute), key, "claude", "m", 100.0, 1, 1, 1, 0, 100)
	priced := func(string) bool { return true }

	// At the cap: the account is refused before the reset.
	if err := l.CheckKeyBudget(ctx, key, []string{"m"}, priced, now); err == nil {
		t.Fatal("the account at its cap was admitted before the reset")
	} else if !IsBudgetExceeded(err) {
		t.Fatalf("CheckKeyBudget before = %v, want a budget refusal", err)
	}

	if err := l.RecordBankedReset(ctx, "claude", "pk-1", key, now.Add(-time.Minute)); err != nil {
		t.Fatalf("record banked reset: %v", err)
	}
	if _, credited, err := l.RedeemBankedReset(ctx, "claude", "pk-1", key, now); err != nil {
		t.Fatalf("redeem: %v", err)
	} else if !credited {
		t.Fatal("the redemption credited nothing")
	}

	// After the reset the account's window is fresh: it is admitted.
	if err := l.CheckKeyBudget(ctx, key, []string{"m"}, priced, now); err != nil {
		t.Fatalf("CheckKeyBudget after the reset = %v, want the account admitted", err)
	}
}

// The credit rides the window that follows the reset: once that
// window is over, the allowance is gone and the account's budget is
// its configured one again.
func TestBankedAllowanceExpiresWithTheRestoredWindow(t *testing.T) {
	l := openKeyBudgetLedger(t)
	ctx := context.Background()
	now := time.Now()
	const key = "gk-expire"
	if err := l.SetKeyBudget(ctx, key, 100, UnpricedFailClosed); err != nil {
		t.Fatalf("set key budget: %v", err)
	}
	seedUsageRow(t, l, now.Add(-6*time.Hour), key, "claude", "m", 20.0, 1, 1, 1, 0, 100)

	// The reset happened six hours ago: its window is over, so the
	// credit it would have carried is gone.
	resetAt := now.Add(-6 * time.Hour)
	if err := l.RecordBankedReset(ctx, "claude", "pk-1", key, resetAt); err != nil {
		t.Fatalf("record banked reset: %v", err)
	}
	if _, credited, err := l.RedeemBankedReset(ctx, "claude", "pk-1", key, now); err != nil {
		t.Fatalf("redeem: %v", err)
	} else if credited {
		t.Fatal("an expired window credited the account")
	}
	allowance, err := l.BankedAllowanceUSD(ctx, key, now)
	if err != nil {
		t.Fatalf("banked allowance: %v", err)
	}
	if allowance != 0 {
		t.Fatalf("allowance = %g, want 0: the credit outlived its window", allowance)
	}
}

// A bank with no account is refused: there is nothing to credit, and
// guessing an account would credit the wrong one.
func TestBankedResetNeedsTheAccountItBelongsTo(t *testing.T) {
	l := openKeyBudgetLedger(t)
	ctx := context.Background()
	if err := l.RecordBankedReset(ctx, "claude", "pk-1", "", time.Now()); err == nil {
		t.Fatal("a banked reset without an account was accepted")
	}
}

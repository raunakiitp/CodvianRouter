package ledger

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestClaudeBankedResetClaim(t *testing.T) {
	l := openKeyBudgetLedger(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(5 * time.Hour)

	// Carry the unused remainder of the old 5-hour window into the new
	// window for the same (provider, key) creds only.
	claimed, recorded, err := l.ClaimBankedReset(ctx, "claude", "key-1", 100.0, 60.0, reset)
	if err != nil {
		t.Fatalf("ClaimBankedReset: %v", err)
	}
	if !recorded {
		t.Fatalf("ClaimBankedReset: expected a row to be recorded")
	}
	if claimed != 60.0 {
		t.Fatalf("ClaimBankedReset: claimed = %g, want 60", claimed)
	}

	// The claimed amount is readable back as kind banked-reset for the
	// same creds, paired with the reset time.
	var kind, dummy string
	var limit, remaining float64
	var resetMs int64
	err = l.db.QueryRowContext(ctx, `
		SELECT kind, limit_value, remaining, reset_at_ms FROM learned_rate_limits
		WHERE provider_id = ? AND provider_key_id = ?`,
		"claude", "key-1").Scan(&kind, &limit, &remaining, &resetMs)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if kind != KindBankedReset {
		t.Fatalf("kind = %q, want %q", kind, KindBankedReset)
	}
	if limit != 100.0 || remaining != 60.0 {
		t.Fatalf("row: limit=%g remaining=%g, want 100/60", limit, remaining)
	}
	if got := time.UnixMilli(resetMs).UTC(); got != reset {
		t.Fatalf("reset_at_ms = %s, want %s", got, reset)
	}

	// No other cred gets a row.
	err = l.db.QueryRowContext(ctx, `SELECT kind FROM learned_rate_limits WHERE provider_id = ? AND provider_key_id = ?`, "claude", "key-2").Scan(&dummy)
	if err != sql.ErrNoRows {
		t.Fatalf("expected no row for another key, got %v", err)
	}

	// Capped at one window's worth: never above the 5-hour cap.
	claimed, recorded, err = l.ClaimBankedReset(ctx, "claude", "key-1", 50.0, 120.0, reset)
	if err != nil || !recorded || claimed != 50.0 {
		t.Fatalf("ClaimBankedReset: claimed=%g recorded=%v err=%v, want 50 true nil", claimed, recorded, err)
	}

	// No remainder: nothing recorded, no row change.
	claimed, recorded, err = l.ClaimBankedReset(ctx, "claude", "key-1", 100.0, 0, reset)
	if err != nil || recorded || claimed != 0 {
		t.Fatalf("ClaimBankedReset: claimed=%g recorded=%v err=%v, want 0 false nil", claimed, recorded, err)
	}

	// No other provider gets this.
	if _, _, err := l.ClaimBankedReset(ctx, "openrouter", "key-1", 100.0, 60.0, reset); err == nil {
		t.Fatalf("ClaimBankedReset: expected error for a non-claude provider")
	}
}

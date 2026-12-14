// Banked-reset claims for Claude OAuth session-limit resets.
//
// When a Claude OAuth credential's session limit resets, the unused
// remainder of its old 5-hour budget window may carry into the new
// window — but only for the same (provider, key) creds that owned the
// old window, and capped at one window's worth and at the 5-hour cap.
// The generic quota bank (internal/quota redeemBank) keeps the amount
// alive in memory for live routing; this ledger row is the durable
// record for the same creds, so no other provider or API-key cred can
// claim or read it.
package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// KindBankedReset marks a learned rate-limit row holding a banked-reset
// claim: the unused remainder of the old 5-hour window carried into
// the new window for the same (provider, key) creds.
const KindBankedReset = "banked-reset"

// bankedResetProvider is the only provider whose OAuth session-limit
// reset may claim a banked remainder: no other provider or API-key
// cred receives this treatment.
const bankedResetProvider = "claude"

// ClaimBankedReset carries the unused remainder of the old 5-hour
// window into the new window for the same (providerID, keyID) creds:
//
//	claimed = min(unusedRemainderUSD, limitUSD)
//
// so the carried amount is capped at one window's worth and can never
// exceed the 5-hour cap. The claimed amount is recorded as a learned
// rate-limit row of kind KindBankedReset keyed by (providerID, keyID),
// so no other cred can claim or read it. Nothing is recorded (and
// Claimed is 0, Recorded false) when the remainder is <= 0. A provider
// other than claude is refused.
func (l *Ledger) ClaimBankedReset(ctx context.Context, providerID, keyID string, limitUSD, unusedRemainderUSD float64, resetAt time.Time) (claimed float64, recorded bool, err error) {
	if providerID != bankedResetProvider {
		return 0, false, fmt.Errorf("ledger: banked-reset claims are Claude OAuth only, not %q", providerID)
	}
	if unusedRemainderUSD <= 0 {
		return 0, false, nil
	}
	claimed = unusedRemainderUSD
	if limitUSD > 0 && claimed > limitUSD {
		claimed = limitUSD
	}
	var resetMs sql.NullInt64
	if !resetAt.IsZero() {
		resetMs = sql.NullInt64{Int64: resetAt.UnixMilli(), Valid: true}
	}
	_, err = l.db.ExecContext(ctx, `
		INSERT INTO learned_rate_limits
		  (provider_id, provider_key_id, kind, limit_value, remaining, reset_at_ms, updated_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider_id, provider_key_id, kind) DO UPDATE SET
		  limit_value = excluded.limit_value, remaining = excluded.remaining,
		  reset_at_ms = excluded.reset_at_ms, updated_ms = excluded.updated_ms`,
		providerID, keyID, KindBankedReset, limitUSD, claimed, resetMs, time.Now().UnixMilli())
	if err != nil {
		return 0, false, fmt.Errorf("ledger: claim banked reset: %w", err)
	}
	return claimed, true, nil
}

// BankedResetClaim reads the banked-reset claim recorded for one
// (provider, key) pair: the amount that was claimed, and whether a row
// exists at all. The read is keyed exactly like the write, so no other
// provider or key can read another cred's claim.
func (l *Ledger) BankedResetClaim(ctx context.Context, providerID, keyID string) (claimed float64, found bool, err error) {
	var remaining sql.NullFloat64
	err = l.rdb.QueryRowContext(ctx,
		`SELECT remaining FROM learned_rate_limits
		WHERE provider_id = ? AND provider_key_id = ? AND kind = ?`,
		providerID, keyID, KindBankedReset).Scan(&remaining)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("ledger: read banked reset: %w", err)
	}
	if !remaining.Valid {
		return 0, false, nil
	}
	return remaining.Float64, true, nil
}

// RollingWindowBudget reports one key's rolling 5-hour budget window
// at the given instant: the window's cap and the priced spend inside
// it.
//
// It is the window the banked-reset redemption reads: the remainder of
// the window that ended at the provider's session-limit reset is what
// the new window inherits. A key with no budget row reports a zero
// cap — there is nothing to bank.
func (l *Ledger) RollingWindowBudget(ctx context.Context, keyID string, at time.Time) (limitUSD, spentUSD float64, err error) {
	st, err := l.KeyBudgetStatus(ctx, keyID, at)
	if err != nil {
		return 0, 0, fmt.Errorf("ledger: rolling window budget: %w", err)
	}
	return st.LimitUSD, st.SpentUSD, nil
}

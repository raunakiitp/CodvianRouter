// Banked-reset claims for Claude OAuth session-limit resets.
//
// When a Claude OAuth credential's session limit resets, the account's
// window starts fresh: the spend the old window had charged is given
// back, so the account's rolling 5-hour budget is restored in full —
// but only for the same (provider, key) creds that owned the old
// window, and capped at one window's worth and at the 5-hour cap.
//
// The bank is DURABLE: a reset that has not been redeemed yet is a row
// in banked_resets, so a restart between the reset and the redemption
// loses nothing — the engine keeps no copy of it in memory. The
// redemption claims the remainder (learned_rate_limits, kind
// banked-reset) and CREDITS it back to the gateway key the window
// belonged to (key_budget_credits): the credited amount rides the
// window that follows the reset and expires with it, so the account's
// rolling 5-hour budget actually changes instead of only recording
// that something happened.
package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// KindBankedReset marks a learned rate-limit row holding a banked-reset
// claim: what a session-limit reset gave the account back — the spend
// the old 5-hour window had charged — restored for the same (provider,
// key) creds.
const KindBankedReset = "banked-reset"

// bankedResetProvider is the only provider whose OAuth session-limit
// reset may claim a banked remainder: no other provider or API-key
// cred receives this treatment.
const bankedResetProvider = "claude"

// BankedReset is one durable pending bank: a session-limit reset whose
// old window's unused remainder is still to be redeemed.
//
// The account it belongs to is the gateway key: the credited amount
// rides THAT account's rolling 5-hour budget window, so no other
// account can ever redeem (or read) this bank.
type BankedReset struct {
	// ProviderID is the provider whose session limit reset.
	ProviderID string
	// ProviderKeyID is the provider-side credential that was limited.
	ProviderKeyID string
	// GatewayKeyID is the account the old window belonged to.
	GatewayKeyID string
	// ResetAt is the instant the upstream named: the bank becomes
	// redeemable once it has passed.
	ResetAt time.Time
}

// RecordBankedReset banks one session-limit reset durably.
//
// The bank is keyed by (provider, provider key, gateway key, reset
// instant), so a second reset for the same creds is banked separately
// and the same reset is never banked twice. The write is synchronous:
// the bank must survive a restart, and a reset is rare (one per
// reset), so the cost is irrelevant next to losing the bank.
//
// An empty gateway key is refused: a bank without an account has
// nothing to credit, and inventing one would credit the wrong
// account.
func (l *Ledger) RecordBankedReset(ctx context.Context, providerID, providerKeyID, gatewayKeyID string, resetAt time.Time) error {
	if providerID == "" {
		return fmt.Errorf("ledger: banked reset needs a provider")
	}
	if gatewayKeyID == "" {
		return fmt.Errorf("ledger: banked reset needs the gateway key it belongs to")
	}
	if resetAt.IsZero() {
		return fmt.Errorf("ledger: banked reset needs the reset instant")
	}
	_, err := l.db.ExecContext(ctx, `
		INSERT INTO banked_resets
		  (provider_id, provider_key_id, gateway_key_id, reset_at_ms, banked_ms)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(provider_id, provider_key_id, gateway_key_id, reset_at_ms) DO UPDATE SET
		  banked_ms = excluded.banked_ms`,
		providerID, providerKeyID, gatewayKeyID, resetAt.UnixMilli(), time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("ledger: record banked reset: %w", err)
	}
	return nil
}

// DueBankedResets returns the pending banks of one (provider, provider
// key, gateway key) triple whose reset instant has passed. A bank that
// was already redeemed is never returned: it is redeemed exactly once.
func (l *Ledger) DueBankedResets(ctx context.Context, providerID, providerKeyID, gatewayKeyID string, now time.Time) ([]BankedReset, error) {
	rows, err := l.rdb.QueryContext(ctx, `
		SELECT reset_at_ms FROM banked_resets
		WHERE provider_id = ? AND provider_key_id = ? AND gateway_key_id = ?
		  AND redeemed_ms IS NULL AND reset_at_ms <= ?
		ORDER BY reset_at_ms`,
		providerID, providerKeyID, gatewayKeyID, now.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("ledger: due banked resets: %w", err)
	}
	defer rows.Close()
	out := []BankedReset{}
	for rows.Next() {
		var resetMs int64
		if err := rows.Scan(&resetMs); err != nil {
			return nil, fmt.Errorf("ledger: due banked resets: %w", err)
		}
		out = append(out, BankedReset{
			ProviderID:    providerID,
			ProviderKeyID: providerKeyID,
			GatewayKeyID:  gatewayKeyID,
			ResetAt:       time.UnixMilli(resetMs).UTC(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: due banked resets: %w", err)
	}
	return out, nil
}

// DueBankedResetsForAccount returns the pending banks of the account
// (the gateway key) whose reset instant has passed, across every
// provider and provider key that banked one. The account is the unit
// the budget gate enforces: the credit rides the account's rolling
// window, so the gate has to be able to redeem the account's banks
// without knowing which provider the next request will use.
// A bank that was already redeemed is never returned: it is redeemed
// exactly once.
func (l *Ledger) DueBankedResetsForAccount(ctx context.Context, gatewayKeyID string, now time.Time) ([]BankedReset, error) {
	if gatewayKeyID == "" {
		return nil, nil
	}
	rows, err := l.rdb.QueryContext(ctx, `
		SELECT provider_id, provider_key_id FROM banked_resets
		WHERE gateway_key_id = ? AND redeemed_ms IS NULL AND reset_at_ms <= ?
		ORDER BY provider_id, provider_key_id`,
		gatewayKeyID, now.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("ledger: due banked resets for account: %w", err)
	}
	defer rows.Close()
	out := []BankedReset{}
	for rows.Next() {
		var providerID, providerKeyID string
		if err := rows.Scan(&providerID, &providerKeyID); err != nil {
			return nil, fmt.Errorf("ledger: due banked resets for account: %w", err)
		}
		out = append(out, BankedReset{
			ProviderID:    providerID,
			ProviderKeyID: providerKeyID,
			GatewayKeyID:  gatewayKeyID,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: due banked resets for account: %w", err)
	}
	return out, nil
}

// RedeemDueBankedResetsForAccount redeems every due bank of the
// account (the gateway key) and returns the total credited and
// whether anything was credited. It is the account-level form of
// RedeemBankedReset: the budget gate enforces the account, so when a
// request is refused for its cap the account's due banks have to be
// redeemed before that refusal — otherwise a reset that has already
// passed is refused by the gate before the engine's pre-dial
// redemption can run, and the account stays at its cap while a bank
// it is owed sits unredeemed.
//
// A bank that is not due, or that belongs to another account, is never
// touched. A read or write failure leaves the banks pending, so the
// next request retries them.
func (l *Ledger) RedeemDueBankedResetsForAccount(ctx context.Context, gatewayKeyID string, now time.Time) (claimedUSD float64, credited bool, err error) {
	if gatewayKeyID == "" {
		return 0, false, nil
	}
	banks, err := l.DueBankedResetsForAccount(ctx, gatewayKeyID, now)
	if err != nil {
		return claimedUSD, credited, err
	}
	for _, bank := range banks {
		amount, didCredit, err := l.RedeemBankedReset(ctx, bank.ProviderID, bank.ProviderKeyID, bank.GatewayKeyID, now)
		if err != nil {
			return claimedUSD, credited, err
		}
		claimedUSD += amount
		if didCredit {
			credited = true
		}
	}
	return claimedUSD, credited, nil
}

// RedeemBankedReset redeems the due banks of one (provider, provider
// key, gateway key) triple: for every pending bank whose reset has
// passed it claims what the reset gave the account back (the spend the
// old window had charged — the claim row, kind banked-reset) and
// CREDITS that amount back to the account the window belonged to.
//
// The credited amount is read back from the durable claim, so the
// credit and the claim can never disagree: a claim that was not
// recorded credits nothing.
//
// It returns the amount credited and whether anything was credited. A
// bank whose window had no cap, or whose remainder was already spent,
// is redeemed with nothing credited — there is no allowance to
// restore. A read or write failure leaves the bank pending, so the
// next request retries it.
func (l *Ledger) RedeemBankedReset(ctx context.Context, providerID, providerKeyID, gatewayKeyID string, now time.Time) (claimedUSD float64, credited bool, err error) {
	if providerID == "" || gatewayKeyID == "" {
		return 0, false, nil
	}
	due, err := l.DueBankedResets(ctx, providerID, providerKeyID, gatewayKeyID, now)
	if err != nil {
		return 0, false, err
	}
	for _, bank := range due {
		// The credit rides the window that follows the reset: once
		// that window is over, the account's spend has aged out of
		// the rolling window on its own and there is nothing left
		// to restore.
		if !bank.ResetAt.Add(RollingWindow).After(now) {
			if err := l.markBankedResetRedeemed(ctx, bank); err != nil {
				return claimedUSD, credited, err
			}
			continue
		}
		// What the reset gives the account back: the spend the old
		// window had charged. A provider whose session window
		// RESETS IN FULL starts the account's window fresh at the
		// reset, so the spend that window had charged no longer
		// counts against the account's rolling 5-hour cap — the
		// account's allowance is restored in full (the unused
		// remainder was never lost: it is part of the restored
		// allowance).
		limitUSD, spentUSD, err := l.RollingWindowBudget(ctx, gatewayKeyID, bank.ResetAt)
		if err != nil {
			return claimedUSD, credited, err
		}
		if limitUSD <= 0 || spentUSD <= 0 {
			// No cap, or nothing was charged: there is no allowance
			// to restore. The bank is redeemed with nothing credited
			// — it is not left pending forever.
			if err := l.markBankedResetRedeemed(ctx, bank); err != nil {
				return claimedUSD, credited, err
			}
			continue
		}
		_, recorded, err := l.ClaimBankedReset(ctx, providerID, gatewayKeyID, limitUSD, spentUSD, bank.ResetAt)
		if err != nil {
			return claimedUSD, credited, err
		}
		if !recorded {
			continue
		}
		// The credited amount is the claim's own amount, read back
		// from the durable claim row.
		amount, found, err := l.BankedResetClaim(ctx, providerID, gatewayKeyID)
		if err != nil {
			return claimedUSD, credited, err
		}
		if !found || amount <= 0 {
			continue
		}
		if err := l.creditBankedReset(ctx, bank, amount, now); err != nil {
			return claimedUSD, credited, err
		}
		claimedUSD += amount
		credited = true
	}
	return claimedUSD, credited, nil
}

// creditBankedReset writes the account's credit for one redeemed bank
// and marks the bank redeemed.
//
// The credit's id is the bank's identity, so a retry after a partial
// failure credits the account once and never twice. The credit expires
// with the window the reset restored (reset + 5 hours): after that the
// account's spend is counted on its own again.
func (l *Ledger) creditBankedReset(ctx context.Context, bank BankedReset, amountUSD float64, now time.Time) error {
	id := fmt.Sprintf("%s|%s|%s|%d", bank.ProviderID, bank.ProviderKeyID, bank.GatewayKeyID, bank.ResetAt.UnixMilli())
	expires := bank.ResetAt.Add(RollingWindow)
	_, err := l.db.ExecContext(ctx, `
		INSERT INTO key_budget_credits
		  (id, gateway_key_id, provider_id, amount_usd, granted_ms, expires_ms)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`,
		id, bank.GatewayKeyID, bank.ProviderID, amountUSD, now.UnixMilli(), expires.UnixMilli())
	if err != nil {
		return fmt.Errorf("ledger: credit banked reset: %w", err)
	}
	if err := l.markBankedResetRedeemed(ctx, bank); err != nil {
		return err
	}
	return nil
}

// markBankedResetRedeemed marks one bank as redeemed: the remainder
// has been claimed (and credited, or found to be nothing to bank).
func (l *Ledger) markBankedResetRedeemed(ctx context.Context, bank BankedReset) error {
	_, err := l.db.ExecContext(ctx, `
		UPDATE banked_resets SET redeemed_ms = ?
		WHERE provider_id = ? AND provider_key_id = ? AND gateway_key_id = ?
		  AND reset_at_ms = ? AND redeemed_ms IS NULL`,
		time.Now().UnixMilli(), bank.ProviderID, bank.ProviderKeyID, bank.GatewayKeyID, bank.ResetAt.UnixMilli())
	if err != nil {
		return fmt.Errorf("ledger: mark banked reset redeemed: %w", err)
	}
	return nil
}

// BankedAllowanceUSD reports the account's active banked allowance:
// the sum of the credited banked resets that have not expired yet.
//
// The allowance is what a redeemed banked reset gave the account back;
// it rides the window that follows the reset and expires with it, so it
// can never grow the account's allowance forever.
func (l *Ledger) BankedAllowanceUSD(ctx context.Context, gatewayKeyID string, now time.Time) (float64, error) {
	if gatewayKeyID == "" {
		return 0, nil
	}
	var amount sql.NullFloat64
	err := l.rdb.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount_usd), 0) FROM key_budget_credits
		WHERE gateway_key_id = ? AND expires_ms > ?`,
		gatewayKeyID, now.UnixMilli()).Scan(&amount)
	if err != nil {
		return 0, fmt.Errorf("ledger: banked allowance: %w", err)
	}
	return amount.Float64, nil
}

// ClaimBankedReset records what a session-limit reset gave the
// account back (providerID, keyID creds only):
//
//	claimed = min(restoredUSD, limitUSD)
//
// so the restored amount is capped at one window's worth and can never
// exceed the 5-hour cap. The claimed amount is recorded as a learned
// rate-limit row of kind KindBankedReset keyed by (providerID, keyID),
// so no other cred can claim or read it. Nothing is recorded (and
// Claimed is 0, Recorded false) when the restored amount is <= 0. A
// provider other than claude is refused.
//
// restoredUSD is the spend the reset restored: the account's window
// starts fresh at the reset, so the spend that window had charged
// stops counting against the account's rolling 5-hour cap.
func (l *Ledger) ClaimBankedReset(ctx context.Context, providerID, keyID string, limitUSD, restoredUSD float64, resetAt time.Time) (claimed float64, recorded bool, err error) {
	if providerID != bankedResetProvider {
		return 0, false, fmt.Errorf("ledger: banked-reset claims are Claude OAuth only, not %q", providerID)
	}
	if restoredUSD <= 0 {
		return 0, false, nil
	}
	claimed = restoredUSD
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

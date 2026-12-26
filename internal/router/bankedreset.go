package router

// Banked-reset redemption (A10).
//
// When a subscription session limit resets, the router REDEEMS the
// banked reset instead of dropping the old window's unused remainder
// on the floor: the remainder is claimed in the ledger (kind
// banked-reset) and credited back to the ACCOUNT the old window
// belonged to, so the account's rolling 5-hour budget actually
// changes. A claim nobody can spend is a note, not a redemption.
//
// The claim is only made for a provider whose OWN documentation
// supports the rollover (quota.SupportsRollover): a provider whose
// documentation does not state the rule never gets a banked amount,
// and no amount is invented.
//
// The amount is the unused remainder of the OLD window — the gateway
// key's rolling 5-hour budget window as of the reset instant, which
// is the router's mirror of the provider's 5-hour session window. The
// bank belongs to the account (gateway key) that owned that window:
// the credit rides that account's budget and no other key can read or
// redeem it.
//
// The bank is DURABLE: the pending bank lives in the ledger database
// (ledger.banked_resets), so a restart between the reset and the
// redemption loses nothing. The engine keeps NO copy of it in memory.
//
// The redemption happens when the router next sees the credential
// after its reset: the credential is eligible again, so the window it
// just left is the one whose remainder is banked. Both request paths
// do it — the non-streaming path (chatWithChainStrategy) and the
// streaming path (chatStreamWithChainStrategy) — before the dial.

import (
	"context"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// bankedResetClaimer is the ledger side of the redemption: it banks
// the reset durably and redeems the due banks. A ledger that does not
// implement it keeps the path closed (no bank, no claim, no invented
// amount).
type bankedResetClaimer interface {
	RecordBankedReset(ctx context.Context, providerID, providerKeyID, gatewayKeyID string, resetAt time.Time) error
	RedeemBankedReset(ctx context.Context, providerID, providerKeyID, gatewayKeyID string, now time.Time) (claimedUSD float64, credited bool, err error)
}

// recordBankedReset banks the session-limit reset an upstream limit
// response named, so the old window's unused remainder can be
// redeemed once the reset has passed.
//
// It is a no-op for a provider whose own documentation does not
// support the rollover, for a response that named no reset, and for a
// request with no account: a bank with no account has no budget to
// credit, and inventing one would credit the wrong account.
//
// The bank is written to the ledger synchronously: it must survive a
// restart, and a reset is rare (one per reset), so the write costs
// nothing next to losing the bank.
func (e *Engine) recordBankedReset(ctx context.Context, att Attempt, sig *adaptive.RateLimitSignals, gatewayKeyID string) {
	if sig == nil || sig.SessionLimitResetAt == nil {
		return
	}
	if !quota.SupportsRollover(att.ProviderID) {
		return
	}
	if gatewayKeyID == "" {
		return
	}
	if e.ledger == nil {
		return
	}
	claimer, ok := e.ledger.(bankedResetClaimer)
	if !ok || claimer == nil {
		return
	}
	_ = claimer.RecordBankedReset(ctx, att.ProviderID, att.KeyID, gatewayKeyID, *sig.SessionLimitResetAt)
}

// redeemBankedResets redeems the banked resets whose session limit
// has reset: for every credential in the chain the ledger claims the
// old window's unused remainder and credits it back to the account
// the window belonged to, so the account's budget changes.
//
// It returns how many claims were credited. A ledger without the
// banked-reset claim (or a request without an account) redeems
// nothing: the path is closed, not faked.
func (e *Engine) redeemBankedResets(ctx context.Context, req provider.ChatRequest, chain []Attempt, now time.Time) int {
	if len(chain) == 0 || req.CallerID == "" {
		return 0
	}
	if e.ledger == nil {
		return 0
	}
	claimer, ok := e.ledger.(bankedResetClaimer)
	if !ok || claimer == nil {
		return 0
	}
	credited := 0
	for _, att := range chain {
		if !quota.SupportsRollover(att.ProviderID) {
			continue
		}
		amount, didCredit, err := claimer.RedeemBankedReset(ctx, att.ProviderID, att.KeyID, req.CallerID, now)
		if err != nil || !didCredit || amount <= 0 {
			continue
		}
		credited++
	}
	return credited
}

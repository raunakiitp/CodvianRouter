package router

// Banked-reset redemption (A10).
//
// When a subscription session limit resets, the router REDEEMS the
// banked reset instead of dropping the old window's unused remainder
// on the floor: it claims the remainder in the ledger (kind
// banked-reset), so the durable record of the redemption exists.
//
// The claim is only made for a provider whose OWN documentation
// supports the rollover (quota.SupportsRollover): a provider whose
// documentation does not state the rule never gets a banked amount,
// and no amount is invented.
//
// The amount is the unused remainder of the OLD window — the gateway
// key's rolling 5-hour budget window as of the reset instant, which
// is the router's mirror of the provider's 5-hour session window. The
// claim is keyed by (provider, gateway key), so the amount belongs to
// the creds that owned the old window and no other key can read it.
//
// The redemption happens when the router next sees the credential
// after its reset: the credential is eligible again, so the window it
// just left is the one whose remainder is banked.

import (
	"context"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// bankedResetClaimer is the ledger side of the redemption: it records
// the claim and reads the window the amount comes from. The concrete
// ledger implements it; a ledger that does not keeps the path closed
// (no claim, no error, no invented amount).
type bankedResetClaimer interface {
	ClaimBankedReset(ctx context.Context, providerID, keyID string, limitUSD, unusedRemainderUSD float64, resetAt time.Time) (claimed float64, recorded bool, err error)
	RollingWindowBudget(ctx context.Context, keyID string, at time.Time) (limitUSD, spentUSD float64, err error)
}

// pendingBankedReset is one session-limit reset whose old window's
// unused remainder is still to be redeemed.
type pendingBankedReset struct {
	providerID string
	resetAt    time.Time
}

// bankedResetState holds the session-limit resets observed but not yet
// redeemed, keyed by client key (provider + NUL + key id).
type bankedResetState struct {
	mu      sync.Mutex
	pending map[string]pendingBankedReset
}

// record notes the session-limit reset an upstream limit response
// named, so the old window's unused remainder can be redeemed once the
// reset has passed.
//
// It is a no-op for a provider whose own documentation does not
// support the rollover, and for a response that named no reset.
func (e *Engine) recordBankedReset(att Attempt, sig *adaptive.RateLimitSignals) {
	if sig == nil || sig.SessionLimitResetAt == nil {
		return
	}
	if !quota.SupportsRollover(att.ProviderID) {
		return
	}
	e.banked.mu.Lock()
	defer e.banked.mu.Unlock()
	if e.banked.pending == nil {
		e.banked.pending = map[string]pendingBankedReset{}
	}
	e.banked.pending[ClientKey(att.ProviderID, att.KeyID)] = pendingBankedReset{
		providerID: att.ProviderID,
		resetAt:    *sig.SessionLimitResetAt,
	}
}

// dueBankedResets returns the pending banked resets for the given
// chain whose reset instant has passed, and clears them from the
// pending set: each is redeemed exactly once (a redemption that could
// not be completed puts its entry back).
func (e *Engine) dueBankedResets(chain []Attempt, now time.Time) map[string]pendingBankedReset {
	due := map[string]pendingBankedReset{}
	e.banked.mu.Lock()
	defer e.banked.mu.Unlock()
	for _, att := range chain {
		ck := ClientKey(att.ProviderID, att.KeyID)
		p, ok := e.banked.pending[ck]
		if !ok || p.resetAt.After(now) {
			continue
		}
		due[ck] = p
		delete(e.banked.pending, ck)
	}
	return due
}

// redeemBankedResets redeems the banked resets whose session limit
// has reset: for each due credential it claims the old window's unused
// remainder in the ledger, so the redemption is recorded instead of
// being dropped.
//
// It returns how many claims were recorded. A ledger without the
// banked-reset claim (or a request without a gateway key) redeems
// nothing: the path is closed, not faked.
func (e *Engine) redeemBankedResets(ctx context.Context, req provider.ChatRequest, chain []Attempt, now time.Time) int {
	if len(chain) == 0 || req.CallerID == "" {
		return 0
	}
	claimer, ok := e.ledger.(bankedResetClaimer)
	if !ok || claimer == nil {
		return 0
	}
	due := e.dueBankedResets(chain, now)
	if len(due) == 0 {
		return 0
	}
	claimed := 0
	for ck, p := range due {
		// The old window's unused remainder: the gateway key's rolling
		// 5-hour budget window as of the reset instant.
		limitUSD, spentUSD, err := claimer.RollingWindowBudget(ctx, req.CallerID, p.resetAt)
		if err != nil {
			// The window could not be read: the amount stays unknown,
			// so nothing is claimed and the reset is put back.
			e.putBackBankedReset(ck, p)
			continue
		}
		if limitUSD <= 0 {
			// No budget cap: there is nothing to bank.
			continue
		}
		unused := limitUSD - spentUSD
		if unused <= 0 {
			continue
		}
		_, recorded, err := claimer.ClaimBankedReset(ctx, p.providerID, req.CallerID, limitUSD, unused, p.resetAt)
		if err != nil {
			e.putBackBankedReset(ck, p)
			continue
		}
		if recorded {
			claimed++
		}
	}
	return claimed
}

// putBackBankedReset restores a pending banked reset whose redemption
// could not be completed, so the next request retries it.
func (e *Engine) putBackBankedReset(clientKey string, p pendingBankedReset) {
	e.banked.mu.Lock()
	defer e.banked.mu.Unlock()
	if e.banked.pending == nil {
		e.banked.pending = map[string]pendingBankedReset{}
	}
	e.banked.pending[clientKey] = p
}

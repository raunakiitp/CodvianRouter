package main

// A10 wiring: the shipped binary's ledger adapter must expose the
// banked-reset claim to the engine. Before this, the ledger's claim
// had no production caller at all, so the redemption path was closed
// in the binary even though it worked in tests.

import (
	"context"
	"testing"
	"time"
)

// bankedResetClaimerProbe is the router's banked-reset claim seam,
// restated here so the shipped adapter is checked against it. The
// router keeps the interface unexported; the method set is the
// contract that matters.
type bankedResetClaimerProbe interface {
	ClaimBankedReset(ctx context.Context, providerID, keyID string, limitUSD, unusedRemainderUSD float64, resetAt time.Time) (claimed float64, recorded bool, err error)
	RollingWindowBudget(ctx context.Context, keyID string, at time.Time) (limitUSD, spentUSD float64, err error)
}

func TestProductionLedgerAdapterExposesTheBankedResetClaim(t *testing.T) {
	var adapter any = &ledgerAdapter{}
	if _, ok := adapter.(bankedResetClaimerProbe); !ok {
		t.Fatal("the shipped ledger adapter does not expose the banked-reset claim: the redemption path would stay closed in the binary")
	}
}

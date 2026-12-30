// Fair-share key pools (Lane D1): a pool groups gateway keys under a
// shared fair-share policy. Each dimension (unit x window) has a global
// pool limit; each member key has a weight (0-100, its share of the
// pool), an optional absolute cap, and a policy (hard | soft | burst).
//
// The ledger IS the counter: consumption is summed from usage_events
// inside the dimension's window, so no counter table exists to drift.
// Key pools are administered through /admin/key-pools and are distinct
// from quota pools (/api/quota-pools): key pools gate exclusive key
// leasing, quota pools gate fair-share routing. The two families share
// one shape and one fair-share decision, so the key-pool types are
// aliases of the quota-pool types and every operation delegates to the
// shared implementation in pool.go / pool_store.go, differing only in
// the tables (key_pools and children) and error wording.
//
// Units: requests (COUNT), tokens (SUM total_tokens), usd (SUM cost_usd).
// Windows: 5h (rolling), hourly (calendar hour), daily / weekly / monthly
// (calendar, via BudgetWindowFor).
package ledger

import (
	"context"
	"fmt"
	"time"
)

// KeyPoolDimension is one (unit x window) axis of a key pool: the global
// pool limit for that unit inside that window.
type KeyPoolDimension = QuotaDimension

// KeyPoolAllocation is one member key's share of a key pool.
type KeyPoolAllocation = PoolAllocation

// KeyPool is one fair-share key pool: its dimensions, its member
// allocations, and the saturation threshold. AccountCount is the number
// of upstream accounts backing the pool.
type KeyPool = QuotaPool

// SetKeyPool upserts a pool with its dimensions and allocations
// in one transaction (dimensions/allocations are replaced wholesale).
func (l *Ledger) SetKeyPool(ctx context.Context, pool KeyPool) error {
	return l.setPool(ctx, keyPoolStore, pool)
}

// GetKeyPool reads one pool with its dimensions and allocations.
// sql.ErrNoRows when the pool does not exist.
func (l *Ledger) GetKeyPool(ctx context.Context, id string) (KeyPool, error) {
	return l.getPool(ctx, keyPoolStore, id)
}

// ListKeyPools reads every pool with dimensions and allocations, ordered by id.
func (l *Ledger) ListKeyPools(ctx context.Context) ([]KeyPool, error) {
	return l.listPools(ctx, keyPoolStore)
}

// DeleteKeyPool removes a pool and its dimensions/allocations.
func (l *Ledger) DeleteKeyPool(ctx context.Context, id string) error {
	return l.deletePool(ctx, keyPoolStore, id)
}

// KeyPoolDimensionStatus reads one dimension's live pool-wide consumption
// in its current window plus the window's reset instant, for the dashboard
// feed. A ledger error fails the read.
// Consumption is summed from usage_events inside the dimension's window
// (mirroring poolDimensionUsed): requests counts rows, tokens sums
// total_tokens, usd sums cost_usd, successful rows only.
func (l *Ledger) KeyPoolDimensionStatus(ctx context.Context, pool KeyPool, dim KeyPoolDimension, now time.Time) (used float64, nextReset time.Time, err error) {
	if _, _, ok := poolWindow(dim.Window, now); !ok {
		return 0, time.Time{}, fmt.Errorf("ledger: unknown key pool window %q", dim.Window)
	}
	return l.PoolDimensionStatus(ctx, pool, dim, now)
}

// KeyPoolsForKey lists the key pools in which keyID holds an allocation
// (Lane D1). Read live from the ledger; a ledger error fails the read.
func (l *Ledger) KeyPoolsForKey(ctx context.Context, keyID string) ([]KeyPool, error) {
	return l.poolsForKeyQuery(ctx, keyPoolStore, keyID)
}

// CheckKeyPoolFairShare is the pre-request gate for one key in one key
// pool (Lane D1, the sector-typical decideFairShare over the key_pools
// store): it returns a block when the key must be refused, and
// penalized=true when a soft-policy key is allowed past its fair share.
// A nil block + penalized=false is a clean allow. A ledger error fails
// closed. The decision itself is CheckPoolFairShare's, shared verbatim.
func (l *Ledger) CheckKeyPoolFairShare(ctx context.Context, keyID string, pool KeyPool, now time.Time) (*FairShareBlock, bool, error) {
	return l.CheckPoolFairShare(ctx, keyID, pool, now)
}

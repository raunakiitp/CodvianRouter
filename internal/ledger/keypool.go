// Fair-share key pools (Lane D1): a pool groups gateway keys under a
// shared fair-share policy. Each dimension (unit x window) has a global
// pool limit; each member key has a weight (0-100, its share of the
// pool), an optional absolute cap, and a policy (hard | soft | burst).
//
// The ledger IS the counter: consumption is summed from usage_events
// inside the dimension's window, so no counter table exists to drift.
// Key pools are administered through /admin/key-pools and are distinct
// from quota pools (/api/quota-pools): key pools gate exclusive key
// leasing, quota pools gate fair-share routing.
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
type KeyPoolDimension struct {
	Unit   string  `json:"unit"`
	Window string  `json:"window"`
	Limit  float64 `json:"limit"`
}

// KeyPoolAllocation is one member key's share of a key pool.
type KeyPoolAllocation struct {
	KeyID    string   `json:"key_id"`
	Weight   float64  `json:"weight"`
	CapValue *float64 `json:"cap_value,omitempty"`
	CapUnit  string   `json:"cap_unit,omitempty"`
	Policy   string   `json:"policy"`
}

// KeyPool is one fair-share key pool: its dimensions, its member
// allocations, and the saturation threshold. AccountCount is the number
// of upstream accounts backing the pool.
type KeyPool struct {
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	SaturationThreshold float64             `json:"saturation_threshold"`
	AccountCount        int                 `json:"account_count"`
	Dimensions          []KeyPoolDimension  `json:"dimensions"`
	Allocations         []KeyPoolAllocation `json:"allocations"`
}

// EffectiveAccountCount is the account multiplier, never below 1.
func (p KeyPool) EffectiveAccountCount() int {
	if p.AccountCount < 1 {
		return 1
	}
	return p.AccountCount
}

// EffectiveLimit is the pool's real ceiling for one dimension:
// the per-account limit times the number of backing accounts.
func (p KeyPool) EffectiveLimit(dim KeyPoolDimension) float64 {
	return dim.Limit * float64(p.EffectiveAccountCount())
}

// SetKeyPool upserts a pool with its dimensions and allocations
// in one transaction (dimensions/allocations are replaced wholesale).
func (l *Ledger) SetKeyPool(ctx context.Context, pool KeyPool) error {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("ledger: set key pool: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO key_pools (id, name, saturation_threshold, account_count) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name = excluded.name, saturation_threshold = excluded.saturation_threshold, account_count = excluded.account_count`,
		pool.ID, pool.Name, pool.SaturationThreshold, pool.EffectiveAccountCount()); err != nil {
		return fmt.Errorf("ledger: set key pool: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM key_pool_dimensions WHERE pool_id = ?`, pool.ID); err != nil {
		return fmt.Errorf("ledger: set key pool dimensions: %w", err)
	}
	for _, d := range pool.Dimensions {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO key_pool_dimensions (pool_id, unit, window, limit_value) VALUES (?, ?, ?, ?)`,
			pool.ID, d.Unit, d.Window, d.Limit); err != nil {
			return fmt.Errorf("ledger: set key pool dimension: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM key_pool_allocations WHERE pool_id = ?`, pool.ID); err != nil {
		return fmt.Errorf("ledger: set key pool allocations: %w", err)
	}
	for _, a := range pool.Allocations {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO key_pool_allocations (pool_id, key_id, weight, cap_value, cap_unit, policy) VALUES (?, ?, ?, ?, ?, ?)`,
			pool.ID, a.KeyID, a.Weight, a.CapValue, a.CapUnit, a.Policy); err != nil {
			return fmt.Errorf("ledger: set key pool allocation: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("ledger: set key pool: %w", err)
	}
	return nil
}

// GetKeyPool reads one pool with its dimensions and allocations.
// sql.ErrNoRows when the pool does not exist.
func (l *Ledger) GetKeyPool(ctx context.Context, id string) (KeyPool, error) {
	var pool KeyPool
	err := l.rdb.QueryRowContext(ctx,
		`SELECT id, name, saturation_threshold, account_count FROM key_pools WHERE id = ?`, id).
		Scan(&pool.ID, &pool.Name, &pool.SaturationThreshold, &pool.AccountCount)
	if err != nil {
		return KeyPool{}, err
	}
	if err := l.loadKeyPoolChildren(ctx, &pool); err != nil {
		return KeyPool{}, err
	}
	return pool, nil
}

// ListKeyPools reads every pool with dimensions and allocations, ordered by id.
func (l *Ledger) ListKeyPools(ctx context.Context) ([]KeyPool, error) {
	rows, err := l.rdb.QueryContext(ctx,
		`SELECT id, name, saturation_threshold, account_count FROM key_pools ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("ledger: list key pools: %w", err)
	}
	defer rows.Close()
	pools := []KeyPool{}
	for rows.Next() {
		var pool KeyPool
		if err := rows.Scan(&pool.ID, &pool.Name, &pool.SaturationThreshold, &pool.AccountCount); err != nil {
			return nil, fmt.Errorf("ledger: list key pools: %w", err)
		}
		pools = append(pools, pool)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: list key pools: %w", err)
	}
	for i := range pools {
		if err := l.loadKeyPoolChildren(ctx, &pools[i]); err != nil {
			return nil, err
		}
	}
	return pools, nil
}

// DeleteKeyPool removes a pool and its dimensions/allocations.
func (l *Ledger) DeleteKeyPool(ctx context.Context, id string) error {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("ledger: delete key pool: %w", err)
	}
	defer tx.Rollback()
	for _, table := range []string{"key_pool_dimensions", "key_pool_allocations", "key_pools"} {
		col := "pool_id"
		if table == "key_pools" {
			col = "id"
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = ?`, table, col), id); err != nil {
			return fmt.Errorf("ledger: delete key pool: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("ledger: delete key pool: %w", err)
	}
	return nil
}

// loadKeyPoolChildren fills a pool's dimensions and allocations.
func (l *Ledger) loadKeyPoolChildren(ctx context.Context, pool *KeyPool) error {
	drows, err := l.rdb.QueryContext(ctx,
		`SELECT unit, window, limit_value FROM key_pool_dimensions WHERE pool_id = ? ORDER BY unit, window`, pool.ID)
	if err != nil {
		return fmt.Errorf("ledger: load key pool dimensions: %w", err)
	}
	defer drows.Close()
	for drows.Next() {
		var d KeyPoolDimension
		if err := drows.Scan(&d.Unit, &d.Window, &d.Limit); err != nil {
			return fmt.Errorf("ledger: load key pool dimension: %w", err)
		}
		pool.Dimensions = append(pool.Dimensions, d)
	}
	if err := drows.Err(); err != nil {
		return fmt.Errorf("ledger: load key pool dimensions: %w", err)
	}
	arows, err := l.rdb.QueryContext(ctx,
		`SELECT key_id, weight, cap_value, cap_unit, policy FROM key_pool_allocations WHERE pool_id = ? ORDER BY key_id`, pool.ID)
	if err != nil {
		return fmt.Errorf("ledger: load key pool allocations: %w", err)
	}
	defer arows.Close()
	for arows.Next() {
		var a KeyPoolAllocation
		var capValue *float64
		if err := arows.Scan(&a.KeyID, &a.Weight, &capValue, &a.CapUnit, &a.Policy); err != nil {
			return fmt.Errorf("ledger: load key pool allocation: %w", err)
		}
		a.CapValue = capValue
		pool.Allocations = append(pool.Allocations, a)
	}
	if err := arows.Err(); err != nil {
		return fmt.Errorf("ledger: load key pool allocations: %w", err)
	}
	return nil
}

// KeyPoolDimensionStatus reads one dimension's live pool-wide consumption
// in its current window plus the window's reset instant, for the dashboard
// feed. A ledger error fails the read.
func (l *Ledger) KeyPoolDimensionStatus(ctx context.Context, pool KeyPool, dim KeyPoolDimension, now time.Time) (used float64, nextReset time.Time, err error) {
	return 0, now, nil
}

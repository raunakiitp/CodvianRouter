package ledger

import (
	"context"
	"database/sql"
	"fmt"
)

// poolStore describes one fair-share pool family's tables and error
// labels. Quota pools and key pools share the same shape (dimensions,
// allocations, saturation threshold, account count) and the same
// fair-share decision; they differ only in which tables hold them,
// the wording of their errors, and two storage details recorded
// below. One implementation serves both so the two families cannot
// drift apart.
type poolStore struct {
	poolsTable       string
	dimensionsTable  string
	allocationsTable string
	// Error prefixes, preserved exactly per family.
	setErr            string
	listErr           string
	forKeyErr         string
	deleteErr         string
	loadDimQueryErr   string
	loadDimScanErr    string
	loadAllocQueryErr string
	loadAllocScanErr  string
	// initEmptyChildren: quota pools report empty (non-nil)
	// dimension/allocation slices; key pools leave them nil.
	initEmptyChildren bool
	// nullCap: quota-pool allocation rows may carry NULL cap
	// columns; key-pool rows are scanned directly.
	nullCap bool
	// invalidate: quota-pool mutations drop the per-key pool and
	// schedule caches; key pools have no such cache.
	invalidate bool
}

var quotaPoolStore = poolStore{
	poolsTable:        "quota_pools",
	dimensionsTable:   "quota_pool_dimensions",
	allocationsTable:  "quota_pool_allocations",
	setErr:            "ledger: set quota pool",
	listErr:           "ledger: list quota pools",
	forKeyErr:         "ledger: pools for key",
	deleteErr:         "ledger: delete quota pool",
	loadDimQueryErr:   "ledger: pool dimensions",
	loadDimScanErr:    "ledger: pool dimensions",
	loadAllocQueryErr: "ledger: pool allocations",
	loadAllocScanErr:  "ledger: pool allocations",
	initEmptyChildren: true,
	nullCap:           true,
	invalidate:        true,
}

var keyPoolStore = poolStore{
	poolsTable:        "key_pools",
	dimensionsTable:   "key_pool_dimensions",
	allocationsTable:  "key_pool_allocations",
	setErr:            "ledger: set key pool",
	listErr:           "ledger: list key pools",
	forKeyErr:         "ledger: key pools for key",
	deleteErr:         "ledger: delete key pool",
	loadDimQueryErr:   "ledger: load key pool dimensions",
	loadDimScanErr:    "ledger: load key pool dimension",
	loadAllocQueryErr: "ledger: load key pool allocations",
	loadAllocScanErr:  "ledger: load key pool allocation",
}

// setPool upserts a pool with its dimensions and allocations in one
// transaction (dimensions/allocations are replaced wholesale).
// Table names come only from the two poolStore literals above.
func (l *Ledger) setPool(ctx context.Context, store poolStore, pool QuotaPool) error {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", store.setErr, err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (id, name, saturation_threshold, account_count) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name = excluded.name, saturation_threshold = excluded.saturation_threshold, account_count = excluded.account_count`,
		store.poolsTable),
		pool.ID, pool.Name, pool.SaturationThreshold, pool.EffectiveAccountCount()); err != nil {
		return fmt.Errorf("%s: %w", store.setErr, err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE pool_id = ?`, store.dimensionsTable), pool.ID); err != nil {
		return fmt.Errorf("%s dimensions: %w", store.setErr, err)
	}
	for _, d := range pool.Dimensions {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`INSERT INTO %s (pool_id, unit, window, limit_value) VALUES (?, ?, ?, ?)`, store.dimensionsTable),
			pool.ID, d.Unit, d.Window, d.Limit); err != nil {
			return fmt.Errorf("%s dimension: %w", store.setErr, err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE pool_id = ?`, store.allocationsTable), pool.ID); err != nil {
		return fmt.Errorf("%s allocations: %w", store.setErr, err)
	}
	for _, a := range pool.Allocations {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`INSERT INTO %s (pool_id, key_id, weight, cap_value, cap_unit, policy) VALUES (?, ?, ?, ?, ?, ?)`, store.allocationsTable),
			pool.ID, a.KeyID, a.Weight, a.CapValue, a.CapUnit, a.Policy); err != nil {
			return fmt.Errorf("%s allocation: %w", store.setErr, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", store.setErr, err)
	}
	if store.invalidate {
		l.invalidatePoolsCache()
		l.invalidateSchedulesCache()
	}
	return nil
}

// getPool reads one pool with its dimensions and allocations.
// sql.ErrNoRows when the pool does not exist.
func (l *Ledger) getPool(ctx context.Context, store poolStore, id string) (QuotaPool, error) {
	var pool QuotaPool
	err := l.rdb.QueryRowContext(ctx, fmt.Sprintf(
		`SELECT id, name, saturation_threshold, account_count FROM %s WHERE id = ?`, store.poolsTable), id).
		Scan(&pool.ID, &pool.Name, &pool.SaturationThreshold, &pool.AccountCount)
	if err != nil {
		return QuotaPool{}, err
	}
	if err := l.loadPoolChildren(ctx, store, &pool); err != nil {
		return QuotaPool{}, err
	}
	return pool, nil
}

// listPools reads every pool with dimensions and allocations, ordered by id.
func (l *Ledger) listPools(ctx context.Context, store poolStore) ([]QuotaPool, error) {
	rows, err := l.rdb.QueryContext(ctx, fmt.Sprintf(
		`SELECT id, name, saturation_threshold, account_count FROM %s ORDER BY id`, store.poolsTable))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", store.listErr, err)
	}
	defer rows.Close()
	pools := []QuotaPool{}
	for rows.Next() {
		var pool QuotaPool
		if err := rows.Scan(&pool.ID, &pool.Name, &pool.SaturationThreshold, &pool.AccountCount); err != nil {
			return nil, fmt.Errorf("%s: %w", store.listErr, err)
		}
		pools = append(pools, pool)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", store.listErr, err)
	}
	for i := range pools {
		if err := l.loadPoolChildren(ctx, store, &pools[i]); err != nil {
			return nil, err
		}
	}
	return pools, nil
}

// poolsForKeyQuery lists the pools in which keyID holds an allocation,
// read live from the ledger.
func (l *Ledger) poolsForKeyQuery(ctx context.Context, store poolStore, keyID string) ([]QuotaPool, error) {
	rows, err := l.rdb.QueryContext(ctx, fmt.Sprintf(
		`SELECT DISTINCT p.id, p.name, p.saturation_threshold, p.account_count FROM %s p
		 JOIN %s a ON a.pool_id = p.id
		 WHERE a.key_id = ? ORDER BY p.id`, store.poolsTable, store.allocationsTable), keyID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", store.forKeyErr, err)
	}
	defer rows.Close()
	pools := []QuotaPool{}
	for rows.Next() {
		var pool QuotaPool
		if err := rows.Scan(&pool.ID, &pool.Name, &pool.SaturationThreshold, &pool.AccountCount); err != nil {
			return nil, fmt.Errorf("%s: %w", store.forKeyErr, err)
		}
		pools = append(pools, pool)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", store.forKeyErr, err)
	}
	for i := range pools {
		if err := l.loadPoolChildren(ctx, store, &pools[i]); err != nil {
			return nil, err
		}
	}
	return pools, nil
}

// deletePool removes a pool and its dimensions/allocations.
func (l *Ledger) deletePool(ctx context.Context, store poolStore, id string) error {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", store.deleteErr, err)
	}
	defer tx.Rollback()
	for _, table := range []string{store.dimensionsTable, store.allocationsTable, store.poolsTable} {
		col := "pool_id"
		if table == store.poolsTable {
			col = "id"
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = ?`, table, col), id); err != nil {
			return fmt.Errorf("%s: %w", store.deleteErr, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", store.deleteErr, err)
	}
	if store.invalidate {
		l.invalidatePoolsCache()
		l.invalidateSchedulesCache()
	}
	return nil
}

// loadPoolChildren fills a pool's dimensions and allocations.
func (l *Ledger) loadPoolChildren(ctx context.Context, store poolStore, pool *QuotaPool) error {
	drows, err := l.rdb.QueryContext(ctx, fmt.Sprintf(
		`SELECT unit, window, limit_value FROM %s WHERE pool_id = ? ORDER BY unit, window`, store.dimensionsTable), pool.ID)
	if err != nil {
		return fmt.Errorf("%s: %w", store.loadDimQueryErr, err)
	}
	if store.initEmptyChildren {
		pool.Dimensions = []QuotaDimension{}
	}
	for drows.Next() {
		var d QuotaDimension
		if err := drows.Scan(&d.Unit, &d.Window, &d.Limit); err != nil {
			drows.Close()
			return fmt.Errorf("%s: %w", store.loadDimScanErr, err)
		}
		pool.Dimensions = append(pool.Dimensions, d)
	}
	drows.Close()
	if err := drows.Err(); err != nil {
		return fmt.Errorf("%s: %w", store.loadDimQueryErr, err)
	}
	arows, err := l.rdb.QueryContext(ctx, fmt.Sprintf(
		`SELECT key_id, weight, cap_value, cap_unit, policy FROM %s WHERE pool_id = ? ORDER BY key_id`, store.allocationsTable), pool.ID)
	if err != nil {
		return fmt.Errorf("%s: %w", store.loadAllocQueryErr, err)
	}
	if store.initEmptyChildren {
		pool.Allocations = []PoolAllocation{}
	}
	for arows.Next() {
		var a PoolAllocation
		if store.nullCap {
			var capValue sql.NullFloat64
			var capUnit sql.NullString
			if err := arows.Scan(&a.KeyID, &a.Weight, &capValue, &capUnit, &a.Policy); err != nil {
				arows.Close()
				return fmt.Errorf("%s: %w", store.loadAllocScanErr, err)
			}
			if capValue.Valid {
				a.CapValue = &capValue.Float64
			}
			if capUnit.Valid {
				a.CapUnit = capUnit.String
			}
		} else {
			var capValue *float64
			if err := arows.Scan(&a.KeyID, &a.Weight, &capValue, &a.CapUnit, &a.Policy); err != nil {
				arows.Close()
				return fmt.Errorf("%s: %w", store.loadAllocScanErr, err)
			}
			a.CapValue = capValue
		}
		pool.Allocations = append(pool.Allocations, a)
	}
	arows.Close()
	if err := arows.Err(); err != nil {
		return fmt.Errorf("%s: %w", store.loadAllocQueryErr, err)
	}
	return nil
}

// Fair-share quota pools (M5.4, the sector baseline lib/quota/fairShare.ts
// + dimensions.ts, verified 2026-11-18).
//
// A pool shares one quota across its member gateway keys. Each
// dimension (unit x window) has a global pool limit; each member
// key has a weight (0-100, its share of the pool), an optional
// absolute cap, and a policy (hard | soft | burst). The decision
// is the sector-typical decideFairShare, ported faithfully:
//
//   - No dimensions → allow.
//   - Unknown policy → hard (fail-safe: never silently allow).
//   - Absolute cap (capValue in the dimension's unit) → block
//     "cap-absolute", always, in either mode.
//   - Pool global limit reached → block "global-saturated", all
//     policies (burst included — no room means no room).
//   - Strict mode (globalUsedPercent >= saturationThreshold,
//     default 0.5): hard blocks at the fair share (weight% of the
//     limit); soft allows but marks the request penalized; burst
//     allows while global headroom exists.
//   - Generous mode (below the threshold): borrowing is allowed —
//     hard allows up to the global limit, soft allows + penalized
//     past its fair share, burst allows.
//
// The ledger IS the counter: consumption is summed from
// usage_events inside the dimension's window (successful rows
// only, shared rows excluded — the same rules as the USD budgets
// and token limits), so no counter table exists to drift.
// the sector baseline keeps separate quota_consumption buckets with a
// sliding-window decay (prev x (1 - elapsed/window) + curr); ours
// sums the window directly — a stricter, simpler count with no
// decay estimate.
//
// Units: requests (COUNT), tokens (SUM total_tokens), usd
// (SUM cost_usd). The "percent" unit has no meaning without an
// external quota to take a percentage of, so config validation
// rejects it. Windows: 5h (rolling), hourly (calendar hour),
// daily / weekly / monthly (calendar, via BudgetWindowFor).
package ledger

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// QuotaDimension is one (unit x window) axis of a pool: the
// global pool limit for that unit inside that window.
type QuotaDimension struct {
	Unit   string  `json:"unit"`
	Window string  `json:"window"`
	Limit  float64 `json:"limit"`
}

// PoolAllocation is one member key's share of a pool.
type PoolAllocation struct {
	KeyID    string   `json:"key_id"`
	Weight   float64  `json:"weight"`
	CapValue *float64 `json:"cap_value,omitempty"`
	CapUnit  string   `json:"cap_unit,omitempty"`
	Policy   string   `json:"policy"`
}

// QuotaPool is one fair-share pool: its dimensions, its member
// allocations, and the saturation threshold that flips generous
// mode into strict mode (0 = the 0.5 default). AccountCount is
// the number of upstream accounts backing the pool (M5.5,
// the sector baseline enforce.ts:199 — the dimension limit is a PER-ACCOUNT
// limit, and the pool's effective limit is limit × accounts:
// N accounts contribute N × L capacity to the shared bucket,
// while consumption stays pool-keyed). 0 = 1 (a single account —
// the M5.4 behaviour, where the dimension limit already was the
// pool limit).
type QuotaPool struct {
	ID                  string           `json:"id"`
	Name                string           `json:"name"`
	SaturationThreshold float64          `json:"saturation_threshold"`
	AccountCount        int              `json:"account_count"`
	Dimensions          []QuotaDimension `json:"dimensions"`
	Allocations         []PoolAllocation `json:"allocations"`
}

// EffectiveAccountCount is the account multiplier, never below 1.
func (p QuotaPool) EffectiveAccountCount() int {
	if p.AccountCount < 1 {
		return 1
	}
	return p.AccountCount
}

// EffectiveLimit is the pool's real ceiling for one dimension:
// the per-account limit times the number of backing accounts.
func (p QuotaPool) EffectiveLimit(dim QuotaDimension) float64 {
	return dim.Limit * float64(p.EffectiveAccountCount())
}

// FairShareBlock is a refused pool decision: the pool, the reason
// (the sector-typical kind/reason names), the effective limit that was
// hit (per-account limit × accounts), and when the blocking window
// resets (so the caller can set an honest Retry-After; for the
// rolling 5h window the bound is now + 5h — usage ages out
// continuously inside it).
type FairShareBlock struct {
	PoolID         string
	Reason         string // "fair-share" | "cap-absolute" | "global-saturated"
	EffectiveLimit float64
	NextReset      time.Time
}

func (b *FairShareBlock) Error() string {
	return fmt.Sprintf("quota pool %s: request blocked (%s); window resets at %s",
		b.PoolID, b.Reason, b.NextReset.UTC().Format(time.RFC3339))
}

// normalizePoolPolicy is the sector-typical fail-safe: any policy outside
// hard | soft | burst is treated as hard (most restrictive), so a
// corrupted row can never silently bypass enforcement.
func normalizePoolPolicy(policy string) string {
	switch policy {
	case "hard", "soft", "burst":
		return policy
	default:
		return "hard"
	}
}

// poolWindow returns the [start, end) window containing now for a
// dimension window name. 5h is rolling; hourly is the calendar
// hour; daily/weekly/monthly are the M5.1 calendar windows.
func poolWindow(window string, now time.Time) (start, end time.Time, ok bool) {
	switch window {
	case "5h":
		return now.Add(-5 * time.Hour), now, true
	case "hourly":
		start = now.UTC().Truncate(time.Hour)
		return start, start.Add(time.Hour), true
	case "daily", "weekly", "monthly":
		interval, good := NormalizeBudgetResetInterval(window)
		if !good {
			return time.Time{}, time.Time{}, false
		}
		w := BudgetWindowFor(interval, "00:00", now)
		return w.PeriodStart, w.NextReset, true
	default:
		return time.Time{}, time.Time{}, false
	}
}

// PoolWindowReset returns the end of the window containing now for a
// dimension window name: an honest retry bound for a blocked caller.
// 5h rolls (now + 5h); calendar windows end at their boundary.
func PoolWindowReset(window string, now time.Time) (time.Time, bool) {
	_, end, ok := poolWindow(window, now)
	if !ok {
		return time.Time{}, false
	}
	if window == "5h" {
		return now.Add(5 * time.Hour), true
	}
	return end, true
}

// poolDimensionUsed sums one dimension's consumption for the given
// keyIDs inside [start, end): requests counts rows, tokens sums
// total_tokens, usd sums cost_usd. Successful rows only (ok = 1),
// shared rows excluded.
func (l *Ledger) poolDimensionUsed(ctx context.Context, unit, window string, keyIDs []string, start, end time.Time) (float64, error) {
	var selectExpr string
	switch unit {
	case "requests":
		selectExpr = "COUNT(*)"
	case "tokens":
		selectExpr = "COALESCE(SUM(total_tokens), 0)"
	case "usd":
		selectExpr = "COALESCE(SUM(cost_usd), 0)"
	default:
		return 0, fmt.Errorf("ledger: unknown pool dimension unit %q", unit)
	}
	query := fmt.Sprintf(`SELECT %s FROM usage_events
		WHERE ok = 1 AND shared = 0 AND ts >= ? AND ts < ?`, selectExpr)
	args := []any{start.UnixMilli(), end.UnixMilli()}
	if len(keyIDs) > 0 {
		placeholders := make([]string, len(keyIDs))
		for i, id := range keyIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query += ` AND gateway_key_id IN (` + strings.Join(placeholders, ",") + `)`
	}
	var used float64
	if err := l.rdb.QueryRowContext(ctx, query, args...).Scan(&used); err != nil {
		return 0, fmt.Errorf("ledger: pool dimension usage: %w", err)
	}
	return used, nil
}

// poolMemberKeys lists the key IDs holding an allocation in a pool.
func poolMemberKeys(pool QuotaPool) []string {
	keys := make([]string, 0, len(pool.Allocations))
	for _, a := range pool.Allocations {
		keys = append(keys, a.KeyID)
	}
	return keys
}

// CheckPoolFairShare is the pre-request gate for one key in one
// pool (the sector-typical decideFairShare): it returns a block when the
// key must be refused, and penalized=true when a soft-policy key
// is allowed past its fair share. A nil block + penalized=false
// is a clean allow. A ledger error fails closed.
func (l *Ledger) CheckPoolFairShare(ctx context.Context, keyID string, pool QuotaPool, now time.Time) (*FairShareBlock, bool, error) {
	var alloc *PoolAllocation
	for i := range pool.Allocations {
		if pool.Allocations[i].KeyID == keyID {
			alloc = &pool.Allocations[i]
			break
		}
	}
	if alloc == nil {
		return nil, false, nil
	}
	if len(pool.Dimensions) == 0 {
		return nil, false, nil
	}
	threshold := pool.SaturationThreshold
	if threshold == 0 {
		threshold = 0.5
	}
	policy := normalizePoolPolicy(alloc.Policy)
	members := poolMemberKeys(pool)
	penalized := false
	for _, dim := range pool.Dimensions {
		start, end, ok := poolWindow(dim.Window, now)
		if !ok {
			continue
		}
		// The block's reset instant: the window end for
		// calendar windows; for the rolling 5h window usage
		// ages out continuously, so the bound is now + 5h.
		reset := end
		if dim.Window == "5h" {
			reset = now.Add(5 * time.Hour)
		}
		// M5.5: the dimension limit is per-account — the pool's
		// real ceiling is limit × backing accounts.
		effectiveLimit := pool.EffectiveLimit(dim)
		consumed, err := l.poolDimensionUsed(ctx, dim.Unit, dim.Window, []string{keyID}, start, end)
		if err != nil {
			return nil, false, err
		}
		total, err := l.poolDimensionUsed(ctx, dim.Unit, dim.Window, members, start, end)
		if err != nil {
			return nil, false, err
		}
		fairShare := alloc.Weight / 100 * effectiveLimit

		// Absolute cap: always enforced, either mode.
		if alloc.CapValue != nil && alloc.CapUnit == dim.Unit && consumed >= *alloc.CapValue {
			return &FairShareBlock{PoolID: pool.ID, Reason: "cap-absolute", EffectiveLimit: effectiveLimit, NextReset: reset}, false, nil
		}
		// Global ceiling: no room means no room, any policy.
		if total >= effectiveLimit {
			return &FairShareBlock{PoolID: pool.ID, Reason: "global-saturated", EffectiveLimit: effectiveLimit, NextReset: reset}, false, nil
		}
		var usedPercent float64
		if effectiveLimit > 0 {
			usedPercent = total / effectiveLimit
		}
		if usedPercent >= threshold {
			// Strict mode.
			switch policy {
			case "hard":
				if consumed >= fairShare {
					return &FairShareBlock{PoolID: pool.ID, Reason: "fair-share", EffectiveLimit: effectiveLimit, NextReset: reset}, false, nil
				}
			case "soft":
				if consumed >= fairShare {
					penalized = true
				}
			case "burst":
				// Allow while global headroom exists (checked above).
			}
		} else {
			// Generous mode: borrowing allowed.
			switch policy {
			case "hard":
				if consumed >= effectiveLimit {
					return &FairShareBlock{PoolID: pool.ID, Reason: "global-saturated", EffectiveLimit: effectiveLimit, NextReset: reset}, false, nil
				}
			case "soft":
				if consumed >= fairShare {
					penalized = true
				}
			case "burst":
			}
		}
	}
	return nil, penalized, nil
}

// PoolKeyDimensionUsage reads one dimension's consumption in its
// current window for one key and for the pool as a whole, plus the
// window's reset instant — the numbers me/status reports per
// account quota (M5.5). A ledger error fails the read.
func (l *Ledger) PoolKeyDimensionUsage(ctx context.Context, pool QuotaPool, dim QuotaDimension, keyID string, now time.Time) (usedByKey, usedTotal float64, nextReset time.Time, err error) {
	start, end, ok := poolWindow(dim.Window, now)
	if !ok {
		return 0, 0, time.Time{}, fmt.Errorf("ledger: unknown pool window %q", dim.Window)
	}
	if keyID != "" {
		usedByKey, err = l.poolDimensionUsed(ctx, dim.Unit, dim.Window, []string{keyID}, start, end)
		if err != nil {
			return 0, 0, time.Time{}, err
		}
	}
	usedTotal, err = l.poolDimensionUsed(ctx, dim.Unit, dim.Window, poolMemberKeys(pool), start, end)
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	if dim.Window == "5h" {
		return usedByKey, usedTotal, now.Add(5 * time.Hour), nil
	}
	return usedByKey, usedTotal, end, nil
}

// PoolDimensionStatus reads one dimension's live pool-wide
// consumption in its current window plus the window's reset
// instant, for the dashboard feed. A ledger error fails the read.
func (l *Ledger) PoolDimensionStatus(ctx context.Context, pool QuotaPool, dim QuotaDimension, now time.Time) (used float64, nextReset time.Time, err error) {
	_, used, nextReset, err = l.PoolKeyDimensionUsage(ctx, pool, dim, "", now)
	return used, nextReset, err
}

// SetQuotaPool upserts a pool with its dimensions and allocations
// in one transaction (dimensions/allocations are replaced wholesale
// — the config + dashboard write the full pool, never a delta).
func (l *Ledger) SetQuotaPool(ctx context.Context, pool QuotaPool) error {
	return l.setPool(ctx, quotaPoolStore, pool)
}

// GetQuotaPool reads one pool with its dimensions and allocations.
// sql.ErrNoRows when the pool does not exist.
func (l *Ledger) GetQuotaPool(ctx context.Context, id string) (QuotaPool, error) {
	return l.getPool(ctx, quotaPoolStore, id)
}

// ListQuotaPools reads every pool with dimensions and allocations,
// ordered by id.
func (l *Ledger) ListQuotaPools(ctx context.Context) ([]QuotaPool, error) {
	return l.listPools(ctx, quotaPoolStore)
}

// PoolsForKey lists the pools in which keyID holds an allocation.
//
// The 2026-12-06 continuation stage table put this JOIN (plus
// loadPoolChildren per pool) at ~194 us per request in
// checkQuotaPools and ~82 us in checkInternalBudgets - one call per
// request each, even with zero pools configured (the common case).
// The result is served from an in-memory cache: every pool mutation
// (SetQuotaPool rewrites a pool's dimensions AND allocations;
// DeleteQuotaPool removes the pool) invalidates the whole cache under
// the same lock, so a check after any mutation reads the database
// fresh; between mutations the tables can only change through this
// process's own writes. Callers treat the returned slice as
// read-only.
func (l *Ledger) PoolsForKey(ctx context.Context, keyID string) ([]QuotaPool, error) {
	l.poolsCacheMu.Lock()
	if cached, ok := l.poolsCache[keyID]; ok {
		l.poolsCacheMu.Unlock()
		return cached, nil
	}
	l.poolsCacheMu.Unlock()

	pools, err := l.poolsForKeyQuery(ctx, quotaPoolStore, keyID)
	if err != nil {
		return nil, err
	}

	l.poolsCacheMu.Lock()
	if l.poolsCache == nil {
		l.poolsCache = make(map[string][]QuotaPool)
	}
	l.poolsCache[keyID] = pools
	l.poolsCacheMu.Unlock()
	return pools, nil
}

// invalidatePoolsCache drops the cached per-key pool lists so the
// next check reads the tables fresh. Called by every pool mutation.
func (l *Ledger) invalidatePoolsCache() {
	l.poolsCacheMu.Lock()
	l.poolsCache = nil
	l.poolsCacheMu.Unlock()
}

// DeleteQuotaPool removes a pool and its dimensions/allocations.
func (l *Ledger) DeleteQuotaPool(ctx context.Context, id string) error {
	return l.deletePool(ctx, quotaPoolStore, id)
}

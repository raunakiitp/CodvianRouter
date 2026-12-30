// Package drr holds the single canonical deficit round-robin (DRR)
// implementation used by both the router (internal/router/cascade.go,
// quotaShareDRR) and the strategy package (internal/strategy/quotashare.go,
// applyDRR / SelectQuotaShare).
//
// It is a leaf package (stdlib only) so neither side needs to import the
// other — the router cannot import internal/strategy (strategy imports
// router, which would be a cycle).
//
// One round: every member gains a quantum equal to its normalized share of
// the total (or 1/n when every share is 0 — an unweighted pool shares
// evenly); the member with the largest deficit wins (ties keep input order)
// and pays a unit cost of 1, so leftover fractional credit carries into the
// next round. The long-run selection frequency therefore converges exactly
// to the share ratio, deterministically.
//
// state is the caller-owned deficit map (one state per pool); a fresh state
// starts every member at deficit 0. Round mutates state and returns a new
// ordering: winner first, then the rest in input order, as indices into ids.
package drr

import "math"

// State is one pool's DRR deficit state: accumulated deficit per member ID
// (higher = this member is "owed" more service).
type State map[string]float64

// NewState returns an empty DRR state.
func NewState() State {
	return make(State)
}

// normalizeShare mirrors normalizeWeight: an explicit 0 disables the member
// relative to weighted siblings (it is never selected while any sibling has
// a positive share); anything missing, non-finite or <= 0 defaults to 1.
// When all shares are 0 the pool is unweighted and shares evenly.
func normalizeShare(share float64) float64 {
	if share == 0 {
		return 0
	}
	if share > 0 && !math.IsNaN(share) && !math.IsInf(share, 0) {
		return share
	}
	return 1
}

// Round applies one DRR round over members identified by ids (in input
// order) with the given raw shares. It mutates state and returns a new
// ordering: winner first, then the rest in input order, as indices into ids.
// len(ids) <= 1 returns the identity order without touching state.
func Round(ids []string, shares []float64, state State) []int {
	if len(ids) <= 1 {
		out := make([]int, len(ids))
		for i := range out {
			out[i] = i
		}
		return out
	}
	norm := make([]float64, len(ids))
	total := 0.0
	for i, share := range shares {
		norm[i] = normalizeShare(share)
		total += norm[i]
	}
	unweighted := total <= 0
	denom := total
	if unweighted {
		denom = float64(len(ids))
	}
	for i := range ids {
		quantum := 1.0 / denom
		if !unweighted {
			quantum = norm[i] / denom
		}
		state[ids[i]] += quantum
	}
	winner := 0
	for i := 1; i < len(ids); i++ {
		if state[ids[i]] > state[ids[winner]] {
			winner = i
		}
	}
	state[ids[winner]] -= 1
	order := make([]int, 0, len(ids))
	order = append(order, winner)
	for i := range ids {
		if i != winner {
			order = append(order, i)
		}
	}
	return order
}

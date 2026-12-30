package server

// Quota-pools management API (M8.18): POST/GET /api/quota-pools
// and GET/PATCH/DELETE /api/quota-pools/{id}.
//
// A management face over the M5.4/M5.5 fair-share pools that
// already exist in the ledger (internal/ledger/pool.go) and the
// config file (config.QuotaPoolConfig). No second store is
// invented: every read and write here goes through the same
// ledger rows the dashboard feeds (handleQuotaPools /
// handleQuotaPoolUpdate) and the pre-call fair-share gate
// (checkQuotaPools) use, so a pool created here is enforced by
// that gate on the chat paths, not merely stored.
//
// Auth is NOT checked here: like handleUsageBudget, these handlers
// assume the guard table has already enforced management auth.
// Registration (guard.go route table + server.go register) is the
// coordinator's job; the proposed tier is Tier 3 MANAGEMENT with
// the admin scope on all five routes (they carry no credentials
// and cannot redirect traffic, so they are not Tier 2
// ALWAYS_PROTECTED like the provider add/delete routes).
//
// Shares rule (new in this slice, on top of the existing
// validateQuotaPoolUpdate): weights are each member's share of
// the pool, so they must sum sensibly — a pool whose allocations
// are all zero has no share to enforce and is refused with a 400
// naming the "allocations" field, and a sum above 100
// over-allocates the pool and is refused the same way.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// apiQuotaPoolView builds one pool's API row: the stored fields
// plus the live per-dimension consumption in the current window —
// the same shape as the dashboard's quotaPoolView, so the two
// feeds can never disagree about what a pool has consumed.
func (s *Server) apiQuotaPoolView(ctx context.Context, pool ledger.QuotaPool, now time.Time) (quotaPoolView, error) {
	view := quotaPoolView{
		ID:                  pool.ID,
		Name:                pool.Name,
		SaturationThreshold: pool.SaturationThreshold,
		Dimensions:          []quotaPoolDimensionView{},
		Allocations:         []quotaPoolAllocationView{},
	}
	if view.SaturationThreshold == 0 {
		view.SaturationThreshold = 0.5
	}
	for _, dim := range pool.Dimensions {
		used, nextReset, err := s.ledger.PoolDimensionStatus(ctx, pool, dim, now)
		if err != nil {
			return view, err
		}
		effectiveLimit := pool.EffectiveLimit(dim)
		usedPercent := 0.0
		if effectiveLimit > 0 {
			usedPercent = used / effectiveLimit
		}
		view.Dimensions = append(view.Dimensions, quotaPoolDimensionView{
			Unit:            dim.Unit,
			Window:          dim.Window,
			Limit:           effectiveLimit,
			PerAccountLimit: dim.Limit,
			AccountCount:    pool.EffectiveAccountCount(),
			Consumed:        used,
			NextReset:       nextReset.UTC().Format(time.RFC3339),
			UsedPercent:     usedPercent,
		})
	}
	for _, a := range pool.Allocations {
		view.Allocations = append(view.Allocations, quotaPoolAllocationView{
			KeyID:    a.KeyID,
			Weight:   a.Weight,
			CapValue: a.CapValue,
			CapUnit:  a.CapUnit,
			Policy:   a.Policy,
		})
	}
	return view, nil
}

// validateAPIQuotaPoolShares enforces the shares rule on top of
// validateQuotaPoolUpdate: with at least one allocation, the
// weights must sum to something above zero and at most 100.
// Both failures name the "allocations" field. An empty allocation
// list is allowed by the existing validation (a pool with no
// members yet) and is not a shares failure.
func validateAPIQuotaPoolShares(p config.QuotaPoolConfig) error {
	if len(p.Allocations) == 0 {
		return nil
	}
	sum := 0.0
	for _, a := range p.Allocations {
		sum += a.Weight
	}
	if sum == 0 {
		return errors.New("allocations: all shares are zero — at least one allocation must have a weight above 0")
	}
	if sum > 100 {
		return fmt.Errorf("allocations: weights sum to %v, above 100 — shares are percentages of the pool", sum)
	}
	return nil
}

// validateAPIQuotaPool runs the existing pool validation plus the
// shares rule, in that order — so an unknown key or a bad
// dimension is reported before the shares check.
func (s *Server) validateAPIQuotaPool(p config.QuotaPoolConfig) error {
	if err := s.validateQuotaPoolUpdate(p); err != nil {
		return err
	}
	return validateAPIQuotaPoolShares(p)
}

// handleAPIQuotaPools serves POST /api/quota-pools (create, 201)
// and GET /api/quota-pools (list, 200). Proposed tier: Tier 3
// MANAGEMENT, admin scope (see file header). The implementation is
// shared with the key-pools API (pool_api_shared.go).
func (s *Server) handleAPIQuotaPools(w http.ResponseWriter, r *http.Request) {
	s.handlePoolFamily(w, r, s.quotaPoolFamily())
}

// handleAPIQuotaPool serves GET /api/quota-pools/{id} (200),
// PATCH /api/quota-pools/{id} (200, partial update) and DELETE
// /api/quota-pools/{id} (200). Proposed tier: Tier 3 MANAGEMENT,
// admin scope (see file header).
func (s *Server) handleAPIQuotaPool(w http.ResponseWriter, r *http.Request) {
	s.handlePoolFamilyItem(w, r, s.quotaPoolFamily())
}

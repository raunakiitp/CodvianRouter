// Key-pools management API (Lane D1): GET/POST /admin/key-pools
// and GET/PATCH/DELETE /admin/key-pools/{id}.
// A management face over the key pools that live in the ledger
// (internal/ledger/keypool.go) and the config file (config.KeypoolConfig).
// Every read and write goes through the same ledger rows, so a pool
// created here is durable and consistent with the config file.
// Auth is NOT checked here: the guard table enforces management auth.
// Proposed tier: Tier 3 MANAGEMENT with the admin scope on all five routes.
package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// keyPoolView builds one pool's API row: the stored fields plus the
// live per-dimension consumption in the current window.
func (s *Server) keyPoolView(ctx context.Context, pool ledger.KeyPool, now time.Time) (keyPoolView, error) {
	view := keyPoolView{
		ID:                  pool.ID,
		Name:                pool.Name,
		SaturationThreshold: pool.SaturationThreshold,
		Dimensions:          []keyPoolDimensionView{},
		Allocations:         []keyPoolAllocationView{},
	}
	if view.SaturationThreshold == 0 {
		view.SaturationThreshold = 0.5
	}
	for _, dim := range pool.Dimensions {
		used, nextReset, err := s.ledger.KeyPoolDimensionStatus(ctx, pool, dim, now)
		if err != nil {
			return view, err
		}
		effectiveLimit := pool.EffectiveLimit(dim)
		usedPercent := 0.0
		if effectiveLimit > 0 {
			usedPercent = used / effectiveLimit
		}
		view.Dimensions = append(view.Dimensions, keyPoolDimensionView{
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
		view.Allocations = append(view.Allocations, keyPoolAllocationView{
			KeyID:    a.KeyID,
			Weight:   a.Weight,
			CapValue: a.CapValue,
			CapUnit:  a.CapUnit,
			Policy:   a.Policy,
		})
	}
	return view, nil
}

// validateKeyPoolShares enforces the shares rule: with at least one
// allocation, the weights must sum to something above zero and at most 100.
func validateKeyPoolShares(p config.KeyPoolConfig) error {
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

func (s *Server) validateKeyPool(p config.KeyPoolConfig) error {
	if p.Name == "" {
		return errors.New("name must not be empty")
	}
	if p.SaturationThreshold < 0 || p.SaturationThreshold > 1 {
		return fmt.Errorf("saturation_threshold must be between 0 and 1 (got %v)", p.SaturationThreshold)
	}
	if p.AccountCount < 0 {
		return fmt.Errorf("account_count must not be negative (got %d)", p.AccountCount)
	}
	if len(p.Dimensions) == 0 {
		return errors.New("must have at least one dimension")
	}
	seenDims := map[string]bool{}
	for _, d := range p.Dimensions {
		key := d.Unit + "/" + d.Window
		if seenDims[key] {
			return fmt.Errorf("duplicate dimension %q", key)
		}
		seenDims[key] = true
		switch d.Unit {
		case "requests", "tokens", "usd":
		default:
			return fmt.Errorf("unknown dimension unit %q (want requests, tokens or usd)", d.Unit)
		}
		switch d.Window {
		case "5h", "hourly", "daily", "weekly", "monthly":
		default:
			return fmt.Errorf("unknown dimension window %q (want 5h, hourly, daily, weekly or monthly)", d.Window)
		}
		if d.Limit <= 0 {
			return fmt.Errorf("dimension %s limit must be positive (got %v)", key, d.Limit)
		}
	}
	for _, a := range p.Allocations {
		if a.KeyID == "" {
			return errors.New("allocation must name a key_id")
		}
		if a.Weight < 0 || a.Weight > 100 {
			return fmt.Errorf("allocation weight for key %q must be 0-100 (got %v)", a.KeyID, a.Weight)
		}
		switch a.Policy {
		case "", "hard", "soft", "burst":
		default:
			return fmt.Errorf("unknown policy %q for key %q (want hard, soft or burst)", a.Policy, a.KeyID)
		}
		if a.CapValue != nil && *a.CapValue <= 0 {
			return fmt.Errorf("cap_value for key %q must be positive (got %v)", a.KeyID, *a.CapValue)
		}
	}
	return validateKeyPoolShares(p)
}

// handleAPIKeyPools serves GET /admin/key-pools (list, 200)
// and POST /admin/key-pools (create, 201). The implementation is
// shared with the quota-pools API (pool_api_shared.go).
func (s *Server) handleAPIKeyPools(w http.ResponseWriter, r *http.Request) {
	s.handlePoolFamily(w, r, s.keyPoolFamily())
}

// handleAPIKeyPool serves GET /admin/key-pools/{id} (200),
// PATCH /admin/key-pools/{id} (200, partial update) and DELETE
// /admin/key-pools/{id} (200).
func (s *Server) handleAPIKeyPool(w http.ResponseWriter, r *http.Request) {
	s.handlePoolFamilyItem(w, r, s.keyPoolFamily())
}

// registerKeyPoolRoutes wires the Lane D1 key-pools API.
func (s *Server) registerKeyPoolRoutes(mux *http.ServeMux) {
	s.register(mux, "GET", "/admin/key-pools", s.handleAPIKeyPools)
	s.register(mux, "POST", "/admin/key-pools", s.handleAPIKeyPools)
	s.register(mux, "GET", "/admin/key-pools/{id}", s.handleAPIKeyPool)
	s.register(mux, "PATCH", "/admin/key-pools/{id}", s.handleAPIKeyPool)
	s.register(mux, "DELETE", "/admin/key-pools/{id}", s.handleAPIKeyPool)
}

type keyPoolView struct {
	ID                  string                  `json:"id"`
	Name                string                  `json:"name"`
	SaturationThreshold float64                 `json:"saturation_threshold"`
	Dimensions          []keyPoolDimensionView  `json:"dimensions"`
	Allocations         []keyPoolAllocationView `json:"allocations"`
}

type keyPoolDimensionView struct {
	Unit            string  `json:"unit"`
	Window          string  `json:"window"`
	Limit           float64 `json:"limit"`
	PerAccountLimit float64 `json:"per_account_limit"`
	AccountCount    int     `json:"account_count"`
	Consumed        float64 `json:"consumed"`
	NextReset       string  `json:"next_reset"`
	UsedPercent     float64 `json:"used_percent"`
}

type keyPoolAllocationView struct {
	KeyID    string   `json:"key_id"`
	Weight   float64  `json:"weight"`
	CapValue *float64 `json:"cap_value,omitempty"`
	CapUnit  string   `json:"cap_unit,omitempty"`
	Policy   string   `json:"policy"`
}

type keyPoolsResponse struct {
	Pools []keyPoolView `json:"pools"`
}

// keyPoolUpdate is the create/patch body, shared with quota pools.
type keyPoolUpdate = quotaPoolUpdate

func keyPoolConfigToLedger(c config.KeyPoolConfig) ledger.KeyPool {
	pool := ledger.KeyPool{
		ID:                  c.ID,
		Name:                c.Name,
		SaturationThreshold: c.SaturationThreshold,
		AccountCount:        c.AccountCount,
	}
	for _, d := range c.Dimensions {
		pool.Dimensions = append(pool.Dimensions, ledger.KeyPoolDimension{
			Unit:   d.Unit,
			Window: d.Window,
			Limit:  d.Limit,
		})
	}
	for _, a := range c.Allocations {
		alloc := ledger.KeyPoolAllocation{
			KeyID:   a.KeyID,
			Weight:  a.Weight,
			CapUnit: a.CapUnit,
			Policy:  a.Policy,
		}
		if a.CapValue != nil {
			alloc.CapValue = a.CapValue
		}
		pool.Allocations = append(pool.Allocations, alloc)
	}
	return pool
}

func keyPoolLedgerToConfig(p ledger.KeyPool) config.KeyPoolConfig {
	c := config.KeyPoolConfig{
		ID:                  p.ID,
		Name:                p.Name,
		SaturationThreshold: p.SaturationThreshold,
		AccountCount:        p.AccountCount,
	}
	for _, d := range p.Dimensions {
		c.Dimensions = append(c.Dimensions, config.KeyPoolDimensionConfig{
			Unit:   d.Unit,
			Window: d.Window,
			Limit:  d.Limit,
		})
	}
	for _, a := range p.Allocations {
		alloc := config.KeyPoolAllocationConfig{
			KeyID:   a.KeyID,
			Weight:  a.Weight,
			CapUnit: a.CapUnit,
			Policy:  a.Policy,
		}
		if a.CapValue != nil {
			alloc.CapValue = a.CapValue
		}
		c.Allocations = append(c.Allocations, alloc)
	}
	return c
}

// KeyPoolDimensionStatus reads one dimension's live pool-wide consumption
// in its current window plus the window's reset instant, for the dashboard
// feed. A ledger error fails the read.
func (s *Server) KeyPoolDimensionStatus(ctx context.Context, pool ledger.KeyPool, dim ledger.KeyPoolDimension, now time.Time) (used float64, nextReset time.Time, err error) {
	return s.ledger.KeyPoolDimensionStatus(ctx, pool, dim, now)
}

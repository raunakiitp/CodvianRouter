package server

// Shared management-API implementation for the two fair-share pool
// families: quota pools (/api/quota-pools, pools_api.go) and key
// pools (/admin/key-pools, key_pools_api.go). The families have the
// same shape, the same ledger operations and the same config-file
// persistence dance; they differ in route, label wording, validation
// rules, view shape and which ledger/config rows they touch. Those
// differences are the poolAPIFamily descriptor; everything else —
// list/create/get/patch/delete, error mapping, config rollback —
// is implemented once here so the families cannot drift apart.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/guardrails"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// poolAPIFamily describes one pool family's API surface.
type poolAPIFamily struct {
	// singular/plural label the family in every error message,
	// e.g. "key pool" / "key pools".
	singular string
	plural   string

	list   func(ctx context.Context) ([]ledger.QuotaPool, error)
	get    func(ctx context.Context, id string) (ledger.QuotaPool, error)
	set    func(ctx context.Context, pool ledger.QuotaPool) error
	delete func(ctx context.Context, id string) error

	// view builds the family's API row for one pool.
	view func(ctx context.Context, pool ledger.QuotaPool, now time.Time) (any, error)
	// validate checks a full pool config before it is stored.
	validate func(p config.QuotaPoolConfig) error
	// configPools points at the family's slice in the config file.
	// Only called when a config is wired.
	configPools func() *[]config.QuotaPoolConfig
	// toLedger/toConfig convert between config and ledger shapes.
	toLedger func(p config.QuotaPoolConfig) ledger.QuotaPool
	toConfig func(p ledger.QuotaPool) config.QuotaPoolConfig
	// logListStatus, when set, logs a per-pool status failure
	// during list (quota pools log; key pools do not).
	logListStatus func(poolID string, err error)
}

// quotaPoolFamily is the /api/quota-pools descriptor.
func (s *Server) quotaPoolFamily() poolAPIFamily {
	return poolAPIFamily{
		singular: "quota pool",
		plural:   "quota pools",
		list:     s.ledger.ListQuotaPools,
		get:      s.ledger.GetQuotaPool,
		set:      s.ledger.SetQuotaPool,
		delete:   s.ledger.DeleteQuotaPool,
		view: func(ctx context.Context, pool ledger.QuotaPool, now time.Time) (any, error) {
			return s.apiQuotaPoolView(ctx, pool, now)
		},
		validate:    s.validateAPIQuotaPool,
		configPools: func() *[]config.QuotaPoolConfig { return &s.cfg.QuotaPools },
		toLedger:    poolConfigToLedger,
		toConfig:    poolLedgerToConfig,
		logListStatus: func(poolID string, err error) {
			s.logger.Printf("api/quota-pools: status failed for pool %s: %v", poolID, guardrails.RedactLogLine(err.Error()))
		},
	}
}

// keyPoolFamily is the /admin/key-pools descriptor.
func (s *Server) keyPoolFamily() poolAPIFamily {
	return poolAPIFamily{
		singular: "key pool",
		plural:   "key pools",
		list:     s.ledger.ListKeyPools,
		get:      s.ledger.GetKeyPool,
		set:      s.ledger.SetKeyPool,
		delete:   s.ledger.DeleteKeyPool,
		view: func(ctx context.Context, pool ledger.QuotaPool, now time.Time) (any, error) {
			return s.keyPoolView(ctx, pool, now)
		},
		validate:    s.validateKeyPool,
		configPools: func() *[]config.QuotaPoolConfig { return &s.cfg.KeyPools },
		toLedger:    keyPoolConfigToLedger,
		toConfig:    keyPoolLedgerToConfig,
	}
}

// handlePoolFamily serves GET (list, 200) and POST (create, 201) on a
// family's collection route.
func (s *Server) handlePoolFamily(w http.ResponseWriter, r *http.Request, fam poolAPIFamily) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, fam.plural+" unavailable: no ledger wired")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handlePoolFamilyList(w, r, fam)
	case http.MethodPost:
		s.handlePoolFamilyCreate(w, r, fam)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePoolFamilyList(w http.ResponseWriter, r *http.Request, fam poolAPIFamily) {
	ctx := r.Context()
	now := time.Now()
	pools, err := fam.list(ctx)
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not list "+fam.plural)
		return
	}
	views := []any{}
	for _, pool := range pools {
		view, err := fam.view(ctx, pool, now)
		if err != nil {
			if fam.logListStatus != nil {
				fam.logListStatus(pool.ID, err)
			}
			writeServerError(w, http.StatusInternalServerError, "could not read "+fam.singular+" status")
			return
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"pools": views})
}

// applyPoolUpdate overlays the present fields of an update body
// onto a pool config (absent fields keep their stored values).
func applyPoolUpdate(next config.QuotaPoolConfig, update quotaPoolUpdate) config.QuotaPoolConfig {
	if update.Name != nil {
		next.Name = *update.Name
	}
	if update.SaturationThreshold != nil {
		next.SaturationThreshold = *update.SaturationThreshold
	}
	if update.AccountCount != nil {
		next.AccountCount = *update.AccountCount
	}
	if update.Dimensions != nil {
		next.Dimensions = *update.Dimensions
	}
	if update.Allocations != nil {
		next.Allocations = *update.Allocations
	}
	return next
}

func (s *Server) handlePoolFamilyCreate(w http.ResponseWriter, r *http.Request, fam poolAPIFamily) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var update quotaPoolUpdate
	if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
		writeError(w, http.StatusBadRequest, "invalid "+fam.singular+": expected {\"id\": string, \"name\": string, \"saturation_threshold\": number, \"account_count\": number, \"dimensions\": [{\"unit\": \"requests\"|\"tokens\"|\"usd\", \"window\": \"5h\"|\"hourly\"|\"daily\"|\"weekly\"|\"monthly\", \"limit\": number}], \"allocations\": [{\"key_id\": string, \"weight\": number, \"cap_value\": number, \"cap_unit\": string, \"policy\": \"hard\"|\"soft\"|\"burst\"}]}")
		return
	}
	ctx := r.Context()
	if update.ID == "" {
		id, err := newAPIID("pool-")
		if err != nil {
			writeServerError(w, http.StatusInternalServerError, "could not create "+fam.singular)
			return
		}
		update.ID = id
	}
	if _, err := fam.get(ctx, update.ID); err == nil {
		writeError(w, http.StatusConflict, fam.singular+" "+update.ID+" already exists")
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		writeServerError(w, http.StatusInternalServerError, "could not read "+fam.singular)
		return
	}
	next := applyPoolUpdate(config.QuotaPoolConfig{ID: update.ID}, update)
	if err := fam.validate(next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := fam.set(ctx, fam.toLedger(next)); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not save "+fam.singular)
		return
	}
	if !s.persistPoolConfig(ctx, fam, next, nil) {
		writeServerError(w, http.StatusInternalServerError, "could not persist "+fam.singular+" config")
		return
	}
	stored, err := fam.get(ctx, update.ID)
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read created "+fam.singular)
		return
	}
	view, err := fam.view(ctx, stored, time.Now())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read created "+fam.singular)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

// persistPoolConfig writes one pool row into the config file
// (when a config + persist function are wired) and rolls the ledger
// back when the save fails. prev is the pre-change pool (nil for a
// create). It returns false when the save failed — it does NOT
// answer the request itself; the caller writes the 500. With no
// config wired it returns true: the ledger is the durable store.
func (s *Server) persistPoolConfig(ctx context.Context, fam poolAPIFamily, next config.QuotaPoolConfig, prev *ledger.QuotaPool) bool {
	if s.cfg == nil || s.configPersist == nil {
		return true
	}
	slice := fam.configPools()
	prevCfg := append([]config.QuotaPoolConfig(nil), *slice...)
	found := false
	for i, p := range *slice {
		if p.ID == next.ID {
			(*slice)[i] = next
			found = true
			break
		}
	}
	if !found {
		*slice = append(*slice, next)
	}
	if err := s.configPersist(); err != nil {
		*slice = prevCfg
		if prev == nil {
			_ = fam.delete(ctx, next.ID)
		} else {
			_ = fam.set(ctx, *prev)
		}
		return false
	}
	return true
}

// handlePoolFamilyItem serves GET (200), PATCH (200, partial update) and
// DELETE (200) on a family's item route.
func (s *Server) handlePoolFamilyItem(w http.ResponseWriter, r *http.Request, fam poolAPIFamily) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, fam.plural+" unavailable: no ledger wired")
		return
	}
	poolID := strings.TrimSpace(r.PathValue("id"))
	if poolID == "" {
		writeError(w, http.StatusBadRequest, fam.singular+" id is required")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handlePoolFamilyGet(w, r, fam, poolID)
	case http.MethodPatch:
		s.handlePoolFamilyPatch(w, r, fam, poolID)
	case http.MethodDelete:
		s.handlePoolFamilyDelete(w, r, fam, poolID)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// readPoolOr404 loads one pool, answering 404/500 itself on failure.
func (s *Server) readPoolOr404(w http.ResponseWriter, r *http.Request, fam poolAPIFamily, poolID string) (ledger.QuotaPool, bool) {
	pool, err := fam.get(r.Context(), poolID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "unknown "+fam.singular+" "+poolID)
			return ledger.QuotaPool{}, false
		}
		writeServerError(w, http.StatusInternalServerError, "could not read "+fam.singular)
		return ledger.QuotaPool{}, false
	}
	return pool, true
}

func (s *Server) handlePoolFamilyGet(w http.ResponseWriter, r *http.Request, fam poolAPIFamily, poolID string) {
	pool, ok := s.readPoolOr404(w, r, fam, poolID)
	if !ok {
		return
	}
	view, err := fam.view(r.Context(), pool, time.Now())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read "+fam.singular+" status")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handlePoolFamilyPatch(w http.ResponseWriter, r *http.Request, fam poolAPIFamily, poolID string) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var update quotaPoolUpdate
	if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
		writeError(w, http.StatusBadRequest, "invalid "+fam.singular+" patch: expected a JSON object with any of {\"name\", \"saturation_threshold\", \"account_count\", \"dimensions\", \"allocations\"}")
		return
	}
	ctx := r.Context()
	prev, ok := s.readPoolOr404(w, r, fam, poolID)
	if !ok {
		return
	}
	next := applyPoolUpdate(fam.toConfig(prev), update)
	if err := fam.validate(next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := fam.set(ctx, fam.toLedger(next)); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not save "+fam.singular)
		return
	}
	prevCopy := prev
	if !s.persistPoolConfig(ctx, fam, next, &prevCopy) {
		writeServerError(w, http.StatusInternalServerError, "could not persist "+fam.singular+" config")
		return
	}
	stored, err := fam.get(ctx, poolID)
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read updated "+fam.singular)
		return
	}
	view, err := fam.view(ctx, stored, time.Now())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read updated "+fam.singular)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handlePoolFamilyDelete(w http.ResponseWriter, r *http.Request, fam poolAPIFamily, poolID string) {
	ctx := r.Context()
	prev, ok := s.readPoolOr404(w, r, fam, poolID)
	if !ok {
		return
	}
	if err := fam.delete(ctx, poolID); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not delete "+fam.singular)
		return
	}
	if s.cfg != nil && s.configPersist != nil {
		slice := fam.configPools()
		prevCfg := append([]config.QuotaPoolConfig(nil), *slice...)
		kept := (*slice)[:0]
		for _, p := range *slice {
			if p.ID != poolID {
				kept = append(kept, p)
			}
		}
		*slice = kept
		if err := s.configPersist(); err != nil {
			*slice = prevCfg
			_ = fam.set(ctx, prev)
			writeServerError(w, http.StatusInternalServerError, "could not persist "+fam.singular+" config")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Package server — B8 key management extended API.
//
// Implements:
//   - Single-key disable/enable   POST /admin/keys/{id}/disable   (B8-10)
//   - Single-key revoke           POST /admin/keys/{id}/revoke    (B8-10)
//   - Per-key daily/weekly/monthly budget limits  PATCH /admin/keys/{id}/budget (B8-11,12,13)
//   - Device tracking per key     GET /api/keys/{id}/devices      (B8-87)
//   - Exclusive lease badge       POST /admin/keys/{id}/lease     (B8-85)
//   - JSON-stream default badge   PATCH /admin/keys/{id}  (field json_stream_default) (B8-86)
//   - Management access tokens    GET/POST/DELETE /admin/management-tokens (B8-99)
//   - Key pools (fair-share)      GET/POST/PATCH/DELETE /admin/key-pools (B8-97)
//   - Budget warn threshold       PATCH /admin/keys/{id}/budget-warn (B8-100)
//   - Budget reset interval       PATCH /admin/keys/{id}/budget-reset (B8-101)
//   - Budget templates            GET/POST /admin/budget-templates (B8-102)
//   - Per-key routing page        GET /dashboard/keys/{id}/routing (B8-94)
//   - Per-key access page         GET /dashboard/keys/{id}/access  (B8-95)

package server

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// ---------------------------------------------------------------------------
// Single-key disable / enable (B8-10)
// ---------------------------------------------------------------------------

// handleKeyDisable serves POST /admin/keys/{id}/disable — sets Disabled=true
// on a single key. The key is refused on the next request without restart.
func (s *Server) handleKeyDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/disable")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	for i := range s.cfg.GatewayKeys {
		if s.cfg.GatewayKeys[i].ID == id {
			// AUD-CODE-001: persist BEFORE claiming success. A
			// failed write used to answer 200 anyway, so the key
			// came back enabled on the next start while the
			// operator believed it was disabled — a security
			// operation that silently did not happen.
			prev := s.cfg.GatewayKeys[i].Disabled
			s.cfg.GatewayKeys[i].Disabled = true
			if err := s.persistConfig(); err != nil {
				// Roll the in-memory state back so it can never
				// diverge from the file, and say what happened.
				s.cfg.GatewayKeys[i].Disabled = prev
				writeError(w, http.StatusInternalServerError, "key state was not persisted: "+err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"id":       id,
				"disabled": true,
			})
			return
		}
	}
	writeError(w, http.StatusNotFound, "key not found: "+id)
}

// handleKeyEnable serves POST /admin/keys/{id}/enable — clears Disabled flag.
func (s *Server) handleKeyEnable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/enable")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	for i := range s.cfg.GatewayKeys {
		if s.cfg.GatewayKeys[i].ID == id {
			// AUD-CODE-001: same truthful-persistence rule as disable.
			prev := s.cfg.GatewayKeys[i].Disabled
			s.cfg.GatewayKeys[i].Disabled = false
			if err := s.persistConfig(); err != nil {
				s.cfg.GatewayKeys[i].Disabled = prev
				writeError(w, http.StatusInternalServerError, "key state was not persisted: "+err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"id":       id,
				"disabled": false,
			})
			return
		}
	}
	writeError(w, http.StatusNotFound, "key not found: "+id)
}

// handleKeyRevoke serves POST /admin/keys/{id}/revoke — permanently deletes
// the key (alias for DELETE /admin/keys/{id} as a named action).
func (s *Server) handleKeyRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/revoke")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	for i, k := range s.cfg.GatewayKeys {
		if k.ID == id {
			// AUD-CODE-001: a revocation that did not reach the file
			// must NOT answer "revoked" — the credential would come
			// back alive on the next start. Restore the key and fail.
			removed := s.cfg.GatewayKeys[i]
			s.cfg.GatewayKeys = append(s.cfg.GatewayKeys[:i], s.cfg.GatewayKeys[i+1:]...)
			if err := s.persistConfig(); err != nil {
				// Put the key back at its old position: grow by one
				// (duplicate the tail), shift right, then overwrite.
				keys := s.cfg.GatewayKeys
				keys = append(keys, keys[len(keys)-1])
				copy(keys[i+1:], keys[i:])
				keys[i] = removed
				s.cfg.GatewayKeys = keys
				writeError(w, http.StatusInternalServerError, "key state was not persisted: "+err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"id":     id,
				"status": "revoked",
			})
			return
		}
	}
	writeError(w, http.StatusNotFound, "key not found: "+id)
}

// ---------------------------------------------------------------------------
// Per-key budget window limits (B8-11, B8-12, B8-13): daily/weekly/monthly
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Budget warn threshold (B8-100)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Budget reset interval (B8-101)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Budget templates (B8-102)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Device tracking per key (B8-87)
// ---------------------------------------------------------------------------

// handleKeyDevices serves GET /api/keys/{id}/devices — returns device tracking
// info for a single key (distinct IPs/UAs seen in the last 30 min).
func (s *Server) handleKeyDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/keys/")
	id = strings.TrimSuffix(id, "/devices")
	id = strings.TrimSpace(id)
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	devices := s.keyDevicesFor(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"key_id":  id,
		"devices": devices,
		"count":   len(devices),
	})
}

// ---------------------------------------------------------------------------
// Exclusive lease badge (B8-85)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Management access tokens (B8-99)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Key pools / fair-share quotas (B8-97)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Per-key routing page (B8-94): GET /dashboard/keys/{id}/routing
// ---------------------------------------------------------------------------

// handleKeyRoutingPage serves GET /dashboard/keys/{id}/routing —
// returns the global routing strategy and this key's persisted
// per-model strategy overrides. The optional model query parameter
// also reports the strategy that would be effective for that model.
func (s *Server) handleKeyRoutingPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/dashboard/keys/")
	id = strings.TrimSuffix(id, "/routing")
	id = strings.TrimSpace(id)
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}

	s.keyMu.RLock()
	key, ok := s.cfg.FindGatewayKey(id)
	s.keyMu.RUnlock()
	if !ok {
		writeError(w, http.StatusNotFound, "key not found: "+id)
		return
	}
	overrides := make(map[string]string, len(key.RoutingOverrides))
	for model, strategyName := range key.RoutingOverrides {
		overrides[model] = strategyName
	}
	globalStrategy := ""
	if rc := s.routingConfig(); rc != nil {
		globalStrategy = rc.GlobalStrategy
	}
	effectiveStrategy := globalStrategy
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model != "" {
		if strategyName := strings.TrimSpace(overrides[model]); strategyName != "" {
			effectiveStrategy = strategyName
		} else if strategyName := strings.TrimSpace(overrides["*"]); strategyName != "" {
			effectiveStrategy = strategyName
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key_id":             id,
		"global_strategy":    globalStrategy,
		"effective_strategy": effectiveStrategy,
		"overrides":          overrides,
	})
}

// ---------------------------------------------------------------------------
// Per-key access page (B8-95): GET /dashboard/keys/{id}/access
// ---------------------------------------------------------------------------

// handleKeyAccessPage serves GET /dashboard/keys/{id}/access —
// returns the access policy (models, endpoints, connections, combos) for a key.
func (s *Server) handleKeyAccessPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/dashboard/keys/")
	id = strings.TrimSuffix(id, "/access")
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	for _, k := range s.cfg.GatewayKeys {
		if k.ID == id {
			writeJSON(w, http.StatusOK, map[string]any{
				"key_id":            id,
				"model_access_mode": k.ModelAccessMode,
				"allowed_models":    k.AllowedModels,
				"blocked_models":    k.BlockedModels,
				"allowed_endpoints": k.AllowedEndpoints,
				"ip_allowlist":      k.IPAllowlist,
				"ip_blocklist":      k.IPBlocklist,
				"key_groups":        k.KeyGroups,
				"forced_model":      k.ForcedModel,
			})
			return
		}
	}
	writeError(w, http.StatusNotFound, "key not found: "+id)
}

// ---------------------------------------------------------------------------
// IP filter settings (B8-131)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// keyIDFromPath extracts a key ID from a URL path that has the form
// prefix + id + suffix (e.g. "/admin/keys/{id}/disable").
func keyIDFromPath(path, prefix, suffix string) string {
	s := strings.TrimPrefix(path, prefix)
	s = strings.TrimSuffix(s, suffix)
	return strings.TrimSpace(s)
}

// newShortID generates a short random hex ID.
func newShortID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// generateSecureToken returns a hex-encoded random token of n bytes.
func generateSecureToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("rand: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// persistConfig saves the config file after a state change and RETURNS
// the error (AUD-CODE-001). It used to swallow the error, so a
// security-sensitive change (disable/enable/revoke) could answer 200
// while nothing was written — the in-memory state and the persisted
// state silently diverged, and the change was lost on restart. Callers
// must treat an error as a failed operation: roll the change back and
// report it. A nil hook (no persistence wired) is not an error.
func (s *Server) persistConfig() error {
	if s.configPersist == nil {
		return nil
	}
	return s.configPersist()
}

// registerB8KeyRoutes registers all B8 key management endpoints.
func (s *Server) registerB8KeyRoutes(mux *http.ServeMux) {
	// Single-key disable/enable/revoke (B8-10)
	s.register(mux, "POST", "/admin/keys/{id}/disable", s.handleKeyDisable)
	s.register(mux, "POST", "/admin/keys/{id}/enable", s.handleKeyEnable)
	s.register(mux, "POST", "/admin/keys/{id}/revoke", s.handleKeyRevoke)

	// Device tracking (B8-87)
	s.register(mux, "GET", "/api/keys/{id}/devices", s.handleKeyDevices)

	// Per-key dashboard pages (B8-94, B8-95)
	s.register(mux, "GET", "/dashboard/keys/{id}/routing", s.handleKeyRoutingPage)
	s.register(mux, "GET", "/dashboard/keys/{id}/access", s.handleKeyAccessPage)

	// Budget windows/warn/reset, lease (Lane D1):
	s.registerKeyBudgetLeaseRoutes(mux)
}

// handleKeyBudget serves PATCH /admin/keys/{id}/budget: writes a REAL
// key_budgets row through SetKeyBudgetConfig, the same enforced store
// the dashboard's key-budgets surface uses.
func (s *Server) handleKeyBudget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/budget")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "key budget unavailable: no ledger wired")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	if _, ok := s.cfg.FindGatewayKey(id); !ok {
		writeError(w, http.StatusNotFound, "unknown gateway key "+id)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		LimitUSD         *float64 `json:"limit_usd,omitempty"`
		DailyLimitUSD    *float64 `json:"daily_limit_usd,omitempty"`
		WeeklyLimitUSD   *float64 `json:"weekly_limit_usd,omitempty"`
		MonthlyLimitUSD  *float64 `json:"monthly_limit_usd,omitempty"`
		WarningThreshold *float64 `json:"warning_threshold,omitempty"`
		ResetInterval    *string  `json:"reset_interval,omitempty"`
		ResetTime        *string  `json:"reset_time,omitempty"`
		UnpricedPolicy   *string  `json:"unpriced_policy,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid budget body")
		return
	}
	existing, err := s.ledger.GetKeyBudget(r.Context(), id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeServerError(w, http.StatusInternalServerError, "could not read key budget")
		return
	}
	b := ledger.KeyBudget{KeyID: id}
	if err == nil {
		b = existing
	}
	if in.LimitUSD != nil {
		if *in.LimitUSD < 0 {
			writeError(w, http.StatusBadRequest, "limit_usd must not be negative")
			return
		}
		b.LimitUSD = *in.LimitUSD
	}
	if in.DailyLimitUSD != nil {
		if *in.DailyLimitUSD <= 0 {
			writeError(w, http.StatusBadRequest, "daily_limit_usd must be positive")
			return
		}
		b.DailyLimitUSD = in.DailyLimitUSD
	}
	if in.WeeklyLimitUSD != nil {
		if *in.WeeklyLimitUSD <= 0 {
			writeError(w, http.StatusBadRequest, "weekly_limit_usd must be positive")
			return
		}
		b.WeeklyLimitUSD = in.WeeklyLimitUSD
	}
	if in.MonthlyLimitUSD != nil {
		if *in.MonthlyLimitUSD <= 0 {
			writeError(w, http.StatusBadRequest, "monthly_limit_usd must be positive")
			return
		}
		b.MonthlyLimitUSD = in.MonthlyLimitUSD
	}
	if in.WarningThreshold != nil {
		warn := *in.WarningThreshold
		if warn < 0 {
			warn = 0
		}
		if warn > 1 {
			warn = 1
		}
		b.WarningThreshold = warn
	}
	if in.ResetInterval != nil {
		if iv, ok := ledger.NormalizeBudgetResetInterval(*in.ResetInterval); ok {
			b.ResetInterval = iv
		} else {
			writeError(w, http.StatusBadRequest, "unknown reset_interval "+*in.ResetInterval)
			return
		}
	}
	if in.ResetTime != nil {
		if rt, ok := ledger.NormalizeBudgetResetTime(*in.ResetTime); ok {
			b.ResetTime = rt
		} else {
			writeError(w, http.StatusBadRequest, "malformed reset_time "+*in.ResetTime)
			return
		}
	}
	if in.UnpricedPolicy != nil {
		if p, ok := ledger.NormalizeUnpricedPolicy(*in.UnpricedPolicy); ok {
			b.UnpricedPolicy = ledger.UnpricedPolicy(p)
		} else {
			writeError(w, http.StatusBadRequest, "unknown unpriced_policy "+*in.UnpricedPolicy)
			return
		}
	}
	if err := s.ledger.SetKeyBudgetConfig(r.Context(), b); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not set key budget: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key_id": id, "budget": b})
}

// handleKeyBudgetWarn serves PATCH /admin/keys/{id}/budget-warn:
// sets the warning threshold on the key's existing budget row.
func (s *Server) handleKeyBudgetWarn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/budget-warn")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "key budget unavailable: no ledger wired")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	if _, ok := s.cfg.FindGatewayKey(id); !ok {
		writeError(w, http.StatusNotFound, "unknown gateway key "+id)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		WarningThreshold *float64 `json:"warning_threshold"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.WarningThreshold == nil {
		writeError(w, http.StatusBadRequest, "expected {\"warning_threshold\": number}")
		return
	}
	warn := *in.WarningThreshold
	if warn < 0 {
		warn = 0
	}
	if warn > 1 {
		warn = 1
	}
	existing, err := s.ledger.GetKeyBudget(r.Context(), id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeServerError(w, http.StatusInternalServerError, "could not read key budget")
		return
	}
	b := ledger.KeyBudget{KeyID: id, WarningThreshold: warn}
	if err == nil {
		b = existing
		b.WarningThreshold = warn
	}
	if err := s.ledger.SetKeyBudgetConfig(r.Context(), b); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not set key budget warn: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key_id": id, "warning_threshold": warn})
}

// handleKeyBudgetReset serves PATCH /admin/keys/{id}/budget-reset:
// sets the reset interval/time on the key's existing budget row.
func (s *Server) handleKeyBudgetReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/budget-reset")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	if _, ok := s.cfg.FindGatewayKey(id); !ok {
		writeError(w, http.StatusNotFound, "unknown gateway key "+id)
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "key budget unavailable: no ledger wired")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		ResetInterval *string `json:"reset_interval,omitempty"`
		ResetTime     *string `json:"reset_time,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid budget-reset body")
		return
	}
	existing, err := s.ledger.GetKeyBudget(r.Context(), id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeServerError(w, http.StatusInternalServerError, "could not read key budget")
		return
	}
	b := ledger.KeyBudget{KeyID: id}
	if err == nil {
		b = existing
	}
	if in.ResetInterval != nil {
		if iv, ok := ledger.NormalizeBudgetResetInterval(*in.ResetInterval); ok {
			b.ResetInterval = iv
		} else {
			writeError(w, http.StatusBadRequest, "unknown reset_interval "+*in.ResetInterval)
			return
		}
	}
	if in.ResetTime != nil {
		if rt, ok := ledger.NormalizeBudgetResetTime(*in.ResetTime); ok {
			b.ResetTime = rt
		} else {
			writeError(w, http.StatusBadRequest, "malformed reset_time "+*in.ResetTime)
			return
		}
	}
	if err := s.ledger.SetKeyBudgetConfig(r.Context(), b); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not set key budget reset: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key_id": id, "reset_interval": b.ResetInterval, "reset_time": b.ResetTime})
}

// handleKeyLease serves POST /admin/keys/{id}/lease: sets or clears the
// exclusive-lease flag on a gateway key.
func (s *Server) handleKeyLease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := keyIDFromPath(r.URL.Path, "/admin/keys/", "/lease")
	if id == "" {
		writeError(w, http.StatusBadRequest, "key id required")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		Lease *bool `json:"lease"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Lease == nil {
		writeError(w, http.StatusBadRequest, "expected {\"lease\": bool}")
		return
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	for i := range s.cfg.GatewayKeys {
		if s.cfg.GatewayKeys[i].ID == id {
			prev := s.cfg.GatewayKeys[i].Leased
			s.cfg.GatewayKeys[i].Leased = *in.Lease
			if err := s.persistConfig(); err != nil {
				s.cfg.GatewayKeys[i].Leased = prev
				writeError(w, http.StatusInternalServerError, "lease state was not persisted: "+err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "leased": *in.Lease})
			return
		}
	}
	writeError(w, http.StatusNotFound, "key not found: "+id)
}

// registerKeyBudgetLeaseRoutes registers the Lane D1 key budget and lease API.
func (s *Server) registerKeyBudgetLeaseRoutes(mux *http.ServeMux) {
	s.register(mux, "PATCH", "/admin/keys/{id}/budget", s.handleKeyBudget)
	s.register(mux, "PATCH", "/admin/keys/{id}/budget-warn", s.handleKeyBudgetWarn)
	s.register(mux, "PATCH", "/admin/keys/{id}/budget-reset", s.handleKeyBudgetReset)
	s.register(mux, "POST", "/admin/keys/{id}/lease", s.handleKeyLease)
}

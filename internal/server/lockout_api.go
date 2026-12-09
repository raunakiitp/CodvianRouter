// Model-lockout operator API (G7): a dashboard-visible GET list of the
// live model lockouts (triples and quota-family locks alike) and a
// POST re-enable that clears one model's triple and quota-family lock
// against the production engine. Mirrors the breaker-reset pattern in
// resilience_api.go: the engine interfaces are optional, an engine
// without them answers 501 honestly, and router.Engine is NOT such an
// engine — the production answer is real data and a real clear.
package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/router"
)

// handleModelLockouts serves GET /api/model-lockouts: every live
// (unexpired) lockout row from the engine, including quota-family
// locks (their Model field carries the family name). Empty list when
// nothing is locked; 501 when the engine cannot report lockouts.
func (s *Server) handleModelLockouts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rep, ok := s.engine.(lockoutReporter)
	if !ok || rep == nil {
		writeError(w, http.StatusNotImplemented, "model lockouts have no backing: the engine exposes no lockout reporter (interface not implemented)")
		return
	}
	locks := rep.ModelLockouts()
	if locks == nil {
		locks = []router.LockoutStatus{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lockouts": locks, "count": len(locks)})
}

// lockoutReEnableRequest is one POST /api/model-lockouts/re-enable
// body: the provider, the key id and the model whose locks clear.
type lockoutReEnableRequest struct {
	ProviderID string `json:"provider_id"`
	KeyID      string `json:"key_id"`
	Model      string `json:"model"`
}

// lockoutReEnabler is optionally implemented by engines that can
// clear one model's lockout manually (router.Engine implements it
// over ModelLockout.ReEnable).
type lockoutReEnabler interface {
	ReEnableModelLockout(providerID, keyID, model string) bool
}

// Compile-time proof that the production engine backs both endpoints:
// router.Engine reports lockouts and re-enables them for real.
var (
	_ lockoutReporter  = (*router.Engine)(nil)
	_ lockoutReEnabler = (*router.Engine)(nil)
)

// handleModelLockoutReEnable serves POST /api/model-lockouts/re-enable:
// clears the triple lock and the quota-family lock on one model.
// Unknown / not-locked model answers 404 (nothing was cleared); an
// engine without the re-enable interface answers 501.
func (s *Server) handleModelLockoutReEnable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req lockoutReEnableRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid re-enable: expected {\"provider_id\": string, \"key_id\": string, \"model\": string}")
		return
	}
	req.ProviderID = strings.TrimSpace(req.ProviderID)
	req.KeyID = strings.TrimSpace(req.KeyID)
	req.Model = strings.TrimSpace(req.Model)
	if req.ProviderID == "" || req.Model == "" {
		writeError(w, http.StatusBadRequest, "re-enable needs provider_id and model (key_id optional for provider-wide keys)")
		return
	}
	enabler, ok := s.engine.(lockoutReEnabler)
	if !ok || enabler == nil {
		writeError(w, http.StatusNotImplemented, "model-lockout re-enable has no backing: the engine exposes no re-enable method (interface not implemented)")
		return
	}
	if !enabler.ReEnableModelLockout(req.ProviderID, req.KeyID, req.Model) {
		writeError(w, http.StatusNotFound, "no live lockout for that provider/key/model")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"re_enabled": true, "provider_id": req.ProviderID, "key_id": req.KeyID, "model": req.Model})
}

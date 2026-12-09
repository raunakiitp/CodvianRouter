// Terminal-credential operator API (Lane G8): a dashboard-visible GET
// list of the persistent terminal credential states (dead keys:
// banned / expired / credits_exhausted) and a POST clear that removes
// one credential's state — or every credential's state — against the
// production engine.
//
// This mirrors the model-lockout API (lockout_api.go) and the
// breaker-reset pattern (resilience_api.go): the engine interfaces are
// optional, an engine without them answers 501 honestly, and
// router.Engine is NOT such an engine — the production answer is real
// data and a real clear.
//
// Operator auth: both routes are TierManagement + admin scope (see the
// guard table in guard.go), so a caller can only list or clear with a
// management gateway key — the same bar as the breaker reset and the
// model-lockout re-enable.
package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/router"
)

// terminalStateReporter is optionally implemented by engines that can
// report persistent terminal credential states.
type terminalStateReporter interface {
	TerminalCredentialStates() []router.CredentialTerminalState
}

// terminalStateClearer is optionally implemented by engines that can
// clear a terminal credential state (one credential, one provider's
// keys, or all). router.Engine implements every method.
type terminalStateClearer interface {
	ClearTerminalCredential(providerID, keyID string) bool
	ClearTerminalCredentialsForProvider(providerID string) int
	ClearAllTerminalCredentials() int
}

// Compile-time proof that the production engine backs both endpoints:
// router.Engine reports terminal credentials and clears them for real.
var (
	_ terminalStateReporter = (*router.Engine)(nil)
	_ terminalStateClearer  = (*router.Engine)(nil)
)

// handleTerminalCredentials serves GET /api/terminal-credentials: every
// live terminal credential state, in (provider, key) order. Empty list
// when no credential is dead; 501 when the engine cannot report them.
func (s *Server) handleTerminalCredentials(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rep, ok := s.engine.(terminalStateReporter)
	if !ok || rep == nil {
		writeError(w, http.StatusNotImplemented, "terminal credential states have no backing: the engine exposes no reporter (interface not implemented)")
		return
	}
	states := rep.TerminalCredentialStates()
	if states == nil {
		states = []router.CredentialTerminalState{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"terminal_credentials": states, "count": len(states)})
}

// terminalStateClearRequest is one POST /api/terminal-credentials/clear
// body. Either {ProviderID (+KeyID)} clears that credential (an empty
// KeyID clears every terminal state on that provider's keys), or
// {All: true} clears every terminal credential state.
type terminalStateClearRequest struct {
	ProviderID string `json:"provider_id"`
	KeyID      string `json:"key_id"`
	All        bool   `json:"all"`
}

// handleTerminalCredentialClear serves POST /api/terminal-credentials/clear.
// A specific credential is 404 when nothing is terminal for it; a
// provider-wide clear that removes nothing is also 404; {"all": true}
// always answers 200 with the number cleared. An engine without the
// clear interface answers 501.
func (s *Server) handleTerminalCredentialClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req terminalStateClearRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid terminal clear: expected {\"provider_id\": string, \"key_id\": string} or {\"all\": true}")
		return
	}
	req.ProviderID = strings.TrimSpace(req.ProviderID)
	req.KeyID = strings.TrimSpace(req.KeyID)
	if !req.All && req.ProviderID == "" {
		writeError(w, http.StatusBadRequest, "terminal clear needs provider_id (+key_id) or {\"all\": true}")
		return
	}
	clearer, ok := s.engine.(terminalStateClearer)
	if !ok || clearer == nil {
		writeError(w, http.StatusNotImplemented, "terminal credential clear has no backing: the engine exposes no clear method (interface not implemented)")
		return
	}
	if req.All {
		n := clearer.ClearAllTerminalCredentials()
		writeJSON(w, http.StatusOK, map[string]any{"cleared": n, "all": true})
		return
	}
	if req.KeyID != "" {
		if !clearer.ClearTerminalCredential(req.ProviderID, req.KeyID) {
			writeError(w, http.StatusNotFound, "no terminal credential state for that provider/key")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"cleared": 1, "provider_id": req.ProviderID, "key_id": req.KeyID})
		return
	}
	n := clearer.ClearTerminalCredentialsForProvider(req.ProviderID)
	if n == 0 {
		writeError(w, http.StatusNotFound, "no terminal credential states for that provider")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": n, "provider_id": req.ProviderID})
}

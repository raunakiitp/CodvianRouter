// Management-tokens management API (Lane D1): GET/POST /admin/management-tokens
// and GET/DELETE /admin/management-tokens/{id}.
// Management tokens are named, revocable tokens that authenticate against
// the management tier. The raw token is returned exactly once at issue time.
// Stored durably in the ledger (internal/ledger/managementtoken.go).
// Auth is NOT checked here: the guard table enforces management auth.
// Proposed tier: GET = Tier 3 MANAGEMENT (admin scope), POST/DELETE = Tier 2 ALWAYS_PROTECTED (admin scope).
package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// defaultMTBudgetUSD is the default rolling 5-hour spend cap for management
// tokens on data-plane routes. Management tokens are primarily for admin
// access; if they are used on data-plane (chat, embeddings, etc.) they must
// be spend-capped. The default is conservative ($10 / 5h) and can be
// overridden via POST /dashboard/key-budgets for the "mt:<id>" key ID.
const defaultMTBudgetUSD = 10.0

// handleAPIManagementTokens serves GET /admin/management-tokens (list, 200)
// and POST /admin/management-tokens (create, 201).
func (s *Server) handleAPIManagementTokens(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "management tokens unavailable: no ledger wired")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleAPIManagementTokensList(w, r)
	case http.MethodPost:
		s.handleAPIManagementTokensCreate(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAPIManagementTokensList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tokens, err := s.ledger.ListManagementTokens(ctx)
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not list management tokens")
		return
	}
	out := make([]managementTokenView, 0, len(tokens))
	for _, tok := range tokens {
		out = append(out, managementTokenView{
			ID:        tok.ID,
			Name:      tok.Name,
			Scopes:    tok.Scopes,
			CreatedAt: tok.CreatedAt,
			LastUsed:  tok.LastUsed,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (s *Server) handleAPIManagementTokensCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid management token: expected {\"name\": string, \"scopes\": [string]}")
		return
	}
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	// Generate a raw token: 32 random bytes, hex-encoded.
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not generate management token")
		return
	}
	rawToken := hex.EncodeToString(raw)
	tokID, err := newAPIID("mt-")
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not generate token id")
		return
	}
	tok := ledger.ManagementToken{
		ID:        tokID,
		Name:      in.Name,
		TokenHash: ledger.HashToken(rawToken),
		Scopes:    in.Scopes,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.ledger.SetManagementToken(r.Context(), tok); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not save management token")
		return
	}
	// Create a default spend budget for this management token so it is
	// capped on data-plane routes (chat, embeddings, images, etc.). The
	// budget key is "mt:" + token ID, matching the KeyID assigned in
	// resolvePrincipal. This default can be overridden via the key-budgets
	// API using that key ID.
	mtBudgetKey := "mt:" + tokID
	if err := s.ledger.SetKeyBudgetConfig(r.Context(), ledger.KeyBudget{
		KeyID:          mtBudgetKey,
		LimitUSD:       defaultMTBudgetUSD,
		UnpricedPolicy: ledger.UnpricedFailClosed,
	}); err != nil {
		// Non-fatal: log but don't fail the token creation. The token
		// will be uncapped on data-plane (same as before this fix) but
		// the admin can set a budget manually.
		s.logger.Printf("management token: failed to create default budget for %s: %v", mtBudgetKey, err)
	}
	// Return the raw token exactly once.
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         tok.ID,
		"name":       tok.Name,
		"token":      rawToken,
		"scopes":     tok.Scopes,
		"created_at": tok.CreatedAt,
		"warning":    "store this token — it is shown only once",
	})
}

// handleAPIManagementToken serves GET /admin/management-tokens/{id} (200)
// and DELETE /admin/management-tokens/{id} (200).
func (s *Server) handleAPIManagementToken(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "management tokens unavailable: no ledger wired")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "management token id is required")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleAPIManagementTokenGet(w, r, id)
	case http.MethodDelete:
		s.handleAPIManagementTokenDelete(w, r, id)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAPIManagementTokenGet(w http.ResponseWriter, r *http.Request, id string) {
	tok, err := s.ledger.GetManagementToken(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown management token "+id)
		return
	}
	writeJSON(w, http.StatusOK, managementTokenView{
		ID:        tok.ID,
		Name:      tok.Name,
		Scopes:    tok.Scopes,
		CreatedAt: tok.CreatedAt,
		LastUsed:  tok.LastUsed,
	})
}

func (s *Server) handleAPIManagementTokenDelete(w http.ResponseWriter, r *http.Request, id string) {
	if err := s.ledger.DeleteManagementToken(r.Context(), id); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not delete management token")
		return
	}
	// Also delete the associated budget row (key ID is "mt:" + token ID)
	mtBudgetKey := "mt:" + id
	_ = s.ledger.DeleteKeyBudget(r.Context(), mtBudgetKey)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// registerManagementTokenRoutes wires the Lane D1 management-tokens API.
func (s *Server) registerManagementTokenRoutes(mux *http.ServeMux) {
	s.register(mux, "GET", "/admin/management-tokens", s.handleAPIManagementTokens)
	s.register(mux, "POST", "/admin/management-tokens", s.handleAPIManagementTokens)
	s.register(mux, "GET", "/admin/management-tokens/{id}", s.handleAPIManagementToken)
	s.register(mux, "DELETE", "/admin/management-tokens/{id}", s.handleAPIManagementToken)
}

type managementTokenView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used,omitempty"`
}

// Management-tokens management API (Lane D1): GET/POST /admin/management-tokens
// and GET/DELETE /admin/management-tokens/{id}.
// Management tokens are named, revocable tokens that authenticate against
// the management tier. The raw token is returned exactly once at issue time.
// Stored durably in the ledger (internal/ledger/managementtoken.go).
// Auth is NOT checked here: the guard table enforces management auth.
// Proposed tier: GET = Tier 3 MANAGEMENT (admin scope), POST/DELETE = Tier 2 ALWAYS_PROTECTED (admin scope).
package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// ensureManagementTokenBudget makes sure the token's default spend
// budget row ("mt:<id>", $10/5h, unpriced fail-closed) exists. An
// existing row — including an operator override — is left exactly
// as it is. A missing row is written; any other read or write
// failure is returned so callers can fail closed instead of letting
// the token run uncapped on data-plane routes.
func (s *Server) ensureManagementTokenBudget(ctx context.Context, tokID string) error {
	if s.ledger == nil {
		return errors.New("management token budget: no ledger wired")
	}
	key := "mt:" + tokID
	if _, err := s.ledger.GetKeyBudget(ctx, key); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return s.ledger.SetKeyBudgetConfig(ctx, ledger.KeyBudget{
		KeyID:          key,
		LimitUSD:       defaultMTBudgetUSD,
		UnpricedPolicy: ledger.UnpricedFailClosed,
	})
}

// backfillManagementTokenBudgets caps every management token that
// has no budget row yet — tokens issued before the default-budget
// write existed. It runs once when the server is built; the lazy
// ensure on authenticated use (resolvePrincipal) covers a row that
// goes missing later. Failures are logged, never silently waived:
// the lazy ensure still fails closed for that token.
func (s *Server) backfillManagementTokenBudgets(ctx context.Context) {
	if s.ledger == nil {
		return
	}
	tokens, err := s.ledger.ListManagementTokens(ctx)
	if err != nil {
		s.logger.Printf("management token budget backfill: list failed: %v", err)
		return
	}
	for _, tok := range tokens {
		if err := s.ensureManagementTokenBudget(ctx, tok.ID); err != nil {
			s.logger.Printf("management token budget backfill: %s: %v", tok.ID, err)
		}
	}
}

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
	// Write the default spend budget BEFORE the token row, and fail
	// closed: a management token must never be issued uncapped on
	// data-plane routes (chat, embeddings, images, etc.). The budget
	// key is "mt:" + token ID, matching the KeyID assigned in
	// resolvePrincipal; the default can be overridden afterwards via
	// the key-budgets API using that key ID.
	if err := s.ledger.SetKeyBudgetConfig(r.Context(), ledger.KeyBudget{
		KeyID:          "mt:" + tokID,
		LimitUSD:       defaultMTBudgetUSD,
		UnpricedPolicy: ledger.UnpricedFailClosed,
	}); err != nil {
		s.logger.Printf("management token: refused to issue uncapped token: budget write failed: %v", err)
		writeServerError(w, http.StatusInternalServerError, "could not create management token budget")
		return
	}
	if err := s.ledger.SetManagementToken(r.Context(), tok); err != nil {
		// The token was not issued; drop its budget row so no orphan
		// cap outlives a token that does not exist.
		_ = s.ledger.DeleteKeyBudget(r.Context(), "mt:"+tokID)
		writeServerError(w, http.StatusInternalServerError, "could not save management token")
		return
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

// Package server implements the OpenAI-compatible HTTP gateway for Codvian Router.
//
// G41 (lane C3): recorded-traffic router-decision replay operator surface.
//
// GET /admin/traffic, GET /admin/traffic/{id} and POST /admin/traffic/replay
// give an operator a live view of the recorded-traffic ledger and a way to
// re-route a recorded row through this server's own engine. The rows hold
// redacted, size-bounded request bodies, so no verbatim secret is served
// here either. Replay never dials a provider this server was not configured
// with: it re-uses this server's engine and its wired clients, so the
// replayed decision is a genuine router decision. All three routes require
// gateway-key auth with the admin scope, and answer 503 when no ledger is
// configured (there is nothing to list or replay without one).
package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// trafficReplayRequest is one POST /admin/traffic/replay body: the id of
// the recorded row to re-route through the engine.
type trafficReplayRequest struct {
	ID int64 `json:"id"`
}

// handleTrafficList serves GET /admin/traffic: the recorded traffic rows,
// oldest first, paginated by ?afterID and capped by ?limit (default 50,
// max 500). Gateway-key auth with the admin scope is enforced by the
// guard table; this handler only runs for authenticated, in-scope calls.
func (s *Server) handleTrafficList(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "traffic recording is not configured: no ledger")
		return
	}
	afterID, _ := strconv.ParseInt(r.URL.Query().Get("afterID"), 10, 64)
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 500 {
				n = 500
			}
			limit = n
		}
	}
	rows, err := s.ledger.TrafficList(r.Context(), afterID, limit)
	if err != nil {
		s.logger.Printf("traffic: list failed: %v", err)
		writeError(w, http.StatusInternalServerError, "could not list traffic")
		return
	}
	var lastID int64
	if len(rows) > 0 {
		lastID = rows[len(rows)-1].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rows":    rows,
		"afterID": lastID,
		"count":   len(rows),
	})
}

// handleTrafficGet serves GET /admin/traffic/{id}: one recorded traffic
// row by id. 404 when the row is unknown. Gateway-key auth with the admin
// scope is enforced by the guard table; the id is parsed from the path
// (the stdlib mux has no path-value accessor, so we trim the prefix).
func (s *Server) handleTrafficGet(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "traffic recording is not configured: no ledger")
		return
	}
	idStr := strings.TrimPrefix(r.URL.Path, "/admin/traffic/")
	if idStr == r.URL.Path || idStr == "" {
		writeError(w, http.StatusBadRequest, "missing traffic row id")
		return
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid traffic row id")
		return
	}
	row, err := s.ledger.TrafficGet(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "traffic row not found")
			return
		}
		s.logger.Printf("traffic: get row %d failed: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not read traffic row")
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// handleTrafficReplay serves POST /admin/traffic/replay: re-routes one
// recorded traffic row through this server's engine and returns the
// replayed router decision plus a human-readable diff against the
// recorded one. An empty diff means the router would serve the same
// decision now. Body: {"id": 123}. Gateway-key auth with the admin
// scope is enforced by the guard table.
func (s *Server) handleTrafficReplay(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "traffic recording is not configured: no ledger")
		return
	}
	var req trafficReplayRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAdminJSONBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	rt, err := s.ledger.TrafficGet(r.Context(), req.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "traffic row not found")
			return
		}
		s.logger.Printf("traffic: get row %d failed: %v", req.ID, err)
		writeError(w, http.StatusInternalServerError, "could not read traffic row")
		return
	}
	replayed, diff, err := s.ReplayTraffic(r.Context(), rt)
	if err != nil {
		s.logger.Printf("traffic: replay of row %d failed: %v", req.ID, err)
		writeError(w, http.StatusInternalServerError, "could not replay traffic row")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"decision": replayed,
		"diff":     diff,
	})
}

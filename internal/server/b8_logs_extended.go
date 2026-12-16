// Package server — B8 extended logs API.
//
// Implements:
//   - Proxy logs tab         GET /api/logs/proxy           (B8-22)
//   - Console output view    GET /api/logs/console         (B8-23)
//   - Activity feed          GET /api/logs/activity        (B8-25)
//   - Conversations view     GET /api/logs/conversations   (B8-26)
//   - Compression log        GET /api/logs/compression     (B8-27)
//   - Audit log (B8 ring)    GET /api/logs/audit           (B8-28)
//     (distinct from GET /dashboard/audit which uses audit.go)
//   - Log export (JSON)      GET /api/logs/export?format=json (B8-126)
//   - Log export destinations GET/POST /api/logs/destinations (B8-127)
//   - Visual request timeline GET /api/logs/timeline/{id}  (B8-24)

package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// ---------------------------------------------------------------------------
// In-memory management-action audit ring buffer (B8-28)
// — This is distinct from the dashboard/audit endpoint in audit.go which reads
//   route-guard denials and MCP events. This ring stores management actions
//   (key created/disabled/revoked, settings changed, etc.) written by the
//   B8 handlers in this file and b8_key_extended.go.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// In-memory console output ring buffer (B8-23)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Proxy logs (B8-22): upstream/downstream proxy request log
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Activity feed (B8-25)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Conversations view (B8-26)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Compression log (B8-27)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Visual request timeline (B8-24)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Log export (JSON format) (B8-126)
// ---------------------------------------------------------------------------

// handleLogExportJSON serves GET /api/logs/export — exports request logs as JSON.
func (s *Server) handleLogExportJSON(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	format := r.URL.Query().Get("format")
	if format != "json" && format != "" {
		writeError(w, http.StatusBadRequest, "this endpoint only serves format=json")
		return
	}
	limit := parseIntQuery(r, "limit", 1000, 50000)
	rows := []map[string]any{}
	if s.ledger != nil {
		ctx := r.Context()
		if events, err := s.ledger.RecentEvents(ctx, limit, ""); err == nil {
			for _, e := range events {
				rows = append(rows, map[string]any{
					"id":                e.ID,
					"timestamp":         e.TS,
					"model":             e.Model,
					"provider":          e.Provider,
					"prompt_tokens":     e.PromptTokens,
					"completion_tokens": e.CompletionTokens,
					"cost_usd":          e.CostUSD,
					"duration_ms":       e.LatencyMS,
					"ok":                e.OK,
				})
			}
		}
	}
	resp := map[string]any{
		"exported_at": time.Now(),
		"count":       len(rows),
		"entries":     rows,
	}
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(resp); err != nil {
		writeServerError(w, http.StatusInternalServerError, "failed to encode response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="codvian-logs.json"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// ---------------------------------------------------------------------------
// Log export destinations (B8-127)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// parseIntQuery returns a query parameter as an int clamped to [1, max].
func parseIntQuery(r *http.Request, key string, defaultVal, max int) int {
	if s := r.URL.Query().Get(key); s != "" {
		var n int
		if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n > 0 && n <= max {
			return n
		}
	}
	return defaultVal
}

// registerB8LogsRoutes registers all B8 log endpoints.
func (s *Server) registerB8LogsRoutes(mux *http.ServeMux) {
	// Log export JSON (B8-126): ledger-backed.
	s.register(mux, "GET", "/api/logs/export", s.handleLogExportJSON)

	// Console output (B8-23): real when a capture ring is attached, honest
	// captured:false otherwise.
	s.register(mux, "GET", "/api/logs/console", s.handleLogsConsole)

	// Visual request timeline (B8-24): honest 404, timelines are not recorded.
	s.register(mux, "GET", "/api/logs/timeline/{id}", s.handleLogsTimeline)

	// Proxy, activity, conversations, compression and audit feeds never
	// recorded anything — they answer 501 feature_unavailable via
	// registerUnavailable, never an invented 200-empty.

	// Log export destinations (Lane D1): GET/POST /api/logs/destinations
	// and GET/PATCH/DELETE /api/logs/destinations/{id}.
	s.registerLogsRoutes(mux)
}

// ---------------------------------------------------------------------------
// GET /api/logs/console — the server's stderr console stream, captured
// into the API log ring (same ring GET /api/logs serves).
// ---------------------------------------------------------------------------

func (s *Server) handleLogsConsole(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ring := s.apiLogRingOf()
	if ring == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"captured": false,
			"lines":    []any{},
			"note":     "no log capture ring attached; the server's stderr console stream is not being captured",
		})
		return
	}
	entries := ring.lines()
	out := make([]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, map[string]any{"at": e.At, "line": e.Line})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"captured": true,
		"lines":    out,
		"total":    len(out),
		"note":     "captured server console lines (redacted), newest first",
	})
}

// ---------------------------------------------------------------------------
// GET /api/logs/timeline/{id} — per-request step timelines are not recorded.
// ---------------------------------------------------------------------------

func (s *Server) handleLogsTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/logs/timeline/")
	id = strings.TrimSpace(id)
	if id == "" {
		writeError(w, http.StatusBadRequest, "timeline id is required")
		return
	}
	writeError(w, http.StatusNotFound, "no timeline recorded for request "+id)
}

// ---------------------------------------------------------------------------
// Log export destinations (CRUD).
// ---------------------------------------------------------------------------

// logExportDestination is one configured log export destination.
type logExportDestination struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Secret    string   `json:"secret,omitempty"`
	Scopes    []string `json:"scopes"`
	CreatedAt string   `json:"created_at"`
}

// handleLogsDestinations serves GET /api/logs/destinations (list)
// and POST /api/logs/destinations (create).
func (s *Server) handleLogsDestinations(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "log export destinations unavailable: no ledger wired")
		return
	}
	switch r.Method {
	case http.MethodGet:
		dests, err := s.ledger.ListLogExportDestinations(r.Context())
		if err != nil {
			writeServerError(w, http.StatusInternalServerError, "could not list log export destinations")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"destinations": dests})
	case http.MethodPost:
		s.handleLogsDestinationsCreate(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleLogsDestinationsCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		Name   string   `json:"name"`
		URL    string   `json:"url"`
		Secret string   `json:"secret,omitempty"`
		Scopes []string `json:"scopes,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid destination: expected {\"name\": string, \"url\": string, \"secret\": string, \"scopes\": [string]}")
		return
	}
	if in.Name == "" || in.URL == "" {
		writeError(w, http.StatusBadRequest, "name and url are required")
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "log export destinations unavailable: no ledger wired")
		return
	}
	id := newShortID()
	d := ledger.LogExportDestination{
		ID:        id,
		Name:      in.Name,
		URL:       in.URL,
		Secret:    in.Secret,
		Scopes:    in.Scopes,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.ledger.SetLogExportDestination(r.Context(), d); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not save log export destination")
		return
	}
	// Return the raw secret exactly once.
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         d.ID,
		"name":       d.Name,
		"url":        d.URL,
		"scopes":     d.Scopes,
		"created_at": d.CreatedAt,
		"secret":     in.Secret,
	})
}

// handleLogsDestinationByID serves GET /api/logs/destinations/{id}
// (200), PATCH /api/logs/destinations/{id} (200) and DELETE
// /api/logs/destinations/{id} (200).
func (s *Server) handleLogsDestinationByID(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "log export destinations unavailable: no ledger wired")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/logs/destinations/")
	id = strings.TrimSpace(id)
	if id == "" {
		writeError(w, http.StatusBadRequest, "destination id is required")
		return
	}
	switch r.Method {
	case http.MethodGet:
		d, err := s.ledger.GetLogExportDestination(r.Context(), id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "destination not found: "+id)
				return
			}
			writeServerError(w, http.StatusInternalServerError, "could not read log export destination")
			return
		}
		// The raw secret is never returned.
		writeJSON(w, http.StatusOK, map[string]any{
			"id":         d.ID,
			"name":       d.Name,
			"url":        d.URL,
			"scopes":     d.Scopes,
			"created_at": d.CreatedAt,
		})
	case http.MethodPatch:
		s.handleLogsDestinationPatch(w, r, id)
	case http.MethodDelete:
		if err := s.ledger.DeleteLogExportDestination(r.Context(), id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "destination not found: "+id)
				return
			}
			writeServerError(w, http.StatusInternalServerError, "could not delete log export destination")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleLogsDestinationPatch(w http.ResponseWriter, r *http.Request, id string) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		Name   *string  `json:"name,omitempty"`
		URL    *string  `json:"url,omitempty"`
		Secret *string  `json:"secret,omitempty"`
		Scopes []string `json:"scopes,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid destination patch")
		return
	}
	d, err := s.ledger.GetLogExportDestination(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "destination not found: "+id)
			return
		}
		writeServerError(w, http.StatusInternalServerError, "could not read log export destination")
		return
	}
	if in.Name != nil {
		d.Name = *in.Name
	}
	if in.URL != nil {
		d.URL = *in.URL
	}
	if in.Secret != nil {
		d.Secret = *in.Secret
	}
	if in.Scopes != nil {
		d.Scopes = in.Scopes
	}
	if err := s.ledger.SetLogExportDestination(r.Context(), d); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not update log export destination")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         d.ID,
		"name":       d.Name,
		"url":        d.URL,
		"scopes":     d.Scopes,
		"created_at": d.CreatedAt,
	})
}

// registerLogsRoutes wires the Lane D1 logs API.
func (s *Server) registerLogsRoutes(mux *http.ServeMux) {
	s.register(mux, "GET", "/api/logs/destinations", s.handleLogsDestinations)
	s.register(mux, "POST", "/api/logs/destinations", s.handleLogsDestinations)
	s.register(mux, "GET", "/api/logs/destinations/{id}", s.handleLogsDestinationByID)
	s.register(mux, "PATCH", "/api/logs/destinations/{id}", s.handleLogsDestinationByID)
	s.register(mux, "DELETE", "/api/logs/destinations/{id}", s.handleLogsDestinationByID)
}

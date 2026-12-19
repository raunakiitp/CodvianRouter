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
	"strconv"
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

	// Visual request timeline (B8-24): built only from the recorded
	// usage-event row for the id; unknown ids answer 404.
	s.register(mux, "GET", "/api/logs/timeline/{id}", s.handleLogsTimeline)

	// Proxy, activity, conversations, compression and audit feeds:
	// each serves only genuinely recorded data (ledger usage events,
	// the agent-session rollup, the durable audit store) and answers
	// recorded:false with an empty list when its source is not wired.
	s.register(mux, "GET", "/api/logs/proxy", s.handleLogsProxy)
	s.register(mux, "GET", "/api/logs/activity", s.handleLogsActivity)
	s.register(mux, "GET", "/api/logs/conversations", s.handleLogsConversations)
	s.register(mux, "GET", "/api/logs/compression", s.handleLogsCompression)
	s.register(mux, "GET", "/api/logs/audit", s.handleLogsAudit)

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
// Recorded log feeds (proxy / activity / conversations / compression /
// audit) and the per-request timeline. Every row served here comes
// from data the router actually records: ledger usage events (one
// row per upstream attempt, including the per-attempt compression
// record), the agent-session rollup (conversation counts, never
// content), and the durable audit store. When a feed's source is
// not wired the answer is recorded:false with an empty list — never
// invented rows, never a bare 501 for a feed that does record.
// ---------------------------------------------------------------------------

// writeLogFeed writes the shared feed envelope: whether the source
// is recording, the entries (newest first), their count, and a note
// naming the recorded source so a reader can tell real rows from an
// unwired feed.
func writeLogFeed(w http.ResponseWriter, recorded bool, entries []map[string]any, note string) {
	if entries == nil {
		entries = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recorded": recorded,
		"entries":  entries,
		"total":    len(entries),
		"note":     note,
	})
}

// recentLogEvents is the shared ledger read for the event-backed
// feeds. ok=false means no ledger is wired (feed not recording).
func (s *Server) recentLogEvents(w http.ResponseWriter, r *http.Request) ([]ledger.UsageEvent, bool) {
	if s.ledger == nil {
		return nil, false
	}
	events, err := s.ledger.RecentEvents(r.Context(), parseIntQuery(r, "limit", 100, 500), ledger.LogAll)
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read recorded log events")
		return nil, false
	}
	return events, true
}

// handleLogsProxy serves GET /api/logs/proxy: the upstream proxy
// attempt log — one entry per recorded provider attempt.
func (s *Server) handleLogsProxy(w http.ResponseWriter, r *http.Request) {
	events, ok := s.recentLogEvents(w, r)
	if !ok {
		if s.ledger == nil {
			writeLogFeed(w, false, nil, "no ledger wired; proxy attempts are not being recorded")
		}
		return
	}
	entries := make([]map[string]any, 0, len(events))
	for _, e := range events {
		entries = append(entries, map[string]any{
			"id": e.ID, "at": e.TS, "provider": e.Provider, "model": e.Model,
			"endpoint": e.Endpoint, "ok": e.OK, "cancelled": e.Cancelled,
			"latency_ms": e.LatencyMS, "prompt_tokens": e.PromptTokens,
			"completion_tokens": e.CompletionTokens, "cost_usd": e.CostUSD,
			"gateway_key_id": e.GatewayKeyID,
		})
	}
	writeLogFeed(w, true, entries, "recorded upstream proxy attempts from the ledger, newest first")
}

// handleLogsActivity serves GET /api/logs/activity: recent recorded
// request activity with its key/session attribution.
func (s *Server) handleLogsActivity(w http.ResponseWriter, r *http.Request) {
	events, ok := s.recentLogEvents(w, r)
	if !ok {
		if s.ledger == nil {
			writeLogFeed(w, false, nil, "no ledger wired; request activity is not being recorded")
		}
		return
	}
	entries := make([]map[string]any, 0, len(events))
	for _, e := range events {
		entries = append(entries, map[string]any{
			"id": e.ID, "at": e.TS, "gateway_key_id": e.GatewayKeyID,
			"session_id": e.SessionID, "project_id": e.ProjectID, "client_id": e.ClientID,
			"provider": e.Provider, "model": e.Model, "endpoint": e.Endpoint,
			"ok": e.OK, "total_tokens": e.TotalTokens, "cost_usd": e.CostUSD,
		})
	}
	writeLogFeed(w, true, entries, "recorded request activity from the ledger, newest first")
}

// handleLogsCompression serves GET /api/logs/compression: the
// per-request compression record (prompt size before compression
// and tokens saved) for attempts where compression actually ran.
func (s *Server) handleLogsCompression(w http.ResponseWriter, r *http.Request) {
	events, ok := s.recentLogEvents(w, r)
	if !ok {
		if s.ledger == nil {
			writeLogFeed(w, false, nil, "no ledger wired; compression records are not being kept")
		}
		return
	}
	entries := make([]map[string]any, 0, len(events))
	for _, e := range events {
		if e.PromptBeforeCompressionTokens == 0 && e.CompressionSavedTokens == 0 {
			continue
		}
		entries = append(entries, map[string]any{
			"id": e.ID, "at": e.TS, "provider": e.Provider, "model": e.Model,
			"prompt_before_compression_tokens": e.PromptBeforeCompressionTokens,
			"compression_saved_tokens":         e.CompressionSavedTokens,
			"prompt_tokens_sent":               e.PromptTokens,
			"cache_tokens_saved":               e.CacheTokensSaved,
		})
	}
	writeLogFeed(w, true, entries, "recorded per-request compression records from the ledger (local token estimates), newest first; attempts without compression are omitted")
}

// handleLogsConversations serves GET /api/logs/conversations: the
// recorded conversation (agent-session) rollup. Counts and cost
// only — message transcripts are not recorded anywhere, and the
// note says so instead of implying content exists.
func (s *Server) handleLogsConversations(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeLogFeed(w, false, nil, "no ledger wired; conversations are not being recorded")
		return
	}
	sessions, err := s.ledger.AllAgentSessions(r.Context(), parseIntQuery(r, "limit", 100, 1000))
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read recorded conversations")
		return
	}
	entries := make([]map[string]any, 0, len(sessions))
	for _, sess := range sessions {
		entries = append(entries, map[string]any{
			"id": sess.ID, "client_session_id": sess.ClientSessionID,
			"client_id": sess.ClientID, "project_id": sess.ProjectID,
			"model": sess.Model, "provider": sess.Provider,
			"requests": sess.Requests, "errors": sess.Errors,
			"input_tokens": sess.InputTokens, "output_tokens": sess.OutputTokens,
			"total_tokens": sess.TotalTokens, "cost_usd": sess.CostUSD,
			"created_at": sess.CreatedAt, "last_seen": sess.LastSeen,
		})
	}
	writeLogFeed(w, true, entries, "recorded conversation sessions from the ledger rollup, most recently active first; counts and cost only — message transcripts are not recorded")
}

// handleLogsAudit serves GET /api/logs/audit: the durable,
// hash-chained request audit events. With no audit store wired the
// feed honestly reports recorded:false.
func (s *Server) handleLogsAudit(w http.ResponseWriter, r *http.Request) {
	s.auditMu.Lock()
	store := s.auditStore
	s.auditMu.Unlock()
	if store == nil {
		writeLogFeed(w, false, nil, "no audit store wired; audit events are not being recorded (see WithAuditStore)")
		return
	}
	events, total, err := store.List(parseIntQuery(r, "limit", 100, 500), parseIntQuery(r, "offset", 0, 100000))
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read recorded audit events")
		return
	}
	entries := make([]map[string]any, 0, len(events))
	for _, e := range events {
		entries = append(entries, map[string]any{
			"at": time.UnixMilli(e.TS).UTC(), "correlation_id": e.CorrelationID,
			"method": e.Method, "path": e.Path, "status_code": e.StatusCode,
			"latency_ms": e.LatencyMs, "failure_class": e.FailureClass,
			"actor_type": e.ActorType, "key_id_hash": e.KeyIDHash,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recorded": true,
		"entries":  entries,
		"total":    total,
		"note":     "recorded audit events from the durable hash-chained audit store, newest first",
	})
}

// ---------------------------------------------------------------------------
// GET /api/logs/timeline/{id} — the recorded timeline of one usage
// event (id = ledger usage-event id, as listed by the proxy and
// activity feeds). Steps are derived only from fields recorded on
// that row: attempt start (recorded time minus recorded latency),
// the compression record when present, the provider attempt, and
// its recorded outcome. An unknown id answers 404.
// ---------------------------------------------------------------------------

func (s *Server) handleLogsTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/logs/timeline/"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "timeline id is required")
		return
	}
	eventID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || eventID <= 0 {
		writeError(w, http.StatusNotFound, "no timeline recorded for request "+id)
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusNotFound, "no timeline recorded for request "+id)
		return
	}
	e, err := s.ledger.UsageEventByID(r.Context(), eventID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no timeline recorded for request "+id)
		return
	}
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read recorded timeline")
		return
	}
	started := e.TS.Add(-time.Duration(e.LatencyMS) * time.Millisecond)
	steps := []map[string]any{
		{"step": "attempt_started", "at": started, "endpoint": e.Endpoint, "gateway_key_id": e.GatewayKeyID},
	}
	if e.PromptBeforeCompressionTokens > 0 || e.CompressionSavedTokens > 0 {
		steps = append(steps, map[string]any{
			"step": "compression_applied", "at": started,
			"prompt_before_compression_tokens": e.PromptBeforeCompressionTokens,
			"compression_saved_tokens":         e.CompressionSavedTokens,
		})
	}
	steps = append(steps, map[string]any{
		"step": "provider_attempt", "at": started,
		"provider": e.Provider, "model": e.Model,
	})
	outcome := "attempt_completed"
	if e.Cancelled {
		outcome = "attempt_cancelled"
	} else if !e.OK {
		outcome = "attempt_failed"
	}
	steps = append(steps, map[string]any{
		"step": outcome, "at": e.TS, "latency_ms": e.LatencyMS,
		"prompt_tokens": e.PromptTokens, "completion_tokens": e.CompletionTokens,
		"total_tokens": e.TotalTokens, "cost_usd": e.CostUSD,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"id":    e.ID,
		"steps": steps,
		"note":  "timeline built only from fields recorded on the ledger usage-event row",
	})
}

// ---------------------------------------------------------------------------
// Log export destinations (CRUD).
// ---------------------------------------------------------------------------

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

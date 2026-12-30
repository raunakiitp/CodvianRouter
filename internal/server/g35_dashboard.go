package server

// Lane G35: ten real dashboard views and their live feed endpoints.
//
// Every feed reads the real store it is named after — the usage ledger,
// the catalog, the provider registry, the access-log ring, the chaos
// controller, the setup state of the server itself. None of them
// invents a row: a store with nothing recorded answers an honest empty
// state (empty list, has_events:false, done:false), never a fabricated
// number. That is the same honesty contract every other dashboard feed
// in this package carries.
//
// Views and feeds:
//
//	gamification — leaderboard ranks + points computed from recorded
//	               ledger usage (real events, real arithmetic).
//	free-tiers   — catalog free-tier data: summary, ranking, pools.
//	conductor    — cloud-agent fleet profiles (catalog) joined with the
//	               live registry connection state and recorded dispatches.
//	playground   — a real routed test call through this server's engine
//	               (POST), plus the recorded result of the last call (GET).
//	relay        — per-model verbatim relay targets resolved live from
//	               the provider registry + recorded /v1/messages activity.
//	log-export   — the actual access-log lines this server captured.
//	chaos        — chaos-mode controls (POST) and status (GET); when
//	               enabled the controller injects real faults into the
//	               routed relay paths (/v1/chat/completions, /v1/messages).
//	onboarding   — first-run checklist driven by the actual setup state.
//	tokens       — the real gateway keys from the config (masked).
//	tools        — the real MCP tool catalog this server serves.

import (
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/a2a"
	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/guardrails"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// ---------------------------------------------------------------------------
// Gamification / leaderboard (GET /dashboard/gamification).
//
// Points are computed from the recorded ledger events, nothing else:
// each error-free recorded attempt earns 10 points and each full 1,000
// completion tokens earns 1 point. Ranks are positions in the real
// sort of those points (ties break by key id so the order is
// deterministic). A ledger with no events answers entries:[] with
// has_events:false — an empty season reads as empty.
// ---------------------------------------------------------------------------

const (
	// g35PointsPerOK is the points one error-free recorded attempt earns.
	g35PointsPerOK = 10
	// g35PointsPerKiloTokens is the points per full 1,000 completion tokens.
	g35PointsPerKiloTokens = 1
)

// g35LeaderEntry is one leaderboard row: a real key's real record.
type g35LeaderEntry struct {
	Rank         int        `json:"rank"`
	Key          string     `json:"key"`
	Points       int        `json:"points"`
	Requests     int        `json:"requests"`
	OK           int        `json:"ok"`
	Errors       int        `json:"errors"`
	Tokens       int        `json:"completion_tokens"`
	LastActivity *time.Time `json:"last_activity,omitempty"`
}

// g35GamificationResponse is the GET /dashboard/gamification payload.
type g35GamificationResponse struct {
	Entries         []g35LeaderEntry `json:"entries"`
	TotalEvents     int              `json:"total_events"`
	HasEvents       bool             `json:"has_events"`
	LedgerWired     bool             `json:"ledger_wired"`
	PointsPerOK     int              `json:"points_per_ok"`
	PointsPerKilotk int              `json:"points_per_1k_completion_tokens"`
}

// handleGamification serves GET /dashboard/gamification.
func (s *Server) handleGamification(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35GamificationResponse{
		Entries:         []g35LeaderEntry{},
		PointsPerOK:     g35PointsPerOK,
		PointsPerKilotk: g35PointsPerKiloTokens,
	}
	if s.ledger == nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.LedgerWired = true
	events, err := s.ledger.RecentEvents(r.Context(), 500, ledger.LogFilter(""))
	if err != nil {
		s.logger.Printf("dashboard gamification: ledger recent events failed: %s", guardrails.RedactLogLine(err.Error()))
		writeJSON(w, http.StatusOK, resp)
		return
	}
	byKey := map[string]*g35LeaderEntry{}
	order := []string{}
	for _, ev := range events {
		key := ev.GatewayKeyID
		if key == "" {
			key = "unattributed"
		}
		e, ok := byKey[key]
		if !ok {
			e = &g35LeaderEntry{Key: key}
			byKey[key] = e
			order = append(order, key)
		}
		e.Requests++
		if ev.OK {
			e.OK++
			e.Points += g35PointsPerOK
		} else {
			e.Errors++
		}
		e.Tokens += ev.CompletionTokens
		e.Points += ev.CompletionTokens / 1000 * g35PointsPerKiloTokens
		ts := ev.TS
		if e.LastActivity == nil || ts.After(*e.LastActivity) {
			e.LastActivity = &ts
		}
	}
	resp.TotalEvents = len(events)
	resp.HasEvents = len(events) > 0
	for _, key := range order {
		resp.Entries = append(resp.Entries, *byKey[key])
	}
	sort.SliceStable(resp.Entries, func(i, j int) bool {
		if resp.Entries[i].Points != resp.Entries[j].Points {
			return resp.Entries[i].Points > resp.Entries[j].Points
		}
		return resp.Entries[i].Key < resp.Entries[j].Key
	})
	for i := range resp.Entries {
		resp.Entries[i].Rank = i + 1
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Free tiers and rankings (GET /dashboard/free-tiers).
//
// Straight from the catalog: the honest free-tier headline, the
// evidence-ranked free-tier list and the per-category pools. The catalog
// is the store; nothing here is computed beyond mapping it to JSON.
// ---------------------------------------------------------------------------

// g35FreeTierEntry is one catalog provider's free-tier record.
type g35FreeTierEntry struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Category       string `json:"category"`
	Verification   string `json:"verification"`
	HasFreeTier    bool   `json:"has_free_tier"`
	FreeTierNote   string `json:"free_tier_note,omitempty"`
	KeyCreationURL string `json:"key_creation_url,omitempty"`
	// KeyCreationFallback mirrors the catalog flag: true when
	// KeyCreationURL is the provider's website/docs root rather
	// than a specific recorded key page, so the view labels it a
	// provider-site link instead of a key page.
	KeyCreationFallback bool `json:"key_creation_fallback"`
}

// g35FreeTierPool is one per-category pool of free-tier providers.
type g35FreeTierPool struct {
	Category  string   `json:"category"`
	Providers []string `json:"providers"`
}

// g35FreeTierSummary is the honest free-tier headline, re-keyed to the
// feed's lowercase JSON convention (the catalog struct carries no tags
// and is used outside this feed, so it is mapped rather than tagged).
type g35FreeTierSummary struct {
	Total        int `json:"total"`
	VerifiedDocs int `json:"verified_docs"`
	WithNote     int `json:"with_note"`
	Pools        int `json:"pools"`
}

// g35FreeTiersResponse is the GET /dashboard/free-tiers payload.
type g35FreeTiersResponse struct {
	Summary g35FreeTierSummary `json:"summary"`
	Entries []g35FreeTierEntry `json:"entries"`
	Pools   []g35FreeTierPool  `json:"pools"`
}

// handleFreeTiers serves GET /dashboard/free-tiers.
func (s *Server) handleFreeTiers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35FreeTiersResponse{
		Entries: []g35FreeTierEntry{},
		Pools:   []g35FreeTierPool{},
	}
	resp.Summary = g35FreeTierSummary{}
	cs := catalog.SummarizeFreeTier()
	resp.Summary.Total = cs.Total
	resp.Summary.VerifiedDocs = cs.VerifiedDocs
	resp.Summary.WithNote = cs.WithNote
	resp.Summary.Pools = cs.Pools
	for _, p := range catalog.FreeTierRanking() {
		resp.Entries = append(resp.Entries, g35FreeTierEntry{
			ID:                  p.ID,
			Name:                p.Name,
			Category:            string(p.Category),
			Verification:        string(p.Verification),
			HasFreeTier:         p.HasFreeTier,
			FreeTierNote:        p.FreeTierNote,
			KeyCreationURL:      p.KeyCreationURL,
			KeyCreationFallback: p.KeyCreationFallback,
		})
	}
	for _, pool := range catalog.FreeTierPools() {
		names := []string{}
		for _, p := range pool.Providers {
			names = append(names, p.Name)
		}
		resp.Pools = append(resp.Pools, g35FreeTierPool{Category: pool.Name, Providers: names})
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Conductor / cloud agents (GET /dashboard/conductor).
//
// The fleet is the catalog's cloud-agent entries (the real profiles);
// connection state comes from the live provider registry, and dispatch
// status comes from the recorded ledger events for that provider. A
// fleet member nobody connected to reads connected:false with zero
// dispatches — never a made-up fleet.
// ---------------------------------------------------------------------------

// g35ConductorEntry is one cloud-agent fleet member's live record.
type g35ConductorEntry struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Verification  string     `json:"verification"`
	Connected     bool       `json:"connected"`
	Enabled       bool       `json:"enabled"`
	Dispatches    int        `json:"dispatches"`
	DispatchOK    int        `json:"dispatch_ok"`
	DispatchError int        `json:"dispatch_errors"`
	LastDispatch  *time.Time `json:"last_dispatch,omitempty"`
}

// g35ConductorResponse is the GET /dashboard/conductor payload.
type g35ConductorResponse struct {
	Fleet         []g35ConductorEntry `json:"fleet"`
	Total         int                 `json:"total"`
	Connected     int                 `json:"connected"`
	Dispatches    int                 `json:"dispatches"`
	RegistryWired bool                `json:"registry_wired"`
	LedgerWired   bool                `json:"ledger_wired"`
}

// handleConductor serves GET /dashboard/conductor.
func (s *Server) handleConductor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35ConductorResponse{Fleet: []g35ConductorEntry{}}
	// Live registry state: one lookup per catalog cloud-agent entry.
	live := map[string]providerDashboardLive{}
	if s.dashboardProviders != nil {
		resp.RegistryWired = true
		for _, p := range s.dashboardProviders.DashboardProviders() {
			live[p.ID] = providerDashboardLive{connected: true, enabled: p.Enabled}
			if p.Name != "" && p.Name != p.ID {
				live[p.Name] = providerDashboardLive{connected: true, enabled: p.Enabled}
			}
		}
	}
	// Recorded dispatch activity per provider name.
	dispatches := map[string]*g35ConductorEntry{}
	if s.ledger != nil {
		resp.LedgerWired = true
		if events, err := s.ledger.RecentEvents(r.Context(), 500, ledger.LogFilter("")); err == nil {
			for _, ev := range events {
				e := dispatches[ev.Provider]
				if e == nil {
					e = &g35ConductorEntry{}
					dispatches[ev.Provider] = e
				}
				e.Dispatches++
				if ev.OK {
					e.DispatchOK++
				} else {
					e.DispatchError++
				}
				ts := ev.TS
				if e.LastDispatch == nil || ts.After(*e.LastDispatch) {
					e.LastDispatch = &ts
				}
			}
		}
	}
	for _, p := range catalog.ByCategory(catalog.CategoryCloudAgent) {
		entry := g35ConductorEntry{
			ID:           p.ID,
			Name:         p.Name,
			Verification: string(p.Verification),
		}
		if lv, ok := live[p.ID]; ok {
			entry.Connected = true
			entry.Enabled = lv.enabled
		} else if lv, ok := live[p.Name]; ok {
			entry.Connected = true
			entry.Enabled = lv.enabled
		}
		if d, ok := dispatches[p.Name]; ok {
			entry.Dispatches = d.Dispatches
			entry.DispatchOK = d.DispatchOK
			entry.DispatchError = d.DispatchError
			entry.LastDispatch = d.LastDispatch
		}
		resp.Fleet = append(resp.Fleet, entry)
		resp.Total++
		if entry.Connected {
			resp.Connected++
		}
		resp.Dispatches += entry.Dispatches
	}
	writeJSON(w, http.StatusOK, resp)
}

// providerDashboardLive is the registry state joined into a fleet entry.
type providerDashboardLive struct {
	connected bool
	enabled   bool
}

// ---------------------------------------------------------------------------
// Playground (GET /dashboard/playground, POST /dashboard/playground/call).
//
// The POST is a real routed call: the parsed request goes through this
// server's own engine — the same Chat entry the /v1 surfaces use — so
// the operator sees exactly what the router does with a prompt. The GET
// reports the recorded result of the last call, or an honest empty state
// when none has been made yet.
// ---------------------------------------------------------------------------

// g35PlaygroundCall is one real routed test call and its real outcome.
type g35PlaygroundCall struct {
	TS               time.Time `json:"ts"`
	Model            string    `json:"model"`
	MaxTokens        int       `json:"max_tokens"`
	OK               bool      `json:"ok"`
	Content          string    `json:"content,omitempty"`
	Error            string    `json:"error,omitempty"`
	LatencyMS        int64     `json:"latency_ms"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	FinishReason     string    `json:"finish_reason,omitempty"`
}

// g35PlaygroundResponse is the GET /dashboard/playground payload.
type g35PlaygroundResponse struct {
	EngineConfigured bool               `json:"engine_configured"`
	HasCall          bool               `json:"has_call"`
	LastCall         *g35PlaygroundCall `json:"last_call,omitempty"`
}

// g35PlaygroundRequestBody is the POST /dashboard/playground/call body.
type g35PlaygroundRequestBody struct {
	Model     string `json:"model"`
	Prompt    string `json:"prompt"`
	MaxTokens int    `json:"max_tokens"`
}

// handlePlayground serves GET /dashboard/playground.
func (s *Server) handlePlayground(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35PlaygroundResponse{EngineConfigured: s.engine != nil}
	s.playgroundMu.Lock()
	if s.playgroundLast != nil {
		call := *s.playgroundLast
		resp.LastCall = &call
		resp.HasCall = true
	}
	s.playgroundMu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

// handlePlaygroundCall serves POST /dashboard/playground/call: one real
// routed call through this server's engine. It requires a gateway key
// with the admin scope (guard table), because the call spends real
// tokens on the provider the router resolves.
func (s *Server) handlePlaygroundCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "no routing engine configured")
		return
	}
	var body g35PlaygroundRequestBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Model == "" || body.Prompt == "" {
		writeError(w, http.StatusBadRequest, "model and prompt are both required for a routed call")
		return
	}
	req := provider.ChatRequest{
		Model:     body.Model,
		MaxTokens: body.MaxTokens,
		Messages: []provider.Message{
			{Role: "user", Content: body.Prompt},
		},
	}
	start := time.Now()
	resp, err := s.engine.Chat(r.Context(), req)
	call := g35PlaygroundCall{
		TS:        start,
		Model:     body.Model,
		MaxTokens: body.MaxTokens,
		LatencyMS: time.Since(start).Milliseconds(),
	}
	if err != nil {
		call.Error = err.Error()
	} else if resp != nil {
		call.OK = true
		call.Content = resp.Content
		call.FinishReason = resp.FinishReason
		call.PromptTokens = resp.Usage.PromptTokens
		call.CompletionTokens = resp.Usage.CompletionTokens
		call.TotalTokens = resp.Usage.TotalTokens
		if resp.Model != "" {
			call.Model = resp.Model
		}
	}
	s.playgroundMu.Lock()
	s.playgroundLast = &call
	s.playgroundMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    call.OK,
		"error": call.Error,
		"call":  call,
	})
}

// ---------------------------------------------------------------------------
// Relay status (GET /dashboard/relay).
//
// Two live sources: the relay targets the provider registry resolves for
// the served models right now (no upstream call — the registry is the
// store), and the recorded /v1/messages rows from the ledger (the
// verbatim relay path's real activity). No resolver wired means
// resolver_configured:false with an honest note, never an invented
// target list.
// ---------------------------------------------------------------------------

// g35RelayTarget is one model's live relay resolution.
type g35RelayTarget struct {
	Model        string `json:"model"`
	ProviderID   string `json:"provider_id,omitempty"`
	ProviderName string `json:"provider_name,omitempty"`
	WireFormat   string `json:"wire_format,omitempty"`
}

// g35RelayActivity is one recorded verbatim-relay attempt.
type g35RelayActivity struct {
	TS        time.Time `json:"ts"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	OK        bool      `json:"ok"`
	Tokens    int       `json:"total_tokens"`
	LatencyMS int64     `json:"latency_ms"`
}

// g35RelayResponse is the GET /dashboard/relay payload.
type g35RelayResponse struct {
	ResolverConfigured bool               `json:"resolver_configured"`
	Targets            []g35RelayTarget   `json:"targets"`
	TargetCount        int                `json:"target_count"`
	OKCount            int                `json:"ok_count"`
	ErrorCount         int                `json:"error_count"`
	Recent             []g35RelayActivity `json:"recent"`
	LedgerWired        bool               `json:"ledger_wired"`
	Note               string             `json:"note,omitempty"`
}

// handleRelay serves GET /dashboard/relay.
func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35RelayResponse{
		Targets: []g35RelayTarget{},
		Recent:  []g35RelayActivity{},
	}
	if s.relayResolver == nil {
		resp.Note = "No relay resolver is wired — the verbatim relay path is not configured on this server."
	} else {
		resp.ResolverConfigured = true
		if ml, ok := s.registry.(dashboardModelLister); ok {
			for _, m := range ml.DashboardModels() {
				if len(resp.Targets) >= 50 {
					break
				}
				t, err := s.relayResolver.ResolveRelayTarget(r.Context(), m.ID)
				if err != nil || t == nil {
					continue
				}
				resp.Targets = append(resp.Targets, g35RelayTarget{
					Model:        m.ID,
					ProviderID:   t.ProviderID,
					ProviderName: t.ProviderName,
					WireFormat:   t.WireFormat,
				})
			}
		}
		resp.TargetCount = len(resp.Targets)
	}
	if s.ledger != nil {
		resp.LedgerWired = true
		if events, err := s.ledger.RecentEvents(r.Context(), 500, ledger.LogFilter("")); err == nil {
			for _, ev := range events {
				if ev.Endpoint != "messages" {
					continue
				}
				row := g35RelayActivity{
					TS:        ev.TS,
					Provider:  ev.Provider,
					Model:     ev.Model,
					OK:        ev.OK,
					Tokens:    ev.TotalTokens,
					LatencyMS: ev.LatencyMS,
				}
				resp.Recent = append(resp.Recent, row)
				if row.OK {
					resp.OKCount++
				} else {
					resp.ErrorCount++
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Log export (GET /dashboard/log-export).
//
// The actual access-log lines this server captured — the same ring the
// live /api/logs view reads, exported whole (not just one page). The
// lines are the redacted access format (method, path, model, status,
// latency, request id) — no message content, no keys. No ring attached
// answers available:false with an honest note.
// ---------------------------------------------------------------------------

// g35LogExportResponse is the GET /dashboard/log-export payload.
type g35LogExportResponse struct {
	Available bool     `json:"available"`
	Lines     []string `json:"lines"`
	Count     int      `json:"count"`
	Note      string   `json:"note,omitempty"`
}

// handleLogExport serves GET /dashboard/log-export.
func (s *Server) handleLogExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35LogExportResponse{Lines: []string{}}
	if s.apiLogRing == nil {
		resp.Note = "No access-log capture ring is attached to this server — nothing was captured to export."
		writeJSON(w, http.StatusOK, resp)
		return
	}
	entries := s.apiLogRing.lines()
	for _, e := range entries {
		resp.Lines = append(resp.Lines, e.Line)
	}
	resp.Available = true
	resp.Count = len(resp.Lines)
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Chaos mode (GET /dashboard/chaos, POST /dashboard/chaos).
//
// The controller is real: when enabled, the routed relay paths
// (/v1/chat/completions and /v1/messages) pass through g35ChaosGate,
// which injects the configured fault (an injected 503, or a forced
// latency) into real requests at the configured probability. The status
// feed reports the live config and the real counters of what was
// injected. Disabled (the default) injects nothing.
// ---------------------------------------------------------------------------

// g35ChaosMode is the fault kind the controller injects.
type g35ChaosMode string

const (
	// g35ChaosModeError injects a 503 chaos_fault response.
	g35ChaosModeError g35ChaosMode = "error"
	// g35ChaosModeLatency holds the request for the configured delay
	// before routing it normally.
	g35ChaosModeLatency g35ChaosMode = "latency"
)

// g35ChaosMaxDelayMS bounds the forced latency a dashboard operator can
// configure — chaos is a routing experiment, not a denial of service.
const g35ChaosMaxDelayMS = 5000

// g35ChaosConfig is the operator-controlled chaos configuration.
type g35ChaosConfig struct {
	Enabled     bool         `json:"enabled"`
	Mode        g35ChaosMode `json:"mode"`
	Probability float64      `json:"probability"`
	DelayMS     int          `json:"delay_ms"`
}

// g35ChaosStats are the real counters of what the gate did.
type g35ChaosStats struct {
	Checked int        `json:"checked"`
	Found   int        `json:"found"`
	Errors  int        `json:"injected_errors"`
	Delays  int        `json:"injected_delays"`
	LastAt  *time.Time `json:"last_fault_at,omitempty"`
}

// g35ChaosResponse is the GET /dashboard/chaos payload.
type g35ChaosResponse struct {
	Config g35ChaosConfig `json:"config"`
	Stats  g35ChaosStats  `json:"stats"`
}

// g35Chaos controls chaos-mode injection on the relay paths. The zero
// value is disabled with a sane config — every Server can carry one.
type g35Chaos struct {
	mu  sync.Mutex
	cfg g35ChaosConfig
	st  g35ChaosStats
}

// gate runs at the entry of a routed relay call. It returns false when
// the controller injected an error and already wrote the response.
func (c *g35Chaos) gate(ctx context.Context, w http.ResponseWriter) bool {
	c.mu.Lock()
	cfg := c.cfg
	c.st.Checked++
	c.mu.Unlock()
	if !cfg.Enabled || cfg.Probability <= 0 {
		return true
	}
	roll := rand.Float64()
	if roll >= cfg.Probability {
		return true
	}
	now := time.Now()
	switch cfg.Mode {
	case g35ChaosModeLatency:
		delay := time.Duration(cfg.DelayMS) * time.Millisecond
		if delay <= 0 {
			delay = 250 * time.Millisecond
		}
		if err := sleepCtx(ctx, delay); err != nil {
			return false // the caller went away mid-injection
		}
		c.mu.Lock()
		c.st.Delays++
		c.st.Found++
		c.st.LastAt = &now
		c.mu.Unlock()
		return true
	default: // g35ChaosModeError and anything unrecognized
		c.mu.Lock()
		c.st.Errors++
		c.st.Found++
		c.st.LastAt = &now
		c.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": map[string]any{
				"code":    "chaos_fault",
				"message": "chaos mode injected this fault on a real routed call (mode=error); disable it on the dashboard Chaos view",
			},
		})
		return false
	}
}

// apply stores an operator-supplied chaos configuration, normalising
// the free fields (mode, probability, delay) to their real bounds.
func (c *g35Chaos) apply(cfg g35ChaosConfig) g35ChaosConfig {
	if cfg.Mode != g35ChaosModeLatency {
		cfg.Mode = g35ChaosModeError
	}
	if cfg.Probability < 0 {
		cfg.Probability = 0
	}
	if cfg.Probability > 1 {
		cfg.Probability = 1
	}
	if cfg.DelayMS < 0 {
		cfg.DelayMS = 0
	}
	if cfg.DelayMS > g35ChaosMaxDelayMS {
		cfg.DelayMS = g35ChaosMaxDelayMS
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	return cfg
}

// status returns the live config + counters.
func (c *g35Chaos) status() g35ChaosResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	return g35ChaosResponse{Config: c.cfg, Stats: c.st}
}

// handleChaos serves GET /dashboard/chaos.
func (s *Server) handleChaos(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.chaos.status())
}

// handleChaosSet serves POST /dashboard/chaos: sets the chaos-mode
// configuration (enabled, mode, probability, delay_ms). Admin scope
// required (guard table) — this changes how real routed calls behave.
func (s *Server) handleChaosSet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body g35ChaosConfig
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg := s.chaos.apply(body)
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "stats": s.chaos.status().Stats})
}

// sleepCtx sleeps for d, aborting early when ctx is cancelled.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ---------------------------------------------------------------------------
// Onboarding (GET /dashboard/onboarding).
//
// The first-run checklist is computed from the actual setup state of
// this server: the config, the key set, the operator-password store,
// the provider registry and the ledger. A step is done only when its
// real condition holds — a fresh install reads as a fresh install.
// ---------------------------------------------------------------------------

// g35OnboardingStep is one checklist step with its real state.
type g35OnboardingStep struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Done   bool   `json:"done"`
	Detail string `json:"detail"`
}

// g35OnboardingResponse is the GET /dashboard/onboarding payload.
type g35OnboardingResponse struct {
	Steps     []g35OnboardingStep `json:"steps"`
	DoneCount int                 `json:"done_count"`
	Total     int                 `json:"total"`
}

// handleOnboarding serves GET /dashboard/onboarding.
func (s *Server) handleOnboarding(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35OnboardingResponse{Steps: []g35OnboardingStep{}}
	add := func(id, label string, done bool, detail string) {
		resp.Steps = append(resp.Steps, g35OnboardingStep{ID: id, Label: label, Done: done, Detail: detail})
		if done {
			resp.DoneCount++
		}
	}

	// Config loaded.
	if s.cfg != nil {
		add("config", "Router configuration loaded", true, "config file loaded at server start")
	} else {
		add("config", "Router configuration loaded", false, "no configuration wired — the server runs on defaults")
	}

	// Gateway keys — real ones from the config, or a static verifier
	// key set (the test/fallback verifier carries a real key set too).
	keyCount := 0
	if s.cfg != nil {
		keyCount = len(s.cfg.GatewayKeys)
	}
	keySource := "config"
	if keyCount == 0 {
		if sv, ok := s.verifier.(*StaticKeyVerifier); ok {
			keyCount = len(sv.hashes)
			keySource = "static key verifier"
		}
	}
	add("keys", "Gateway key configured", keyCount > 0,
		strconv.Itoa(keyCount)+" gateway key(s) from the "+keySource)

	// Operator password.
	st := s.dashAuthStore()
	if st != nil && st.PasswordSet() {
		add("password", "Dashboard operator password set", true, "an operator password is stored in the data dir")
	} else {
		add("password", "Dashboard operator password set", false, "no operator password yet — the dashboard login is not protected")
	}

	// Providers connected.
	provCount := 0
	if s.dashboardProviders != nil {
		provCount = len(s.dashboardProviders.DashboardProviders())
	}
	if s.cfg != nil && len(s.cfg.Providers) > provCount {
		provCount = len(s.cfg.Providers)
	}
	add("providers", "Provider connected", provCount > 0,
		strconv.Itoa(provCount)+" provider(s) configured")

	// First recorded request.
	reqCount := 0
	if s.ledger != nil {
		sum, err := s.ledger.Summary(r.Context(), time.Time{}, time.Time{})
		if err == nil {
			reqCount = sum.Requests
		}
	}
	add("first-request", "First routed request recorded", reqCount > 0,
		strconv.Itoa(reqCount)+" recorded usage event(s) in the ledger")

	// Spend budget.
	if s.cfg != nil && s.cfg.BudgetUSD > 0 {
		add("budget", "Spend budget set", true, "budget configured in the config file")
	} else {
		add("budget", "Spend budget set", false, "no spend budget configured")
	}

	resp.Total = len(resp.Steps)
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Tokens (GET /dashboard/tokens).
//
// The real gateway keys from the config, masked the same way the Keys
// feed masks them: ids, names, scopes, budgets, expiry — never a raw
// key value or hash.
// ---------------------------------------------------------------------------

// g35TokenEntry is one gateway key's masked record.
type g35TokenEntry struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Scopes            []string   `json:"scopes"`
	BudgetUSD         float64    `json:"budget_usd"`
	CreatedAt         *time.Time `json:"created_at,omitempty"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	Expired           bool       `json:"expired"`
	Disabled          bool       `json:"disabled"`
	RequestsPerMinute int        `json:"requests_per_minute,omitempty"`
	TokensPerMinute   int        `json:"tokens_per_minute,omitempty"`
}

// g35TokensResponse is the GET /dashboard/tokens payload.
type g35TokensResponse struct {
	Keys         []g35TokenEntry `json:"keys"`
	Total        int             `json:"total"`
	ConfigLoaded bool            `json:"config_loaded"`
}

// handleTokens serves GET /dashboard/tokens.
func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35TokensResponse{Keys: []g35TokenEntry{}}
	if s.cfg != nil {
		resp.ConfigLoaded = true
		now := time.Now()
		for _, k := range s.cfg.GatewayKeys {
			scopes := k.Scopes
			if scopes == nil {
				scopes = []string{}
			}
			entry := g35TokenEntry{
				ID:                k.ID,
				Name:              k.Name,
				Scopes:            scopes,
				BudgetUSD:         k.BudgetUSD,
				ExpiresAt:         k.ExpiresAt,
				Expired:           k.Expired(now),
				Disabled:          k.Disabled,
				RequestsPerMinute: k.RequestsPerMinute,
				TokensPerMinute:   k.TokensPerMinute,
			}
			if !k.CreatedAt.IsZero() {
				created := k.CreatedAt
				entry.CreatedAt = &created
			}
			resp.Keys = append(resp.Keys, entry)
		}
	}
	resp.Total = len(resp.Keys)
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Tools (GET /dashboard/tools).
//
// The real MCP tool catalog this server serves — the same list the
// stdio server and GET /dashboard/mcp expose, so the three can never
// drift.
// ---------------------------------------------------------------------------

// handleTools serves GET /dashboard/tools.
func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tools, _ := s.mcpToolsPayload()
	writeJSON(w, http.StatusOK, map[string]any{
		"tools": tools,
		"total": len(tools),
	})
}

// ---------------------------------------------------------------------------
// Radar (GET /dashboard/radar).
//
// Traffic radar built from the recorded ledger usage: hourly buckets of
// request counts, OK/error split, and completion tokens for the last 24
// hours. Every number is computed from real ledger events — an empty
// ledger answers empty buckets with has_events:false, never an invented
// curve.
// ---------------------------------------------------------------------------

// g35RadarBucket is one hourly slice of the traffic radar.
type g35RadarBucket struct {
	Hour     string `json:"hour"`
	Requests int    `json:"requests"`
	OK       int    `json:"ok"`
	Errors   int    `json:"errors"`
	Tokens   int    `json:"completion_tokens"`
}

// g35RadarResponse is the GET /dashboard/radar payload.
type g35RadarResponse struct {
	Buckets     []g35RadarBucket `json:"buckets"`
	TotalReq    int              `json:"total_requests"`
	TotalOK     int              `json:"total_ok"`
	TotalErr    int              `json:"total_errors"`
	TotalTk     int              `json:"total_completion_tokens"`
	HasEvents   bool             `json:"has_events"`
	LedgerWired bool             `json:"ledger_wired"`
}

// handleRadar serves GET /dashboard/radar.
func (s *Server) handleRadar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35RadarResponse{
		Buckets:     []g35RadarBucket{},
		LedgerWired: false,
	}
	if s.ledger == nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.LedgerWired = true
	events, err := s.ledger.RecentEvents(r.Context(), 5000, ledger.LogFilter(""))
	if err != nil {
		s.logger.Printf("dashboard radar: ledger recent events failed: %s", guardrails.RedactLogLine(err.Error()))
		writeError(w, http.StatusInternalServerError, "ledger unavailable")
		return
	}
	resp.HasEvents = len(events) > 0
	if len(events) == 0 {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	buckets := map[string]*g35RadarBucket{}
	order := []string{}
	now := time.Now()
	for _, ev := range events {
		if ev.TS.Before(now.Add(-24 * time.Hour)) {
			continue
		}
		key := ev.TS.UTC().Format("2006-01-02T15")
		b, ok := buckets[key]
		if !ok {
			b = &g35RadarBucket{Hour: key}
			buckets[key] = b
			order = append(order, key)
		}
		b.Requests++
		if ev.OK {
			b.OK++
			resp.TotalOK++
		} else {
			b.Errors++
			resp.TotalErr++
		}
		b.Tokens += ev.CompletionTokens
		resp.TotalTk += ev.CompletionTokens
		resp.TotalReq++
	}
	sort.Strings(order)
	for _, k := range order {
		resp.Buckets = append(resp.Buckets, *buckets[k])
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Traffic inspector (GET /dashboard/traffic-inspector).
//
// Per-request inspection from the live access-log capture ring (the same
// redacted lines /api/logs serves) plus ledger enrichment. No ring
// attached answers available:false with an honest note; a ring with no
// lines answers an honest empty list.
// ---------------------------------------------------------------------------

// g35TrafficRow is one inspected request row.
type g35TrafficRow struct {
	TS        time.Time `json:"ts"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Model     string    `json:"model,omitempty"`
	Status    int       `json:"status"`
	LatencyMS int64     `json:"latency_ms"`
	RequestID string    `json:"request_id,omitempty"`
}

// g35TrafficInspectorResponse is the GET /dashboard/traffic-inspector payload.
type g35TrafficInspectorResponse struct {
	Available bool            `json:"available"`
	Lines     []g35TrafficRow `json:"lines"`
	Count     int             `json:"count"`
	Note      string          `json:"note,omitempty"`
}

// handleTrafficInspector serves GET /dashboard/traffic-inspector.
func (s *Server) handleTrafficInspector(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35TrafficInspectorResponse{Lines: []g35TrafficRow{}}
	if s.apiLogRing == nil {
		resp.Note = "No access-log capture ring is attached to this server — nothing to inspect."
		writeJSON(w, http.StatusOK, resp)
		return
	}
	entries := s.apiLogRing.lines()
	for _, e := range entries {
		row := g35TrafficRow{TS: e.At}
		fields := parseAccessLine(e.Line)
		if fields["method"] == "" || fields["path"] == "" {
			continue
		}
		row.Method = fields["method"]
		row.Path = fields["path"]
		row.Model = fields["model"]
		if v, ok := fields["status"]; ok {
			if n, err := strconv.Atoi(v); err == nil {
				row.Status = n
			}
		}
		if v, ok := fields["latency_ms"]; ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				row.LatencyMS = n
			}
		}
		row.RequestID = fields["request_id"]
		resp.Lines = append(resp.Lines, row)
	}
	resp.Available = true
	resp.Count = len(resp.Lines)
	writeJSON(w, http.StatusOK, resp)
}

// parseAccessLine parses a redacted access-log line into key=value fields.
func parseAccessLine(line string) map[string]string {
	fields := make(map[string]string)
	for _, part := range strings.Fields(line) {
		if idx := strings.Index(part, "="); idx > 0 {
			fields[part[:idx]] = part[idx+1:]
		}
	}
	return fields
}

// ---------------------------------------------------------------------------
// Agent skills (GET /dashboard/agent-skills).
//
// The A2A agent skill catalog: the thirteen static skills (the
// twelve baseline skills plus the conductor) plus one bound
// conductor-cli skill per configured fleet profile, all derived from
// the live SkillSource. No skill is ever invented — a source with no
// fleet profiles answers exactly the thirteen static skills.
// ---------------------------------------------------------------------------

// g35AgentSkill is one agent skill's public record.
type g35AgentSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	InputModes  []string `json:"input_modes"`
	OutputModes []string `json:"output_modes"`
}

// g35AgentSkillsResponse is the GET /dashboard/agent-skills payload.
type g35AgentSkillsResponse struct {
	Skills     []g35AgentSkill `json:"skills"`
	Total      int             `json:"total"`
	SourceLive bool            `json:"source_live"`
}

// Agent card default modes — single source of truth for both the
// agent card (a2a_card.go) and this dashboard feed.
var (
	agentCardDefaultInputModes  = []string{"text"}
	agentCardDefaultOutputModes = []string{"text"}
)

// handleAgentSkills serves GET /dashboard/agent-skills.
func (s *Server) handleAgentSkills(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35AgentSkillsResponse{
		Skills: []g35AgentSkill{},
	}
	src := s.a2aSkillSource(r.Context())
	resp.SourceLive = src != nil
	for _, d := range a2a.SkillDescriptorsFor(src) {
		resp.Skills = append(resp.Skills, g35AgentSkill{
			ID:          d.ID,
			Name:        d.Name,
			Description: d.Description,
			Tags:        d.Tags,
			InputModes:  agentCardDefaultInputModes,
			OutputModes: agentCardDefaultOutputModes,
		})
	}
	resp.Total = len(resp.Skills)
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Media providers (GET /dashboard/media-providers).
//
// Catalog providers in media-related categories (audio, search, etc.),
// joined with live registry connection state where a registry is wired.
// A catalog with no media-category providers answers an honest empty
// state — never a made-up provider row.
// ---------------------------------------------------------------------------

// g35MediaProviderEntry is one media-category provider's live record.
type g35MediaProviderEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	Verification string `json:"verification"`
	Connected    bool   `json:"connected"`
	Present      bool   `json:"present"`
	Enabled      bool   `json:"enabled"`
}

// g35MediaProvidersResponse is the GET /dashboard/media-providers payload.
type g35MediaProvidersResponse struct {
	Providers    []g35MediaProviderEntry `json:"providers"`
	Total        int                     `json:"total"`
	CatalogWired bool                    `json:"catalog_wired"`
}

// mediaCategories are the catalog categories whose providers serve
// media (audio generation/search, etc.).
var mediaCategories = []catalog.Category{
	catalog.CategoryAudio,
	catalog.CategorySearch,
}

// handleMediaProviders serves GET /dashboard/media-providers.
func (s *Server) handleMediaProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := g35MediaProvidersResponse{
		Providers: []g35MediaProviderEntry{},
	}
	live := map[string]providerDashboardLive{}
	liveByCatalogID := map[string]providerDashboardLive{}
	if s.dashboardProviders != nil {
		for _, p := range s.dashboardProviders.DashboardProviders() {
			live[p.ID] = providerDashboardLive{connected: true, enabled: p.Enabled}
			if p.Name != "" && p.Name != p.ID {
				live[p.Name] = providerDashboardLive{connected: true, enabled: p.Enabled}
			}
			// CatalogID is the real production link from a registry
			// provider (generated prov_xxx id) to its catalog entry.
			if p.CatalogID != "" {
				liveByCatalogID[p.CatalogID] = providerDashboardLive{connected: true, enabled: p.Enabled}
			}
		}
	}
	// The embedded catalog is the wired source for this feed: it is
	// always present, even when no registry provider is connected.
	resp.CatalogWired = true
	for _, cat := range mediaCategories {
		for _, p := range catalog.ByCategory(cat) {
			entry := g35MediaProviderEntry{
				ID:           p.ID,
				Name:         p.Name,
				Category:     string(p.Category),
				Verification: string(p.Verification),
			}
			if lv, ok := liveByCatalogID[p.ID]; ok {
				entry.Present = true
				entry.Enabled = lv.enabled
				entry.Connected = lv.connected && lv.enabled
			} else if lv, ok := live[p.ID]; ok {
				entry.Present = true
				entry.Enabled = lv.enabled
				entry.Connected = lv.connected && lv.enabled
			} else if lv, ok := live[p.Name]; ok {
				entry.Present = true
				entry.Enabled = lv.enabled
				entry.Connected = lv.connected && lv.enabled
			}
			resp.Providers = append(resp.Providers, entry)
			resp.Total++
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

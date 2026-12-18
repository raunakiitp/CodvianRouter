// G30 — proxy pool family (3 tools), CCR family (6 tools) and the
// seven single tools.
//
// proxy: a real pool of egress proxies taken from the
// CODVIAN_PROXY_ENDPOINTS env var (comma-separated proxy URLs),
// probed by actually dialling through them. A proxy URL's userinfo
// is never echoed back.
//
// ccr: the real compression marker store (internal/compress
// CCRStore, a SQLite database) exposed through an optional Source
// capability; a process without a store says so.
//
// singles: session_snapshot / resilience_profile / pricing_sync /
// provider_metrics / route_request / test_combo / research_query —
// each reads only live state off the wired Source and Server, and
// route_request never spends anything (it decides and estimates; it
// does not call a provider).
package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// ---------------------------------------------------------------------------
// proxy pool
// ---------------------------------------------------------------------------

// ProxyState is one configured proxy's live check state. URL is
// redacted: scheme + host + port only, never credentials.
type ProxyState struct {
	URL       string    `json:"url"`
	LastCheck time.Time `json:"last_check,omitempty"`
	LatencyMS float64   `json:"latency_ms,omitempty"`
	Health    string    `json:"health"` // unknown | healthy | unhealthy
	Error     string    `json:"error,omitempty"`
}

// ProxyPool is the configured egress proxy pool.
type ProxyPool struct {
	mu      sync.Mutex
	proxies []*ProxyState
	// malformed counts entries in the spec that are not usable proxy
	// URLs. They are kept in proxies with an empty URL and
	// health=unhealthy so the misconfiguration is visible in
	// proxy_list instead of being silently dropped.
	malformed int
}

// NewProxyPool builds the pool from a comma-separated proxy URL
// list. Malformed entries are kept with health=unhealthy and the
// parse error, so misconfiguration is visible, not swallowed.
func NewProxyPool(spec string) *ProxyPool {
	p := &ProxyPool{}
	if strings.TrimSpace(spec) == "" {
		return p
	}
	for _, raw := range strings.Split(spec, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		st := &ProxyState{Health: "unknown"}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			st.Health = "unhealthy"
			st.Error = "invalid proxy URL"
			p.malformed++
			p.proxies = append(p.proxies, st)
			continue
		}
		st.URL = u.Scheme + "://" + u.Host
		p.proxies = append(p.proxies, st)
	}
	return p
}

// Malformed returns how many entries in the spec were not usable proxy
// URLs (kept in the pool with an empty URL and health=unhealthy).
func (p *ProxyPool) Malformed() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.malformed
}

// ValidEndpoints reports whether the spec yielded at least one usable
// proxy URL. An empty spec or one whose entries are all malformed has
// none; that is a configuration error, not an exhausted pool.
func (p *ProxyPool) ValidEndpoints() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, st := range p.proxies {
		if st.URL != "" {
			return true
		}
	}
	return false
}

// ConfigError reports a pool configuration problem that is not a health
// result. It is non-nil when the pool has no usable endpoint at all:
// either the spec is empty or every entry is malformed. Callers must
// surface this as a configuration error and must not translate it into
// "the pool is exhausted" — there is nothing to probe and no endpoint
// that could be tried.
func (p *ProxyPool) ConfigError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.proxies) == 0 {
		return fmt.Errorf("proxy pool has no endpoints (spec is empty)")
	}
	valid := 0
	for _, st := range p.proxies {
		if st.URL != "" {
			valid++
		}
	}
	if valid == 0 {
		return fmt.Errorf("proxy pool has no valid endpoints: all %d entries are malformed", len(p.proxies))
	}
	return nil
}

// List returns the pool's current states (a copy).
func (p *ProxyPool) List() []ProxyState {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]ProxyState, len(p.proxies))
	for i, st := range p.proxies {
		out[i] = *st
	}
	return out
}

// Check probes one proxy (empty name = every proxy) by really
// dialling an HTTP(S) request through it, and records latency and
// health. Probes with no configured target use a well-known stable
// endpoint.
func (p *ProxyPool) Check(target string) ([]ProxyState, error) {
	if target == "" {
		target = "https://www.example.com/"
	}
	if _, err := url.Parse(target); err != nil {
		return nil, fmt.Errorf("proxy_check: invalid probe target %q: %w", target, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, st := range p.proxies {
		start := time.Now()
		u, _ := url.Parse(st.URL)
		client := &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				Proxy: http.ProxyURL(u),
			},
		}
		resp, err := client.Get(target)
		lat := float64(time.Since(start).Microseconds()) / 1000.0
		st.LastCheck = time.Now().UTC()
		st.LatencyMS = 0
		st.Error = ""
		if err != nil {
			st.Health = "unhealthy"
			st.Error = err.Error()
			continue
		}
		_ = resp.Body.Close()
		st.LatencyMS = lat
		if resp.StatusCode >= 500 {
			st.Health = "unhealthy"
			st.Error = fmt.Sprintf("probe returned HTTP %d", resp.StatusCode)
		} else {
			st.Health = "healthy"
		}
	}
	out := make([]ProxyState, len(p.proxies))
	for i, st := range p.proxies {
		out[i] = *st
	}
	return out, nil
}

func g30Proxy(s *Server) (*ProxyPool, string) {
	if s.proxypool == nil {
		return nil, "proxy tools are not wired in this process: no proxy pool is configured (set CODVIAN_PROXY_ENDPOINTS)"
	}
	return s.proxypool, ""
}

func toolProxyList(s *Server, args map[string]any) (map[string]any, string) {
	p, errMsg := g30Proxy(s)
	if errMsg != "" {
		return nil, errMsg
	}
	states := p.List()
	return toolResult(map[string]any{"count": len(states), "proxies": states}), ""
}

func toolProxyCheck(s *Server, args map[string]any) (map[string]any, string) {
	p, errMsg := g30Proxy(s)
	if errMsg != "" {
		return nil, errMsg
	}
	target, _ := stringArg(args, "target")
	// A pool with no usable endpoint is a configuration error, not a
	// health result: report it honestly and do not record "exhausted"
	// (there is no endpoint to probe and no request to fail over).
	if err := p.ConfigError(); err != nil {
		return nil, err.Error()
	}
	states, err := p.Check(target)
	if err != nil {
		return nil, err.Error()
	}
	healthy := 0
	for _, st := range states {
		if st.Health == "healthy" {
			healthy++
		}
	}
	// Observe real pool transitions and deliver webhooks on them.
	// All unhealthy -> exhausted. Some unhealthy -> set aside.
	// All healthy -> recovered (emits only if the pool was degraded).
	// A pool with zero valid endpoints is rejected above as a config
	// error; it must never be recorded as exhausted here.
	switch {
	case healthy == len(states):
		if s.proxyPoolHealth != nil {
			s.proxyPoolHealth.Recovered("default")
		}
	case healthy == 0:
		if s.proxyPoolHealth != nil {
			s.proxyPoolHealth.MarkExhausted("default", 0)
		}
	default:
		if s.proxyPoolHealth != nil {
			s.proxyPoolHealth.SetAside("default", "health-check-failed")
		}
	}
	return toolResult(map[string]any{"count": len(states), "healthy": healthy, "proxies": states}), ""
}

func toolProxyStats(s *Server, args map[string]any) (map[string]any, string) {
	p, errMsg := g30Proxy(s)
	if errMsg != "" {
		return nil, errMsg
	}
	counts := map[string]int{"healthy": 0, "unhealthy": 0, "unknown": 0}
	for _, st := range p.List() {
		counts[st.Health]++
	}
	return toolResult(map[string]any{
		"configured": len(p.List()), "by_health": counts,
	}), ""
}

func proxyTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "proxy_list", desc: "The configured egress proxy pool with each proxy's last check state. Credentials in proxy URLs are never echoed: URLs are reported scheme+host only.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolProxyList},
		{name: "proxy_check", desc: "Really probe the configured proxies (all of them, or via the given target URL) by dialling HTTP through each one, and report measured latency and health per proxy.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"target": map[string]any{"type": "string", "description": "URL to fetch through the proxy (default a stable well-known endpoint)"},
			},
		}, scopes: []string{ScopeReadQuota}, handler: toolProxyCheck},
		{name: "proxy_stats", desc: "Pool totals: configured proxies and the health breakdown (healthy / unhealthy / unknown) from the recorded checks.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolProxyStats},
	}
}

// ---------------------------------------------------------------------------
// ccr family
// ---------------------------------------------------------------------------

// CCRStoreSource is the optional Source capability the ccr tools
// need: the live compression marker store of this process. A nil
// store (stdio mode) means the tools honestly report that there is
// no store here.
type CCRStoreSource interface {
	MCPCCRStore() *compress.CCRStore
}

func g30CCR(s *Server) (*compress.CCRStore, string) {
	src, ok := s.src.(CCRStoreSource)
	if !ok {
		return nil, "ccr tools are not available in this process: no compression marker store is wired"
	}
	store := src.MCPCCRStore()
	if store == nil {
		return nil, "ccr tools are not available in this process: no compression marker store is wired"
	}
	return store, ""
}

func toolCCRStatus(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30CCR(s)
	if errMsg != "" {
		return nil, errMsg
	}
	count, err := store.Count()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{
		"markers": count, "ttl_hours": int(compress.CCRTTL / time.Hour),
	}), ""
}

func toolCCRGet(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30CCR(s)
	if errMsg != "" {
		return nil, errMsg
	}
	sha, msg := reqStringArg(args, "sha")
	if msg != "" {
		return nil, "sha: " + msg
	}
	if content, ok := store.Get(sha); ok {
		return toolResult(map[string]any{"sha": sha, "found": true, "content": content, "bytes": len(content)}), ""
	}
	if content, ok := store.GetByPrefix(sha); ok {
		return toolResult(map[string]any{"sha": sha, "found": true, "content": content, "bytes": len(content)}), ""
	}
	return toolResult(map[string]any{"sha": sha, "found": false}), ""
}

// ccrMarkerRe finds retrieval markers in text so ccr_expand can
// expand them from the real store.
func toolCCRExpand(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30CCR(s)
	if errMsg != "" {
		return nil, errMsg
	}
	text, msg := reqStringArg(args, "text")
	if msg != "" {
		return nil, "text: " + msg
	}
	expanded := text
	expandedCount := 0
	missing := []string{}
	for {
		raw, ok := compress.ParseCCRRef(extractCCRMarker(expanded))
		if !ok {
			break
		}
		content, found := store.Get(raw)
		if !found {
			content, found = store.GetByPrefix(raw)
		}
		if !found {
			missing = append(missing, raw)
			break
		}
		expanded = strings.Replace(expanded, compress.CCRRefMarker(raw), content, 1)
		expandedCount++
	}
	return toolResult(map[string]any{
		"expanded_markers": expandedCount, "missing": missing, "text": expanded,
	}), ""
}

// extractCCRMarker returns the first [ccr:ref sha=...] marker in s.
func extractCCRMarker(s string) string {
	start := strings.Index(s, "[ccr:ref sha=")
	if start < 0 {
		return ""
	}
	end := strings.Index(s[start:], "]")
	if end < 0 {
		return ""
	}
	return s[start : start+end+1]
}

func toolCCRRender(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30CCR(s)
	if errMsg != "" {
		return nil, errMsg
	}
	text, msg := reqStringArg(args, "text")
	if msg != "" {
		return nil, "text: " + msg
	}
	// Store the full content under its real content hash and return
	// the marker form, exactly what the engine does on the serve
	// path (compress.ApplyCCR), so expansion round-trips.
	sum := sha256.Sum256([]byte(text))
	sha := hex.EncodeToString(sum[:])
	if err := store.Put(sha, text); err != nil {
		return nil, err.Error()
	}
	marker := compress.CCRRefMarker(sha)
	return toolResult(map[string]any{
		"marker": marker, "sha": sha, "bytes": len(text),
		"retrievable": func() bool { _, ok := store.Get(sha); return ok }(),
	}), ""
}

func toolCCRPrune(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30CCR(s)
	if errMsg != "" {
		return nil, errMsg
	}
	n, err := store.Prune()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"pruned": n}), ""
}

func toolCCRList(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30CCR(s)
	if errMsg != "" {
		return nil, errMsg
	}
	limit := 50
	if n, msg := g30OptInt(args, "limit"); msg != "" {
		return nil, "limit: " + msg
	} else if n > 0 {
		limit = n
	}
	markers, err := store.Recent(limit)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"count": len(markers), "markers": markers}), ""
}

func ccrTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "ccr_status", desc: "The compression marker store of this process: live marker count and the retrieval TTL, counted from the real store database.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCCRStatus},
		{name: "ccr_get", desc: "Retrieve stored content by retrieval sha (full or prefix) from the marker store. A miss reads as found=false, never as fabricated content.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"sha": map[string]any{"type": "string", "description": "Retrieval sha, full or prefix (required)"},
			},
			"required": []string{"sha"},
		}, scopes: []string{ScopeReadCompression}, handler: toolCCRGet},
		{name: "ccr_expand", desc: "Expand the [ccr:ref sha=...] markers in the given text back to their stored content, from the live marker store.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string", "description": "Text containing retrieval markers (required)"},
			},
			"required": []string{"text"},
		}, scopes: []string{ScopeReadCompression}, handler: toolCCRExpand},
		{name: "ccr_render", desc: "Store text in the marker store under its real content hash and return the retrieval marker for it — the same mechanism the compression engine uses on the serve path.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string", "description": "Content to store (required)"},
			},
			"required": []string{"text"},
		}, scopes: []string{ScopeManageCache}, handler: toolCCRRender},
		{name: "ccr_prune", desc: "DESTRUCTIVE: delete expired markers from the store and report how many were removed. Requires mcp:manage:cache AND mcp:destructive.", schema: emptySchema(), scopes: []string{ScopeManageCache, ScopeDestructive}, handler: toolCCRPrune},
		{name: "ccr_list", desc: "The most recent markers in the store with sizes and creation times, read live from the database.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{"type": "number", "description": "Maximum markers (default 50)"},
			},
		}, scopes: []string{ScopeReadCompression}, handler: toolCCRList},
	}
}

// ---------------------------------------------------------------------------
// singles
// ---------------------------------------------------------------------------

func toolSessionSnapshot(s *Server, args map[string]any) (map[string]any, string) {
	tools := s.visibleTools()
	active := s.src.ActiveCombo()
	return toolResult(map[string]any{
		"protocol_version": ProtocolVersion,
		"server_name":      ServerName,
		"server_version":   s.version,
		"identity_kind":    s.identity.Kind,
		"identity_id":      s.identity.ID,
		"identity_scopes":  len(s.identity.Scopes),
		"tools_advertised": len(tools),
		"active_combo":     active,
		"status":           s.src.Status(),
		"snapshot_at":      time.Now().UTC(),
	}), ""
}

func toolResilienceProfile(s *Server, args map[string]any) (map[string]any, string) {
	status := s.src.Status()
	db := s.src.DBHealth()
	cache := s.src.CacheStats()
	return toolResult(map[string]any{
		"providers":         status.Providers,
		"enabled_providers": status.EnabledProviders,
		"auto_router":       status.AutoRouter,
		"db_healthy":        db.Healthy,
		"db_files":          db.Files,
		"cache":             cache,
		"profiled_at":       time.Now().UTC(),
	}), ""
}

func toolPricingSync(s *Server, args map[string]any) (map[string]any, string) {
	models := s.src.Models()
	rows := []map[string]any{}
	priced := 0
	for _, m := range models {
		prompt, completion, known := s.src.ModelPrices(m.ProviderID, m.ID)
		row := map[string]any{
			"provider_id": m.ProviderID, "provider_name": m.ProviderName, "model": m.ID,
			"priced": known,
		}
		if known {
			priced++
			if prompt != nil {
				row["prompt_per_1m"] = *prompt
			}
			if completion != nil {
				row["completion_per_1m"] = *completion
			}
		}
		rows = append(rows, row)
	}
	return toolResult(map[string]any{
		"models": len(rows), "priced": priced, "unpriced": len(rows) - priced,
		"price_book": rows,
	}), ""
}

func toolProviderMetrics(s *Server, args map[string]any) (map[string]any, string) {
	stats := s.src.ModelStats()
	type providerAgg struct {
		Provider      string
		Requests      int
		OK            int
		LatencyWeight float64
		LatencyEvents int
	}
	agg := map[string]*providerAgg{}
	order := []string{}
	for _, st := range stats {
		a, ok := agg[st.Provider]
		if !ok {
			a = &providerAgg{Provider: st.Provider}
			agg[st.Provider] = a
			order = append(order, st.Provider)
		}
		a.Requests += st.Requests
		a.OK += st.OK
		if st.LatencyKnown {
			a.LatencyWeight += st.MeanLatencyMS * float64(st.LatencyEvents)
			a.LatencyEvents += st.LatencyEvents
		}
	}
	rows := []map[string]any{}
	for _, p := range order {
		a := agg[p]
		row := map[string]any{
			"provider": a.Provider, "requests": a.Requests, "ok": a.OK,
			"errors": a.Requests - a.OK,
		}
		if a.LatencyEvents > 0 {
			row["mean_latency_ms"] = a.LatencyWeight / float64(a.LatencyEvents)
			row["latency_events"] = a.LatencyEvents
		}
		rows = append(rows, row)
	}
	return toolResult(map[string]any{"count": len(rows), "providers": rows}), ""
}

func toolRouteRequest(s *Server, args map[string]any) (map[string]any, string) {
	model, msg := reqStringArg(args, "model")
	if msg != "" {
		return nil, "model: " + msg
	}
	promptTokens := 1000
	if n, msg := g30OptInt(args, "prompt_tokens"); msg != "" {
		return nil, "prompt_tokens: " + msg
	} else if n > 0 {
		promptTokens = n
	}
	maxOutput := 0
	if n, msg := g30OptInt(args, "max_output_tokens"); msg != "" {
		return nil, "max_output_tokens: " + msg
	} else if n > 0 {
		maxOutput = n
	}
	explanation, err := s.src.ExplainRoute(model)
	if err != nil {
		return nil, err.Error()
	}
	simulation, err := s.src.SimulateRoute(model, promptTokens)
	if err != nil {
		return nil, err.Error()
	}
	// Cost estimate for the FIRST attempt only, from the real price
	// book. Never a spend: nothing is called, nothing is recorded as
	// consumption — this is a decision + estimate, the same numbers
	// route_preview reports.
	cost := map[string]any{"cost_known": false}
	if len(simulation.Attempts) > 0 {
		first := simulation.Attempts[0]
		promptPrice, completionPrice, known := s.src.ModelPrices(first.Provider, first.Model)
		if known && promptPrice != nil {
			est := *promptPrice * float64(promptTokens) / 1_000_000
			cost["prompt_usd"] = est
			cost["cost_known"] = true
			if completionPrice != nil && maxOutput > 0 {
				cost["completion_usd"] = *completionPrice * float64(maxOutput) / 1_000_000
				cost["total_usd"] = est + *completionPrice*float64(maxOutput)/1_000_000
			}
		}
	}
	return toolResult(map[string]any{
		"model": model, "prompt_tokens": promptTokens, "max_output_tokens": maxOutput,
		"route": explanation, "simulation": simulation, "estimated_cost": cost,
		"note": "decision and estimate only: no provider call, no quota consumed",
	}), ""
}

// StrategyValidator is the optional Source capability test_combo
// needs: a live check that a strategy name is known. Production
// Sources validate through internal/strategy; a Source without the
// capability makes test_combo refuse to guess.
type StrategyValidator interface {
	MCPStrategyKnown(name string) bool
}

func toolTestCombo(s *Server, args map[string]any) (map[string]any, string) {
	members, errMsg := reqStringListArg(args, "members")
	if errMsg != "" {
		return nil, errMsg
	}
	strategyName, errMsg := optStringArg(args, "strategy")
	if errMsg != "" {
		return nil, errMsg
	}
	models := map[string]bool{}
	for _, m := range s.src.Models() {
		models[m.ID] = true
	}
	memberRows := []map[string]any{}
	usable := true
	for _, m := range members {
		ok := models[m]
		if !ok {
			usable = false
		}
		memberRows = append(memberRows, map[string]any{"member": m, "known_model": ok})
	}
	strategyOK := true
	strategyChecked := true
	if strategyName != "" {
		v, ok := s.src.(StrategyValidator)
		if !ok {
			return nil, "test_combo: strategy validation is not available in this process"
		}
		strategyOK = v.MCPStrategyKnown(strategyName)
		strategyChecked = strategyOK
		if !strategyOK {
			usable = false
		}
	}
	return toolResult(map[string]any{
		"members": memberRows, "strategy": strategyName,
		"strategy_known": strategyOK, "strategy_checked": strategyChecked,
		"usable": usable,
		"note":   "validation only: no combo was created or activated",
	}), ""
}

func singleTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "session_snapshot", desc: "A snapshot of this MCP session as it really is: protocol version, server version, caller identity kind and scope count, advertised tool count, active combo and live router status.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolSessionSnapshot},
		{name: "resilience_profile", desc: "The router's live resilience facts: provider counts, auto-router state, database health per file and the cache layer presence/counts, all read at call time.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolResilienceProfile},
		{name: "pricing_sync", desc: "The live price-book coverage for every model the router serves: which (provider, model) pairs are priced, with the real per-1M prices from the price book, and which are unpriced.", schema: emptySchema(), scopes: []string{ScopeReadCost}, handler: toolPricingSync},
		{name: "provider_metrics", desc: "Per-provider request/ok/error totals and measured mean latency, aggregated from the real ledger model stats.", schema: emptySchema(), scopes: []string{ScopeReadCost}, handler: toolProviderMetrics},
		{name: "route_request", desc: "Resolve one request to its real route: the live routing decision, the simulated fallback attempts at the given prompt size and the first-attempt cost estimate from the price book. Decision and estimate only: nothing is called and no quota is consumed.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"model":             map[string]any{"type": "string", "description": "Model to route (required)"},
				"prompt_tokens":     map[string]any{"type": "number", "description": "Prompt size for the estimate (default 1000)"},
				"max_output_tokens": map[string]any{"type": "number", "description": "Expected output size for the completion estimate"},
			},
			"required": []string{"model"},
		}, scopes: []string{ScopeReadRouting}, handler: toolRouteRequest},
		{name: "test_combo", desc: "Validate a proposed combo against the live model registry without creating anything: each member's existence as a known model and the strategy's validity, plus an overall usable verdict.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"members":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Combo member model ids (required)"},
				"strategy": map[string]any{"type": "string", "description": "Strategy name to validate"},
			},
			"required": []string{"members"},
		}, scopes: []string{ScopeReadRouting}, handler: toolTestCombo},
		{name: "research_query", desc: "Run a real research query through the configured research API and return its answer, results and citations unchanged. Requires RESEARCH_TOKEN.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Research query (required)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolResearchQuery},
	}
}

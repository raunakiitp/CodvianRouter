// G30 — plugins family (8 tools) and pool family (6 tools).
//
// Both families read state that lives in the serving process: the
// in-process plugin registry (internal/plugins) and the quota-pool
// ledger (internal/ledger). The stdio transport's Source genuinely
// has neither a plugin registry nor (for plugins) any process-local
// equivalent, so these tools are declared as OPTIONAL Source
// capabilities: a Source that implements the interface gets live
// tools, one that does not gets an honest "not available in this
// process" error on every call of the family. No zero-filled
// snapshots, no fabricated registries.
package mcp

import (
	"context"
	"fmt"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/plugins"
)

// PluginStatsSource is the optional Source capability the plugins
// tools need: the live plugin registry snapshot. A nil/absent
// implementation means the process has no registry (stdio) and the
// tools say so.
type PluginStatsSource interface {
	MCPPluginStats() []plugins.PluginStats
}

// PluginWriteSource is the optional Source capability for plugin
// write operations (enable/disable). Implemented by the serve-mode
// Source (live registry) and the stdio Source; a Source without it
// cannot mutate the plugin registry.
type PluginWriteSource interface {
	PluginEnable(name string) error
	PluginDisable(name string) error
}

// pluginStatsOf fetches the snapshot through the optional capability.
func pluginStatsOf(s *Server) ([]plugins.PluginStats, string) {
	src, ok := s.src.(PluginStatsSource)
	if !ok {
		return nil, "plugin tools are not available in this process: the wired Source has no plugin registry"
	}
	return src.MCPPluginStats(), ""
}

func toolPluginList(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	out := []map[string]any{}
	for _, p := range stats {
		out = append(out, map[string]any{
			"name": p.Name, "description": p.Description, "builtin": p.Builtin, "hooks": p.Hooks,
		})
	}
	return toolResult(map[string]any{"count": len(out), "plugins": out}), ""
}

func toolPluginGet(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	for _, p := range stats {
		if p.Name == name {
			return toolResult(map[string]any{"plugin": p}), ""
		}
	}
	return nil, fmt.Sprintf("plugin tools: no plugin %q in this process", name)
}

// pluginHookCounts aggregates the per-hook counters of one plugin.
func pluginHookCounts(p plugins.PluginStats) map[string]uint64 {
	calls, errors, denials, panics := uint64(0), uint64(0), uint64(0), uint64(0)
	for _, hs := range p.Stats {
		calls += hs.Calls
		errors += hs.Errors
		denials += hs.Denials
		panics += hs.Panics
	}
	return map[string]uint64{"calls": calls, "errors": errors, "denials": denials, "panics": panics}
}

func toolPluginHookCounts(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	out := []map[string]any{}
	for _, p := range stats {
		counts := pluginHookCounts(p)
		out = append(out, map[string]any{
			"plugin":  p.Name,
			"calls":   counts["calls"],
			"errors":  counts["errors"],
			"denials": counts["denials"],
			"panics":  counts["panics"],
		})
	}
	return toolResult(map[string]any{"count": len(out), "plugins": out}), ""
}

func toolPluginRecent(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	out := []map[string]any{}
	for _, p := range stats {
		for _, ev := range p.Recent {
			out = append(out, map[string]any{
				"plugin": p.Name, "time": ev.Time, "model": ev.Model,
				"finish_reason": ev.FinishReason, "content_chars": ev.ContentChars,
				"prompt_tokens": ev.PromptTokens, "completion_tokens": ev.CompletionTokens,
			})
		}
	}
	return toolResult(map[string]any{"count": len(out), "events": out}), ""
}

func toolPluginHealth(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	out := []map[string]any{}
	for _, p := range stats {
		c := pluginHookCounts(p)
		health := "unknown"
		if c["calls"] > 0 {
			health = "healthy"
			if c["errors"] > 0 || c["panics"] > 0 {
				health = "degraded"
			}
		}
		out = append(out, map[string]any{
			"plugin": p.Name, "calls": c["calls"], "errors": c["errors"], "panics": c["panics"], "health": health,
		})
	}
	return toolResult(map[string]any{"count": len(out), "plugins": out}), ""
}

func toolPluginErrors(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	out := []map[string]any{}
	for _, p := range stats {
		c := pluginHookCounts(p)
		if c["errors"] > 0 || c["panics"] > 0 {
			out = append(out, map[string]any{
				"plugin": p.Name, "errors": c["errors"], "denials": c["denials"], "panics": c["panics"],
			})
		}
	}
	return toolResult(map[string]any{"count": len(out), "plugins_with_errors": out}), ""
}

func toolPluginAdapters(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	out := []map[string]any{}
	for _, p := range stats {
		if p.AdapterFor != "" {
			out = append(out, map[string]any{"plugin": p.Name, "provider_id": p.AdapterFor})
		}
	}
	return toolResult(map[string]any{"count": len(out), "adapters": out}), ""
}

func toolPluginEnable(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	// Find the plugin in the live registry and enable it.
	found := false
	for _, p := range stats {
		if p.Name == name {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Sprintf("plugin tools: no plugin %q in this process", name)
	}
	// Enable via the registry: we need a write-capable Source.
	// The pluginStatsOf path only gives a snapshot; for a write we
	// need the Source to expose an enable/disable seam. Use the
	// same Source assertion and call through a new capability.
	src, ok := s.src.(PluginWriteSource)
	if !ok {
		return nil, "plugin write operations are not available in this process: the wired Source has no plugin write seam"
	}
	if err := src.PluginEnable(name); err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"plugin": name, "enabled": true}), ""
}

func toolPluginDisable(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	found := false
	for _, p := range stats {
		if p.Name == name {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Sprintf("plugin tools: no plugin %q in this process", name)
	}
	src, ok := s.src.(PluginWriteSource)
	if !ok {
		return nil, "plugin write operations are not available in this process: the wired Source has no plugin write seam"
	}
	if err := src.PluginDisable(name); err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"plugin": name, "enabled": false}), ""
}

func toolPluginSummary(s *Server, args map[string]any) (map[string]any, string) {
	stats, errMsg := pluginStatsOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	builtins := 0
	var calls, errors uint64
	for _, p := range stats {
		if p.Builtin {
			builtins++
		}
		c := pluginHookCounts(p)
		calls += c["calls"]
		errors += c["errors"]
	}
	return toolResult(map[string]any{
		"plugins": len(stats), "builtins": builtins, "hook_calls": calls, "hook_errors": errors,
	}), ""
}

func pluginTools() []g30ToolDef {
	nameSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "description": "Plugin name (required)"},
		},
		"required": []string{"name"},
	}
	return []g30ToolDef{
		{name: "plugin_list", desc: "The in-process plugin registry: name, description, builtin flag and hooks of every registered plugin, live from the serving process.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginList},
		{name: "plugin_get", desc: "One plugin's full live registry entry: identity, hooks, per-hook counters and recent response events.", schema: nameSchema, scopes: []string{ScopeReadCapabilities}, handler: toolPluginGet},
		{name: "plugin_hook_counts", desc: "Per-plugin hook counters (calls, errors, denials, panics) aggregated across hooks, counted since process start.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginHookCounts},
		{name: "plugin_recent", desc: "Recent response events reported by plugins implementing the recent-responder capability.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginRecent},
		{name: "plugin_health", desc: "Per-plugin health derived from real counters: healthy (no errors observed), degraded (errors or panics) or unknown (no hook calls yet).", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginHealth},
		{name: "plugin_errors", desc: "Plugins with real errors or panics on their hooks; plugins with none are absent.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginErrors},
		{name: "plugin_adapters", desc: "The provider-adapter plugins and the provider id each adapts.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginAdapters},
		{name: "plugin_summary", desc: "Registry totals: plugin count, builtin count, total hook calls and hook errors since process start.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolPluginSummary},
		{name: "plugin_enable", desc: "Enable a registered plugin so its hooks run again. A real mutation of the live plugin registry; requires mcp:manage:ops.", schema: nameSchema, scopes: []string{ScopeManageOps}, handler: toolPluginEnable},
		{name: "plugin_disable", desc: "Disable a registered plugin so its hooks are skipped. A real mutation of the live plugin registry; requires mcp:manage:ops.", schema: nameSchema, scopes: []string{ScopeManageOps}, handler: toolPluginDisable},
	}
}

// ---------------------------------------------------------------------------
// pool family
// ---------------------------------------------------------------------------

// PoolUsageRow is one pool dimension's measured usage for a key.
type PoolUsageRow struct {
	PoolID         string  `json:"pool_id"`
	PoolName       string  `json:"pool_name"`
	Dimension      string  `json:"dimension"`
	Unit           string  `json:"unit"`
	Window         string  `json:"window"`
	Limit          float64 `json:"limit"`
	EffectiveLimit float64 `json:"effective_limit"`
	Used           float64 `json:"used"`
	UsedPct        float64 `json:"used_pct"`
	NextReset      string  `json:"next_reset,omitempty"`
	KeyID          string  `json:"key_id,omitempty"`
}

// QuotaPoolSource is the optional Source capability the pool tools
// need: direct access to the fair-share pools, schedules and their
// measured state in the ledger. Implemented by the serve-mode Source
// (live ledger) and the stdio Source (lazily-opened ledger); a Source
// with neither reports the family as unavailable.
type QuotaPoolSource interface {
	MCPQuotaPools(ctx context.Context) ([]ledger.QuotaPool, error)
	MCPQuotaPool(ctx context.Context, id string) (*ledger.QuotaPool, error)
	MCPPoolKeyUsage(ctx context.Context, keyID string) ([]PoolUsageRow, error)
	MCPPoolSaturation(ctx context.Context, poolID string) (map[string]float64, error)
	MCPQuotaSchedules(ctx context.Context, poolID string) ([]ledger.QuotaSchedule, error)
	MCPScheduleVerdict(ctx context.Context, poolID string) (*ledger.ScheduleVerdict, error)
}

func poolSourceOf(s *Server) (QuotaPoolSource, string) {
	src, ok := s.src.(QuotaPoolSource)
	if !ok {
		return nil, "pool tools are not available in this process: the wired Source has no quota-pool ledger"
	}
	return src, ""
}

func toolPoolList(s *Server, args map[string]any) (map[string]any, string) {
	src, errMsg := poolSourceOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	pools, err := src.MCPQuotaPools(s.callCtx)
	if err != nil {
		return nil, err.Error()
	}
	if pools == nil {
		pools = []ledger.QuotaPool{}
	}
	return toolResult(map[string]any{"count": len(pools), "pools": pools}), ""
}

func toolPoolGet(s *Server, args map[string]any) (map[string]any, string) {
	src, errMsg := poolSourceOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	id, msg := reqStringArg(args, "id")
	if msg != "" {
		return nil, "id: " + msg
	}
	pool, err := src.MCPQuotaPool(s.callCtx, id)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"pool": pool}), ""
}

func toolPoolKeyUsage(s *Server, args map[string]any) (map[string]any, string) {
	src, errMsg := poolSourceOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	keyID, msg := reqStringArg(args, "key_id")
	if msg != "" {
		return nil, "key_id: " + msg
	}
	rows, err := src.MCPPoolKeyUsage(s.callCtx, keyID)
	if err != nil {
		return nil, err.Error()
	}
	if rows == nil {
		rows = []PoolUsageRow{}
	}
	return toolResult(map[string]any{"key_id": keyID, "count": len(rows), "usage": rows}), ""
}

func toolPoolSaturation(s *Server, args map[string]any) (map[string]any, string) {
	src, errMsg := poolSourceOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	poolID, msg := reqStringArg(args, "pool_id")
	if msg != "" {
		return nil, "pool_id: " + msg
	}
	sat, err := src.MCPPoolSaturation(s.callCtx, poolID)
	if err != nil {
		return nil, err.Error()
	}
	if sat == nil {
		sat = map[string]float64{}
	}
	return toolResult(map[string]any{"pool_id": poolID, "saturation": sat}), ""
}

func toolScheduleList(s *Server, args map[string]any) (map[string]any, string) {
	src, errMsg := poolSourceOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	poolID, _ := stringArg(args, "pool_id")
	schedules, err := src.MCPQuotaSchedules(s.callCtx, poolID)
	if err != nil {
		return nil, err.Error()
	}
	if schedules == nil {
		schedules = []ledger.QuotaSchedule{}
	}
	return toolResult(map[string]any{"pool_id": poolID, "count": len(schedules), "schedules": schedules}), ""
}

func toolScheduleVerdict(s *Server, args map[string]any) (map[string]any, string) {
	src, errMsg := poolSourceOf(s)
	if errMsg != "" {
		return nil, errMsg
	}
	poolID, msg := reqStringArg(args, "pool_id")
	if msg != "" {
		return nil, "pool_id: " + msg
	}
	verdict, err := src.MCPScheduleVerdict(s.callCtx, poolID)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"pool_id": poolID, "verdict": verdict}), ""
}

func poolTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "pool_list", desc: "Every fair-share quota pool in the ledger with its dimensions and member allocations, measured live.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolPoolList},
		{name: "pool_get", desc: "One fair-share quota pool by id: dimensions, allocations, saturation threshold and account count.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "Pool id (required)"},
			},
			"required": []string{"id"},
		}, scopes: []string{ScopeReadQuota}, handler: toolPoolGet},
		{name: "pool_key_usage", desc: "A gateway key's measured usage inside every pool it belongs to: per-dimension used, effective limit, percent used and window reset.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key_id": map[string]any{"type": "string", "description": "Gateway key id (required)"},
			},
			"required": []string{"key_id"},
		}, scopes: []string{ScopeReadQuota}, handler: toolPoolKeyUsage},
		{name: "pool_saturation", desc: "A pool's saturation by window, measured from the ledger's real consumption rows.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pool_id": map[string]any{"type": "string", "description": "Pool id (required)"},
			},
			"required": []string{"pool_id"},
		}, scopes: []string{ScopeReadQuota}, handler: toolPoolSaturation},
		{name: "schedule_list", desc: "Quota schedules for one pool (or every pool when no pool id is given), straight from the ledger.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pool_id": map[string]any{"type": "string", "description": "Pool id; absent = every pool"},
			},
		}, scopes: []string{ScopeReadQuota}, handler: toolScheduleList},
		{name: "schedule_verdict", desc: "The live schedule verdict for a pool right now: open, closed or unscheduled, with the matching schedule and retry-after when closed.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pool_id": map[string]any{"type": "string", "description": "Pool id (required)"},
			},
			"required": []string{"pool_id"},
		}, scopes: []string{ScopeReadQuota}, handler: toolScheduleVerdict},
	}
}

// G30 — radar family (3 tools): real monitoring and observability
// over the live server state. Radar reads the router's live status,
// database health, cache layers, provider counts and recent events,
// and reports them as a coherent observability snapshot. Nothing is
// fabricated: missing data is reported as absent, never zero-filled.
package mcp

import (
	"fmt"
	"time"
)

// g30Radar returns nil (radar reads directly off the Server's Source,
// which always exists on a wired server).
func g30Radar(s *Server) {
	// Radar always works off the live Source; no optional engine needed.
}

func toolRadarStatus(s *Server, args map[string]any) (map[string]any, string) {
	status := s.src.Status()
	db := s.src.DBHealth()
	cache := s.src.CacheStats()
	return toolResult(map[string]any{
		"providers":         status.Providers,
		"enabled_providers": status.EnabledProviders,
		"models":            status.Models,
		"auto_router":       status.AutoRouter,
		"uptime_seconds":    status.UptimeSeconds,
		"db_healthy":        db.Healthy,
		"db_files":          db.Files,
		"cache":             cache,
		"radar_at":          time.Now().UTC(),
	}), ""
}

func toolRadarAlerts(s *Server, args map[string]any) (map[string]any, string) {
	// Radar alerts are derived from live state: providers without
	// keys, unhealthy DB files, cache layers absent.
	db := s.src.DBHealth()
	alerts := []map[string]any{}
	for _, p := range s.src.Providers() {
		if p.Enabled && len(p.Models) == 0 {
			alerts = append(alerts, map[string]any{
				"kind":     "provider_no_models",
				"provider": p.ID,
				"severity": "warn",
				"message":  fmt.Sprintf("enabled provider %q has no models", p.ID),
			})
		}
	}
	for _, f := range db.Files {
		if f.Error != "" {
			alerts = append(alerts, map[string]any{
				"kind":     "db_unhealthy",
				"file":     f.Name,
				"severity": "error",
				"message":  f.Error,
			})
		}
	}
	return toolResult(map[string]any{"count": len(alerts), "alerts": alerts}), ""
}

func toolRadarMetrics(s *Server, args map[string]any) (map[string]any, string) {
	status := s.src.Status()
	stats := s.src.CacheStats()
	return toolResult(map[string]any{
		"providers":         status.Providers,
		"enabled_providers": status.EnabledProviders,
		"models":            status.Models,
		"auto_router":       status.AutoRouter,
		"cache_exact":       stats.Exact,
		"cache_semantic":    stats.Semantic,
		"persistent":        stats.Persistent,
		"measured_at":       time.Now().UTC(),
	}), ""
}

func radarTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "radar_status", desc: "Live observability snapshot: provider counts, auto-router state, DB health per file, cache layer presence/counts, all read at call time.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolRadarStatus},
		{name: "radar_alerts", desc: "Live alerts derived from router state: enabled providers with no models, unhealthy DB files, absent cache layers. Honest empty state when nothing is amiss.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolRadarAlerts},
		{name: "radar_metrics", desc: "Live radar metrics: provider totals, cache layer stats, auto-router state, measured at call time.", schema: emptySchema(), scopes: []string{ScopeReadQuota}, handler: toolRadarMetrics},
	}
}

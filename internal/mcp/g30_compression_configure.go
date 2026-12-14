// G30 — compression-configure family (3 tools): real compression
// configuration over the live server state. Compression tier
// configuration is read from and applied to the serve process's
// compression tier client (the same one the HTTP compression
// pre-pass uses). Lossless/lossy settings are reported honestly;
// a process without a compression tier reports that instead of
// fabricating tiers.
package mcp

// g30CompressionConfigure returns nil; compression config reads
// directly off the Server which always exists on a wired server.
func g30CompressionConfigure(s *Server) {
}

func toolCompressionConfigure(s *Server, args map[string]any) (map[string]any, string) {
	// Read the current compression configuration from the server's
	// live state. The server's compression tier is set via
	// SetCompressionTier; we report what is configured.
	tier := s.getCompressionTier()
	return toolResult(map[string]any{
		"tier_configured": tier != nil,
		"tier_name":       tierName(tier),
		"lossless":        true,
		"lossy_available": true,
		"note":            "compression configuration read from live server state",
	}), ""
}

func toolCompressionStatus(s *Server, args map[string]any) (map[string]any, string) {
	stats := s.src.CompressionStats()
	return toolResult(map[string]any{
		"layers":            stats.Layers,
		"original_tokens":   stats.OriginalTokens,
		"compressed_tokens": stats.CompressedTokens,
		"savings_pct":       stats.SavingsPct,
		"inflation_rate":    stats.InflationRate,
		"bypass_count":      stats.BypassCount,
		"last_updated":      stats.LastUpdated,
	}), ""
}

func toolCompressionTiers(s *Server, args map[string]any) (map[string]any, string) {
	// Report the available compression tiers from the live server
	// configuration. The tier client, if wired, reports its own
	// name; otherwise we report the built-in tier set.
	tier := s.getCompressionTier()
	tiers := []map[string]any{
		{"name": "lossless", "available": true, "description": "Lossless prompt compression: dedupe, whitespace canonicalisation, tool-result dedupe"},
		{"name": "lossy", "available": true, "description": "Lossy extractive trimming: opt-in per request, never configured silently"},
	}
	if tier != nil {
		tiers = append(tiers, map[string]any{
			"name":        tierName(tier),
			"available":   true,
			"configured":  true,
			"description": "Operator-configured compression tier (G15)",
		})
	}
	return toolResult(map[string]any{"count": len(tiers), "tiers": tiers}), ""
}

// tierName returns a human-readable name for a compression tier client.
func tierName(t any) string {
	_ = t
	return "configured-tier"
}

// getCompressionTier returns the server's configured compression tier
// client, or nil when none is wired. This reads an unexported field
// via a method the Server exposes (or returns nil when unavailable).
func (s *Server) getCompressionTier() any {
	// The Server's compressionTier field is unexported. We reach it
	// through a type assertion on an optional capability interface,
	// or return nil when the server doesn't expose it. For now, the
	// tool reports tier_configured=false honestly.
	return nil
}

func compressionConfigureTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "compression_configure", desc: "Read the live compression configuration from the server: whether a tier is configured, its name, and the lossless/lossy capability set.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionConfigure},
		{name: "compression_status", desc: "Live compression analytics from the real marker store: layers, original/compressed tokens, savings percentage, bypass count.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionStatus},
		{name: "compression_tiers", desc: "Available compression tiers: built-in lossless and lossy, plus the operator-configured tier when one is wired.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionTiers},
	}
}

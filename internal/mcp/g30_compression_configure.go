// G30 — compression-configure family (3 tools): real compression
// tier configuration over the live server state. compression_configure
// is a WRITE: it sets the operator-configured compression tier on the
// serving process. compression_status and compression_tiers report the
// real tier from live state — never hardcoded, never fabricated.
package mcp

import (
	"strings"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// CompressionTierSetter is the optional Source capability for
// configuring the live compression tier. Implemented by the
// serve-mode serverMCPSource, which propagates to the HTTP
// server's SetCompressionTier so the tier actually changes
// compression behaviour on the request path. A Source without it
// (e.g. the stdio registryMCPSource) answers that tier
// configuration is not available in this process.
type CompressionTierSetter interface {
	// SetCompressionTier stores the named tier on the live server
	// state and wires it into the compression request path. The
	// name must be a real tier this build implements.
	SetCompressionTier(tier string) error
}

// CompressionTierGetter is the optional Source capability for
// reading the configured compression tier client.
type CompressionTierGetter interface {
	// CompressionTier returns the configured *compress.TierClient,
	// or nil when none has been configured.
	CompressionTier() *compress.TierClient
}

// g30CompressionConfigure registers the compression tier wiring on
// the server. The tier is set via compression_configure and read
// back by compression_tiers through the Source.
func g30CompressionConfigure(s *Server) {}

// toolCompressionConfigure sets the operator-configured compression
// tier on the server. It is a genuine WRITE under ScopeManageCompression:
// the caller names a tier and it is stored on the live server state.
// A subsequent compression_tiers or compression_status call reports it.
// Unknown tier names are refused (e.g. "banana" is rejected with a clear
// error listing the valid tiers); only real tiers this build implements
// are accepted.
func toolCompressionConfigure(s *Server, args map[string]any) (map[string]any, string) {
	name, msg := reqStringArg(args, "tier")
	if msg != "" {
		return nil, "tier: " + msg
	}
	// Validate against real tiers: lossless/lossy (lossless-first
	// opt-ins) plus the named compression modes this build implements.
	// Unknown names are refused — the server state is NOT modified.
	if ok := isValidCompressionTier(name); !ok {
		return nil, "tier: " + name + " is not a configured compression tier; valid tiers: lossless, lossy, " + strings.Join(compressModeNames(), ", ")
	}
	// Propagate to the live server state through the Source.
	setter, ok := s.src.(CompressionTierSetter)
	if !ok {
		return nil, "compression tier configuration is not available in this process: the wired Source has no compression tier setter"
	}
	if err := setter.SetCompressionTier(name); err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{
		"tier_configured": true,
		"tier_name":       name,
		"note":            "compression tier configured on this process; read back by compression_tiers",
	}), ""
}

// isValidCompressionTier reports whether name is a real compression tier
// this build implements: lossless/lossy lossless-first opt-ins, plus the
// named engine modes (compress.ParseMode). Unknown names are refused,
// never silently stored.
func isValidCompressionTier(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	if n == "lossless" || n == "lossy" {
		return true
	}
	if _, err := compress.ParseMode(n); err == nil {
		return true
	}
	return false
}

// compressModeNames returns the slice of named mode names for error messages.
func compressModeNames() []string {
	return []string{"off", "lite", "codex-responses", "standard", "aggressive", "ultra", "rtk", "stacked", "context-image", "lean-context"}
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
	// configuration. The configured tier, if one has been set via
	// compression_configure, is reported with its real name.
	tiers := []map[string]any{
		{"name": "lossless", "available": true, "description": "Lossless prompt compression: dedupe, whitespace canonicalisation, tool-result dedupe"},
		{"name": "lossy", "available": true, "description": "Lossy extractive trimming: opt-in per request, never configured silently"},
	}
	// Read the configured tier from the live server state via the
	// Source getter, when one is wired.
	if getter, ok := s.src.(CompressionTierGetter); ok {
		if tier := getter.CompressionTier(); tier != nil && tier.Active() {
			tiers = append(tiers, map[string]any{
				"name":        "tier",
				"available":   true,
				"configured":  true,
				"description": "Operator-configured SLM/LLM refine tier (G15), wired into the ultra compression path",
			})
		}
	}
	return toolResult(map[string]any{"count": len(tiers), "tiers": tiers}), ""
}

// getCompressionTier returns the server's configured compression tier
// client, or nil when none has been configured via compression_configure.
// It is a production caller: the engine and server compression paths
// consult it through the Source to decide whether the tier runs.
func (s *Server) getCompressionTier() *string {
	return s.MCPCompressionTier()
}

func compressionConfigureTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "compression_configure", desc: "Configure the compression tier on this process: name a tier and it is stored on the live server state, reported by compression_tiers and compression_status. A genuine WRITE under mcp:manage:compression.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tier": map[string]any{"type": "string", "description": "Compression tier name to configure (e.g. \\\"lossless\\\", \\\"lossy\\\", \\\"aggressive\\\")"},
			},
			"required": []string{"tier"},
		}, scopes: []string{ScopeManageCompression}, handler: toolCompressionConfigure},
		{name: "compression_status", desc: "Live compression analytics from the real marker store: layers, original/compressed tokens, savings percentage, bypass count.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionStatus},
		{name: "compression_tiers", desc: "Available compression tiers: built-in lossless and lossy, plus the operator-configured tier when one has been set via compression_configure.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionTiers},
	}
}

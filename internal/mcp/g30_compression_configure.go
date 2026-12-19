// G30 — compression-configure family (3 tools): operator
// compression-tier configuration over the live server state.
// compression_configure is a WRITE: the named tier becomes the
// operator default on the serving process — requests carrying no
// compression signal of their own run that tier's pipeline, and
// "ultra" arms the SLM/LLM refine tier. compression_tiers and
// compression_status report the tier actually in force — never
// hardcoded, never fabricated.
package mcp

import (
	"strings"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// CompressionTierSetter is the optional Source capability for
// configuring the operator compression tier. Implemented by the
// serve-mode serverMCPSource, which applies the tier to the HTTP
// server so the named tier changes compression behaviour on the
// request path. A Source without it (e.g. the stdio
// registryMCPSource) answers that tier configuration is not
// available in this process.
type CompressionTierSetter interface {
	// SetCompressionTier applies the named operator tier to the
	// live server state. The name must be a real tier this build
	// implements; "lossy" is refused (lossy trimming is a
	// per-request opt-in, never an operator default).
	SetCompressionTier(tier string) error
}

// CompressionTierState is the operator compression-tier state a
// Source reports: the configured tier name ("" before any
// configure call), the default engine mode it applies to
// requests carrying no compression signal, and whether the
// SLM/LLM refine tier is armed for ultra requests.
type CompressionTierState struct {
	TierName     string
	DefaultMode  string
	RefineActive bool
}

// CompressionTierStateGetter is the optional Source capability
// for reading the operator compression-tier state in force.
type CompressionTierStateGetter interface {
	CompressionTierState() CompressionTierState
}

// CompressionTierGetter is the optional Source capability for
// reading the configured refine tier client.
type CompressionTierGetter interface {
	// CompressionTier returns the configured *compress.TierClient,
	// or nil when none has been configured.
	CompressionTier() *compress.TierClient
}

// compressionTierState reads the operator tier state from the
// Source: the state getter when wired, else the refine client
// alone (an unnamed startup-installed refine tier).
func compressionTierState(s *Server) CompressionTierState {
	if getter, ok := s.src.(CompressionTierStateGetter); ok {
		return getter.CompressionTierState()
	}
	if getter, ok := s.src.(CompressionTierGetter); ok {
		return CompressionTierState{RefineActive: getter.CompressionTier().Active()}
	}
	return CompressionTierState{}
}

// toolCompressionConfigure sets the operator compression tier on
// the server. It is a genuine WRITE under ScopeManageCompression:
// the caller names a tier and the live server state changes —
// subsequent requests carrying no compression signal of their
// own run that tier's pipeline. Unknown tier names are refused
// with the valid list; "lossy" is refused with the reason
// (lossy trimming is a per-request opt-in, never an operator
// default). A refused configure never modifies server state.
func toolCompressionConfigure(s *Server, args map[string]any) (map[string]any, string) {
	name, msg := reqStringArg(args, "tier")
	if msg != "" {
		return nil, "tier: " + msg
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "lossy" {
		return nil, "tier: lossy trimming is a per-request opt-in (compression.lossy_max_prompt_tokens), never an operator default; name \"lossless\", \"off\", or an engine mode instead"
	}
	if ok := isValidCompressionTier(n); !ok {
		return nil, "tier: " + name + " is not a compression tier this build implements; valid tiers: lossless, " + strings.Join(compressModeNames(), ", ")
	}
	setter, ok := s.src.(CompressionTierSetter)
	if !ok {
		return nil, "compression tier configuration is not available in this process: the wired Source has no compression tier setter"
	}
	if err := setter.SetCompressionTier(n); err != nil {
		return nil, err.Error()
	}
	state := compressionTierState(s)
	return toolResult(map[string]any{
		"tier_configured": true,
		"tier_name":       state.TierName,
		"default_mode":    state.DefaultMode,
		"refine_active":   state.RefineActive,
		"note":            "operator compression tier in force on this process; requests with no compression signal of their own run it; read back by compression_tiers and compression_status",
	}), ""
}

// isValidCompressionTier reports whether name is an operator
// tier this build implements: the "lossless" default plus the
// named engine modes (compress.ParseMode, which includes
// "off"). Unknown names are refused, never silently stored.
func isValidCompressionTier(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	if n == "lossless" {
		return true
	}
	if _, err := compress.ParseMode(n); err == nil {
		return true
	}
	return false
}

// compressModeNames returns the engine mode names ParseMode
// accepts, for error messages and the tool description.
func compressModeNames() []string {
	return []string{"off", "lite", "codex-responses", "standard", "aggressive", "ultra", "rtk", "stacked", "context-image", "lean-context"}
}

func toolCompressionStatus(s *Server, args map[string]any) (map[string]any, string) {
	stats := s.src.CompressionStats()
	state := compressionTierState(s)
	return toolResult(map[string]any{
		"layers":            stats.Layers,
		"original_tokens":   stats.OriginalTokens,
		"compressed_tokens": stats.CompressedTokens,
		"savings_pct":       stats.SavingsPct,
		"inflation_rate":    stats.InflationRate,
		"bypass_count":      stats.BypassCount,
		"last_updated":      stats.LastUpdated,
		"operator_tier": map[string]any{
			"tier_name":     state.TierName,
			"default_mode":  state.DefaultMode,
			"refine_active": state.RefineActive,
		},
	}), ""
}

func toolCompressionTiers(s *Server, args map[string]any) (map[string]any, string) {
	// Report the compression tiers from the live server state:
	// the two built-in flavours, plus the operator tier actually
	// in force under its real name when one has been configured.
	state := compressionTierState(s)
	tiers := []map[string]any{
		{"name": "lossless", "available": true, "description": "Lossless prompt compression: dedupe, whitespace canonicalisation, tool-result dedupe"},
		{"name": "lossy", "available": true, "description": "Lossy extractive trimming: per-request opt-in only (compression.lossy_max_prompt_tokens), never an operator default"},
	}
	if state.TierName == "lossless" {
		// The built-in lossless row IS the configured tier; mark
		// it instead of appending a duplicate-named row.
		tiers[0]["configured"] = true
		tiers[0]["default_mode"] = state.DefaultMode
		tiers[0]["refine_active"] = state.RefineActive
		tiers[0]["description"] = compressionTierDescription(state)
	} else if state.TierName != "" {
		tiers = append(tiers, map[string]any{
			"name":          state.TierName,
			"available":     true,
			"configured":    true,
			"default_mode":  state.DefaultMode,
			"refine_active": state.RefineActive,
			"description":   compressionTierDescription(state),
		})
	}
	return toolResult(map[string]any{
		"count": len(tiers),
		"tiers": tiers,
		"operator_default": map[string]any{
			"tier_name":     state.TierName,
			"default_mode":  state.DefaultMode,
			"refine_active": state.RefineActive,
		},
	}), ""
}

// compressionTierDescription describes what the configured
// operator tier does on the request path.
func compressionTierDescription(state CompressionTierState) string {
	switch state.TierName {
	case "off":
		return "Operator default cleared and refine tier disarmed: only a request's own compression signal or the config file's per-model list compresses"
	case "lossless":
		return "Requests with no compression signal of their own get the lossless steps by default"
	default:
		desc := "Requests with no compression signal of their own run the " + state.DefaultMode + " pipeline by default; lossy steps still require the request's own lossy budget"
		if state.TierName == "ultra" {
			if state.RefineActive {
				desc += "; the SLM/LLM refine tier is armed from the config file's endpoints"
			} else {
				desc += "; no refine tier endpoint is configured, so ultra runs heuristic-only"
			}
		}
		return desc
	}
}

func compressionConfigureTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "compression_configure", desc: "Set the operator compression tier on this process: the named tier becomes the default pipeline for requests carrying no compression signal of their own (a request's own mode, opt-out, or lossy budget always wins), \"ultra\" arms the SLM/LLM refine tier, and \"off\" clears the default and disarms the refine tier. Reported by compression_tiers and compression_status. A genuine WRITE under mcp:manage:compression.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tier": map[string]any{"type": "string", "description": "Operator compression tier: \"lossless\" or an engine mode (\"off\", \"lite\", \"standard\", \"aggressive\", \"ultra\", \"rtk\", \"stacked\", \"codex-responses\", \"context-image\", \"lean-context\")"},
			},
			"required": []string{"tier"},
		}, scopes: []string{ScopeManageCompression}, handler: toolCompressionConfigure},
		{name: "compression_status", desc: "Live compression analytics from the real marker store: layers, original/compressed tokens, savings percentage, bypass count, plus the operator compression tier in force.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionStatus},
		{name: "compression_tiers", desc: "Compression tiers: the built-in lossless and lossy flavours, plus the operator tier in force under its real name when one has been set via compression_configure.", schema: emptySchema(), scopes: []string{ScopeReadCompression}, handler: toolCompressionTiers},
	}
}

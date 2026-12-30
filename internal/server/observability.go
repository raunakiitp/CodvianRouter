// Observability feed (GET /dashboard/observability).
//
// Surfaces the engine's observability accessors — PredictiveTTFT,
// LastRelayStatus, CompressionPoolSubmitted, LedgerRecordAttempts,
// SessionLimitsInstalled — plus the provider-package cache stats
// (EntraTokenCacheStats, VertexMintCoolingDown) — as a single live
// JSON payload. Every value is read from the running engine at
// request time; nothing is estimated, cached, or invented.
//
// The engine accessors are reached through interface probing: an
// engine that does not implement observabilityReporter (a test
// double, or a degraded wrapper) answers the honest zero state for
// each accessor, never an invented number. The package-level cache
// stats always report live in-process totals.
//
// Tier 3 MANAGEMENT, auth-exempt like the other dashboard feeds:
// counters, timers and booleans only — no keys, no message content,
// no provider secrets.
package server

import (
	"net/http"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// observabilityReporter is optionally implemented by engines that
// expose the observability accessors (router.Engine).
type observabilityReporter interface {
	AllTTFTStats() []router.TTFTStat
	LastRelayStatus() (router.RelayStatus, bool)
	CompressionPoolSubmitted() uint64
	LedgerRecordAttempts() uint64
	SessionLimitsInstalled() bool
}

// entraCacheStats is the shared Entra minted-token cache's live
// totals, surfaced from provider.EntraTokenCacheStats.
type entraCacheStats struct {
	Mints int64 `json:"mints"`
	Hits  int64 `json:"hits"`
	Keys  int   `json:"keys"`
}

// observabilityResponse is the GET /dashboard/observability payload.
type observabilityResponse struct {
	PredictiveTTFT           []router.TTFTStat `json:"predictive_ttft"`
	LastRelayStatus          *relayStatusEntry `json:"last_relay_status"`
	CompressionPoolSubmitted uint64            `json:"compression_pool_submitted"`
	LedgerRecordAttempts     uint64            `json:"ledger_record_attempts"`
	EntraTokenCacheStats     entraCacheStats   `json:"entra_token_cache_stats"`
	VertexMintCoolingDown    int               `json:"vertex_mint_cooling_down"`
	SessionLimitsInstalled   bool              `json:"session_limits_installed"`
}

// relayStatusEntry is a JSON-safe copy of router.RelayStatus for the
// observability feed. nil when no context-relay request has run yet.
type relayStatusEntry struct {
	Attempts          int    `json:"attempts"`
	FromProvider      string `json:"from_provider"`
	FromModel         string `json:"from_model"`
	HandoffActive     bool   `json:"handoff_active"`
	HandoffSummarised bool   `json:"handoff_summarised"`
	DegradeReason     string `json:"degrade_reason"`
	Messages          int    `json:"messages"`
}

// observabilityFeed builds the live observability payload from the
// engine's accessors and the provider package's cache stats.
func (s *Server) observabilityFeed() observabilityResponse {
	resp := observabilityResponse{}

	if rep, ok := s.engine.(observabilityReporter); ok && rep != nil {
		resp.PredictiveTTFT = rep.AllTTFTStats()
		if st, ok := rep.LastRelayStatus(); ok {
			resp.LastRelayStatus = &relayStatusEntry{
				Attempts:          st.Attempts,
				FromProvider:      st.FromProvider,
				FromModel:         st.FromModel,
				HandoffActive:     st.HandoffActive,
				HandoffSummarised: st.HandoffSummarised,
				DegradeReason:     st.DegradeReason,
				Messages:          st.Messages,
			}
		}
		resp.CompressionPoolSubmitted = rep.CompressionPoolSubmitted()
		resp.LedgerRecordAttempts = rep.LedgerRecordAttempts()
		resp.SessionLimitsInstalled = rep.SessionLimitsInstalled()
	}

	mints, hits, keys := provider.EntraTokenCacheStats()
	resp.EntraTokenCacheStats = entraCacheStats{Mints: mints, Hits: hits, Keys: keys}
	resp.VertexMintCoolingDown = provider.VertexMintCoolingDown()

	return resp
}

// handleDashboardObservability serves GET /dashboard/observability.
func (s *Server) handleDashboardObservability(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.observabilityFeed())
}

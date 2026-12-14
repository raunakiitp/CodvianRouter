// Observability server tests (Lane B21): the live GET
// /dashboard/observability feed against the real engine accessors and
// the provider package's cache stats. Every value must come from live
// in-process state — never an estimate, never a placeholder.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// obsMockEngine implements server.Engine plus every observability
// accessor, so the feed's interface probing can be exercised with
// known live values.
type obsMockEngine struct {
	ttftStats      []router.TTFTStat
	lastRelay      *router.RelayStatus
	compression    uint64
	ledgerAttempts uint64
	sessionLimits  bool
}

func (m obsMockEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: "ok"}, nil
}

func (m obsMockEngine) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: "ok"}, nil
}

func (m obsMockEngine) AllTTFTStats() []router.TTFTStat { return m.ttftStats }
func (m obsMockEngine) LastRelayStatus() (router.RelayStatus, bool) {
	if m.lastRelay == nil {
		return router.RelayStatus{}, false
	}
	return *m.lastRelay, true
}
func (m obsMockEngine) CompressionPoolSubmitted() uint64 { return m.compression }
func (m obsMockEngine) LedgerRecordAttempts() uint64     { return m.ledgerAttempts }
func (m obsMockEngine) SessionLimitsInstalled() bool     { return m.sessionLimits }

// nonObsEngine implements server.Engine but none of the observability
// accessors — the feed must answer the honest zero state for it.
type nonObsEngine struct{}

func (nonObsEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: "ok"}, nil
}

func (nonObsEngine) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: "ok"}, nil
}

func obsFeed(t *testing.T, srv *Server) observabilityResponse {
	t.Helper()
	rec := doReq(t, srv, http.MethodGet, "/dashboard/observability", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/observability status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var resp observabilityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode observability: %v (body %s)", err, rec.Body.String())
	}
	return resp
}

// TestServerObservabilityFeed: real engine reports live accessor
// values; non-reporting engine answers honest zeros.
func TestServerObservabilityFeed(t *testing.T) {
	// Real engine: no providers yet, nothing has run.
	eng := router.NewEngine(map[string]provider.Client{}, nil, router.Config{
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "a", Model: model}}
		},
	})
	srv := newTestServer(t, eng)
	resp := obsFeed(t, srv)

	if resp.CompressionPoolSubmitted != 0 {
		t.Errorf("compression_pool_submitted = %d, want 0 (nothing submitted yet)", resp.CompressionPoolSubmitted)
	}
	if resp.LedgerRecordAttempts != 0 {
		t.Errorf("ledger_record_attempts = %d, want 0 (nothing attempted yet)", resp.LedgerRecordAttempts)
	}
	if resp.SessionLimitsInstalled {
		t.Error("session_limits_installed = true, want false (no tracker installed)")
	}
	if resp.LastRelayStatus != nil {
		t.Errorf("last_relay_status = %+v, want nil (no relay has run)", resp.LastRelayStatus)
	}
	if len(resp.PredictiveTTFT) != 0 {
		t.Errorf("predictive_ttft = %d entries, want 0 (no samples recorded)", len(resp.PredictiveTTFT))
	}
	if resp.EntraTokenCacheStats.Keys != 0 {
		t.Errorf("entra_token_cache_stats.keys = %d, want 0 (no credentials cached)", resp.EntraTokenCacheStats.Keys)
	}
	if resp.VertexMintCoolingDown != 0 {
		t.Errorf("vertex_mint_cooling_down = %d, want 0 (no keys in cooldown)", resp.VertexMintCoolingDown)
	}

	// Bite proof: record a real TTFT sample through the engine, then
	// confirm the feed reports it. PredictiveTTFT's data path is
	// recordTTFT -> ttftStats.add -> PredictiveTTFT/AllTTFTStats.
	eng.RecordTTFT("prov-a", 300*time.Millisecond)
	eng.RecordTTFT("prov-a", 320*time.Millisecond)
	eng.RecordTTFT("prov-a", 280*time.Millisecond)
	resp = obsFeed(t, srv)
	if len(resp.PredictiveTTFT) != 1 {
		t.Fatalf("predictive_ttft = %d entries, want 1 after recording samples", len(resp.PredictiveTTFT))
	}
	tt := resp.PredictiveTTFT[0]
	if tt.ProviderID != "prov-a" {
		t.Errorf("predictive_ttft[0].provider_id = %q, want prov-a", tt.ProviderID)
	}
	if tt.Samples != 3 {
		t.Errorf("predictive_ttft[0].samples = %d, want 3", tt.Samples)
	}
	if tt.AvgMs < 290 || tt.AvgMs > 310 {
		t.Errorf("predictive_ttft[0].avg_ms = %.1f, want ~300 ms", tt.AvgMs)
	}

	// Bite proof: ledger record attempts is a live counter.
	eng.RecordLedgerAttempt()
	resp = obsFeed(t, srv)
	if resp.LedgerRecordAttempts != 1 {
		t.Errorf("ledger_record_attempts = %d, want 1 after one RecordAttempt", resp.LedgerRecordAttempts)
	}

	// Non-reporting engine answers honest zeros, never invented.
	resp = obsFeed(t, newTestServer(t, nonObsEngine{}))
	if resp.CompressionPoolSubmitted != 0 || resp.LedgerRecordAttempts != 0 || resp.SessionLimitsInstalled || resp.LastRelayStatus != nil || len(resp.PredictiveTTFT) != 0 || resp.EntraTokenCacheStats.Keys != 0 || resp.VertexMintCoolingDown != 0 {
		t.Errorf("non-reporting feed = %+v, want all zeros/empty", resp)
	}
}

// TestServerObservabilityRouteRegistered: the observability feed is
// a registered route (call-site guard): it answers through the real
// ServeHTTP chain.
func TestServerObservabilityRouteRegistered(t *testing.T) {
	eng := router.NewEngine(map[string]provider.Client{}, nil, router.Config{
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "a", Model: model}}
		},
	})
	srv := newTestServer(t, eng)

	// GET answers 200 through the real handler chain.
	rec := doReq(t, srv, http.MethodGet, "/dashboard/observability", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/observability status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}

	// Non-GET is method-not-allowed.
	rec = doReq(t, srv, http.MethodPost, "/dashboard/observability", "", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /dashboard/observability status = %d, want 405 (body %s)", rec.Code, rec.Body.String())
	}
}

// Lane G28: modality-bridge settings page (Vision / Audio / Video tabs).
//
//   - TestModalityBridgePageTabs: the settings page route and the live feed
//     route are registered for real (the 501 stubs are gone) and the served
//     dashboard carries the three tabs.
//   - TestModalityBridgeFeed: GET /dashboard/feeds/modality-bridge reports
//     per-modality bridge status, enablement, models/endpoints and the
//     modality.Stats snapshot.
//   - TestModalityBridgeTogglePersists: the on/off toggle is wired to the
//     real config value through PATCH /api/settings/modality, the existing
//     settings-save path (persisted via persistConfig).
package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/modality"
)

// mbEngine is fakeEngine plus the optional ModalityStats sink the feed reads.
type mbEngine struct {
	*fakeEngine
	st *modality.Stats
}

func (e mbEngine) ModalityStats() *modality.Stats { return e.st }

type mbFeed struct {
	Modalities []mbRow `json:"modalities"`
	Stats      mbStats `json:"stats"`
}

type mbRow struct {
	Modality  string `json:"modality"`
	Enabled   bool   `json:"enabled"`
	Status    string `json:"status"`
	ConfigKey string `json:"config_key,omitempty"`
	Model     string `json:"model,omitempty"`
	Provider  string `json:"provider,omitempty"`
}

type mbStats struct {
	DescribesAttempted   int `json:"describes_attempted"`
	DescribesSucceeded   int `json:"describes_succeeded"`
	DescribesFailed      int `json:"describes_failed"`
	TranscribesAttempted int `json:"transcribes_attempted"`
	TranscribesSucceeded int `json:"transcribes_succeeded"`
	TranscribesFailed    int `json:"transcribes_failed"`
	CacheHits            int `json:"cache_hits"`
	CacheMisses          int `json:"cache_misses"`
	Direct               int `json:"direct"`
	Reroute              int `json:"reroute"`
	Unbridged            int `json:"unbridged"`
	Describe             int `json:"describe"`
	Transcribe           int `json:"transcribe"`
}

// TestModalityBridgePageTabs: the stubs are out, the real routes are in the
// guard table, and the served settings page carries Vision/Audio/Video tabs.
func TestModalityBridgePageTabs(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})

	// The page route serves the dashboard SPA.
	rec := doReq(t, srv, http.MethodGet, "/dashboard/settings/modality-bridge", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/settings/modality-bridge: status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Codvian Router", `data-view="settings"`,
		`data-mb-tab="vision"`, `data-mb-tab="audio"`, `data-mb-tab="video"`,
		`id="mbToggle-vision"`, `id="mbToggle-audio"`, `id="mbToggle-video"`,
		"bridges.describe.enabled", "bridges.transcribe.enabled", "bridges.video"} {
		if !strings.Contains(body, want) {
			t.Errorf("served settings page missing %q", want)
		}
	}
	// The feed route answers live (exempt read-only feed, like the others).
	rec = doReq(t, srv, http.MethodGet, "/dashboard/feeds/modality-bridge", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/feeds/modality-bridge: status = %d, want 200", rec.Code)
	}
	var f mbFeed
	if err := json.NewDecoder(rec.Body).Decode(&f); err != nil {
		t.Fatalf("feed body is not JSON: %v", err)
	}
	if len(f.Modalities) != 3 {
		t.Fatalf("feed has %d modalities, want 3 (vision, audio, video)", len(f.Modalities))
	}

	// Guard table: real routes registered, stubs gone (no other stub touched).
	have := map[string]bool{}
	for _, r := range RouteTable() {
		have[r.Method+" "+r.Path] = true
	}
	for _, want := range []string{"GET /dashboard/settings/modality-bridge", "GET /dashboard/feeds/modality-bridge", "PATCH /api/settings/modality"} {
		if !have[want] {
			t.Errorf("guard table missing route %q", want)
		}
	}
	// The GET stub is gone; only the real PATCH settings-save path remains.
	if have["GET /api/settings/modality"] {
		t.Errorf("guard table still contains the 501 stub GET /api/settings/modality")
	}
}

// TestModalityBridgeFeed: the feed reports per-modality status, enablement,
// models/endpoints and the live modality.Stats snapshot.
func TestModalityBridgePageFeed(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Bridges = &config.BridgesConfig{
		Enable:     true,
		Describe:   &config.BridgeModel{Enabled: true, Model: "gpt-4o", Provider: "openai"},
		Transcribe: &config.BridgeModel{Enabled: true, Model: "whisper-1", Provider: "openai"},
		Video:      true,
	}
	st := &modality.Stats{}
	st.RecordDescribe(true)
	st.RecordDescribe(true)
	st.RecordDescribe(false)
	st.RecordTranscribe(true)
	st.RecordTranscribe(false)
	st.RecordCacheHit()
	st.RecordCacheHit()
	st.RecordCacheMiss()
	st.RecordDecision(modality.Direct)
	st.RecordDecision(modality.Reroute)
	st.RecordDecision(modality.Unbridged)
	st.RecordDecision(modality.Describe)

	_, adminKey := issueScopedKey(t, cfg, "bridge-admin", []string{"chat", "models", "admin"})
	srv := newTestServer(t, &mbEngine{fakeEngine: &fakeEngine{}, st: st}, WithConfig(cfg))
	rec := doReq(t, srv, http.MethodGet, "/dashboard/feeds/modality-bridge", "", adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/feeds/modality-bridge: status = %d, want 200", rec.Code)
	}
	var f mbFeed
	if err := json.NewDecoder(rec.Body).Decode(&f); err != nil {
		t.Fatalf("feed body is not JSON: %v", err)
	}
	byMod := map[string]mbRow{}
	for _, m := range f.Modalities {
		byMod[m.Modality] = m
	}
	if v := byMod["vision"]; !v.Enabled || v.Model != "gpt-4o" || v.Provider != "openai" {
		t.Errorf("vision row = %+v, want enabled with gpt-4o via openai", v)
	}
	if a := byMod["audio"]; !a.Enabled || a.Model != "whisper-1" || a.Provider != "openai" {
		t.Errorf("audio row = %+v, want enabled with whisper-1 via openai", a)
	}
	if v := byMod["video"]; !v.Enabled {
		t.Errorf("video row = %+v, want enabled", v)
	}
	for _, m := range f.Modalities {
		if !strings.Contains(m.Status, "enabled") {
			t.Errorf("%s status %q should report enabled", m.Modality, m.Status)
		}
	}
	s := f.Stats
	if s.DescribesAttempted != 3 || s.DescribesSucceeded != 2 || s.DescribesFailed != 1 {
		t.Errorf("describe stats = %d/%d/%d, want 3/2/1", s.DescribesAttempted, s.DescribesSucceeded, s.DescribesFailed)
	}
	if s.TranscribesAttempted != 2 || s.TranscribesSucceeded != 1 || s.TranscribesFailed != 1 {
		t.Errorf("transcribe stats = %d/%d/%d, want 2/1/1", s.TranscribesAttempted, s.TranscribesSucceeded, s.TranscribesFailed)
	}
	if s.CacheHits != 2 || s.CacheMisses != 1 {
		t.Errorf("cache = %d hits / %d misses, want 2 / 1", s.CacheHits, s.CacheMisses)
	}
	if s.Direct != 1 || s.Reroute != 1 || s.Unbridged != 1 || s.Describe != 1 || s.Transcribe != 0 {
		t.Errorf("decisions = direct %d reroute %d unbridged %d describe %d transcribe %d, want 1/1/1/1/0",
			s.Direct, s.Reroute, s.Unbridged, s.Describe, s.Transcribe)
	}
}

// TestModalityBridgeTogglePersists: flipping a toggle persists the real
// config value through PATCH /api/settings/modality (the existing
// settings-save path), and the feed reflects it.
func TestModalityBridgePageTogglePersists(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Bridges = &config.BridgesConfig{
		Enable:   true,
		Describe: &config.BridgeModel{Enabled: false, Model: "gpt-4o", Provider: "openai"},
	}
	var persisted int
	_, adminKey := issueScopedKey(t, cfg, "bridge-admin", []string{"chat", "models", "admin"})
	srv := newTestServer(t, &mbEngine{fakeEngine: &fakeEngine{}},
		WithConfig(cfg),
		WithConfigPersist(func() error { persisted++; return nil }))

	// No key: the settings-save path is admin-scoped, so it refuses.
	rec := doReq(t, srv, http.MethodPatch, "/api/settings/modality",
		`{"describe":{"enabled":true}}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("PATCH /api/settings/modality without key: status = %d, want 401", rec.Code)
	}

	// Enable vision bridging: persisted through the settings-save path.
	rec = doReq(t, srv, http.MethodPatch, "/api/settings/modality",
		`{"describe":{"enabled":true}}`, adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings/modality: status = %d, want 200", rec.Code)
	}
	if !cfg.Bridges.Describe.Enabled {
		t.Errorf("cfg.Bridges.Describe.Enabled not persisted to true")
	}
	if persisted != 1 {
		t.Errorf("persistConfig called %d times, want 1", persisted)
	}
	// The model/pin fields the request did not touch are left alone.
	if cfg.Bridges.Describe.Model != "gpt-4o" || cfg.Bridges.Describe.Provider != "openai" {
		t.Errorf("untouched bridge fields were cleared: %+v", cfg.Bridges.Describe)
	}

	// The feed reflects the toggle.
	rec = doReq(t, srv, http.MethodGet, "/dashboard/feeds/modality-bridge", "", adminKey)
	var f mbFeed
	if err := json.NewDecoder(rec.Body).Decode(&f); err != nil {
		t.Fatalf("feed body is not JSON: %v", err)
	}
	byMod := map[string]mbRow{}
	for _, m := range f.Modalities {
		byMod[m.Modality] = m
	}
	if !byMod["vision"].Enabled {
		t.Errorf("vision not enabled in feed after toggle")
	}

	// Flip it off: persisted again.
	rec = doReq(t, srv, http.MethodPatch, "/api/settings/modality",
		`{"describe":{"enabled":false}}`, adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings/modality (off): status = %d, want 200", rec.Code)
	}
	if cfg.Bridges.Describe.Enabled {
		t.Errorf("cfg.Bridges.Describe.Enabled not persisted to false")
	}
	if persisted != 2 {
		t.Errorf("persistConfig called %d times, want 2", persisted)
	}
}

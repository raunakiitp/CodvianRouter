// Package server — G28 modality-bridge settings page and feed.
//
// GET /dashboard/settings/modality-bridge serves the dashboard SPA (the direct
// URL works just like GET /dashboard); GET /dashboard/feeds/modality-bridge is
// the live JSON feed with per-modality bridge status, enablement and the
// modality.Stats snapshot; PATCH /api/settings/modality is the real
// settings-save path for the per-modality toggles (it replaced the 501
// feature_unavailable stub).
package server

import (
	"encoding/json"
	"net/http"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/modality"
)

// modalityBridgeRow is one modality's bridge status as the dashboard feed
// reports it: whether the bridge is enabled for that modality, an honest
// status line (including the exact config key used to enable it), and the
// pinned model/endpoint the modality can use.
type modalityBridgeRow struct {
	Modality   string `json:"modality"`
	Label      string `json:"label,omitempty"`
	Enabled    bool   `json:"enabled"`
	Status     string `json:"status"`
	ConfigKey  string `json:"config_key,omitempty"`
	Model      string `json:"model,omitempty"`
	Provider   string `json:"provider,omitempty"`
}

// modalityBridgeStats is the modality.Stats snapshot in feed-friendly names.
type modalityBridgeStats struct {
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

type modalityBridgeFeed struct {
	Modalities []modalityBridgeRow   `json:"modalities"`
	Stats      modalityBridgeStats `json:"stats"`
}

// bridgeEffective reports whether the bridge is live for one modality: the
// master bridges.enable switch must be on and the per-modality flag must be
// on. Video has no pinned model — it is a single bool.
func bridgeEffective(b *config.BridgesConfig, mod modality.Modality) bool {
	if b == nil || !b.Enable {
		return false
	}
	switch mod {
	case modality.Vision:
		return b.Describe != nil && b.Describe.Enabled
	case modality.Audio:
		return b.Transcribe != nil && b.Transcribe.Enabled
	case modality.Video:
		return b.Video
	}
	return false
}

func bridgeModelRow(b *config.BridgesConfig, m *config.BridgeModel) (model, provider string) {
	if m != nil && m.Model != "" {
		return m.Model, m.Provider
	}
	return "", ""
}

func (s *Server) modalityBridgeConfig() *config.BridgesConfig {
	if s.cfg == nil {
		return nil
	}
	return s.cfg.Bridges
}

// handleModalityBridgeFeed serves GET /dashboard/feeds/modality-bridge: one
// row per modality (vision, audio, video) with bridge status, enablement, the
// models/endpoints each modality can use, plus the live modality.Stats
// snapshot. Counts only: no keys, no message content.
func (s *Server) handleModalityBridgeFeed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	b := s.modalityBridgeConfig()

	var snap modality.Snapshot
	if sp, ok := s.engine.(interface{ ModalityStats() *modality.Stats }); ok {
		if st := sp.ModalityStats(); st != nil {
			snap = st.Snapshot()
		}
	}

	describeModel, describeProvider := bridgeModelRow(b, func() *config.BridgeModel {
		if b != nil {
			return b.Describe
		}
		return nil
	}())
	transcribeModel, transcribeProvider := bridgeModelRow(b, func() *config.BridgeModel {
		if b != nil {
			return b.Transcribe
		}
		return nil
	}())

	status := func(enabled bool, master bool, detail string) string {
		if b == nil {
			return "not configured — the bridges config block is absent"
		}
		if !master {
			return "media-to-text bridging is off — enable bridges.enable first"
		}
		if !enabled {
			return detail
		}
		return "enabled"
	}

	rows := []modalityBridgeRow{
		{
			Modality:   "vision",
			Label:      "Vision",
			Enabled:    bridgeEffective(b, modality.Vision),
			Status: status(bridgeEffective(b, modality.Vision), b != nil && b.Enable,
				"not enabled — set bridges.describe.enabled (and bridges.enable=true)"),
			ConfigKey:  "bridges.describe.enabled (requires bridges.enable=true)",
			Model:      describeModel,
			Provider:   describeProvider,
		},
		{
			Modality:   "audio",
			Label:      "Audio",
			Enabled:    bridgeEffective(b, modality.Audio),
			Status: status(bridgeEffective(b, modality.Audio), b != nil && b.Enable,
				"not enabled — set bridges.transcribe.enabled (and bridges.enable=true)"),
			ConfigKey:  "bridges.transcribe.enabled (requires bridges.enable=true)",
			Model:      transcribeModel,
			Provider:   transcribeProvider,
		},
		{
			Modality:   "video",
			Label:      "Video",
			Enabled:    bridgeEffective(b, modality.Video),
			Status: status(bridgeEffective(b, modality.Video), b != nil && b.Enable,
				"not enabled — set bridges.video (and bridges.enable=true)"),
			ConfigKey:  "bridges.video (requires bridges.enable=true)",
			Model:      "",
			Provider:   "",
		},
	}
	writeJSON(w, http.StatusOK, modalityBridgeFeed{Modalities: rows, Stats: modalityBridgeStats{
		DescribesAttempted:   snap.DescribesAttempted,
		DescribesSucceeded:   snap.DescribesSucceeded,
		DescribesFailed:      snap.DescribesFailed,
		TranscribesAttempted: snap.TranscribesAttempted,
		TranscribesSucceeded: snap.TranscribesSucceeded,
		TranscribesFailed:    snap.TranscribesFailed,
		CacheHits:            snap.CacheHits,
		CacheMisses:          snap.CacheMisses,
		Direct:               snap.Direct,
		Reroute:              snap.Reroute,
		Unbridged:            snap.Unbridged,
		Describe:             snap.Describe,
		Transcribe:           snap.Transcribe,
	}})
}

// bridgesPatch is the PATCH /api/settings/modality request body: every field
// is optional and only present fields are applied, so a toggle can flip one
// modality without touching the rest.
type bridgesPatch struct {
	Enable     *bool              `json:"enable,omitempty"`
	Video      *bool              `json:"video,omitempty"`
	Describe   *bridgeModelPatch  `json:"describe,omitempty"`
	Transcribe *bridgeModelPatch  `json:"transcribe,omitempty"`
	Scope      *string            `json:"scope,omitempty"`
}

type bridgeModelPatch struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Model    *string `json:"model,omitempty"`
	Provider *string `json:"provider,omitempty"`
}

// handleModalitySettingsPatch serves PATCH /api/settings/modality: merges the
// supplied bridge settings into the config and persists them through the
// existing config-save hook (persistConfig), the same path other settings
// mutations use. Answers the persisted configuration.
func (s *Server) handleModalitySettingsPatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "no config loaded")
		return
	}
	var patch bridgesPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	cur := s.cfg.Bridges
	if cur == nil {
		cur = &config.BridgesConfig{}
	}
	original := s.cfg.Bridges
	if patch.Enable != nil {
		cur.Enable = *patch.Enable
	}
	if patch.Video != nil {
		cur.Video = *patch.Video
	}
	if patch.Scope != nil {
		cur.Scope = *patch.Scope
	}
	applyBridgeModel := func(target **config.BridgeModel, src *bridgeModelPatch) {
		if src == nil {
			return
		}
		if *target == nil {
			*target = &config.BridgeModel{}
		}
		if src.Enabled != nil {
			(*target).Enabled = *src.Enabled
		}
		if src.Model != nil {
			(*target).Model = *src.Model
		}
		if src.Provider != nil {
			(*target).Provider = *src.Provider
		}
	}
	applyBridgeModel(&cur.Describe, patch.Describe)
	applyBridgeModel(&cur.Transcribe, patch.Transcribe)

	s.cfg.Bridges = cur
	if err := s.persistConfig(); err != nil {
		// Roll back the in-memory change so state and disk never diverge.
		// (A nil persist hook is not an error.)
		s.cfg.Bridges = original
		writeServerError(w, http.StatusInternalServerError, "could not persist modality bridge settings")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"bridges": cur,
	})
}

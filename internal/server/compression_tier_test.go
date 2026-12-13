package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// G15: the HTTP compression pre-pass hands the operator-configured
// SLM/LLM refine tier the same way the engine path does, so an ultra
// request over HTTP refines through the configured endpoint.
func TestApplyCompressionUsesConfiguredTier(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tier      string `json:"tier"`
			Text      string `json:"text"`
			MaxTokens int    `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls++
		runes := []rune(req.Text)
		n := req.MaxTokens * 4
		if n < 1 {
			n = 1
		}
		if n > len(runes) {
			n = len(runes)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": string(runes[:n])})
	}))
	defer srv.Close()

	tsrv := newTestServer(t, &fakeEngine{})
	tsrv.SetCompressionTier(compress.NewTierClient(compress.TierConfig{
		SLMURL: srv.URL, LLMURL: srv.URL, TargetRatio: 0.40, MinMessageTokens: 12,
	}))
	long := strings.Repeat("the quick brown fox jumps over the lazy dog and keeps running ", 40)
	req := &provider.ChatRequest{
		Model:       "m",
		Compression: &provider.CompressionRequest{Mode: "ultra", LossyMaxPromptTokens: 400},
		Messages:    []provider.Message{{Role: "user", Content: long}},
	}
	tsrv.applyCompression(req)
	if calls == 0 {
		t.Fatal("the HTTP compression pre-pass never called the configured tier")
	}
}

package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// G15 production caller: with a tier configured on the engine, the
// ultra compression mode hands real messages to the operator's refine
// endpoint on the request path. Without it, ultra stays heuristic-only
// (the tier-free factor pin in the compression budget gate covers that
// side).
func TestEngineUltraUsesConfiguredCompressionTier(t *testing.T) {
	type tierReq struct {
		Tier      string `json:"tier"`
		Model     string `json:"model"`
		Text      string `json:"text"`
		MaxTokens int    `json:"max_tokens"`
	}
	calls := 0
	seenText := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req tierReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls++
		if seenText == "" {
			seenText = req.Text
		}
		// A budget-honouring compressor: keep roughly max_tokens*4 runes.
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

	tier := compress.NewTierClient(compress.TierConfig{
		SLMURL:           srv.URL,
		LLMURL:           srv.URL,
		TargetRatio:      0.40,
		MinMessageTokens: 12,
	})
	client := okClient("served")
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt { return []Attempt{{ProviderID: "p", Model: model}} }
	cfg.CompressionTier = tier
	eng := NewEngine(map[string]provider.Client{"p": client}, nil, cfg)

	long := strings.Repeat("the quick brown fox jumps over the lazy dog and keeps running ", 40)
	if _, err := eng.Chat(context.Background(), provider.ChatRequest{
		Model:       "m",
		Compression: &provider.CompressionRequest{Mode: "ultra", LossyMaxPromptTokens: 400},
		Messages:    []provider.Message{{Role: "user", Content: long}},
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if calls == 0 {
		t.Fatal("the configured compression tier was never called on the engine's request path")
	}
	if !strings.Contains(seenText, "quick brown fox") {
		t.Fatalf("the tier received %q, which is not a slice of the real request message", seenText)
	}

	// And with no tier configured the step stays off: nothing is called
	// and the request still succeeds.
	plain := okClient("served")
	cfg2 := testConfig()
	cfg2.ChainFor = func(model string) []Attempt { return []Attempt{{ProviderID: "p", Model: model}} }
	eng2 := NewEngine(map[string]provider.Client{"p": plain}, nil, cfg2)
	before := calls
	if _, err := eng2.Chat(context.Background(), provider.ChatRequest{
		Model:       "m",
		Compression: &provider.CompressionRequest{Mode: "ultra", LossyMaxPromptTokens: 400},
		Messages:    []provider.Message{{Role: "user", Content: long}},
	}); err != nil {
		t.Fatalf("Chat without a tier: %v", err)
	}
	if calls != before {
		t.Fatalf("an unconfigured tier was called (%d -> %d calls)", before, calls)
	}
}

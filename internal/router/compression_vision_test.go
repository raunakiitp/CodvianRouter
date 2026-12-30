package router

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestCompressionVisionCapableChainRule pins the compression
// vision gate's chain rule: rendering is safe only when the
// fallback chain is non-empty and every attempt is confirmed
// vision-capable (known && capable). An unknown attempt, a
// confirmed text-only attempt, an empty chain or a missing
// capability hook all keep context as text, because the
// compression stamp is shared across the whole chain.
func TestCompressionVisionCapableChainRule(t *testing.T) {
	caps := map[string][2]bool{
		"vision-a": {true, true},
		"vision-b": {true, true},
		"texty":    {false, true},
	}
	hook := func(providerID, model string) (bool, bool) {
		c, ok := caps[providerID]
		if !ok {
			return false, false
		}
		return c[0], c[1]
	}
	mk := func(chain []Attempt, h func(string, string) (bool, bool)) *Engine {
		cfg := testConfig()
		cfg.ChainFor = func(string) []Attempt { return chain }
		cfg.VisionCapability = h
		return NewEngine(map[string]provider.Client{}, nil, cfg)
	}
	allVision := []Attempt{{ProviderID: "vision-a", Model: "m"}, {ProviderID: "vision-b", Model: "m"}}
	if !mk(allVision, hook).CompressionVisionCapable("m") {
		t.Fatal("all-confirmed-vision chain must be compression-vision-capable")
	}
	withTexty := []Attempt{{ProviderID: "vision-a", Model: "m"}, {ProviderID: "texty", Model: "m"}}
	if mk(withTexty, hook).CompressionVisionCapable("m") {
		t.Fatal("chain with a confirmed text-only attempt must not render")
	}
	withUnknown := []Attempt{{ProviderID: "vision-a", Model: "m"}, {ProviderID: "mystery", Model: "m"}}
	if mk(withUnknown, hook).CompressionVisionCapable("m") {
		t.Fatal("chain with an unknown attempt must not render")
	}
	if mk(nil, hook).CompressionVisionCapable("m") {
		t.Fatal("empty chain must not render")
	}
	if mk(allVision, nil).CompressionVisionCapable("m") {
		t.Fatal("missing capability hook must not render")
	}
}

// TestMaybeCompressVisionGateWiring proves the router compression
// point forwards the chain rule into context-image rendering: a
// vision-capable chain renders the long assistant turn as a
// user-role image message, a text-only chain keeps it as text,
// and neither ever puts an image part outside the user role.
func TestMaybeCompressVisionGateWiring(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("the router records what happened and why it matters for debugging ", 60))
	mkReq := func() provider.ChatRequest {
		return provider.ChatRequest{
			Model:       "m",
			Compression: &provider.CompressionRequest{Mode: "context-image"},
			Messages: []provider.Message{
				{Role: "assistant", Content: long},
				{Role: "user", Content: "summarize"},
			},
		}
	}
	hookFor := func(capable bool) func(string, string) (bool, bool) {
		return func(string, string) (bool, bool) { return capable, true }
	}
	mk := func(capable bool) *Engine {
		cfg := testConfig()
		cfg.ChainFor = func(string) []Attempt { return []Attempt{{ProviderID: "p", Model: "m"}} }
		cfg.VisionCapability = hookFor(capable)
		return NewEngine(map[string]provider.Client{}, nil, cfg)
	}
	hasUserImage := func(msgs []provider.Message) bool {
		found := false
		for _, m := range msgs {
			for _, p := range m.Parts {
				if p.Type == "image_url" {
					if m.Role != "user" {
						t.Fatalf("image part outside the user role: %+v", m)
					}
					found = true
				}
			}
		}
		return found
	}
	if out := mk(true).maybeCompress(mkReq()); !hasUserImage(out.Messages) {
		t.Fatal("vision-capable chain did not render through maybeCompress")
	}
	if out := mk(false).maybeCompress(mkReq()); hasUserImage(out.Messages) {
		t.Fatal("text-only chain rendered through maybeCompress")
	}
}

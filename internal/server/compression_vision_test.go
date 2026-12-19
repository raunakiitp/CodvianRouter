package server

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// visionFakeEngine is a fakeEngine that also answers the
// compression vision-capability seam.
type visionFakeEngine struct {
	*fakeEngine
	capable bool
}

func (v *visionFakeEngine) CompressionVisionCapable(string) bool { return v.capable }

// TestApplyCompressionVisionGateWiring proves the server
// compression point forwards the engine's affirmative vision
// capability into context-image rendering: capable renders the
// long assistant turn as a user-role image message, incapable
// keeps it as text, and image parts never leave the user role.
func TestApplyCompressionVisionGateWiring(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("the router records what happened and why it matters for debugging ", 60))
	for _, capable := range []bool{true, false} {
		s := &Server{engine: &visionFakeEngine{fakeEngine: &fakeEngine{}, capable: capable}}
		req := &provider.ChatRequest{
			Model:       "gpt-4o",
			Compression: &provider.CompressionRequest{Mode: "context-image"},
			Messages: []provider.Message{
				{Role: "assistant", Content: long},
				{Role: "user", Content: "summarize"},
			},
		}
		s.applyCompression(req)
		found := false
		for _, m := range req.Messages {
			for _, p := range m.Parts {
				if p.Type == "image_url" {
					if m.Role != "user" {
						t.Fatalf("capable=%v: image part outside the user role: %+v", capable, m)
					}
					found = true
				}
			}
		}
		if capable && !found {
			t.Fatal("vision-capable engine did not render through applyCompression")
		}
		if !capable && found {
			t.Fatal("text-only engine rendered through applyCompression")
		}
	}
}

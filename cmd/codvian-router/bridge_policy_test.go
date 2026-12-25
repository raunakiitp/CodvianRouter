package main

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestBridgePolicyForPropagatesVideoAllowlist is the call-site guard for
// the cmd wiring: bridgePolicy (main.go) must hand the configured
// VideoAllowlist through to the modality Bridge policy, entry for entry.
//
// The bite proof: temporarily dropping `VideoAllowlist: cfg.Bridges.VideoAllowlist`
// (main.go:7351) from bridgePolicy must make this test FAIL (exit != 0),
// and restoring it must make the test PASS again (exit 0). That proves the
// guard protects the production call site, not a test seam.
func TestBridgePolicyForPropagatesVideoAllowlist(t *testing.T) {
	cfg := &config.Config{
		Bridges: &config.BridgesConfig{
			Enable: true,
			Video:  true,
			VideoAllowlist: []string{
				"video/video-model",
				"gemini/gemini-2.5-flash-lite",
			},
		},
	}
	p := bridgePolicy(cfg, provider.NewRegistry(nil))
	if p == nil {
		t.Fatal("bridgePolicy = nil, want the operator policy")
	}
	if p.Video != true {
		t.Fatalf("p.Video = false, want true")
	}
	if len(p.VideoAllowlist) != 2 ||
		p.VideoAllowlist[0] != "video/video-model" ||
		p.VideoAllowlist[1] != "gemini/gemini-2.5-flash-lite" {
		t.Fatalf("p.VideoAllowlist = %v, want [video/video-model gemini/gemini-2.5-flash-lite]", p.VideoAllowlist)
	}
}

// bridgePolicyIgnoresVideoWhenDisabled checks the rest of the policy
// surface: with Bridges.Video false the policy carries the allowlist but
// the Bridge outcome stays off (opt-in, nothing turns on by surprise).
func TestBridgePolicyVideoOptInDefault(t *testing.T) {
	cfg := &config.Config{
		Bridges: &config.BridgesConfig{
			VideoAllowlist: []string{"gemini/gemini-2.5-flash-lite"},
		},
	}
	p := bridgePolicy(cfg, provider.NewRegistry(nil))
	if p == nil {
		t.Fatal("bridgePolicy = nil, want the operator policy")
	}
	if p.Video != false {
		t.Fatalf("p.Video = true, want false (video bridge is opt-in)")
	}
	if len(p.VideoAllowlist) != 1 || p.VideoAllowlist[0] != "gemini/gemini-2.5-flash-lite" {
		t.Fatalf("p.VideoAllowlist = %v, want [gemini/gemini-2.5-flash-lite]", p.VideoAllowlist)
	}
}

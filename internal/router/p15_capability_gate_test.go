// P1.5 capability gate on the direct path: when the caller requires
// capabilities (Config.RequireCapabilities), an attempt must hold each
// one with VERIFIED support. Unknown — including a provider/model the
// matrix never heard of — never satisfies a requirement, unlike the
// CT-1 tool pre-check which fails open for plain chat traffic.
package router

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/capability"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// capabilityLookupFrom builds a Config.CapabilityLookup from a
// providerID -> ModelCapabilities table (model id ignored).
func capabilityLookupFrom(table map[string]capability.ModelCapabilities) func(string, string) (capability.ModelCapabilities, bool) {
	return func(providerID, _ string) (capability.ModelCapabilities, bool) {
		mc, ok := table[providerID]
		return mc, ok
	}
}

func verifiedVision() capability.ModelCapabilities {
	return capability.ModelCapabilities{
		capability.CapVision: {
			Capability: capability.CapVision,
			Support:    capability.SupportSupported,
			Provenance: capability.Provenance{Source: capability.SourceModelsDevSync, Verification: capability.VerificationVerified},
		},
	}
}

func unverifiedVision() capability.ModelCapabilities {
	return capability.ModelCapabilities{
		capability.CapVision: {
			Capability: capability.CapVision,
			Support:    capability.SupportSupported,
			Provenance: capability.Provenance{Source: capability.SourceOperatorConfig, Verification: capability.VerificationUnverified},
		},
	}
}

// TestP15CapabilityGateSkipsUnverified: a declared-but-unverified model
// and a model absent from the matrix are both skipped; the verified
// target serves.
func TestP15CapabilityGateSkipsUnverified(t *testing.T) {
	ctx := context.Background()
	declared := errClient(&provider.UpstreamError{StatusCode: 500, Body: "must never be dialled"})
	unknown := errClient(&provider.UpstreamError{StatusCode: 500, Body: "must never be dialled"})
	known := okClient("ok")
	eng := NewEngine(map[string]provider.Client{"declared": declared, "unknown": unknown, "known": known}, nil, Config{
		HedgeDelay:          -1,
		RequireCapabilities: []capability.Capability{capability.CapVision},
		CapabilityLookup: capabilityLookupFrom(map[string]capability.ModelCapabilities{
			"declared": unverifiedVision(),
			"known":    verifiedVision(),
			// "unknown" intentionally absent: no evidence at all.
		}),
	})
	resp, _, err := eng.ChatWithChain(ctx, chainFor("declared", "unknown", "known"), coolReq("m"))
	if err != nil || resp.Content != "ok" {
		t.Fatalf("chat = %v, %v, want ok + nil", resp, err)
	}
	if declared.chatCalls() != 0 || unknown.chatCalls() != 0 {
		t.Fatalf("unverified attempts dialled: declared=%d unknown=%d, want 0/0", declared.chatCalls(), unknown.chatCalls())
	}
	if known.chatCalls() != 1 {
		t.Fatalf("verified attempt called %d times, want 1", known.chatCalls())
	}
}

// TestP15CapabilityGateNoVerifiedAttempt: when nothing in the chain is
// verified for the required capability, the request fails with
// ErrNoAvailableAttempt instead of dialling an unverified model.
func TestP15CapabilityGateNoVerifiedAttempt(t *testing.T) {
	ctx := context.Background()
	a := errClient(&provider.UpstreamError{StatusCode: 500, Body: "must never be dialled"})
	eng := NewEngine(map[string]provider.Client{"a": a}, nil, Config{
		HedgeDelay:          -1,
		RequireCapabilities: []capability.Capability{capability.CapVision},
		CapabilityLookup: capabilityLookupFrom(map[string]capability.ModelCapabilities{
			"a": unverifiedVision(),
		}),
	})
	_, _, err := eng.ChatWithChain(ctx, chainFor("a"), coolReq("m"))
	if err != ErrNoAvailableAttempt {
		t.Fatalf("err = %v, want ErrNoAvailableAttempt", err)
	}
	if got := a.chatCalls(); got != 0 {
		t.Fatalf("unverified provider called %d times, want 0", got)
	}
}

// TestP15CapabilityGateAppliesToStreaming: the same requirement is
// enforced on the streaming path — an unverified attempt never dials, a
// verified one serves, and the stream is never opened against a
// filtered target.
func TestP15CapabilityGateAppliesToStreaming(t *testing.T) {
	ctx := context.Background()
	declared := errClient(&provider.UpstreamError{StatusCode: 500, Body: "must never be dialled"})
	known := okClient("ok")
	eng := NewEngine(map[string]provider.Client{"declared": declared, "known": known}, nil, Config{
		HedgeDelay:          -1,
		RequireCapabilities: []capability.Capability{capability.CapVision},
		CapabilityLookup: capabilityLookupFrom(map[string]capability.ModelCapabilities{
			"declared": unverifiedVision(),
			"known":    verifiedVision(),
		}),
	})
	events, err := eng.ChatStreamWithChain(ctx, chainFor("declared", "known"), coolReq("m"))
	if err != nil {
		t.Fatalf("ChatStreamWithChain: %v", err)
	}
	var terminal error
	got := ""
	for ev := range events {
		if ev.Delta != "" {
			got += ev.Delta
		}
		if ev.Err != nil {
			terminal = ev.Err
		}
	}
	if terminal != nil {
		t.Fatalf("stream terminal error = %v, want nil", terminal)
	}
	if got == "" {
		t.Fatal("stream produced no delta")
	}
	if declared.streamCalls() != 0 {
		t.Fatalf("unverified attempt was dialled on the streaming path (%d calls), want 0", declared.streamCalls())
	}
	if known.streamCalls() != 1 {
		t.Fatalf("verified attempt stream calls = %d, want 1", known.streamCalls())
	}
}

// TestP15CapabilityGateStreamingNoVerifiedAttempt: with nothing
// verified, the stream terminates with ErrNoAvailableAttempt and no
// provider is ever dialled.
func TestP15CapabilityGateStreamingNoVerifiedAttempt(t *testing.T) {
	ctx := context.Background()
	a := errClient(&provider.UpstreamError{StatusCode: 500, Body: "must never be dialled"})
	eng := NewEngine(map[string]provider.Client{"a": a}, nil, Config{
		HedgeDelay:          -1,
		RequireCapabilities: []capability.Capability{capability.CapVision},
		CapabilityLookup: capabilityLookupFrom(map[string]capability.ModelCapabilities{
			"a": unverifiedVision(),
		}),
	})
	events, err := eng.ChatStreamWithChain(ctx, chainFor("a"), coolReq("m"))
	if err != nil {
		t.Fatalf("ChatStreamWithChain: %v", err)
	}
	var terminal error
	for ev := range events {
		if ev.Err != nil {
			terminal = ev.Err
		}
	}
	if terminal != ErrNoAvailableAttempt {
		t.Fatalf("stream terminal error = %v, want ErrNoAvailableAttempt", terminal)
	}
	if got := a.streamCalls(); got != 0 {
		t.Fatalf("unverified provider streamed %d times, want 0", got)
	}
}

// TestP15NoRequirementKeepsDefaultRouting: an empty
// RequireCapabilities list leaves the chain untouched even when the
// lookup says nothing is verified — default behaviour must not change.
func TestP15NoRequirementKeepsDefaultRouting(t *testing.T) {
	ctx := context.Background()
	a := okClient("aye")
	eng := NewEngine(map[string]provider.Client{"a": a}, nil, Config{
		HedgeDelay: -1,
		CapabilityLookup: capabilityLookupFrom(map[string]capability.ModelCapabilities{
			"a": unverifiedVision(),
		}),
	})
	resp, _, err := eng.ChatWithChain(ctx, chainFor("a"), coolReq("m"))
	if err != nil || resp.Content != "aye" {
		t.Fatalf("chat = %v, %v, want aye + nil", resp, err)
	}
	if got := a.chatCalls(); got != 1 {
		t.Fatalf("provider A called %d times, want 1", got)
	}
}

// TestP15SyncedCapabilitiesChangeRouting: a sync that flips a
// model's reasoning/tools capability changes the routing decision,
// not just the registry field. Before the sync applies, the model is
// filtered out of a require_capabilities chain; after it applies, the
// model serves. The decision (which attempt dials) is asserted, not
// just the field value.
func TestP15SyncedCapabilitiesChangeRouting(t *testing.T) {
	ctx := context.Background()

	// Seed a provider registry with one model that has no tool
	// calling and no reasoning yet.
	dir := t.TempDir()
	storePath := filepath.Join(dir, "providers.json")
	store := provider.NewJSONFileStore(storePath)
	if err := store.Save([]provider.ProviderConfig{{
		ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Enabled: true,
		Models: []provider.Model{{ID: "gpt-4o"}},
	}}); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	reg := provider.NewRegistry(store)
	if err := reg.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}

	// The capability lookup reads the registry live — a sync that
	// mutates the registry is immediately visible.
	lookup := CapabilityLookupFromRegistry(reg)

	// The target client records whether it was dialled.
	target := okClient("ok")

	newEngineWithClients := func(clients map[string]provider.Client, reqs []capability.Capability) *Engine {
		return NewEngine(clients, nil, Config{
			HedgeDelay:          -1,
			RequireCapabilities: reqs,
			CapabilityLookup:    lookup,
		})
	}
	newEngine := func() *Engine {
		return newEngineWithClients(map[string]provider.Client{"openai": target}, []capability.Capability{capability.CapToolCalling})
	}

	// BEFORE sync: gpt-4o has Tools=nil → CapToolCalling not verified →
	// the target is skipped, the decoy is skipped, nothing serves.
	eng := newEngine()
	_, _, err := eng.ChatWithChain(ctx, []Attempt{
		{ProviderID: "openai", Model: "gpt-4o"},
		{ProviderID: "openai", Model: "gpt-4o"},
	}, coolReq("gpt-4o"))
	if err != ErrNoAvailableAttempt {
		t.Fatalf("before sync: err = %v, want ErrNoAvailableAttempt", err)
	}
	if target.chatCalls() != 0 {
		t.Fatalf("before sync: target called %d times, want 0", target.chatCalls())
	}

	// SYNC APPLIES: models.dev reports tool calling for gpt-4o.
	if err := reg.ApplySyncedTools("openai", "gpt-4o", true); err != nil {
		t.Fatalf("ApplySyncedTools: %v", err)
	}

	// AFTER sync: gpt-4o has Tools=true → CapToolCalling verified →
	// the target serves, the decoy is never dialled.
	eng = newEngine()
	_, _, err = eng.ChatWithChain(ctx, []Attempt{
		{ProviderID: "openai", Model: "gpt-4o"},
		{ProviderID: "openai", Model: "gpt-4o"},
	}, coolReq("gpt-4o"))
	if err != nil {
		t.Fatalf("after sync: err = %v, want nil", err)
	}
	if target.chatCalls() != 1 {
		t.Fatalf("after sync: target called %d times, want 1", target.chatCalls())
	}

	// Same for reasoning: before, nothing verified for reasoning.
	eng = newEngine()
	eng.cfg.RequireCapabilities = []capability.Capability{capability.CapReasoning}
	_, _, err = eng.ChatWithChain(ctx, []Attempt{
		{ProviderID: "openai", Model: "gpt-4o"},
		{ProviderID: "openai", Model: "gpt-4o"},
	}, coolReq("gpt-4o"))
	if err != ErrNoAvailableAttempt {
		t.Fatalf("reasoning before sync: err = %v, want ErrNoAvailableAttempt", err)
	}

	// Sync applies reasoning.
	if err := reg.ApplySyncedReasoning("openai", "gpt-4o", true); err != nil {
		t.Fatalf("ApplySyncedReasoning: %v", err)
	}

	// After: reasoning is verified, target serves.
	target2 := okClient("ok")
	eng = newEngineWithClients(map[string]provider.Client{"openai": target2}, []capability.Capability{capability.CapReasoning})
	resp, _, err := eng.ChatWithChain(ctx, []Attempt{
		{ProviderID: "openai", Model: "gpt-4o"},
		{ProviderID: "openai", Model: "gpt-4o"},
	}, coolReq("gpt-4o"))
	if err != nil {
		t.Fatalf("reasoning after sync: err = %v, want nil", err)
	}
	if resp.Content != "ok" {
		t.Fatalf("reasoning after sync: resp = %q, want ok", resp.Content)
	}
	if target2.chatCalls() != 1 {
		t.Fatalf("reasoning after sync: target called %d times, want 1", target2.chatCalls())
	}
}

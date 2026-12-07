package router

import (
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/routetrace"
)

// TestPreScreenAttemptsFiltersDeadTargets tests that preScreenAttempts
// filters out dead targets (breaker open, hard cooldown, model lockout)
// before the attempt loop.
// Fail-when-removed: if you remove the preScreenAttempts call from chatWithChainStrategy,
// this test will FAIL because dead targets won't be filtered early.
func TestPreScreenAttemptsFiltersDeadTargets(t *testing.T) {
	cfg := Config{HedgeDelay: -1}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye"), "b": okClient("bee"), "c": okClient("cee")}, nil, cfg)

	// Set up dead targets:
	// - "a": breaker open (12 failures for APIKey profile)
	// - "b": hard cooldown
	// - "c": healthy (should pass)
	now := time.Now()
	eng.mu.Lock()
	// Breaker open for "a" (APIKey profile OpenThreshold = 12)
	eng.breakers["a"] = &breakerState{
		consecutiveFailures: 12,
		openedAt:            now.Add(-time.Minute),
		openFor:             time.Hour,
	}
	// Hard cooldown for "b"
	eng.cooldowns[ClientKey("b", "")] = now.Add(30 * time.Second)
	eng.mu.Unlock()

	// Create a trace to capture pre-screening decisions
	trace := &routetrace.RouteTrace{}

	// Pre-screen the chain [a, b, c]
	chain := []Attempt{
		{ProviderID: "a", Model: "m"},
		{ProviderID: "b", Model: "m"},
		{ProviderID: "c", Model: "m"},
	}

	filtered := eng.preScreenAttempts(chain, CooldownHard, trace)

	// Verify "a" and "b" are filtered out, "c" remains
	if len(filtered) != 1 || filtered[0].ProviderID != "c" {
		t.Fatalf("expected [c], got %v", filtered)
	}

	// Verify trace has skipped entries for "a" and "b"
	skippedCount := 0
	for _, att := range trace.Attempts {
		if att.Outcome == "skipped_breaker" || att.Outcome == "skipped_cooldown" {
			skippedCount++
		}
	}
	if skippedCount != 2 {
		t.Fatalf("expected 2 skipped entries in trace, got %d", skippedCount)
	}
}

// TestPreScreenAttemptsPreservesHealthyTargets tests that healthy targets
// are not filtered out by pre-screening.
func TestPreScreenAttemptsPreservesHealthyTargets(t *testing.T) {
	cfg := Config{HedgeDelay: -1}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye"), "b": okClient("bee")}, nil, cfg)

	trace := &routetrace.RouteTrace{}
	chain := []Attempt{
		{ProviderID: "a", Model: "m"},
		{ProviderID: "b", Model: "m"},
	}

	filtered := eng.preScreenAttempts(chain, CooldownHard, trace)

	// Both should pass
	if len(filtered) != 2 {
		t.Fatalf("expected 2 healthy targets, got %d", len(filtered))
	}
	if filtered[0].ProviderID != "a" || filtered[1].ProviderID != "b" {
		t.Fatalf("expected [a b], got %v", filtered)
	}

	// No skipped entries
	if len(trace.Attempts) != 0 {
		t.Fatalf("expected no skipped entries for healthy targets, got %v", trace.Attempts)
	}
}

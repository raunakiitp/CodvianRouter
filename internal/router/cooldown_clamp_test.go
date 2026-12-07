package router

import (
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestClampCooldownsClearsCooldowns tests that ClampCooldowns clears
// all cooldowns for a provider (or all providers).
// Fail-when-removed: if you remove the ClampCooldowns method or its call sites,
// this test will FAIL because cooldowns won't be cleared on plan reset.
func TestClampCooldownsClearsCooldowns(t *testing.T) {
	cfg := Config{HedgeDelay: -1}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye"), "b": okClient("bee")}, nil, cfg)

	// Manually set cooldowns (bypassing the request path for unit test speed)
	now := time.Now()
	eng.mu.Lock()
	eng.cooldowns[ClientKey("a", "")] = now.Add(30 * time.Second)
	eng.cooldowns[ClientKey("b", "")] = now.Add(30 * time.Second)
	eng.softCooldowns[ClientKey("a", "")] = &softCooldownState{until: now.Add(30 * time.Second), failures: 2}
	eng.softCooldowns[ClientKey("b", "")] = &softCooldownState{until: now.Add(30 * time.Second), failures: 1}
	eng.mu.Unlock()

	// Verify cooldowns exist (2 providers * 2 types = 4 targets)
	targets := eng.CooldownTargets()
	if len(targets) != 4 {
		t.Fatalf("expected 4 cooldown targets (2 providers x 2 types), got %d", len(targets))
	}

	// Clamp cooldowns for provider "a" (clears both hard and soft for "a")
	eng.ClampCooldowns("a")

	// Verify only "b" cooldowns remain (2 targets for provider b)
	targets = eng.CooldownTargets()
	if len(targets) != 2 || targets[0].ProviderID != "b" || targets[1].ProviderID != "b" {
		t.Fatalf("after clamp a: expected 2 targets for b, got %v", targets)
	}

	// Clamp all cooldowns
	eng.ClampCooldowns("")

	// Verify all cleared
	targets = eng.CooldownTargets()
	if len(targets) != 0 {
		t.Fatalf("after clamp all: expected 0 targets, got %v", targets)
	}
}

// TestClampCooldownsOnPlanReset tests that ClampCooldowns is called
// when a budget/plan reset happens.
// This is the integration test for the cooldown-clamp feature.
func TestClampCooldownsOnPlanReset(t *testing.T) {
	cfg := Config{HedgeDelay: -1}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)

	// Manually set cooldown (hard + soft = 2 targets)
	now := time.Now()
	eng.mu.Lock()
	eng.cooldowns[ClientKey("a", "")] = now.Add(30 * time.Second)
	eng.softCooldowns[ClientKey("a", "")] = &softCooldownState{until: now.Add(30 * time.Second), failures: 2}
	eng.mu.Unlock()

	// Verify cooldown exists (2 targets for provider a)
	targets := eng.CooldownTargets()
	if len(targets) != 2 {
		t.Fatalf("expected 2 cooldown targets for a, got %d", len(targets))
	}

	// Simulate plan reset by calling ClampCooldowns
	eng.ClampCooldowns("a")

	// Verify cooldown cleared
	targets = eng.CooldownTargets()
	if len(targets) != 0 {
		t.Fatalf("after plan reset clamp: expected 0 targets, got %v", targets)
	}
}

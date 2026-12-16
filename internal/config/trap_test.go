package config

import (
	"encoding/json"
	"testing"
)

// TestFreshInstallTrap reproduces the trap: fresh default config with 5
// allowlist entries + one configured provider that is NOT in the allowlist
// should validate (the operator should be able to add their first provider
// without pre-configuring all 5 default entries).
func TestFreshInstallTrap(t *testing.T) {
	// Fresh default config with 5 allowlist entries
	cfg := DefaultConfig(t.TempDir())
	t.Logf("DefaultConfig Bridges.VideoAllowlist: %v", cfg.Bridges.VideoAllowlist)

	// Simulate adding ONE provider (e.g., "openai" - NOT in the allowlist)
	providersJSON := `[{"id":"openai","base_url":"https://api.openai.com/v1","models":[{"id":"gpt-4o"}]}]`
	var providers []ProviderConfig
	if err := json.Unmarshal([]byte(providersJSON), &providers); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	cfg.Providers = providers

	t.Log("After adding 1 provider (openai, not in allowlist), validating...")
	err := cfg.Validate()
	if err != nil {
		t.Fatalf("VALIDATION FAILED (trap!): %v", err)
	}
	t.Log("VALIDATION PASSED")
}

// TestFreshInstallGeminiProvider adds a gemini provider that offers both
// models in the default allowlist for gemini - this should pass.
func TestFreshInstallGeminiProvider(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	// Provider gemini offering BOTH models from the default allowlist
	providersJSON := `[{"id":"gemini","base_url":"https://generativelanguage.googleapis.com/v1","models":[{"id":"gemini-2.5-flash-lite"},{"id":"gemini-flash-latest"}]}]`
	var providers []ProviderConfig
	if err := json.Unmarshal([]byte(providersJSON), &providers); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	cfg.Providers = providers

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("VALIDATION FAILED: %v", err)
	}
	t.Log("Gemini provider with both allowlist models validates correctly")
}

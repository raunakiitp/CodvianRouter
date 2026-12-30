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

// TestShippedVideoAllowlistExact pins the shipped default: exactly the
// five evidenced entries, in order.
func TestShippedVideoAllowlistExact(t *testing.T) {
	want := []string{
		"gemini/gemini-2.5-flash-lite",
		"gemini/gemini-flash-latest",
		"nvidia/nemotron-3.5-super-vl-120b-a12b",
		"bedrock/amazon.nova-pro-v1:0",
		"stepfun/step-5",
	}
	cfg := DefaultConfig(t.TempDir())
	got := cfg.Bridges.VideoAllowlist
	if len(got) != len(want) {
		t.Fatalf("shipped allowlist = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("shipped allowlist[%d] = %q, want %q (full %v)", i, got[i], want[i], got)
		}
	}
}

// TestPartialProviderKeepsShippedAllowlistValid is the partial-provider
// trap: configuring a provider named in the shipped allowlist that
// offers only some (or none) of the shipped models must still
// validate — shipped defaults the operator never wrote cannot make
// their config invalid.
func TestPartialProviderKeepsShippedAllowlistValid(t *testing.T) {
	cases := []struct {
		name      string
		providers string
	}{
		{"gemini one of two", `[{"id":"gemini","base_url":"https://generativelanguage.googleapis.com/v1","models":[{"id":"gemini-2.5-flash-lite"}]}]`},
		{"gemini neither", `[{"id":"gemini","base_url":"https://generativelanguage.googleapis.com/v1","models":[{"id":"gemini-2.5-pro"}]}]`},
		{"nvidia different model", `[{"id":"nvidia","base_url":"https://api.nvidia.com/v1","models":[{"id":"nvidia/llama-3.1-nemotron-safety-guard-8b-v3"}]}]`},
		{"bedrock different model", `[{"id":"bedrock","base_url":"https://bedrock.example/v1","models":[{"id":"amazon.titan-text-lite-v1"}]}]`},
		{"stepfun different model", `[{"id":"stepfun","base_url":"https://api.stepfun.example/v1","models":[{"id":"step-1"}]}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig(t.TempDir())
			var providers []ProviderConfig
			if err := json.Unmarshal([]byte(tc.providers), &providers); err != nil {
				t.Fatalf("unmarshal providers: %v", err)
			}
			cfg.Providers = providers
			if err := cfg.Validate(); err != nil {
				t.Fatalf("partial provider invalidated shipped defaults: %v", err)
			}
		})
	}
}

// TestOperatorVideoAllowlistTypoStillRejected: an entry the operator
// adds beyond the shipped defaults is membership-checked strictly.
func TestOperatorVideoAllowlistTypoStillRejected(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.Bridges.VideoAllowlist = append(cfg.Bridges.VideoAllowlist, "gemini/gemini-no-such-model")
	var providers []ProviderConfig
	if err := json.Unmarshal([]byte(`[{"id":"gemini","base_url":"https://generativelanguage.googleapis.com/v1","models":[{"id":"gemini-2.5-flash-lite"}]}]`), &providers); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	cfg.Providers = providers
	if err := cfg.Validate(); err == nil {
		t.Fatal("operator typo entry validated; want rejection")
	}
}

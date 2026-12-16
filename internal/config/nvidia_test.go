package config

import (
	"encoding/json"
	"testing"
)

// TestNvidiaSlashInModelId checks that the Nvidia entry with a slash in
// the model ID validates correctly. The catalog lists nvidia models with
// the "nvidia/" prefix (e.g., "nvidia/nemotron-3.5-super-vl-120b-a12b"),
// and the allowlist entry is "nvidia/nemotron-3.5-super-vl-120b-a12b".
// The parser splits on the first slash, giving provider="nvidia",
// model="nemotron-3.5-super-vl-120b-a12b", but the actual model ID is
// the full "nvidia/nemotron-3.5-super-vl-120b-a12b". The validator should
// also try the entry as a bare model ID under the provider.
func TestNvidiaSlashInModelId(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	// Use a config with ONLY the nvidia allowlist entry
	cfg.Bridges.VideoAllowlist = []string{"nvidia/nemotron-3.5-super-vl-120b-a12b"}

	// Provider nvidia offering the full prefixed model ID
	providersJSON := `[{"id":"nvidia","base_url":"https://api.nvidia.com/v1","models":[{"id":"nvidia/nemotron-3.5-super-vl-120b-a12b"}]}]`
	var providers []ProviderConfig
	if err := json.Unmarshal([]byte(providersJSON), &providers); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	cfg.Providers = providers

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("Nvidia allowlist entry should validate: %v", err)
	}
	t.Log("Nvidia slash-in-model-id entry validates correctly")
}

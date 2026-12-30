package catalog

import "testing"

// TestMaxOutputForModel reads the models.dev limit.output the catalog
// carries per (provider, model): exact-ID matches come straight from
// the snapshot, the gemini alias resolves catalog "gemini" to
// models.dev's "google", deprecated models are skipped, and anything
// unknown reports ok = false (limits are never invented).
func TestMaxOutputForModel(t *testing.T) {
	tests := []struct {
		provider, model string
		wantMax         int
		wantOk          bool
	}{
		{"openai", "gpt-5.6-luna", 128000, true},
		{"anthropic", "claude-haiku-4-5", 64000, true},
		// catalog "gemini" is Google AI Studio, which models.dev
		// publishes as "google": gemini-2.5-flash-lite carries
		// limit.output 65536 there.
		{"gemini", "gemini-2.5-flash-lite", 65536, true},
		// gpt-4o is marked deprecated in the snapshot: skipped, so
		// no maximum is reported for it.
		{"openai", "gpt-4o", 0, false},
		{"no-such-provider", "gpt-5.6-luna", 0, false},
		{"openai", "no-such-model", 0, false},
	}
	for _, tc := range tests {
		max, ok := MaxOutputForModel(tc.provider, tc.model)
		if max != tc.wantMax || ok != tc.wantOk {
			t.Errorf("MaxOutputForModel(%q, %q) = (%d, %v), want (%d, %v)",
				tc.provider, tc.model, max, ok, tc.wantMax, tc.wantOk)
		}
	}
}

// TestMaxOutputForModelAliasedProviders covers the gap-fill: catalog
// providers whose ID differs from their models.dev provider ID
// (bedrock -> amazon-bedrock, vertex -> google-vertex, fireworks ->
// fireworks-ai) now report their declared maxima instead of silently
// never clamping.
func TestMaxOutputForModelAliasedProviders(t *testing.T) {
	tests := []struct {
		provider, model string
		wantMax         int
		wantOk          bool
	}{
		{"bedrock", "anthropic.claude-haiku-4-5-20251001-v1:0", 64000, true},
		{"vertex", "claude-haiku-4-5@20251001", 64000, true},
		{"cohere", "command-a-03-2025", 8000, true},
		// perplexity: every models.dev model is deprecated, so no
		// maximum is reported — the named remainder, never invented.
		{"perplexity", "sonar-pro", 0, false},
	}
	for _, tc := range tests {
		max, ok := MaxOutputForModel(tc.provider, tc.model)
		if max != tc.wantMax || ok != tc.wantOk {
			t.Errorf("MaxOutputForModel(%q, %q) = (%d, %v), want (%d, %v)",
				tc.provider, tc.model, max, ok, tc.wantMax, tc.wantOk)
		}
	}
}

// TestMaxOutputCoverageMatchesStaticModels is the coverage guard:
// every catalog provider with a static model list has a limits entry
// (so the production clamp can fire for it), except perplexity,
// whose models.dev models are all deprecated, and voyage-ai, an
// embedding-only provider with no chat max_tokens to clamp. Every
// documented alias
// in maxOutputSource likewise resolves to a real entry.
func TestMaxOutputCoverageMatchesStaticModels(t *testing.T) {
	for providerID := range staticModelsByID {
		if providerID == "perplexity" || providerID == "voyage-ai" {
			continue
		}
		if _, ok := staticMaxOutputByID[providerID]; !ok {
			t.Errorf("provider %q has static models but no max-output limits entry; the clamp can never fire for it", providerID)
		}
	}
	for catalogID, sourceID := range maxOutputSource {
		if _, ok := staticMaxOutputByID[catalogID]; !ok {
			t.Errorf("alias %q -> %q has no limits entry", catalogID, sourceID)
		}
	}
}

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

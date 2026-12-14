package strategy

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/cache"
)

// TestCacheAffinityMarkerSingleImplementationGuard: strategy's
// SupportsPromptCacheMarker must agree with the canonical
// cache.SupportsPromptCacheMarker on every provider input — there is one
// marker implementation (in internal/cache). If a divergent mirror is ever
// reintroduced in strategy, the outcomes diverge and this test fails.
func TestCacheAffinityMarkerSingleImplementationGuard(t *testing.T) {
	providers := []string{
		"anthropic", "claude", "openai", "gemini", "bedrock", "vertex", "cohere",
		"openrouter", "fireworks", "together", "groq", "xai",
		"Anthropic", "ANTHROPIC", " Anthropic ", "anthropic\t", "claude\n",
		"anthropic\r", "claude\r\n", " Anthropic\t\n\r ",
	}
	for _, p := range providers {
		want := cache.SupportsPromptCacheMarker(p)
		got := SupportsPromptCacheMarker(p)
		if got != want {
			t.Fatalf("SupportsPromptCacheMarker(%q) = %v, want %v (matching cache.SupportsPromptCacheMarker)", p, got, want)
		}
	}
}

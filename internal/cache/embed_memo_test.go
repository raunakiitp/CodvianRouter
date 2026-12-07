package cache

import "testing"

// A15 continuation-2: one request embeds the same semantic text twice -
// the LOOKUP (degrade.lookup) and the STORE (degrade.store) - and the
// clean CPU profile put that bag-of-words embed at ~70 us per request.
// The vector is a pure function of the text, so the memo makes the
// second computation a hit.
//
// FAILS WHEN REMOVED: delete the memo lookup in embedMemoized and the
// hit counter stays at 0, so this fails.
func TestEmbedMemoServesTheSecondEmbed(t *testing.T) {
	c := NewLocalSemanticCacheWithConfig(LocalSemanticCacheConfig{MaxEntries: 10})
	text := "the quick brown fox jumps over the lazy dog, twice"

	first := c.embedMemoized(text)
	second := c.embedMemoized(text)
	if len(first) != len(second) {
		t.Fatalf("vector lengths differ: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("vector differs at %d: %v vs %v (the memo must return the same value)", i, first[i], second[i])
		}
	}
	if got := c.embedMemoHits.Load(); got != 1 {
		t.Fatalf("embedMemoHits = %d, want 1 (the second embed of the same text must be a memo hit)", got)
	}

	// The memo hands out copies: a caller that mutates its vector must
	// not corrupt what the next caller receives.
	first[0] = 999
	third := c.embedMemoized(text)
	if third[0] == 999 {
		t.Fatal("the memo handed out a mutable alias; a caller could corrupt another caller's vector")
	}
}

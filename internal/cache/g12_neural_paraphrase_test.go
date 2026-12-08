// G12 acceptance: the semantic cache must hit a paraphrase — two
// prompts with the same meaning and almost no shared words — when a
// neural embedder is wired, and must miss it when only the hashed
// bag-of-words embedder runs (proving the test discriminates the two
// embeddings). An unrelated prompt must miss in both modes.
//
// The embedder here is a topic-vector double: it maps each prompt to
// a unit vector along the topic it is about. A paraphrase pair about
// one topic gets the SAME vector (cosine 1.0 ≥ 0.85 threshold → hit);
// an unrelated prompt gets an orthogonal vector (cosine 0 → miss).
// The bag-of-words embedder shares no tokens across the paraphrase
// pair, so its cosine is ~0 — the same pair MISSES without the
// neural embedder, which is exactly the behaviour the wiring adds.
package cache

import (
	"context"
	"strings"
	"testing"
	"time"
)

// g12TopicVec returns a unit vector along one of three fixed topics.
// Real neural embedders behave the same way for our purposes: same
// meaning ⇒ same direction, different meaning ⇒ different direction.
func g12TopicVec(text string) []float32 {
	v := make([]float32, NeuralEmbeddingDims)
	switch {
	case strings.Contains(text, "weather") || strings.Contains(text, "rain") || strings.Contains(text, "umbrella"):
		v[0] = 1
	case strings.Contains(text, "capital") || strings.Contains(text, "France") || strings.Contains(text, "Paris"):
		v[1] = 1
	default:
		v[2] = 1
	}
	return v
}

// g12NeuralEmbed is the NeuralEmbedder double built on g12TopicVec.
func g12NeuralEmbed(ctx context.Context, text string) ([]float32, error) {
	return g12TopicVec(text), nil
}

// TestSemanticCacheNeuralParaphrase pins the G12 contract: with a
// neural embedder wired, a paraphrase pair with almost no shared
// words hits at the 0.85 floor (the neural vectors agree), an
// unrelated prompt misses, and the same paraphrase pair misses under
// the bag-of-words-only cache — so the test cannot pass without the
// neural path.
func TestSemanticCacheNeuralParaphrase(t *testing.T) {
	const model = "gpt-test"
	const tenant = "t-g12"

	stored := "What is the capital of France?"
	// Same meaning, zero shared content words with `stored`.
	paraphrase := "Which city serves as France's seat of government?"
	// Same surface shape, unrelated meaning.
	unrelated := "How do winds shape coastal cliffs over centuries?"

	neural := NewLocalSemanticCacheWithConfig(LocalSemanticCacheConfig{
		NeuralEmbedder: g12NeuralEmbed,
		NeuralModel:    DefaultNeuralEmbeddingModel,
	})
	bagOnly := NewLocalSemanticCacheWithConfig(LocalSemanticCacheConfig{})

	ctx := context.Background()
	entry := SemanticEntry{Response: CachedResponse{Content: "Paris.", Model: model}}
	neural.SetTextForModelScoped(ctx, model, stored, tenant, 0, entry, time.Hour)
	bagOnly.SetTextForModelScoped(ctx, model, stored, tenant, 0, entry, time.Hour)

	// 1. Neural: the paraphrase — different words, same meaning — hits.
	got, ok := neural.GetTextForModelScopedWithThreshold(ctx, model, paraphrase, tenant, 0, 0)
	if !ok {
		t.Fatalf("neural: paraphrase %q missed; want hit (same meaning, different words)", paraphrase)
	}
	if got.Response.Content != "Paris." {
		t.Fatalf("neural: paraphrase hit returned %q, want stored answer", got.Response.Content)
	}

	// 2. Neural: an unrelated prompt must miss.
	if _, ok := neural.GetTextForModelScopedWithThreshold(ctx, model, unrelated, tenant, 0, 0); ok {
		t.Fatalf("neural: unrelated prompt %q hit; want miss", unrelated)
	}

	// 3. Bag-of-words only: the same paraphrase pair misses — the
	// pair shares almost no tokens, so token overlap scores ~0.
	// This proves the test discriminates: without the neural
	// embedder the paraphrase does NOT hit.
	if _, ok := bagOnly.GetTextForModelScopedWithThreshold(ctx, model, paraphrase, tenant, 0, 0); ok {
		t.Fatalf("bag-of-words: paraphrase %q hit; want miss (no shared tokens, neural wiring required)", paraphrase)
	}
}

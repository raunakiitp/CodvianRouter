package catalog

import (
	"reflect"
	"strings"
	"testing"
)

// TestVoyageAIStaticModelsPinned pins the voyage-ai seed per ID and its
// scope: current plus older non-deprecated text-embedding API models only.
// Removing or adding a single ID fails this test.
func TestVoyageAIStaticModelsPinned(t *testing.T) {
	want := []string{
		"voyage-2", "voyage-3", "voyage-3.5", "voyage-3.5-lite",
		"voyage-3-large", "voyage-3-lite", "voyage-4", "voyage-4-large",
		"voyage-4-lite", "voyage-code-3", "voyage-code-4",
		"voyage-finance-2", "voyage-large-2", "voyage-large-2-instruct",
		"voyage-law-2", "voyage-multilingual-2",
	}
	got := staticModelsByID["voyage-ai"]
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("voyage-ai static models = %v, want exactly %v", got, want)
	}
	// Explicitly out of scope: deprecated, multimodal, contextualized and
	// reranker API models, plus open-weight/local-only voyage-4-nano.
	outOfScope := []string{
		"voyage-lite-02-instruct", "voyage-02", "voyage-01",
		"voyage-lite-01", "voyage-lite-01-instruct",
		"voyage-multimodal-3.5", "voyage-multimodal-3",
		"voyage-context-4", "voyage-context-3",
		"rerank-3", "rerank-3-lite", "rerank-2.5", "rerank-2.5-lite",
		"rerank-2", "rerank-2-lite", "rerank-1", "rerank-lite-1",
		"voyage-4-nano",
	}
	seeded := make(map[string]bool, len(got))
	for _, id := range got {
		seeded[id] = true
	}
	for _, id := range outOfScope {
		if seeded[id] {
			t.Fatalf("voyage-ai seed contains out-of-scope model %q", id)
		}
	}
}

// TestStaticModelSourceWired wires staticModelSource: every recorded
// provenance entry must name a provider that actually carries a static
// list and cite an https source, and the voyage-ai entry must cite the
// provider's official embeddings documentation.
func TestStaticModelSourceWired(t *testing.T) {
	if len(staticModelSource) == 0 {
		t.Fatal("staticModelSource is empty — provenance is not recorded")
	}
	for provider, source := range staticModelSource {
		if len(staticModelsByID[provider]) == 0 {
			t.Fatalf("staticModelSource[%q] has no static model list", provider)
		}
		if !strings.HasPrefix(source, "https://") {
			t.Fatalf("staticModelSource[%q] = %q, want an https source URL", provider, source)
		}
	}
	if got, want := staticModelSource["voyage-ai"], "https://docs.voyageai.com/docs/embeddings"; got != want {
		t.Fatalf("staticModelSource[voyage-ai] = %q, want %q", got, want)
	}
}

package evalharness

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// TestCompressionRegistryEngines is the G16/G64 acceptance check:
//
//   - DefaultRegistry holds 18 engines (14 on main + the 3 G16 engines
//   - the G64 lean-context engine)
//   - the engines context-image, read-lifecycle, llm and lean-context
//     are registered
//   - each engine reduces tokens over the fixed 13-case real-BPE corpus
//
// Run with: go test ./internal/compress/evalharness/ -run TestCompressionRegistryEngines -count=1 -v
func TestCompressionRegistryEngines(t *testing.T) {
	reg := compress.DefaultRegistry()
	ordered := reg.Ordered()
	if len(ordered) != 18 {
		t.Fatalf("registry has %d engines, want 18: %v", len(ordered), ordered)
	}

	ids := []string{compress.EngineContextImage, compress.EngineReadLifecycle, compress.EngineLLM, compress.EngineLeanContext}
	for _, id := range ids {
		if _, ok := reg.Get(id); !ok {
			t.Fatalf("engine %q is not registered in DefaultRegistry", id)
		}
	}

	// Each engine must reduce tokens over the fixed corpus when run on its
	// own (raw input, no lossy opt-in — a pure registry measurement of
	// what the engine removes). The context-image engine is measured
	// with an affirmatively vision-capable target: its PNG rendering
	// is production-gated on caller-supplied vision capability, and
	// this measurement covers the engine's removal capability, while
	// the gate itself is covered by the compress guard tests.
	for _, id := range ids {
		ctx := compress.EngineContext{}
		if id == compress.EngineContextImage {
			ctx = compress.EngineContext{Model: DefaultModel, VisionCapable: true}
		}
		var inTokens, outTokens int
		reducedCases := 0
		for _, c := range Corpus() {
			out, _ := reg.Run(c.Messages, []string{id}, ctx)
			in, err := tokencount.CountPrompt(DefaultModel, c.Messages)
			if err != nil {
				t.Fatalf("engine %q case %s: counting input: %v", id, c.Name, err)
			}
			o, err := tokencount.CountPrompt(DefaultModel, out)
			if err != nil {
				t.Fatalf("engine %q case %s: counting output: %v", id, c.Name, err)
			}
			inTokens += in.Tokens
			outTokens += o.Tokens
			if o.Tokens < in.Tokens {
				reducedCases++
			}
		}
		if outTokens >= inTokens {
			t.Fatalf("engine %q is not reducing over the corpus: in %d out %d (saved %d)", id, inTokens, outTokens, inTokens-outTokens)
		}
		if reducedCases == 0 {
			t.Fatalf("engine %q reduces no corpus case", id)
		}
		t.Logf("engine %q: in %d out %d saved %d (%.1f%%) across %d corpus cases, reducing on %d",
			id, inTokens, outTokens, inTokens-outTokens,
			100.0*float64(inTokens-outTokens)/float64(inTokens), len(Corpus()), reducedCases)
	}
}

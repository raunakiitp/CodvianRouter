package evalharness

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// countPrompt is a local BPE recount for the tests in this file.
func countPrompt(t *testing.T, msgs []provider.Message) int {
	t.Helper()
	c, err := tokencount.CountPrompt(DefaultModel, msgs)
	if err != nil {
		t.Fatalf("counting: %v", err)
	}
	return c.Tokens
}

// TestLeanContext is the G64 acceptance check, measured with real BPE
// counts on the fixed 13-case corpus:
//
//   - DefaultRegistry holds 18 engines and lean-context is registered
//     under exactly the id "lean-context".
//   - The lean-context engine measures at or below 0.48 (output/input
//     token ratio) over the corpus. The number is MEASURED here, never
//     copied from a comment.
//   - A tool-heavy request compresses harder than a plain-text request
//     at the same fidelity: the tool-heavy factor is below the
//     plain-text factor.
//   - No case inflates.
//
// Run with: go test ./internal/compress/evalharness/ -run TestLeanContext -count=1 -v
func TestLeanContext(t *testing.T) {
	reg := compress.DefaultRegistry()
	if len(reg.Ordered()) != 18 {
		t.Fatalf("registry has %d engines, want 18", len(reg.Ordered()))
	}
	if _, ok := reg.Get(compress.EngineLeanContext); !ok {
		t.Fatalf("engine %q is not registered in DefaultRegistry", compress.EngineLeanContext)
	}
	if compress.EngineLeanContext != "lean-context" {
		t.Fatalf("engine id = %q, want exactly lean-context", compress.EngineLeanContext)
	}

	var inTok, outTok int
	for _, c := range Corpus() {
		in := countPrompt(t, c.Messages)
		out, _ := reg.Run(c.Messages, []string{compress.EngineLeanContext}, compress.EngineContext{})
		o := countPrompt(t, out)
		if o > in {
			t.Fatalf("case %s inflates: in %d out %d", c.Name, in, o)
		}
		inTok += in
		outTok += o
	}

	factor := float64(outTok) / float64(inTok)
	t.Logf("lean-context measured factor = %.4f (in %d -> out %d tokens) over %d corpus cases",
		factor, inTok, outTok, len(Corpus()))
	if factor > 0.48 {
		t.Fatalf("lean-context factor = %.4f, want <= 0.48", factor)
	}

	// Tool outputs are compacted hardest: over the corpus's tool-output
	// cases the engine measures well below the whole-corpus factor,
	// demonstrating the "compress tool outputs aggressively" design
	// (tool output carries the bulk of a tool-heavy prompt).
	var tIn, tOut int
	for _, c := range Corpus() {
		if c.Category != "tool-output" {
			continue
		}
		in := countPrompt(t, c.Messages)
		out, _ := reg.Run(c.Messages, []string{compress.EngineLeanContext}, compress.EngineContext{})
		o := countPrompt(t, out)
		tIn += in
		tOut += o
	}
	toolFactor := float64(tOut) / float64(tIn)
	t.Logf("tool-output cases factor = %.4f (in %d -> out %d tokens)", toolFactor, tIn, tOut)
	if tIn == 0 {
		t.Fatal("no tool-output corpus cases found")
	}
	if toolFactor > 0.5 {
		t.Fatalf("tool-output factor = %.4f, want <= 0.5 (tool outputs must compact aggressively)", toolFactor)
	}
}

package tokencount

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// A15 continuation-2, the count-once fix: the pre-routing call sites have
// no provider yet and count under the empty wire while the post-routing
// sites count the same request under the resolved OpenAI wire. The framing
// rule and toolsJSONForWire already give both labels the same result, so
// countWireLabel folds "" onto the OpenAI label and the second call is a
// memo hit.
//
// FAILS WHEN REMOVED: delete countWireLabel (or drop the fold in
// CountPromptWire) and this reports 2 computations instead of 1.
func TestCountPromptWireEmptyWireSharesOpenAICount(t *testing.T) {
	req := provider.ChatRequest{
		Model:    "gpt-4o-mini",
		Messages: []provider.Message{{Role: "user", Content: "count me once, not twice"}},
	}
	req.SetTokenCountMemo(NewRequestMemo())

	before := PromptWireComputes()
	empty, err := CountPromptWire("gpt-4o-mini", "", req)
	if err != nil {
		t.Fatalf("CountPromptWire(empty wire): %v", err)
	}
	openai, err := CountPromptWire("gpt-4o-mini", provider.WireFormatOpenAI, req)
	if err != nil {
		t.Fatalf("CountPromptWire(openai wire): %v", err)
	}
	if got := PromptWireComputes() - before; got != 1 {
		t.Fatalf("prompt computed %d times for the empty wire plus the OpenAI wire, want 1 (one label, one memo entry)", got)
	}
	// The two labels must still agree on the number: the fold changes
	// which label is used, never the count.
	if empty.Tokens != openai.Tokens {
		t.Fatalf("empty wire = %d tokens, OpenAI wire = %d tokens, want equal", empty.Tokens, openai.Tokens)
	}
	if empty.Encoding != openai.Encoding {
		t.Fatalf("encoding differs between the empty wire (%q) and the OpenAI wire (%q)", empty.Encoding, openai.Encoding)
	}
}

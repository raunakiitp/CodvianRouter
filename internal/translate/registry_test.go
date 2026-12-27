package translate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func TestFormatsRegistered(t *testing.T) {
	wantSupported := map[Format]bool{
		FormatOpenAI:          true,
		FormatOpenAIResponses: true,
		FormatOpenAIResponse:  false,
		FormatClaude:          true,
		FormatGemini:          true,
		FormatClova:           true,
		FormatCodex:           false,
		FormatAntigravity:     true,
		FormatKiro:            true,
		FormatCursor:          true,
	}
	if len(AllFormats) != len(wantSupported) {
		t.Fatalf("AllFormats has %d entries, want %d", len(AllFormats), len(wantSupported))
	}
	for _, f := range AllFormats {
		info, ok := FormatInfoOf(f)
		if !ok {
			t.Fatalf("format %q is in AllFormats but not registered", f)
		}
		if info.Name != f {
			t.Errorf("FormatInfoOf(%q).Name = %q, want %q", f, info.Name, f)
		}
		if info.Supported != wantSupported[f] {
			t.Errorf("FormatInfoOf(%q).Supported = %v, want %v", f, info.Supported, wantSupported[f])
		}
	}
	// codex is patterns-only: registered, unsupported, with a recorded reason.
	codex, _ := FormatInfoOf(FormatCodex)
	if codex.Supported {
		t.Error("codex must not be supported (no translator exists)")
	}
	if !strings.Contains(codex.Reason, "patterns-only") {
		t.Errorf("codex reason should record patterns-only, got %q", codex.Reason)
	}
	// openai-response is registered but has no translator yet.
	openAIResponse, _ := FormatInfoOf(FormatOpenAIResponse)
	if openAIResponse.Supported || openAIResponse.Reason == "" {
		t.Errorf("openai-response must be unsupported with a recorded reason, got %+v", openAIResponse)
	}
}

func TestNeedsTranslationTable(t *testing.T) {
	cases := []struct {
		from, to Format
		want     bool
	}{
		// The eight A6.1 pairs, request direction openai -> provider.
		{FormatOpenAI, FormatClaude, true},
		{FormatOpenAI, FormatGemini, true},
		{FormatClaude, FormatGemini, true},
		{FormatGemini, FormatClaude, true},
		{FormatOpenAI, FormatClova, true},
		{FormatOpenAI, FormatKiro, true},
		{FormatOpenAI, FormatCursor, true},
		{FormatOpenAI, FormatAntigravity, true},
		{FormatOpenAI, FormatOpenAIResponses, true},
		// Reverse directions of the openai<->X pairs are not
		// registered (they are A1 pairs with one request direction:
		// openai->X, one response direction: X->openai).
		{FormatClova, FormatOpenAI, false},
		{FormatKiro, FormatOpenAI, false},
		{FormatCursor, FormatOpenAI, false},
		{FormatAntigravity, FormatOpenAI, false},
		{FormatOpenAIResponses, FormatOpenAI, false},
		{FormatClaude, FormatOpenAI, false},
		// Same format: nothing to translate.
		{FormatOpenAI, FormatOpenAI, false},
		{FormatClaude, FormatClaude, false},
		// Unsupported formats translate nothing.
		{FormatOpenAI, FormatCodex, false},
		{FormatCodex, FormatClaude, false},
		{FormatCodex, FormatCodex, false},
		{FormatOpenAI, FormatOpenAIResponse, false},
		{FormatOpenAIResponse, FormatClaude, false},
		// Unknown formats.
		{"bogus", FormatClaude, false},
		{FormatClaude, "bogus", false},
		{"bogus", "bogus", false},
	}
	for _, c := range cases {
		if got := NeedsTranslation(c.from, c.to); got != c.want {
			t.Errorf("NeedsTranslation(%q, %q) = %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

func TestPairsHaveRequestAndResponse(t *testing.T) {
	pairs := [][2]Format{
		{FormatOpenAI, FormatClaude},
		{FormatOpenAI, FormatGemini},
		{FormatClaude, FormatGemini},
		{FormatGemini, FormatClaude},
		{FormatOpenAI, FormatClova},
		{FormatOpenAI, FormatKiro},
		{FormatOpenAI, FormatCursor},
		{FormatOpenAI, FormatAntigravity},
		{FormatOpenAI, FormatOpenAIResponses},
	}
	for _, p := range pairs {
		pair, ok := PairForOf(p[0], p[1])
		if !ok {
			t.Fatalf("no registered pair %s -> %s", p[0], p[1])
		}
		if pair.Request == nil {
			t.Errorf("pair %s -> %s has no request converter", p[0], p[1])
		}
		if pair.Response == nil {
			t.Errorf("pair %s -> %s has no response converter", p[0], p[1])
		}
		if p[0] == FormatOpenAI && p[1] == FormatCursor && pair.Followup == nil {
			t.Errorf("pair openai -> cursor has no follow-up converter")
		}
	}
}

func TestIsolatedRegistryDoesNotAffectDefault(t *testing.T) {
	r := NewRegistry()
	r.RegisterFormat(&FormatInfo{Name: "isolated-test-format", Supported: true})
	if _, ok := FormatInfoOf("isolated-test-format"); ok {
		t.Fatal("isolated registry leaked into the default registry")
	}
	_, ok := PairForOf("isolated-test-format", FormatClaude)
	if ok {
		t.Fatal("isolated registry pair leaked into the default registry")
	}
}

func ptrFloat64(v float64) *float64 { return &v }

// testTool builds a wire.ToolDefinition with an anonymous-struct
// function payload identical in shape to wire.ToolDefinition.Function.
func testToolDefinition() wire.ToolDefinition {
	fn := struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters,omitempty"`
	}{Name: "get_weather", Parameters: json.RawMessage(`{"type":"object"}`)}
	return wire.ToolDefinition{Type: "function", Function: fn}
}

func testOpenAIRequest() wire.ChatCompletionRequest {
	return wire.ChatCompletionRequest{
		Model:       "gpt-4o",
		Temperature: ptrFloat64(0.7),
		MaxTokens:   512,
		Stop:        []string{"\\n\\n"},
		Messages: []wire.ChatMessage{
			{Role: "system", Content: mustJSON("You are a helpful assistant.")},
			{Role: "user", Content: mustJSON("What is the weather in Tokyo?")},
		},
		Tools:      []wire.ToolDefinition{testToolDefinition()},
		ToolChoice: "auto",
	}
}

package translate

import (
	"encoding/json"
	"testing"
)

func withStripConfig(t *testing.T, f Format, cfg *StripConfig) {
	t.Helper()
	prev := stripConfigs[f]
	t.Cleanup(func() { stripConfigs[f] = prev })
	stripConfigs[f] = cfg
}

func withMaxOutputLookup(t *testing.T, lookup func(model string) (int, bool)) {
	t.Helper()
	prev := MaxOutputLookup
	t.Cleanup(func() { MaxOutputLookup = prev })
	MaxOutputLookup = lookup
}

type stripProbe struct {
	Temperature  json.RawMessage `json:"temperature"`
	Stop         json.RawMessage `json:"stop"`
	MaxTokens    int             `json:"max_tokens"`
	Thinking     map[string]any  `json:"thinking,omitempty"`
	OutputConfig map[string]any  `json:"output_config,omitempty"`
	Model        string          `json:"model"`
}

func TestStripConfigDeclaredForEveryTarget(t *testing.T) {
	for _, f := range []Format{
		FormatClaude, FormatGemini, FormatClova, FormatKiro,
		FormatCursor, FormatAntigravity, FormatOpenAIResponses,
	} {
		cfg, ok := StripConfigOf(f)
		if !ok || cfg == nil {
			t.Errorf("StripConfigOf(%q) = nil, want a declared strip config", f)
			continue
		}
		_ = cfg
	}
}

func TestStripCanonicalKiroDropsSamplingParams(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatKiro, req)
	if err != nil {
		t.Fatalf("StripCanonical(kiro) failed: %v", err)
	}
	if out.MaxTokens != 0 {
		t.Errorf("max_tokens = %d, want 0 (dropped for kiro)", out.MaxTokens)
	}
	if out.Temperature != nil {
		t.Errorf("temperature = %v, want nil (dropped for kiro)", *out.Temperature)
	}
	if out.TopP != nil {
		t.Errorf("top_p = %v, want nil (dropped for kiro)", *out.TopP)
	}
	if out.Stop != nil {
		t.Errorf("stop = %v, want nil (dropped for kiro)", out.Stop)
	}
	if out.Model != "gpt-4o" {
		t.Errorf("model = %q, want %q (non-param fields preserved)", out.Model, "gpt-4o")
	}
	if len(out.Messages) != 2 {
		t.Errorf("messages = %d, want 2 (non-param fields preserved)", len(out.Messages))
	}
}

func TestStripCanonicalCursorDropsSamplingParams(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatCursor, req)
	if err != nil {
		t.Fatalf("StripCanonical(cursor) failed: %v", err)
	}
	if out.MaxTokens != 0 || out.Temperature != nil || out.TopP != nil || out.Stop != nil {
		t.Errorf("sampling params not fully dropped for cursor: %+v", out)
	}
	if out.Model != "gpt-4o" {
		t.Errorf("model = %q, want %q", out.Model, "gpt-4o")
	}
}

func TestStripCanonicalResponsesDropsStop(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatOpenAIResponses, req)
	if err != nil {
		t.Fatalf("StripCanonical(openai-responses) failed: %v", err)
	}
	if out.Stop != nil {
		t.Errorf("stop = %v, want nil (dropped for openai-responses)", out.Stop)
	}
	if out.MaxTokens != 512 {
		t.Errorf("max_tokens = %d, want 512 (only stop is dropped)", out.MaxTokens)
	}
}

func TestStripCanonicalClaudePassesThrough(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatClaude, req)
	if err != nil {
		t.Fatalf("StripCanonical(claude) failed: %v", err)
	}
	if out.MaxTokens != 512 || out.Temperature == nil || *out.Temperature != 0.7 || out.Stop == nil || len(out.Stop) != 1 {
		t.Errorf("claude declared pass-through was stripped: %+v", out)
	}
}

func TestStripCanonicalClovaPassesThrough(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatClova, req)
	if err != nil {
		t.Fatalf("StripCanonical(clova) failed: %v", err)
	}
	if out.MaxTokens != 512 || out.Temperature == nil || out.Stop == nil {
		t.Errorf("clova declared pass-through was stripped: %+v", out)
	}
}

func TestStripCanonicalGeminiPassesThrough(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatGemini, req)
	if err != nil {
		t.Fatalf("StripCanonical(gemini) failed: %v", err)
	}
	if out.MaxTokens != 512 || out.Temperature == nil {
		t.Errorf("gemini declared pass-through was stripped: %+v", out)
	}
}

func TestStripCanonicalAntigravityPassesThrough(t *testing.T) {
	req := testOpenAIRequest()
	out, err := StripCanonical(FormatAntigravity, req)
	if err != nil {
		t.Fatalf("StripCanonical(antigravity) failed: %v", err)
	}
	if out.MaxTokens != 512 {
		t.Errorf("antigravity declared pass-through was stripped: %+v", out)
	}
}

func TestStripCanonicalClampMaxOutput(t *testing.T) {
	withMaxOutputLookup(t, func(model string) (int, bool) {
		if model == "gpt-4o" {
			return 4096, true
		}
		return 0, false
	})
	withStripConfig(t, FormatGemini, &StripConfig{ClampMaxOutput: true, MaxOutputField: "max_tokens"})

	req := testOpenAIRequest()
	req.MaxTokens = 50000
	out, err := StripCanonical(FormatGemini, req)
	if err != nil {
		t.Fatalf("StripCanonical failed: %v", err)
	}
	if out.MaxTokens != 4096 {
		t.Errorf("max_tokens = %d, want 4096 (clamped to model max output)", out.MaxTokens)
	}

	req = testOpenAIRequest()
	out, err = StripCanonical(FormatGemini, req)
	if err != nil {
		t.Fatalf("StripCanonical failed: %v", err)
	}
	if out.MaxTokens != 512 {
		t.Errorf("max_tokens = %d, want 512 (below-limit value must not be clamped)", out.MaxTokens)
	}
}

func TestStripCanonicalClampNoLookupIsNoop(t *testing.T) {
	withMaxOutputLookup(t, nil)
	withStripConfig(t, FormatGemini, &StripConfig{ClampMaxOutput: true, MaxOutputField: "max_tokens"})

	req := testOpenAIRequest()
	req.MaxTokens = 50000
	out, err := StripCanonical(FormatGemini, req)
	if err != nil {
		t.Fatalf("StripCanonical failed: %v", err)
	}
	if out.MaxTokens != 50000 {
		t.Errorf("max_tokens = %d, want 50000 (no lookup: clamp is a no-op, limits are never invented)", out.MaxTokens)
	}
}

func TestStripCanonicalUnknownParamFails(t *testing.T) {
	withStripConfig(t, FormatClaude, &StripConfig{
		Params: map[string]StripRule{"bogus": {Drop: true}},
	})
	req := testOpenAIRequest()
	if _, err := StripCanonical(FormatClaude, req); err == nil {
		t.Error("StripCanonical with an unknown canonical parameter must fail")
	}
}

func TestStripTargetDropIfNull(t *testing.T) {
	withStripConfig(t, FormatClova, &StripConfig{
		Params: map[string]StripRule{"temperature": {DropIfNull: true}},
	})
	v := &stripProbe{Temperature: json.RawMessage("null"), Stop: json.RawMessage("null"), MaxTokens: 5}
	out, err := StripTarget(FormatClova, v)
	if err != nil {
		t.Fatalf("StripTarget failed: %v", err)
	}
	got := out.(*stripProbe)
	if string(got.Temperature) != "" {
		t.Errorf("temperature = %q, want dropped (null value dropped per dropIfNull)", got.Temperature)
	}
	if string(got.Stop) != "null" {
		t.Errorf("stop = %q, want null (not in config, untouched)", got.Stop)
	}
	if got.MaxTokens != 5 {
		t.Errorf("max_tokens = %d, want 5", got.MaxTokens)
	}
}

func TestStripTargetThinkingTypeMap(t *testing.T) {
	withStripConfig(t, FormatAntigravity, &StripConfig{
		ThinkingField:   "thinking",
		ThinkingTypeMap: map[string]string{"low": "medium"},
	})
	v := &stripProbe{Thinking: map[string]any{"type": "low", "budget": 100}, Model: "m"}
	out, err := StripTarget(FormatAntigravity, v)
	if err != nil {
		t.Fatalf("StripTarget failed: %v", err)
	}
	got := out.(*stripProbe)
	if got.Thinking["type"] != "medium" {
		t.Errorf("thinking.type = %v, want medium (mapped per ThinkingTypeMap)", got.Thinking["type"])
	}
	if got.Thinking["budget"] != float64(100) {
		t.Errorf("thinking.budget = %v, want 100 (unmapped fields preserved)", got.Thinking["budget"])
	}
	if got.Model != "m" {
		t.Errorf("model = %q, want m", got.Model)
	}
}

func TestStripTargetDropOutputConfigFields(t *testing.T) {
	withStripConfig(t, FormatKiro, &StripConfig{
		DropOutputConfigFields: []string{"output_config"},
	})
	v := &stripProbe{OutputConfig: map[string]any{"x": 1}, Model: "m"}
	out, err := StripTarget(FormatKiro, v)
	if err != nil {
		t.Fatalf("StripTarget failed: %v", err)
	}
	got := out.(*stripProbe)
	if got.OutputConfig != nil {
		t.Errorf("output_config = %v, want nil (dropped per DropOutputConfigFields)", got.OutputConfig)
	}
	if got.Model != "m" {
		t.Errorf("model = %q, want m", got.Model)
	}
}

func TestStripTargetUnknownFormatPassesThrough(t *testing.T) {
	v := &stripProbe{Temperature: json.RawMessage("0.7"), MaxTokens: 5, Model: "m"}
	out, err := StripTarget(FormatCodex, v)
	if err != nil {
		t.Fatalf("StripTarget(codex) failed: %v", err)
	}
	got := out.(*stripProbe)
	if string(got.Temperature) != "0.7" || got.MaxTokens != 5 || got.Model != "m" {
		t.Errorf("codex pass-through was altered: %+v", got)
	}
}

func TestTranslateRequestClovaPassesThrough(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatClova, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> clova) failed: %v", err)
	}
	cr, ok := out.(*ClovaRequest)
	if !ok {
		t.Fatalf("got %T, want *ClovaRequest", out)
	}
	if cr.MaxTokens != 512 {
		t.Errorf("maxTokens = %d, want 512 (clova declared pass-through)", cr.MaxTokens)
	}
	if cr.Temperature == nil || *cr.Temperature != 0.7 {
		t.Errorf("temperature = %v, want 0.7", cr.Temperature)
	}
}

func TestTranslateRequestResponsesDropsStop(t *testing.T) {
	req := testOpenAIRequest()
	req.Stop = []string{"\n\n"}
	out, err := translateRequest(FormatOpenAI, FormatOpenAIResponses, req)
	if err != nil {
		t.Fatalf("stop must be dropped per config, not refused: %v", err)
	}
	rr, ok := out.(*ResponsesRequest)
	if !ok {
		t.Fatalf("got %T, want *ResponsesRequest", out)
	}
	if rr.Model != "gpt-4o" {
		t.Errorf("model = %q, want %q", rr.Model, "gpt-4o")
	}
}

func TestTranslateRequestClampsMaxTokens(t *testing.T) {
	withMaxOutputLookup(t, func(string) (int, bool) { return 256, true })
	withStripConfig(t, FormatClova, &StripConfig{ClampMaxOutput: true, MaxOutputField: "maxTokens"})

	req := testOpenAIRequest()
	req.MaxTokens = 5000
	out, err := translateRequest(FormatOpenAI, FormatClova, req)
	if err != nil {
		t.Fatalf("translateRequest failed: %v", err)
	}
	cr, ok := out.(*ClovaRequest)
	if !ok {
		t.Fatalf("got %T, want *ClovaRequest", out)
	}
	if cr.MaxTokens != 256 {
		t.Errorf("maxTokens = %d, want 256 (clamped to model max output end-to-end)", cr.MaxTokens)
	}
}

package translate

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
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

func stripParamDropped(out wire.ChatCompletionRequest, name string) bool {
	switch name {
	case "max_tokens":
		return out.MaxTokens == 0
	case "temperature":
		return out.Temperature == nil
	case "top_p":
		return out.TopP == nil
	case "stop":
		return out.Stop == nil
	case "stream":
		return !out.Stream
	case "tools":
		return out.Tools == nil
	case "tool_choice":
		return out.ToolChoice == nil
	}
	return false
}

// stripParamPreserved reports whether the canonical param survived
// untouched, using testOpenAIRequest's values as the baseline.
func stripParamPreserved(out wire.ChatCompletionRequest, name string) bool {
	switch name {
	case "max_tokens":
		return out.MaxTokens == 512
	case "temperature":
		return out.Temperature != nil && *out.Temperature == 0.7
	case "top_p":
		return out.TopP == nil
	case "stop":
		return len(out.Stop) == 1 && out.Stop[0] == "\n\n"
	case "stream":
		return !out.Stream
	case "tools":
		return len(out.Tools) == 1
	case "tool_choice":
		return out.ToolChoice != nil && out.ToolChoice == "auto"
	}
	return false
}

var stripRuleTargets = map[string]Format{
	"claude":           FormatClaude,
	"gemini":           FormatGemini,
	"clova":            FormatClova,
	"antigravity":      FormatAntigravity,
	"openai":           FormatOpenAI,
	"openai-responses": FormatOpenAIResponses,
	"openai-response":  FormatOpenAIResponse,
}

// TestParamStripRules verifies the 20 model/provider-matched strip rules:
// one rule per model/provider pair, each naming provider and model, the
// params stripped, and a reason; every rule applies end-to-end through
// StripCanonical (the production stripping path).
func TestParamStripRules(t *testing.T) {
	if got := len(ModelStripRules); got != 20 {
		t.Fatalf("ModelStripRules = %d rules, want 20 model/provider-matched rules", got)
	}
	seen := make(map[string]bool)
	for i, r := range ModelStripRules {
		if r.Provider == "" {
			t.Errorf("rule %d: provider must name the provider", i)
			continue
		}
		if _, ok := stripRuleTargets[r.Provider]; !ok {
			t.Errorf("rule %d: unknown provider %q (want one of claude, gemini, clova, antigravity, openai)", i, r.Provider)
		}
		if r.Model == "" {
			t.Errorf("rule %d: model must name the model", i)
		}
		if len(r.Params) == 0 {
			t.Errorf("rule %s/%s: must strip at least one param", r.Provider, r.Model)
		}
		for name, rule := range r.Params {
			if !rule.Drop {
				t.Errorf("rule %s/%s: param %q must be dropped, not %v", r.Provider, r.Model, name, rule)
			}
			switch name {
			case "max_tokens", "temperature", "top_p", "stop", "stream", "tools", "tool_choice":
			default:
				t.Errorf("rule %s/%s: unknown canonical parameter %q", r.Provider, r.Model, name)
			}
		}
		if strings.TrimSpace(r.Reason) == "" {
			t.Errorf("rule %s/%s: reason must document why params are stripped", r.Provider, r.Model)
		}
		key := r.Provider + "/" + r.Model
		if seen[key] {
			t.Errorf("duplicate rule %q (one rule per model/provider pair)", key)
		}
		seen[key] = true
	}

	// Apply every rule end-to-end: the named params are dropped for the
	// named model on the named target; everything else survives.
	withMaxOutputLookup(t, nil) // keep the clamp out of this pure stripping test
	for _, r := range ModelStripRules {
		to, ok := stripRuleTargets[r.Provider]
		if !ok {
			t.Fatalf("no target format for provider %q", r.Provider)
		}
		withStripConfig(t, to, &StripConfig{})
		req := testOpenAIRequest()
		req.Model = r.Model
		out, err := StripCanonical(to, req)
		if err != nil {
			t.Fatalf("StripCanonical(%s, %s) failed: %v", to, r.Model, err)
		}
		if out.Model != r.Model {
			t.Errorf("rule %s/%s: model = %q, want %q (model must be preserved)", r.Provider, r.Model, out.Model, r.Model)
		}
		for name := range r.Params {
			if !stripParamDropped(out, name) {
				t.Errorf("rule %s/%s: %s = %v, want dropped (stripped per rule: %s)", r.Provider, r.Model, name, paramValue(out, name), r.Reason)
			}
		}
		// max_tokens is not stripped by any rule: it must survive intact.
		if out.MaxTokens != 512 {
			t.Errorf("rule %s/%s: max_tokens = %d, want 512 (untouched by rule)", r.Provider, r.Model, out.MaxTokens)
		}
	}
}

// TestParamStripRulesGPT5ReasoningGuard covers the GPT-5-style reasoning
// case: the reasoning param is preserved per model (never stripped), and
// a reasoning_effort above the per-model cap is clamped down to it.
func TestParamStripRulesGPT5ReasoningGuard(t *testing.T) {
	var gpt5 *ModelStripRule
	for i := range ModelStripRules {
		if ModelStripRules[i].Provider == "openai" && ModelStripRules[i].Model == "gpt-5" {
			gpt5 = &ModelStripRules[i]
		}
	}
	if gpt5 == nil {
		t.Fatal("gpt-5/openai reasoning rule missing from ModelStripRules")
	}
	if gpt5.ReasoningEffortCap == "" {
		t.Fatal("gpt-5/openai rule must clamp reasoning effort per model")
	}
	// Effort above the cap steps down to it; at or below is preserved.
	for _, c := range []struct{ in, want string }{
		{"high", "medium"}, {"xhigh", "medium"}, {"medium", "medium"}, {"low", "low"}, {"minimal", "minimal"},
	} {
		if got := clampReasoningEffort(c.in, gpt5.ReasoningEffortCap); got != c.want {
			t.Errorf("clampReasoningEffort(%q, %q) = %q, want %q", c.in, gpt5.ReasoningEffortCap, got, c.want)
		}
	}
	// End to end through the production stripping path: gpt-5 drops the
	// sampling params, keeps reasoning_effort (clamped to the cap).
	withMaxOutputLookup(t, nil)
	withStripConfig(t, FormatOpenAI, &StripConfig{})
	req := testOpenAIRequest()
	req.Model = "gpt-5"
	req.ReasoningEffort = "high"
	out, err := StripCanonical(FormatOpenAI, req)
	if err != nil {
		t.Fatalf("StripCanonical(openai, gpt-5) failed: %v", err)
	}
	if out.Temperature != nil || out.TopP != nil {
		t.Errorf("gpt-5: sampling params not stripped: %+v", out)
	}
	if out.ReasoningEffort != "medium" {
		t.Errorf("gpt-5: reasoning_effort = %q, want medium (clamped to per-model cap)", out.ReasoningEffort)
	}
	// An effort at/below the cap is preserved, never stripped.
	req = testOpenAIRequest()
	req.Model = "gpt-5"
	req.ReasoningEffort = "low"
	out, err = StripCanonical(FormatOpenAI, req)
	if err != nil {
		t.Fatalf("StripCanonical(openai, gpt-5, low) failed: %v", err)
	}
	if out.ReasoningEffort != "low" {
		t.Errorf("gpt-5: reasoning_effort = %q, want low (preserved, below cap)", out.ReasoningEffort)
	}
}

// paramValue renders a canonical param for failure messages only.
func paramValue(out wire.ChatCompletionRequest, name string) string {
	switch name {
	case "max_tokens":
		return fmt.Sprintf("%d", out.MaxTokens)
	case "temperature":
		if out.Temperature == nil {
			return "nil"
		}
		return fmt.Sprintf("%g", *out.Temperature)
	case "top_p":
		if out.TopP == nil {
			return "nil"
		}
		return fmt.Sprintf("%g", *out.TopP)
	case "stop":
		return fmt.Sprintf("%v", out.Stop)
	case "stream":
		return fmt.Sprintf("%v", out.Stream)
	case "tools":
		return fmt.Sprintf("%d", len(out.Tools))
	case "tool_choice":
		return fmt.Sprintf("%v", out.ToolChoice)
	}
	return name
}

// TestMaxOutputLookupClamp verifies the live max-output clamp: MaxOutputLookup
// is assigned in the production stripping path, so an over-limit max_tokens is
// clamped to the looked-up per-model maximum, below-limit values are untouched,
// and models without a looked-up maximum are never clamped (limits are never
// invented). gpt-5.6-luna is catalog-listed (openai's static list) and models.dev
// reports limit.output 128000 for it (fetched 2026-12-09, same snapshot the
// static model lists were taken from).
func TestMaxOutputLookupClamp(t *testing.T) {
	prev := MaxOutputLookup
	t.Cleanup(func() { MaxOutputLookup = prev })
	MaxOutputLookup = maxOutputForModel
	withStripConfig(t, FormatGemini, &StripConfig{ClampMaxOutput: true, MaxOutputField: "max_tokens"})

	over := testOpenAIRequest() // model gpt-5.6-luna -> looked-up maximum 128000
	over.Model = "gpt-5.6-luna"
	over.MaxTokens = 200000
	out, err := StripCanonical(FormatGemini, over)
	if err != nil {
		t.Fatalf("StripCanonical failed: %v", err)
	}
	if out.MaxTokens != 128000 {
		t.Errorf("max_tokens = %d, want 128000 (over-limit value clamped to looked-up maximum)", out.MaxTokens)
	}

	under := testOpenAIRequest() // below the looked-up maximum: no clamp
	under.Model = "gpt-5.6-luna"
	under.MaxTokens = 512
	out, err = StripCanonical(FormatGemini, under)
	if err != nil {
		t.Fatalf("StripCanonical failed: %v", err)
	}
	if out.MaxTokens != 512 {
		t.Errorf("max_tokens = %d, want 512 (below the looked-up maximum: no clamp)", out.MaxTokens)
	}

	unknown := testOpenAIRequest()
	unknown.Model = "no-such-model"
	unknown.MaxTokens = 50000
	out, err = StripCanonical(FormatGemini, unknown)
	if err != nil {
		t.Fatalf("StripCanonical failed: %v", err)
	}
	if out.MaxTokens != 50000 {
		t.Errorf("max_tokens = %d, want 50000 (unknown model: limit never invented)", out.MaxTokens)
	}
}

// TestMaxOutputLookupCatalogDriven proves the clamp is catalog-driven:
// gpt-5.6-luna is catalog-listed and carries a models.dev limit.output, so it
// clamps to 128000; claude-3-opus is not catalog-listed by any provider (and the
// snapshot carries no limit.output for it), so it is never clamped; an unknown
// model is never clamped either.
func TestMaxOutputLookupCatalogDriven(t *testing.T) {
	prev := MaxOutputLookup
	t.Cleanup(func() { MaxOutputLookup = prev })
	MaxOutputLookup = maxOutputForModel

	if max, ok := MaxOutputLookup("gpt-5.6-luna"); !ok || max != 128000 {
		t.Errorf("MaxOutputLookup(gpt-5.6-luna) = (%d, %v), want (128000, true) (catalog-listed model is clamped)", max, ok)
	}
	if max, ok := MaxOutputLookup("claude-3-opus"); ok {
		t.Errorf("MaxOutputLookup(claude-3-opus) = (%d, true), want ok=false (not catalog-listed: never clamped)", max)
	}
	if max, ok := MaxOutputLookup("no-such-model"); ok {
		t.Errorf("MaxOutputLookup(no-such-model) = (%d, true), want ok=false (unknown model: limit never invented)", max)
	}
}

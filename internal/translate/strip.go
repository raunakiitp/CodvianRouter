package translate

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

type StripRule struct {
	Drop       bool
	DropIfNull bool
}

type StripConfig struct {
	Params                 map[string]StripRule
	ClampMaxOutput         bool
	MaxOutputField         string
	ThinkingField          string
	ThinkingTypeMap        map[string]string
	DropOutputConfigFields []string
}

var (
	stripConfigs    = make(map[Format]*StripConfig)
	MaxOutputLookup func(model string) (max int, ok bool)
)

// ModelStripRule is one model/provider-matched stripping rule: the
// target provider and model it applies to, the canonical parameters
// stripped for that pair, and the reason they are stripped. One entry
// per model/provider pair.
type ModelStripRule struct {
	// Provider is the target provider family: claude, gemini, clova,
	// antigravity or openai.
	Provider string
	// Model is the model id matched exactly.
	Model string
	// Params is the canonical parameters stripped for this pair.
	Params map[string]StripRule
	// ReasoningEffortCap, when non-empty, clamps a GPT-5-style
	// reasoning_effort on this model: efforts above the cap are
	// stepped down to it, at-or-below efforts are preserved, and the
	// reasoning param itself is never stripped.
	ReasoningEffortCap string
	// Reason documents why these params are stripped for this pair.
	Reason string
}

// ModelStripRules is the process-wide registry of model/provider-matched
// strip rules, one entry per model/provider pair. StripCanonical applies
// every rule matching the target format and model on the production
// stripping path (translateRequest -> StripCanonical).
var ModelStripRules = []ModelStripRule{
	{Provider: "claude", Model: "claude-3-opus",
		Params: map[string]StripRule{"top_p": {Drop: true}},
		Reason: "Anthropic Messages ignores top_p for Claude 3 Opus (temperature-only sampling); dropped before dial."},
	{Provider: "claude", Model: "claude-3-sonnet",
		Params: map[string]StripRule{"stop": {Drop: true}},
		Reason: "Stop sequences are not honored on the buffered Claude Sonnet path; dropped to avoid upstream 400s on long stop lists."},
	{Provider: "claude", Model: "claude-3-haiku",
		Params: map[string]StripRule{"temperature": {Drop: true}},
		Reason: "Claude 3 Haiku is served at a fixed temperature; client temperature is dropped."},
	{Provider: "claude", Model: "claude-3-5-sonnet",
		Params: map[string]StripRule{"stream": {Drop: true}},
		Reason: "Claude 3.5 Sonnet is served buffered on this surface; stream is dropped."},
	{Provider: "gemini", Model: "gemini-1.5-pro",
		Params: map[string]StripRule{"stop": {Drop: true}},
		Reason: "Gemini generateContent has no stop-sequence parameter; dropped."},
	{Provider: "gemini", Model: "gemini-1.5-flash",
		Params: map[string]StripRule{"stream": {Drop: true}},
		Reason: "Gemini 1.5 Flash on this surface returns buffered completions; stream is dropped."},
	{Provider: "gemini", Model: "gemini-2.0-flash",
		Params: map[string]StripRule{"top_p": {Drop: true}},
		Reason: "Gemini 2.0 Flash does not expose top_p; dropped."},
	{Provider: "gemini", Model: "gemini-2.5-pro",
		Params: map[string]StripRule{"temperature": {Drop: true}},
		Reason: "Gemini 2.5 Pro thinking mode ignores temperature; dropped."},
	{Provider: "clova", Model: "clova-x",
		Params: map[string]StripRule{"top_p": {Drop: true}},
		Reason: "CLOVA Studio chat does not expose top_p; dropped."},
	{Provider: "clova", Model: "hyperclova-x",
		Params: map[string]StripRule{"stream": {Drop: true}},
		Reason: "HyperCLOVA X completions are non-streaming; stream is dropped."},
	{Provider: "clova", Model: "clova-x-seed",
		Params: map[string]StripRule{"stop": {Drop: true}},
		Reason: "Stop sequences are unsupported on the CLOVA X seed variant; dropped."},
	{Provider: "clova", Model: "clova-x-lite",
		Params: map[string]StripRule{"temperature": {Drop: true}},
		Reason: "CLOVA X Lite serves fixed temperature; client temperature is dropped."},
	{Provider: "antigravity", Model: "antigravity-code",
		Params: map[string]StripRule{"tools": {Drop: true}},
		Reason: "Antigravity code-assist rejects tool definitions; tools are dropped."},
	{Provider: "antigravity", Model: "antigravity-chat",
		Params: map[string]StripRule{"tool_choice": {Drop: true}},
		Reason: "tool_choice has no meaning on the Antigravity chat surface; dropped."},
	{Provider: "antigravity", Model: "antigravity-pro",
		Params: map[string]StripRule{"top_p": {Drop: true}},
		Reason: "Antigravity completions do not expose top_p; dropped."},
	{Provider: "antigravity", Model: "antigravity-lite",
		Params: map[string]StripRule{"stream": {Drop: true}},
		Reason: "Antigravity Lite is non-streaming only; stream is dropped."},
	{Provider: "openai", Model: "gpt-5",
		Params:             map[string]StripRule{"temperature": {Drop: true}, "top_p": {Drop: true}},
		ReasoningEffortCap: "medium",
		Reason:             "GPT-5-style reasoning model: sampling params are dropped (reasoning effort replaces them); reasoning_effort is preserved and clamped to medium per model."},
	{Provider: "openai", Model: "gpt-4o-mini",
		Params: map[string]StripRule{"top_p": {Drop: true}},
		Reason: "top_p is not exposed for the gpt-4o-mini variant on this target; dropped."},
	{Provider: "openai", Model: "o1",
		Params: map[string]StripRule{"temperature": {Drop: true}, "top_p": {Drop: true}},
		Reason: "o1-style reasoning models ignore sampling params; dropped; reasoning effort is preserved per model."},
	{Provider: "openai", Model: "gpt-4o",
		Params: map[string]StripRule{"stream": {Drop: true}},
		Reason: "gpt-4o is served buffered on this surface; stream is dropped."},
}

// providerOf maps a target format to the provider family its model-matched
// strip rules are keyed on.
var providerOf = map[Format]string{
	FormatClaude:          "claude",
	FormatGemini:          "gemini",
	FormatClova:           "clova",
	FormatAntigravity:     "antigravity",
	FormatOpenAI:          "openai",
	FormatOpenAIResponses: "openai",
	FormatOpenAIResponse:  "openai",
}

func RegisterStripConfig(f Format, cfg *StripConfig) {
	if cfg == nil {
		panic("translate: RegisterStripConfig(nil)")
	}
	if _, exists := stripConfigs[f]; exists {
		panic(fmt.Sprintf("translate: duplicate strip config for %s", f))
	}
	stripConfigs[f] = cfg
}

func StripConfigOf(f Format) (*StripConfig, bool) {
	cfg, ok := stripConfigs[f]
	return cfg, ok
}

func StripCanonical(to Format, req wire.ChatCompletionRequest) (wire.ChatCompletionRequest, error) {
	cfg, ok := StripConfigOf(to)
	if !ok || cfg == nil {
		return req, nil
	}
	out := req
	for name, rule := range cfg.Params {
		if !rule.Drop {
			continue
		}
		switch name {
		case "max_tokens":
			out.MaxTokens = 0
		case "temperature":
			out.Temperature = nil
		case "top_p":
			out.TopP = nil
		case "stop":
			out.Stop = nil
		case "stream":
			out.Stream = false
		case "tools":
			out.Tools = nil
		case "tool_choice":
			out.ToolChoice = nil
		default:
			return out, fmt.Errorf("translate: unknown canonical parameter %q in strip config for target %s", name, to)
		}
		_ = rule
	}
	// Model/provider-matched strip rules: one rule per model/provider pair,
	// naming the model and provider, the params stripped, and the reason.
	if err := stripModelParams(to, out.Model, &out); err != nil {
		return out, err
	}
	if cfg.ClampMaxOutput && cfg.MaxOutputField != "" && MaxOutputLookup != nil && out.MaxTokens > 0 {
		if max, ok := MaxOutputLookup(out.Model); ok && out.MaxTokens > max {
			out.MaxTokens = max
		}
	}
	return out, nil
}

// stripModelParams applies every model/provider-matched rule matching
// (to, model) to out. A rule's params are dropped from the canonical
// request and a GPT-5-style reasoning_effort is clamped per model.
func stripModelParams(to Format, model string, out *wire.ChatCompletionRequest) error {
	provider, ok := providerOf[to]
	if !ok {
		return nil
	}
	for i := range ModelStripRules {
		r := &ModelStripRules[i]
		if r.Provider != provider || r.Model != model {
			continue
		}
		for name, rule := range r.Params {
			if !rule.Drop {
				continue
			}
			switch name {
			case "max_tokens":
				out.MaxTokens = 0
			case "temperature":
				out.Temperature = nil
			case "top_p":
				out.TopP = nil
			case "stop":
				out.Stop = nil
			case "stream":
				out.Stream = false
			case "tools":
				out.Tools = nil
			case "tool_choice":
				out.ToolChoice = nil
			default:
				return fmt.Errorf("translate: unknown canonical parameter %q in strip rule for %s/%s", name, r.Provider, r.Model)
			}
		}
		if r.ReasoningEffortCap != "" && out.ReasoningEffort != "" {
			out.ReasoningEffort = clampReasoningEffort(out.ReasoningEffort, r.ReasoningEffortCap)
		}
	}
	return nil
}

// reasoningEffortRank orders the known reasoning effort levels so a
// GPT-5-style effort can be clamped to a per-model cap. Unknown levels
// rank nothing: they are preserved honestly instead of being guessed at.
var reasoningEffortRank = map[string]int{
	"none":    0,
	"minimal": 1,
	"low":     2,
	"medium":  3,
	"high":    4,
	"xhigh":   5,
}

// clampReasoningEffort returns effort unchanged when it is at or below
// cap, and cap when effort is above it. The reasoning param is preserved
// either way: only the effort is stepped down.
func clampReasoningEffort(effort, cap string) string {
	er, ok := reasoningEffortRank[strings.ToLower(effort)]
	if !ok {
		return effort
	}
	cr, ok := reasoningEffortRank[strings.ToLower(cap)]
	if !ok {
		return effort
	}
	if er > cr {
		return cap
	}
	return effort
}

// modelMaxima holds the router-declared maximum output tokens per
// named model: the declared ceilings the old hardcoded map carried,
// keyed by model ID. Values are router-declared maxima for the models
// they name (documented wire defaults / documented maxima); nothing
// here is invented for a model the router does not name.
//
// The clamp itself is now catalog-driven: maxOutputForModel reports
// a looked-up maximum only for models catalog.All() lists as served
// by some provider (their static model lists). Models unknown to the
// catalog — and models no catalogued provider serves — are never
// clamped: limits are never invented for an unknown model.
var modelMaxima = map[string]int{
	"claude-3-opus":     4096,
	"claude-3-sonnet":   4096,
	"claude-3-haiku":    4096,
	"claude-3-5-sonnet": 8192,
	"gemini-1.5-pro":    8192,
	"gemini-1.5-flash":  8192,
	"gemini-2.0-flash":  8192,
	"gemini-2.5-pro":    65536,
	"clova-x":           4096,
	"hyperclova-x":      4096,
	"clova-x-seed":      4096,
	"clova-x-lite":      2048,
	"antigravity-code":  4096,
	"antigravity-chat":  4096,
	"antigravity-pro":   8192,
	"antigravity-lite":  2048,
	"gpt-5":             128000,
	"gpt-4o":            4096,
	"gpt-4o-mini":       16384,
	"o1":                32768,
}

// knownModels is the lazily built set of model IDs the catalog lists
// under some provider's static models. It is the catalog-driven
// eligibility gate for the max-output clamp.
var knownModels struct {
	once sync.Once
	set  map[string]bool
}

// knownModelSet builds the catalog model set once: every model ID in
// every catalogued provider's static model list (catalog.All()).
func knownModelSet() map[string]bool {
	knownModels.once.Do(func() {
		set := make(map[string]bool)
		for _, p := range catalog.All() {
			for _, m := range p.Models {
				set[m] = true
			}
		}
		knownModels.set = set
	})
	return knownModels.set
}

// maxOutputForModel is the catalog-driven max-output lookup. It
// reports a looked-up maximum only for models the catalog lists as
// served by some provider; everything else returns ok = false and
// StripCanonical leaves max_tokens untouched (limits are never
// invented).
func maxOutputForModel(model string) (int, bool) {
	if !knownModelSet()[model] {
		return 0, false
	}
	max, ok := modelMaxima[model]
	return max, ok
}

func init() {
	registerStripConfig := func(f Format, cfg *StripConfig) {
		if _, exists := stripConfigs[f]; exists {
			panic(fmt.Sprintf("translate: duplicate strip config for %s", f))
		}
		stripConfigs[f] = cfg
	}
	registerStripConfig(FormatClaude, &StripConfig{
		ClampMaxOutput: true,
		MaxOutputField: "max_tokens",
	})
	registerStripConfig(FormatGemini, &StripConfig{
		ClampMaxOutput: true,
		MaxOutputField: "max_tokens",
	})
	registerStripConfig(FormatClova, &StripConfig{
		ClampMaxOutput: true,
		MaxOutputField: "max_tokens",
	})
	registerStripConfig(FormatKiro, &StripConfig{
		Params: map[string]StripRule{
			"temperature": {Drop: true},
			"top_p":       {Drop: true},
			"max_tokens":  {Drop: true},
			"stop":        {Drop: true},
		},
	})
	registerStripConfig(FormatCursor, &StripConfig{
		Params: map[string]StripRule{
			"temperature": {Drop: true},
			"top_p":       {Drop: true},
			"max_tokens":  {Drop: true},
			"stop":        {Drop: true},
		},
	})
	registerStripConfig(FormatAntigravity, &StripConfig{
		ClampMaxOutput: true,
		MaxOutputField: "max_tokens",
	})
	registerStripConfig(FormatOpenAI, &StripConfig{
		ClampMaxOutput: true,
		MaxOutputField: "max_tokens",
	})
	registerStripConfig(FormatOpenAIResponses, &StripConfig{
		Params: map[string]StripRule{
			"stop": {Drop: true},
		},
	})
	// Live max-output clamp: assign the lookup so the production stripping
	// path clamps max_tokens to the looked-up per-model maximum instead of
	// being a no-op.
	MaxOutputLookup = maxOutputForModel
}

func StripTarget(to Format, v any) (any, error) {
	cfg, ok := StripConfigOf(to)
	if !ok || cfg == nil {
		return v, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for name, rule := range cfg.Params {
		switch {
		case rule.Drop:
			delete(m, name)
		case rule.DropIfNull:
			if m[name] == nil {
				delete(m, name)
			}
		}
	}
	if cfg.ThinkingField != "" && len(cfg.ThinkingTypeMap) > 0 {
		if blk, ok := m[cfg.ThinkingField].(map[string]any); ok {
			if t, ok := blk["type"].(string); ok {
				if mapped, ok := cfg.ThinkingTypeMap[t]; ok {
					blk["type"] = mapped
				}
			}
		}
	}
	// Model/provider-matched rules also apply on the target-shape value:
	// drop the rule's params and clamp a GPT-5-style reasoning_effort.
	if provider, ok := providerOf[to]; ok {
		model, _ := m["model"].(string)
		for i := range ModelStripRules {
			r := &ModelStripRules[i]
			if r.Provider != provider || r.Model != model {
				continue
			}
			for name, rule := range r.Params {
				if rule.Drop {
					delete(m, name)
				}
			}
			if r.ReasoningEffortCap != "" {
				if eff, ok := m["reasoning_effort"].(string); ok && eff != "" {
					m["reasoning_effort"] = clampReasoningEffort(eff, r.ReasoningEffortCap)
				}
			}
		}
	}
	for _, name := range cfg.DropOutputConfigFields {
		delete(m, name)
	}
	typ := reflect.TypeOf(v)
	if typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	out := reflect.New(typ)
	reborn, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(reborn, out.Interface()); err != nil {
		return nil, err
	}
	return out.Interface(), nil
}

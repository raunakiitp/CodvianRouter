package translate

import (
	"encoding/json"
	"fmt"
	"reflect"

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
	if cfg.ClampMaxOutput && cfg.MaxOutputField != "" && MaxOutputLookup != nil && out.MaxTokens > 0 {
		if max, ok := MaxOutputLookup(out.Model); ok && out.MaxTokens > max {
			out.MaxTokens = max
		}
	}
	return out, nil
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

func init() {
	registerStripConfig := func(f Format, cfg *StripConfig) {
		if _, exists := stripConfigs[f]; exists {
			panic(fmt.Sprintf("translate: duplicate strip config for %s", f))
		}
		stripConfigs[f] = cfg
	}
	registerStripConfig(FormatClaude, &StripConfig{})
	registerStripConfig(FormatGemini, &StripConfig{})
	registerStripConfig(FormatClova, &StripConfig{})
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
	registerStripConfig(FormatAntigravity, &StripConfig{})
	registerStripConfig(FormatOpenAIResponses, &StripConfig{
		Params: map[string]StripRule{
			"stop": {Drop: true},
		},
	})
}

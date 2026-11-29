// Package translate — A6-D2 depth features.
//
// Schema coercion, reasoning replay across wires, deferred-tool hoisting,
// strict system hoist, XML tool-call handling, and tool-call ID
// normalization (normalizeToolCallId equivalent).
package translate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/reasoning"
	"github.com/raunakiitp/codvian-router/internal/translate/webtool"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// ========================================================================
// 1. Schema coercion
// ========================================================================

// Dialect is a target wire's JSON-schema dialect for tool parameters.
type Dialect string

const (
	DialectOpenAI    Dialect = "openai"
	DialectAnthropic Dialect = "anthropic"
	DialectGemini    Dialect = "gemini"
	DialectBedrock   Dialect = "bedrock"
	DialectCohere    Dialect = "cohere"
	DialectResponses Dialect = "responses"
)

// maxSchemaDepth caps recursion so a malformed schema cannot cause
// runaway coercion.
const maxSchemaDepth = 16

// CoerceSchema normalizes schema into a form acceptable to dialect and
// returns the normalized JSON. An empty or null schema yields the
// default object schema. It never invents constraints: constructs the
// target accepts are kept as-is, constructs it rejects are dropped.
// Coercion is idempotent and schema-preserving.
func CoerceSchema(schema json.RawMessage, dialect Dialect) (json.RawMessage, error) {
	switch dialect {
	case DialectOpenAI, DialectAnthropic, DialectGemini, DialectBedrock, DialectCohere, DialectResponses:
	default:
		return nil, fmt.Errorf("translate: unknown schema dialect %q", dialect)
	}
	var v any
	if len(schema) > 0 {
		if err := json.Unmarshal(schema, &v); err != nil {
			return nil, fmt.Errorf("translate: schema is not valid JSON: %w", err)
		}
	}
	out, err := coerceValue(v, dialect, 0)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{"type": "object"}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("translate: cannot marshal coerced schema: %w", err)
	}
	return json.RawMessage(b), nil
}

func coerceValue(v any, dialect Dialect, depth int) (any, error) {
	if depth > maxSchemaDepth {
		return map[string]any{"type": "object"}, nil
	}
	switch v := v.(type) {
	case map[string]any:
		return coerceObject(v, dialect, depth)
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			ci, err := coerceValue(item, dialect, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, ci)
		}
		return out, nil
	default:
		return v, nil
	}
}

func coerceObject(m map[string]any, dialect Dialect, depth int) (map[string]any, error) {
	out := make(map[string]any, len(m))
	for k, val := range m {
		if dialect == DialectGemini && (k == "$schema" || k == "$ref" || k == "additionalProperties") {
			continue
		}
		if dialect == DialectAnthropic && k == "$ref" {
			continue
		}
		out[k] = val
	}
	if _, hasType := out["type"]; !hasType {
		switch {
		case isObjectShape(out):
			out["type"] = "object"
		case isArrayShape(out):
			out["type"] = "array"
		}
	}
	if t, ok := out["type"]; ok {
		if arr, isArr := t.([]any); isArr && len(arr) > 0 {
			out["type"] = arr[0]
		}
	}
	if req, ok := out["required"]; ok {
		if reqList, isList := req.([]any); isList {
			clean := make([]string, 0, len(reqList))
			for _, r := range reqList {
				if s, isStr := r.(string); isStr {
					clean = append(clean, s)
				}
			}
			out["required"] = clean
		} else {
			delete(out, "required")
		}
	}
	for _, k := range []string{"properties", "items", "additionalProperties", "default"} {
		if val, ok := out[k]; ok {
			cv, err := coerceValue(val, dialect, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = cv
		}
	}
	return out, nil
}

func isObjectShape(m map[string]any) bool {
	if _, ok := m["properties"]; ok {
		return true
	}
	_, hasAdditional := m["additionalProperties"]
	_, hasItems := m["items"]
	return hasAdditional || hasItems
}

func isArrayShape(m map[string]any) bool {
	_, ok := m["items"]
	return ok
}

// ========================================================================
// 2. Reasoning replay across wires
// ========================================================================

// ReasoningReplayForFormat validates state for a hop to the target
// format's wire and returns the reasoning.Check verdict, the single
// source of truth for what survives a hop.
func ReasoningReplayForFormat(to Format, st *reasoning.State) (reasoning.Status, string, error) {
	if st == nil || st.Empty() {
		return reasoning.StatusNone, "", nil
	}
	wire := reasoning.WireOpenAI
	switch to {
	case FormatClaude:
		wire = reasoning.WireAnthropic
	case FormatGemini:
		wire = reasoning.WireGemini
	case FormatOpenAI, FormatOpenAIResponses:
		wire = reasoning.WireOpenAI
	}
	return reasoning.Check(st, wire, "")
}

// ========================================================================
// 3. Deferred-tool hoisting
// ========================================================================

// HoistDeferredTools normalizes (tools, toolChoice) so that a deferred
// tool choice still carries the tool definitions, and refuses a
// required/any choice when no tools are defined. Idempotent.
func HoistDeferredTools(tools []wire.ToolDefinition, toolChoice any) ([]wire.ToolDefinition, any, error) {
	out := tools
	if len(out) == 0 {
		out = nil
	}
	switch tc := toolChoice.(type) {
	case nil:
		if len(out) > 0 {
			return out, "auto", nil
		}
		return out, nil, nil
	case string:
		switch tc {
		case "none":
			return nil, "none", nil
		case "auto":
			return out, "auto", nil
		case "required", "any":
			if len(out) == 0 {
				return nil, nil, fmt.Errorf("translate: tool_choice %q with no tools defined", tc)
			}
			return out, tc, nil
		default:
			return out, tc, nil
		}
	case map[string]any:
		t, _ := tc["type"].(string)
		switch t {
		case "none":
			return nil, "none", nil
		case "required", "any", "tool":
			if len(out) == 0 {
				return nil, nil, fmt.Errorf("translate: tool_choice names a tool with no tools defined")
			}
			return out, tc, nil
		default:
			return out, tc, nil
		}
	default:
		return out, toolChoice, nil
	}
}

// ========================================================================
// 4. Strict system hoist
// ========================================================================

// StrictSystemHoist collects the leading system/developer messages and
// returns their joined text. It returns an error when a system/developer
// message appears after a non-system message, because hoisting it would
// reorder the conversation.
func StrictSystemHoist(messages []wire.ChatMessage) (string, error) {
	var parts []string
	seenNonSystem := false
	for i, m := range messages {
		switch m.Role {
		case "system", "developer":
			if seenNonSystem {
				return "", fmt.Errorf("translate: messages[%d] %s message appears after non-system content; system prompt must lead", i, m.Role)
			}
			text, err := messageContentText(m.Content)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		default:
			seenNonSystem = true
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// messageContentText extracts the plain text of a chat message's content.
func messageContentText(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var parts []wire.ContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("translate: message content is neither a string nor a content-part array")
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String(), nil
}

// ========================================================================
// 5. XML tool-call handling
// ========================================================================

// toolCallRe matches a <tool-call name="...">...</tool-call> or
// self-closing <tool-call name="..." arguments="{...}"/> emission.
var toolCallRe = regexp.MustCompile("(?is)<tool-call\\s+name=\"([^\"]*)\"(?:\\s+arguments=\"([^\"]*)\")?\\s*>(.*?)</tool-call>|<tool-call\\s+name=\"([^\"]*)\"\\s*/>")

func escapeAttr(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	return s
}

func escapeText(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// ========================================================================
// 6. Tool-call ID normalization (normalizeToolCallId equivalent)
// ========================================================================

// NormalizeToolCallID returns a stable provider-safe id for a tool call
// derived from its name and arguments, so the same logical call always
// gets the same id across wires.
func NormalizeToolCallID(name, args string) string {
	if name == "" {
		name = "unknown"
	}
	return "tc_" + fmt.Sprintf("%d", tcFnv1a(name+"::"+args))
}

// NormalizeToolCalls ensures every call carries an id (minting a
// deterministic fallback from name+args when missing) and that ids are
// unique across the slice.
func NormalizeToolCalls(calls []wire.ToolCall) []wire.ToolCall {
	out := make([]wire.ToolCall, 0, len(calls))
	seen := make(map[string]bool)
	for _, c := range calls {
		id := c.ID
		if id == "" {
			id = NormalizeToolCallID(c.Function.Name, c.Function.Arguments)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		c.ID = id
		out = append(out, c)
	}
	return out
}

const tcFnvOffset uint64 = 14695981039346656037
const tcFnvPrime uint64 = 1099511628211

func tcFnv1a(s string) uint64 {
	h := tcFnvOffset
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= tcFnvPrime
	}
	return h
}

// MarshalToolsXML renders tool definitions into XML for the system prompt
// of a text-only provider. Thin wrapper over the single webtool serializer.
func MarshalToolsXML(tools []wire.ToolDefinition) string {
	if len(tools) == 0 {
		return ""
	}
	return "<tools>" + webtool.SerializeTools(tools) + "</tools>"
}

// rxAttrCall matches the self-closing arguments-attribute emission.
var rxAttrCall = regexp.MustCompile("(?s)<tool-call\\s+name=\"([^\"]*)\"\\s+arguments=\"([^\"]*)\"\\s*/>")

// ParseXMLToolCalls parses <tool-call> emissions into OpenAI-shaped tool
// calls with stable normalized ids. Paired and plain self-closing forms go
// through the single webtool parser; the arguments-attribute form is matched
// here and validated identically. Invalid JSON arguments are an error.
func ParseXMLToolCalls(text string) ([]wire.ToolCall, error) {
	raw, err := webtool.ParseToolCalls(text)
	if err != nil {
		return nil, err
	}
	for _, m := range rxAttrCall.FindAllStringSubmatch(text, -1) {
		raw = append(raw, wire.ToolCall{
			Type:     "function",
			Function: wire.ToolCallFunction{Name: m[1], Arguments: m[2]},
		})
	}
	var out []wire.ToolCall
	seen := make(map[string]bool)
	for _, c := range raw {
		name := c.Function.Name
		if strings.TrimSpace(name) == "" {
			continue
		}
		args := strings.TrimSpace(c.Function.Arguments)
		if args == "" {
			args = "{}"
		}
		if !json.Valid([]byte(args)) {
			return nil, fmt.Errorf("webtool: tool-call %q arguments are not valid JSON", name)
		}
		id := NormalizeToolCallID(name, args)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, wire.ToolCall{
			ID:       id,
			Type:     "function",
			Function: wire.ToolCallFunction{Name: name, Arguments: args},
		})
	}
	return out, nil
}

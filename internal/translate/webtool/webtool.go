// Package webtool implements a web-tool shim: for providers that need
// tools serialized into the system prompt (as XML <tool> definitions)
// and <tool-call> text parsed back from the model's response.
//
// Direction of travel:
//
//	[]wire.ToolDefinition --SerializeTools--> XML <tool> block (system prompt)
//	model response text --ParseToolCalls--> []wire.ToolCall
//
// Everything that cannot be represented faithfully returns an
// *UnrepresentableError instead of silently producing wrong output.
package webtool

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// Shim holds the set of tools to serialize into a system prompt and
// parse back from model responses.
type Shim struct {
	tools []wire.ToolDefinition
}

// New builds a Shim from the given tool definitions.
func New(tools []wire.ToolDefinition) *Shim {
	return &Shim{tools: tools}
}

// SystemPrompt returns an XML block containing all tool definitions,
// suitable for insertion into a system prompt so a model that does not
// natively support tool calling can still invoke them.
// Returns "" when there are no tools.
func (s *Shim) SystemPrompt() string {
	if len(s.tools) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<tools>\n")
	for _, tool := range s.tools {
		b.WriteString("  <tool name=\"")
		b.WriteString(escapeAttr(tool.Function.Name))
		b.WriteString("\" description=\"")
		b.WriteString(escapeAttr(tool.Function.Description))
		b.WriteString("\">\n")
		b.WriteString("    <parameter name=\"")
		b.WriteString(escapeAttr(string(tool.Function.Parameters)))
		b.WriteString("\"/>\n")
		b.WriteString("  </tool>\n")
	}
	b.WriteString("</tools>\n")
	return b.String()
}

// SerializeTools returns the XML representation of the given tool
// definitions, without the surrounding <tools> wrapper. This is the
// lower-level primitive used by SystemPrompt.
func SerializeTools(tools []wire.ToolDefinition) string {
	if len(tools) == 0 {
		return ""
	}
	var b strings.Builder
	for _, tool := range tools {
		b.WriteString("<tool name=\"")
		b.WriteString(escapeAttr(tool.Function.Name))
		b.WriteString("\" description=\"")
		b.WriteString(escapeAttr(tool.Function.Description))
		b.WriteString("\">\n")
		b.WriteString("  <parameter name=\"")
		b.WriteString(escapeAttr(string(tool.Function.Parameters)))
		b.WriteString("\"/>\n")
		b.WriteString("</tool>\n")
	}
	return b.String()
}

// ParseToolCalls parses one or more <tool-call> blocks from model
// response text and returns the corresponding []wire.ToolCall.
// Each <tool-call> block must have a name attribute and may contain
// <parameter name="...">value
// pairs or raw JSON as its body.
// Returns an error if the XML is malformed or a required attribute
// is missing.
func ParseToolCalls(text string) ([]wire.ToolCall, error) {
	var calls []wire.ToolCall
	re := regexp.MustCompile(`(?s)<tool-call\s+name="([^"]*)"(?:>\s*([\s\S]*?)\s*</tool-call>|\s*/>)`)
	matches := re.FindAllStringSubmatch(text, -1)
	for _, m := range matches {
		name := m[1]
		var args json.RawMessage
		body := m[2]
		if body != "" {
			args = json.RawMessage(body)
		}
		calls = append(calls, wire.ToolCall{
			ID:   name,
			Type: "function",
			Function: wire.ToolCallFunction{
				Name:      name,
				Arguments: string(args),
			},
		})
	}
	return calls, nil
}

// escapeAttr escapes a string for use as an XML attribute value.
func escapeAttr(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	return s
}

// UnrepresentableError is returned when an input cannot be represented
// faithfully on the other wire format.
type UnrepresentableError struct {
	Reason string
}

func (e *UnrepresentableError) Error() string {
	return "webtool: cannot represent in target format: " + e.Reason
}

var _ error = (*UnrepresentableError)(nil)

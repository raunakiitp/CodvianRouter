package translate

// A6-R1 / A6-R2: depth helpers wired into the live translation path.
// Six helpers (schema coercion, reasoning replay, deferred-tool hoist,
// strict system hoist, XML tool mode, tool-id normalisation) had no
// production caller before this file. translateRequest now runs them
// on every canonical OpenAI request; translateResponse recovers a
// text-only target tool call. The XML serializer and parser used here
// are the single webtool implementation.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/reasoning"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

func depthDialectFor(to Format) (Dialect, bool) {
	switch to {
	case FormatClaude:
		return DialectAnthropic, true
	case FormatGemini, FormatAntigravity:
		return DialectGemini, true
	case FormatOpenAIResponses:
		return DialectResponses, true
	case FormatOpenAI, FormatClova, FormatKiro:
		return DialectOpenAI, true
	}
	return "", false
}

func strictSystemFormat(to Format) bool {
	switch to {
	case FormatClaude, FormatGemini, FormatAntigravity, FormatClova:
		return true
	}
	return false
}

func reasoningWireFor(to Format) (string, bool) {
	switch to {
	case FormatClaude:
		return reasoning.WireAnthropic, true
	case FormatGemini, FormatAntigravity:
		return reasoning.WireGemini, true
	case FormatOpenAI, FormatOpenAIResponses:
		return reasoning.WireOpenAI, true
	}
	return "", false
}

func textOnlyToolFormat(to Format) bool {
	return to == FormatCursor
}

func applyRequestDepth(to Format, req wire.ChatCompletionRequest) (wire.ChatCompletionRequest, error) {
	if req.ToolChoice != nil {
		tools, choice, err := HoistDeferredTools(req.Tools, req.ToolChoice)
		if err != nil {
			return req, err
		}
		req.Tools, req.ToolChoice = tools, choice
	}
	// Depth helper 2: tool-schema budget — refuse the hop with a typed
	// error when the total serialized tool-schema size exceeds the
	// per-request budget, before any schema is coerced or any provider
	// is dialled.
	if err := (SchemaBudget{MaxBytes: DefaultSchemaBudgetBytes}).Enforce(req.Tools); err != nil {
		return req, err
	}
	if d, ok := depthDialectFor(to); ok && len(req.Tools) > 0 {
		for i := range req.Tools {
			p := req.Tools[i].Function.Parameters
			if len(p) == 0 {
				continue
			}
			coerced, err := CoerceSchema(p, d)
			if err != nil {
				return req, fmt.Errorf("translate: tool %q parameters: %w", req.Tools[i].Function.Name, err)
			}
			req.Tools[i].Function.Parameters = coerced
		}
	}
	msgs, err := normalizeMessageToolCallIDs(req.Messages)
	if err != nil {
		return req, err
	}
	req.Messages = msgs
	if strictSystemFormat(to) {
		if _, err := StrictSystemHoist(req.Messages); err != nil {
			return req, err
		}
	}
	wireName, carriesReasoning := reasoningWireFor(to)
	for i := range req.Messages {
		st := req.Messages[i].Reasoning
		if st == nil || st.Empty() {
			continue
		}
		if !carriesReasoning {
			return req, fmt.Errorf("translate: messages[%d].reasoning: target wire %s has no reasoning slot; refusing the hop instead of dropping the state", i, to)
		}
		status, _, err := ReasoningReplayForFormat(to, st)
		if err != nil {
			return req, err
		}
		if status == reasoning.StatusDropped || status == reasoning.StatusUnrepresentable {
			return req, fmt.Errorf("translate: messages[%d].reasoning cannot be replayed on %s (%s/%s)", i, to, wireName, status)
		}
	}
	if textOnlyToolFormat(to) && (len(req.Tools) > 0 || hasToolTurns(req.Messages)) {
		req = foldToolsIntoPrompt(req)
	}
	return req, nil
}

func hasToolTurns(msgs []wire.ChatMessage) bool {
	for _, m := range msgs {
		if len(m.ToolCalls) > 0 || m.Role == "tool" {
			return true
		}
	}
	return false
}

func normalizeMessageToolCallIDs(msgs []wire.ChatMessage) ([]wire.ChatMessage, error) {
	out := make([]wire.ChatMessage, len(msgs))
	copy(out, msgs)
	for i := range out {
		if len(out[i].ToolCalls) > 0 {
			normalized, err := StrictToolCalls(out[i].ToolCalls)
			if err != nil {
				return out, err
			}
			out[i].ToolCalls = normalized
		}
	}
	return out, nil
}

func foldToolsIntoPrompt(req wire.ChatCompletionRequest) wire.ChatCompletionRequest {
	nameByID := make(map[string]string)
	for _, m := range req.Messages {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && tc.Function.Name != "" {
				nameByID[tc.ID] = tc.Function.Name
			}
		}
	}
	var instruction string
	if len(req.Tools) > 0 {
		instruction = MarshalToolsXML(req.Tools) + "\n\nCall a tool by replying with one or more <tool-call name=\"NAME\">JSON_ARGUMENTS</tool-call> blocks. A call is not a normal answer."
	}
	out := make([]wire.ChatMessage, 0, len(req.Messages)+1)
	if instruction != "" {
		out = append(out, wire.ChatMessage{Role: "system", Content: jsonString(instruction)})
	}
	for _, m := range req.Messages {
		switch {
		case m.Role == "tool":
			name := nameByID[m.ToolCallID]
			if name == "" {
				name = "tool"
			}
			out = append(out, wire.ChatMessage{Role: "user", Content: jsonString("Tool result from " + name + ":\n" + contentText(m.Content))})
		case len(m.ToolCalls) > 0:
			body := contentText(m.Content)
			for _, tc := range m.ToolCalls {
				args := tc.Function.Arguments
				if args == "" {
					args = "{}"
				}
				body += "\n<tool-call name=\"" + tc.Function.Name + "\">" + args + "</tool-call>"
			}
			nm := m
			nm.Role = "assistant"
			nm.ToolCalls = nil
			nm.ToolCallID = ""
			nm.Content = jsonString(body)
			out = append(out, nm)
		default:
			out = append(out, m)
		}
	}
	req.Messages = out
	req.Tools = nil
	req.ToolChoice = nil
	return req
}

func jsonString(s string) json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage("")
	}
	return json.RawMessage(b)
}

func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []wire.ContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return ""
	}
	out := ""
	for _, p := range parts {
		if p.Type == "text" && p.Text != "" {
			if out != "" {
				out += "\n"
			}
			out += p.Text
		}
	}
	return out
}
func recoverTextToolCalls(to Format, resp any) any {
	if !textOnlyToolFormat(to) {
		return resp
	}
	cr, ok := resp.(*wire.ChatCompletionResponse)
	if !ok || cr == nil || len(cr.Choices) == 0 {
		return resp
	}
	for ci := range cr.Choices {
		msg := &cr.Choices[ci].Message
		if msg.Role != "assistant" || len(msg.Content) == 0 {
			continue
		}
		text := contentText(msg.Content)
		if text == "" {
			continue
		}
		calls, err := ParseXMLToolCalls(text)
		if err != nil || len(calls) == 0 {
			continue
		}
		msg.Content = jsonString(stripXMLToolCalls(text))
		msg.ToolCalls = calls
		if cr.Choices[ci].FinishReason == "" || cr.Choices[ci].FinishReason == "stop" {
			cr.Choices[ci].FinishReason = "tool_calls"
		}
	}
	return cr
}

func stripXMLToolCalls(text string) string {
	return strings.TrimSpace(toolCallRe.ReplaceAllString(text, ""))
}

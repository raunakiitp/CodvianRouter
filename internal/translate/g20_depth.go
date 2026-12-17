// Package translate.
//
// This file adds the G20 translator depth helpers on top of the A6 depth
// layer (schema coercion, reasoning replay, deferred-tool hoist, strict
// system hoist, XML tool mode, tool-id normalisation). Each helper is a
// pure, testable translation primitive with a typed error path:
//
//  1. Claude server-side web-search bridging  (BridgeClaudeWebSearch)
//  2. Tool-schema budget                       (SchemaBudget.Enforce)
//  3. Tool-call shim/strictness                (StrictToolCalls)
//  4. Responses tool-history restore           (RestoreToolHistory)
//  5. DeepSeek web-tool prompt binding         (BindDeepSeekWebTools)
//  6. Video-part conversion to Gemini shape    (ConvertVideoPartToGemini)
//
// applyRequestDepth wires helpers 2 and 3 into the live OpenAI -> target
// translation path (tool-schema budget enforcement and strict tool-call
// normalisation, each refusing malformed requests with a typed error before
// any provider is dialled). Helper 1 (BridgeClaudeWebSearch) and helpers
// 4–6 (RestoreToolHistory, BindDeepSeekWebTools, ConvertVideoPartToGemini)
// are pure, testable primitives with no production caller; they are
// exercised only by g20_depth_test.go.
package translate

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/responses"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// ========================================================================
// 1. Claude server-side web-search bridging
// ========================================================================

// webSearchToolChoice names the Anthropic tool-choice types that ask for
// a server-side web search.
var webSearchToolChoice = map[string]bool{
	"web_search_20250305": true,
	"web_search":          true,
}

// ErrWebSearchUnavailable is returned when the server-side web-search
// call the router would make on behalf of a Claude client cannot be
// completed.
var ErrWebSearchUnavailable = errors.New("translate: claude web search unavailable")

// WebSearchCall is the server-side web-search call the router issues for
// a Claude client request that asked for web search.
type WebSearchCall struct {
	Query string
}

// WebSearchResult is one server-side search result.
type WebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// searchResultBlock renders search results as tool_result content text.
func searchResultBlock(results []WebSearchResult) string {
	var b strings.Builder
	for i, r := range results {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(r.Title)
		if r.URL != "" {
			b.WriteString(" (" + r.URL + ")")
		}
		if r.Snippet != "" {
			b.WriteString(": " + r.Snippet)
		}
	}
	return b.String()
}

// BridgeClaudeWebSearch translates a Claude client web-search request into
// a server-side web-search call and back into Claude response shape.
//
// The client request must carry a web_search tool choice and a user query.
// The search callback performs the server-side web-search call (the router
// owns the call; clients never reach a search engine directly). On success
// the response is an Anthropic-shaped assistant message containing the
// server tool_use block, the tool_result block with the search results,
// and a text answer built from the results. A search failure returns
// ErrWebSearchUnavailable and no partial response.
func BridgeClaudeWebSearch(req *wire.AnthropicRequest, doSearch func(WebSearchCall) ([]WebSearchResult, error)) (*wire.AnthropicResponse, error) {
	if req == nil {
		return nil, ErrWebSearchUnavailable
	}
	tc := req.ToolChoice
	if tc == nil || !webSearchToolChoice[tc.Type] {
		return nil, ErrWebSearchUnavailable
	}
	query := lastUserMessageText(req.Messages)
	if strings.TrimSpace(query) == "" {
		return nil, ErrWebSearchUnavailable
	}
	results, err := doSearch(WebSearchCall{Query: query})
	if err != nil {
		return nil, ErrWebSearchUnavailable
	}
	searchID := NormalizeToolCallID("web_search", query)
	input, _ := json.Marshal(map[string]string{"query": query})
	resultsJSON, _ := json.Marshal(results)
	content := []wire.AnthropicBlock{
		{Type: "tool_use", ID: searchID, Name: "web_search", Input: json.RawMessage(input)},
		{Type: "tool_result", ToolUseID: searchID, Content: string(resultsJSON)},
		{Type: "text", Text: "Search results for " + query + ":\n" + searchResultBlock(results)},
	}
	stopReason := "end_turn"
	return &wire.AnthropicResponse{
		ID:         "msg_claude_web_search_bridge",
		Type:       "message",
		Role:       "assistant",
		Content:    content,
		Model:      req.Model,
		StopReason: &stopReason,
	}, nil
}

// lastUserMessageText returns the plain text of the last user message.
func lastUserMessageText(msgs []wire.AnthropicMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "user" {
			continue
		}
		var b strings.Builder
		for _, blk := range msgs[i].Content {
			if blk.Type == "text" {
				b.WriteString(blk.Text)
			}
		}
		return b.String()
	}
	return ""
}

// ========================================================================
// 2. Tool-schema budget
// ========================================================================

// ErrSchemaBudgetExceeded is returned when the total serialized size of
// a request's tool parameter schemas exceeds the configured budget.
var ErrSchemaBudgetExceeded = errors.New("translate: tool schema budget exceeded")

// SchemaBudgetError is the typed error returned by SchemaBudget.Enforce.
type SchemaBudgetError struct {
	Budget int // configured maximum, in bytes
	Got    int // observed total, in bytes
}

func (e *SchemaBudgetError) Error() string {
	return fmt.Sprintf("translate: tool schema budget exceeded: %d bytes over the %d-byte budget", e.Got-e.Budget, e.Budget)
}

func (e *SchemaBudgetError) Unwrap() error { return ErrSchemaBudgetExceeded }

// SchemaBudget caps the total serialized size of tool parameter schemas
// in a single request. A zero MaxBytes means unlimited.
type SchemaBudget struct {
	MaxBytes int
}

// Enforce returns nil when the total size of the tools' parameter schemas
// is within budget, and a *SchemaBudgetError (wrapping
// ErrSchemaBudgetExceeded) otherwise.
func (b SchemaBudget) Enforce(tools []wire.ToolDefinition) error {
	total := 0
	for _, t := range tools {
		schema := t.Function.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		encoded, err := json.Marshal(schema)
		if err != nil {
			return fmt.Errorf("translate: tool %q schema: %w", t.Function.Name, err)
		}
		total += len(encoded)
	}
	if b.MaxBytes > 0 && total > b.MaxBytes {
		return &SchemaBudgetError{Budget: b.MaxBytes, Got: total}
	}
	return nil
}

// DefaultSchemaBudgetBytes is the per-request tool-schema budget the live
// translation path enforces (1 MB is ample for any legitimate tool set).
const DefaultSchemaBudgetBytes = 1 << 20

// ========================================================================
// 3. Tool-call shim/strictness
// ========================================================================

// ShimError is the typed error returned when a loose tool call cannot be
// normalized into a strict call.
type ShimError struct {
	Index  int    // position of the offending call in the input slice
	Reason string // why the call could not be normalized
}

func (e *ShimError) Error() string {
	return fmt.Sprintf("translate: tool call [%d] is not strict: %s", e.Index, e.Reason)
}

// StrictToolCalls normalizes loose tool calls into strict calls: every
// call gets type "function", a non-empty name, valid JSON arguments
// (empty arguments become "{}"), and a deterministic id derived from
// name+arguments when missing. Duplicate ids collapse to the first call.
// Malformed calls (empty name, non-function type, non-JSON arguments)
// are rejected with *ShimError before any provider is dialled.
func StrictToolCalls(calls []wire.ToolCall) ([]wire.ToolCall, error) {
	out := make([]wire.ToolCall, 0, len(calls))
	seen := make(map[string]bool)
	for i, c := range calls {
		if c.Type != "" && c.Type != "function" {
			return nil, &ShimError{Index: i, Reason: "type " + c.Type + " is not function"}
		}
		c.Type = "function"
		name := strings.TrimSpace(c.Function.Name)
		if name == "" {
			return nil, &ShimError{Index: i, Reason: "function.name is empty"}
		}
		args := strings.TrimSpace(c.Function.Arguments)
		if args == "" {
			args = "{}"
		}
		if !json.Valid([]byte(args)) {
			return nil, &ShimError{Index: i, Reason: "function.arguments is not valid JSON"}
		}
		c.Function.Name = name
		c.Function.Arguments = args
		if c.ID == "" {
			c.ID = NormalizeToolCallID(name, args)
		}
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	return out, nil
}

// ========================================================================
// 4. Responses tool-history restore
// ========================================================================

// ErrResponseNotFound is returned by RestoreToolHistory when no stored
// response matches previous_response_id for the caller.
type ErrResponseNotFound struct {
	ID    string
	Owner string
}

func (e *ErrResponseNotFound) Error() string {
	return fmt.Sprintf("translate: responses history: response %q not found for owner %q", e.ID, e.Owner)
}

// RestoreToolHistory restores the tool history of a stored Responses
// record so a continuation naming previous_response_id resumes with the
// earlier tool calls visible: it decodes the stored transcript and
// returns its messages (assistant tool-call turns and tool-result turns
// included) in order. The resumed request re-sends these messages, so
// earlier tool calls are seen by the next turn.
// Unknown previous_response_id returns *ErrResponseNotFound.
func RestoreToolHistory(store *responses.Store, previousID, owner string) ([]wire.ChatMessage, error) {
	if store == nil {
		return nil, &ErrResponseNotFound{ID: previousID, Owner: owner}
	}
	rec, ok := store.Get(previousID, owner)
	if !ok {
		return nil, &ErrResponseNotFound{ID: previousID, Owner: owner}
	}
	var msgs []wire.ChatMessage
	if len(rec.TranscriptJSON) > 0 {
		if err := json.Unmarshal(rec.TranscriptJSON, &msgs); err != nil {
			return nil, fmt.Errorf("translate: responses history: transcript for %q is unreadable: %w", previousID, err)
		}
	}
	return msgs, nil
}

// ========================================================================
// 5. DeepSeek web-tool prompt binding
// ========================================================================

// ErrWebToolBinding is the typed error returned when web tools cannot be
// bound into a DeepSeek prompt.
type ErrWebToolBinding struct {
	Reason string
}

func (e *ErrWebToolBinding) Error() string {
	return "translate: deepseek web tool binding: " + e.Reason
}

// BindDeepSeekWebTools binds web-tool definitions into the system prompt
// DeepSeek receives, as XML tool definitions. DeepSeek's OpenAI-wire
// surface does not execute web tools on the mock-surface executor, so the
// tools are bound into the prompt instead and parsed back from the model's
// response with the XML tool-call parser. Every tool must carry a name,
// otherwise binding is refused with *ErrWebToolBinding.
func BindDeepSeekWebTools(systemPrompt string, tools []wire.ToolDefinition) (string, error) {
	for _, t := range tools {
		if strings.TrimSpace(t.Function.Name) == "" {
			return "", &ErrWebToolBinding{Reason: "tool has no function name"}
		}
	}
	bound := strings.TrimSpace(systemPrompt)
	if len(tools) > 0 {
		bound = bound + "\n\n" + MarshalToolsXML(tools)
	}
	return bound, nil
}

// ========================================================================
// 6. Video-part conversion to Gemini video-part shape
// ========================================================================

// ConvertVideoPartToGemini converts one OpenAI content part of type
// "video" into a Gemini video part carrying base64 video data. The video
// url must be a base64 data: url; arbitrary http(s) urls and missing
// payloads are unrepresentable on the Gemini wire and return
// *wire.UnrepresentableError.
func ConvertVideoPartToGemini(p wire.ContentPart) (wire.GeminiPart, error) {
	if p.Type != "video" || p.VideoURL == nil || strings.TrimSpace(p.VideoURL.URL) == "" {
		return wire.GeminiPart{}, &wire.UnrepresentableError{Reason: "translate: video part has no video url"}
	}
	url := strings.TrimSpace(p.VideoURL.URL)
	if !strings.HasPrefix(url, "data:") {
		return wire.GeminiPart{}, &wire.UnrepresentableError{Reason: fmt.Sprintf("translate: video url %q is not a base64 data url", url)}
	}
	rest := strings.TrimPrefix(url, "data:")
	semi := strings.Index(rest, ";base64,")
	if semi < 0 {
		return wire.GeminiPart{}, &wire.UnrepresentableError{Reason: fmt.Sprintf("translate: video url %q is not a base64 data url", url)}
	}
	mimeType := rest[:semi]
	data := rest[semi+len(";base64,"):]
	if strings.TrimSpace(data) == "" {
		return wire.GeminiPart{}, &wire.UnrepresentableError{Reason: fmt.Sprintf("translate: video url %q has empty video data", url)}
	}
	return wire.GeminiPart{VideoData: &wire.GeminiVideoData{MimeType: mimeType, Data: data}}, nil
}

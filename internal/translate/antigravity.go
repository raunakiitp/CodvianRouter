package translate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// ---------------------------------------------------------------------------
// Pair: openai <-> antigravity (Google Antigravity / Cloud Code Assist).
//
// SHAPE PROVENANCE: Google Antigravity's backend is the Cloud Code
// Assist API at cloudcode-pa.googleapis.com
// (v1internal:generateContent and v1internal:streamGenerateContent?alt=sse).
// It is not publicly documented as a stable JSON contract; the shapes
// below are the protocol facts verifiable from open-source clients
// that exercise the surface (notably usamashehab/antigravity-proxy,
// whose README documents the envelope and whose source shows it
// verbatim):
//
//	{
//	  "project": "<code-assist project id>",
//	  "model": "<backend model name>",
//	  "request": { ...native Gemini generateContent body... },
//	  "requestType": "agent",
//	  "userAgent": "antigravity",
//	  "requestId": "agent-<hex>"
//	}
//
// Responses are wrapped the same way: {"response": {...Gemini
// GenerateContentResponse...}} (stream payloads tolerate a bare
// Gemini response too, as the reference client's unwrap does).
//
// Because the inner `request` IS the native Gemini shape, this pair
// REUSES the existing Gemini wire logic rather than duplicating it:
// wire.ConvertGeminiRequest builds the inner body, and
// wire.ConvertGeminiResponse / wire.TranslateGeminiStream handle the
// inner response/stream — the pair only owns the envelope.
//
// RECORDED DIVERGENCES: the surface is not officially documented;
// sampling maps through the Gemini shape (generationConfig), which is
// the documented behaviour of the inner request. Model names differ
// from the OpenAI-facing names (e.g. gemini-3.1-pro ->
// gemini-3.1-pro-low); the caller supplies the backend model name and
// this converter passes it through untouched.
// ---------------------------------------------------------------------------

// AntigravityEnvelope is the Cloud Code Assist request wrapper. The
// inner Request is a native Gemini generateContent body (built by
// wire.ConvertGeminiRequest).
type AntigravityEnvelope struct {
	Project     string              `json:"project,omitempty"`
	Model       string              `json:"model,omitempty"`
	Request     *wire.GeminiRequest `json:"request,omitempty"`
	RequestType string              `json:"requestType,omitempty"` // "agent"
	UserAgent   string              `json:"userAgent,omitempty"`   // "antigravity"
	RequestID   string              `json:"requestId,omitempty"`   // "agent-<hex>"
}

// AntigravityResponse is the Cloud Code Assist response wrapper: the
// Gemini GenerateContentResponse under "response".
type AntigravityResponse struct {
	Response *wire.GeminiResponse `json:"response,omitempty"`
}

// Antigravity request constants, verbatim from the observed surface.
const (
	AntigravityRequestType = "agent"
	AntigravityUserAgent   = "antigravity"
)

// ---------------------------------------------------------------------------
// Request conversion: OpenAI -> Antigravity envelope.
// ---------------------------------------------------------------------------

// ConvertAntigravityRequest converts an OpenAI chat-completions request
// into the Antigravity Cloud Code Assist envelope, reusing
// wire.ConvertGeminiRequest for the inner Gemini body. project is the
// Cloud Code Assist project id (discovered via v1internal:loadCodeAssist
// by the transport layer); when empty a random requestId is generated
// ("agent-<hex>"), matching the observed client behaviour.
func ConvertAntigravityRequest(req wire.ChatCompletionRequest, project string) (*AntigravityEnvelope, error) {
	if strings.TrimSpace(req.Model) == "" {
		return nil, unrep("model is empty")
	}
	inner, err := wire.ConvertGeminiRequest(req)
	if err != nil {
		return nil, err
	}
	id, err := newRequestID()
	if err != nil {
		return nil, fmt.Errorf("translate: generate requestId: %w", err)
	}
	return &AntigravityEnvelope{
		Project:     project,
		Model:       req.Model,
		Request:     inner,
		RequestType: AntigravityRequestType,
		UserAgent:   AntigravityUserAgent,
		RequestID:   id,
	}, nil
}

// newRequestID mints a requestId in the observed "agent-<hex>" form.
func newRequestID() (string, error) {
	hex, err := newUUIDv4()
	if err != nil {
		return "", err
	}
	hex = strings.ReplaceAll(hex, "-", "")
	return "agent-" + hex, nil
}

// ConvertAntigravityToOpenAIRequest translates an Antigravity-format
// client request (the Cloud Code Assist envelope) into the canonical
// OpenAI chat-completions request: the server-edge intake direction.
//
// The envelope's model is used as the OpenAI model (the caller
// supplies the backend model name). The inner Gemini generateContent
// body maps to OpenAI messages, tools, tool_choice and generation
// parameters:
//
//   - systemInstruction becomes system message(s),
//   - contents with role "user" become user messages, role "model"
//     assistant messages, role "function" tool-result messages;
//   - text parts become content, inlineData parts become image_url
//     parts, functionCall parts become tool calls (ids are minted by
//     the router because the Antigravity shape carries none),
//     functionResponse parts become tool results matched to the
//     earliest unmatched assistant call of the same name;
//   - tools (functionDeclarations) become OpenAI function tools and
//     toolConfig's functionCallingConfig becomes tool_choice
//     ("none", a named function, "required", or absent -> auto);
//   - generationConfig becomes temperature/top_p/max_tokens/stop.
//
// The Antigravity envelope carries no stream flag: streaming intake
// speaks the streamGenerateContent transport and is translated by
// TranslateAntigravityStream instead.
func ConvertAntigravityToOpenAIRequest(env *AntigravityEnvelope) (*wire.ChatCompletionRequest, error) {
	if env == nil {
		return nil, unrep("antigravity request is empty")
	}
	if strings.TrimSpace(env.Model) == "" {
		return nil, unrep("antigravity model is empty")
	}
	if env.Request == nil {
		return nil, unrep("antigravity request has no inner Gemini body")
	}
	if len(env.Request.Contents) == 0 {
		return nil, unrep("antigravity request has no contents")
	}

	out := &wire.ChatCompletionRequest{Model: env.Model}

	if env.Request.SystemInstruction != nil {
		text, err := antigravityPartsToContent(env.Request.SystemInstruction.Parts)
		if err != nil {
			return nil, err
		}
		if len(text) > 0 {
			out.Messages = append(out.Messages, wire.ChatMessage{Role: "system", Content: text})
		}
	}

	// Assistant tool-call ids the router mints so tool results can be
	// matched back to the call that asked for them (Antigravity's
	// shape carries no call ids).
	nextCallID := 0
	mintCallID := func() string {
		nextCallID++
		return fmt.Sprintf("call-antigravity-%d", nextCallID)
	}
	// pending holds unmatched assistant call ids per function name,
	// so a functionResponse can name the call it answers.
	pending := make(map[string][]string)

	for _, content := range env.Request.Contents {
		var msg wire.ChatMessage
		switch content.Role {
		case "user":
			msg.Role = "user"
		case "model":
			msg.Role = "assistant"
		case "function":
			msg.Role = "tool"
		default:
			return nil, unrep("antigravity message role %q is not representable as an OpenAI message", content.Role)
		}

		var toolCalls []wire.ToolCall
		contentParts := make([]wire.GeminiPart, 0, len(content.Parts))
		for _, p := range content.Parts {
			switch {
			case p.FunctionCall != nil:
				id := mintCallID()
				args := string(p.FunctionCall.Args)
				if args == "" {
					args = "{}"
				}
				toolCalls = append(toolCalls, wire.ToolCall{
					ID:   id,
					Type: "function",
					Function: wire.ToolCallFunction{
						Name:      p.FunctionCall.Name,
						Arguments: args,
					},
				})
				pending[p.FunctionCall.Name] = append(pending[p.FunctionCall.Name], id)
			case p.FunctionResponse != nil:
				// tool result: matched to a pending call by name
			default:
				contentParts = append(contentParts, p)
			}
		}

		cContent, err := antigravityPartsToContent(contentParts)
		if err != nil {
			return nil, err
		}
		msg.Content = cContent

		if len(toolCalls) > 0 {
			msg.ToolCalls = toolCalls
		}

		if msg.Role == "tool" {
			var responded bool
			for _, p := range content.Parts {
				if p.FunctionResponse == nil {
					continue
				}
				responded = true
				msg.Name = p.FunctionResponse.Name
				if ids := pending[p.FunctionResponse.Name]; len(ids) > 0 {
					msg.ToolCallID = ids[0]
					pending[p.FunctionResponse.Name] = ids[1:]
				}
				if len(p.FunctionResponse.Response) > 0 {
					msg.Content = p.FunctionResponse.Response
				} else {
					msg.Content = mustJSON("")
				}
			}
			if !responded {
				return nil, unrep("antigravity tool message has no function_response part")
			}
		}

		out.Messages = append(out.Messages, msg)
	}

	if env.Request.Tools != nil {
		for _, gt := range env.Request.Tools {
			for _, decl := range gt.FunctionDeclarations {
				if strings.TrimSpace(decl.Name) == "" {
					return nil, unrep("antigravity tool declaration has no name")
				}
				params := decl.Parameters
				if len(params) == 0 {
					params = json.RawMessage(`{"type":"object"}`)
				}
				out.Tools = append(out.Tools, wire.ToolDefinition{
					Type: "function",
					Function: struct {
						Name        string          `json:"name"`
						Description string          `json:"description,omitempty"`
						Parameters  json.RawMessage `json:"parameters,omitempty"`
					}{Name: decl.Name, Description: decl.Description, Parameters: params},
				})
			}
		}
	}

	if env.Request.ToolConfig != nil {
		switch env.Request.ToolConfig.FunctionCallingConfig.Mode {
		case "", "AUTO":
			// absent tool_choice means auto
		case "NONE":
			out.ToolChoice = "none"
		case "ANY":
			names := env.Request.ToolConfig.FunctionCallingConfig.AllowedFunctionNames
			switch len(names) {
			case 0:
				out.ToolChoice = "required"
			case 1:
				out.ToolChoice = map[string]any{
					"type": "function",
					"function": map[string]any{
						"name": names[0],
					},
				}
			default:
				out.ToolChoice = "required"
			}
		default:
			return nil, unrep("antigravity tool_config mode %q is not representable as tool_choice",
				env.Request.ToolConfig.FunctionCallingConfig.Mode)
		}
	}

	if env.Request.GenerationConfig != nil {
		gc := env.Request.GenerationConfig
		out.Temperature = gc.Temperature
		out.TopP = gc.TopP
		if gc.MaxOutputTokens != nil && *gc.MaxOutputTokens > 0 {
			out.MaxTokens = *gc.MaxOutputTokens
		}
		out.Stop = append([]string(nil), gc.StopSequences...)
	}
	// thinkingConfig is a router-side reasoning budget; the Antigravity
	// envelope carries none, so nothing is mapped here.

	if len(out.Messages) == 0 {
		return nil, unrep("antigravity request has no representable messages")
	}
	return out, nil
}

// antigravityPartsToContent turns Gemini parts into OpenAI content: a
// single text part becomes a plain JSON string, anything else (or
// multiple parts) becomes a marshaled []ContentPart with data: URLs
// for inline images. Parts that carry no representable content are
// skipped, so callers must filter functionCall/functionResponse parts
// first.
func antigravityPartsToContent(parts []wire.GeminiPart) (json.RawMessage, error) {
	var textParts []string
	out := make([]wire.ContentPart, 0, len(parts))
	for _, p := range parts {
		if p.Text != "" {
			textParts = append(textParts, p.Text)
			out = append(out, wire.ContentPart{Type: "text", Text: p.Text})
			continue
		}
		if p.InlineData != nil {
			out = append(out, wire.ContentPart{
				Type: "image_url",
				ImageURL: &wire.ImageURLPart{
					URL: "data:" + p.InlineData.MimeType + ";base64," + p.InlineData.Data,
				},
			})
			continue
		}
		return nil, unrep("antigravity message part is not representable as OpenAI content")
	}
	if len(out) == 0 {
		return nil, nil
	}
	if len(textParts) == 1 && len(out) == 1 {
		return mustJSON(textParts[0]), nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// ---------------------------------------------------------------------------
// Response conversion: Antigravity envelope -> OpenAI.
// ---------------------------------------------------------------------------

// ConvertAntigravityResponse unwraps the {"response": ...} envelope and
// reuses wire.ConvertGeminiResponse for the inner Gemini response.
// Responses without a "response" body return *UnrepresentableError.
func ConvertAntigravityResponse(resp *AntigravityResponse) (*wire.ChatCompletionResponse, error) {
	if resp == nil || resp.Response == nil {
		return nil, unrep("antigravity response has no inner Gemini response")
	}
	return wire.ConvertGeminiResponse(resp.Response)
}

// ConvertOpenAIResponseToAntigravity translates a canonical OpenAI
// chat-completion response back into the Antigravity envelope shape:
// the OpenAI response is converted to a Gemini GenerateContentResponse
// via wire.ConvertChatCompletionToGemini and wrapped as
// {"response": {...Gemini response...}}. This is the server-edge
// back-translation direction: the canonical response must be returned
// to the Antigravity client in Antigravity shape, not copied in OpenAI
// shape.
func ConvertOpenAIResponseToAntigravity(resp *wire.ChatCompletionResponse) (*AntigravityResponse, error) {
	if resp == nil {
		return nil, unrep("chat completion response is nil")
	}
	gemini, err := wire.ConvertChatCompletionToGemini(resp)
	if err != nil {
		return nil, err
	}
	return &AntigravityResponse{Response: gemini}, nil
}

// ---------------------------------------------------------------------------
// Error mapping: Antigravity provider error -> OpenAI client shape.
//
// The Cloud Code Assist error envelope is the Gemini one, on both
// paths: unary failures answer a Google API error body
// ({"error":{"code":429,"message":"...","status":"RESOURCE_EXHAUSTED"}})
// and stream failures arrive inside the response envelope
// ({"response":{"error":{...}}}), so the provider-side error type is
// *wire.GeminiError (the stream translator unwraps the envelope before
// the wire maps it). This pair therefore has its own MapError rather
// than passing raw provider errors to an OpenAI-shaped client: the
// mapped *OpenAIError reports the provider HTTP status, OpenAI error
// type, provider status code and message, and keeps the provider error
// accessible through errors.As / Unwrap so retryability is the
// provider's, not an invented one.
// ---------------------------------------------------------------------------

// MapAntigravityToOpenAI maps a Google Antigravity (Cloud Code Assist)
// provider error into the OpenAI client shape. It preserves the
// provider HTTP status, status name (as both the OpenAI type and the
// provider code) and message, and wraps the *wire.GeminiError so
// errors.As recovers the provider shape after translation. Errors that
// are not provider errors pass through unchanged.
func MapAntigravityToOpenAI(err error) error {
	if err == nil {
		return nil
	}
	var ge *wire.GeminiError
	if errors.As(err, &ge) {
		return &OpenAIError{
			StatusCode: ge.StatusCode,
			Type:       geminiToOpenAIType(ge.Status),
			Code:       ge.Status,
			Message:    ge.Message,
			Provider:   ge,
		}
	}
	return err
}

// ---------------------------------------------------------------------------
// Streaming: Antigravity SSE -> OpenAI chat-completion chunks.
//
// The stream endpoint (v1internal:streamGenerateContent?alt=sse) sends
// one {"response": {...}} envelope per SSE data payload (a bare Gemini
// response is tolerated, mirroring the reference client's unwrap). The
// pair unwraps the envelopes and delegates to
// wire.TranslateGeminiStream, so Gemini thought parts, tool calls,
// usage and errors translate exactly as on the native Gemini wire.
// ---------------------------------------------------------------------------

// TranslateAntigravityStream reads an Antigravity SSE stream, unwraps
// the {"response": ...} envelopes, and emits OpenAI
// chat.completion.chunk values via emit, in order. It returns the
// reassembled result when the stream ends.
func TranslateAntigravityStream(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
	pr, pw := io.Pipe()
	go func() {
		err := readSSE(r, func(ev sseEvent) error {
			data := strings.TrimSpace(ev.data)
			if data == "" || data == "[DONE]" {
				return nil
			}
			payload := data
			// Unwrap {"response": {...}}; tolerate a bare Gemini
			// payload (the reference client's unwrap does both).
			var probe struct {
				Response json.RawMessage `json:"response"`
			}
			if err := json.Unmarshal([]byte(data), &probe); err == nil && len(probe.Response) > 0 {
				payload = string(probe.Response)
			}
			_, werr := fmt.Fprintf(pw, "data: %s\n\n", payload)
			return werr
		})
		// CloseWithError(nil) makes the reader see EOF; an error
		// propagates to the inner translator.
		pw.CloseWithError(err)
	}()
	return wire.TranslateGeminiStream(pr, emit)
}

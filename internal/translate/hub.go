package translate

import (
	"fmt"
	"io"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// The translate hub: format-agnostic request/response conversion over
// the registry's registered directional pairs.
//
// Concrete value contract (what callers pass in and get back):
//
//
//	Format            Request in            Response in (provider -> client)
//	------            ----------            -------------------------------
//	openai            wire.ChatCompletionRequest    *wire.ChatCompletionResponse
//	claude            *wire.AnthropicRequest        *wire.AnthropicResponse
//	gemini            *wire.GeminiRequest           *wire.GeminiResponse
//	clova             *ClovaRequest                 *ClovaResponse
//	kiro              *KiroRequest                  *KiroAssistantResponseMessage
//	cursor            *CursorAgentCreateRequest   *CursorResultEvent
//	cursor follow-up  *CursorAgentFollowupRequest via Pair.Followup
//	antigravity       *AntigravityEnvelope          *AntigravityResponse
//	openai-responses  *ResponsesRequest             *ResponsesResponse
//
// Values are accepted in place of pointers and vice versa; the hub
// dereferences pointers automatically. Pairs without a registered
// converter (codex, openai-response, any unregistered direction) fail
// with a loud *UnrepresentableError instead of silently passing the
// request through untranslated.
//
// Direction of travel per pair: From-format request -> To-format
// request; To-format response -> From-format response. The canonical
// client format is OpenAI: for every openai<->X pair the request
// direction is openai->X and the response direction is X->openai.
// claude<->gemini is registered in both directions for both request
// and response.
//
// Streaming is per pair: every registered pair sets Pair.Stream, and
// translateStream always routes through the pair's own translator -- a
// stream never falls back to a generic wire translator, and Anthropic
// streams never go through bare wire.TranslateStream. Both hub halves
// map provider errors through the pair's own MapError (registry.go):
// translateStream so a mid-stream error event carries the client shape
// (Anthropic -> *wire.AnthropicError via wire.MapStreamError, Gemini ->
// *wire.GeminiError, CLOVA -> *ClovaError, Cursor -> *CursorError, Kiro
// -> *KiroError, Responses -> *ResponsesError, Antigravity -> the
// Gemini-shaped envelope mapped by MapAntigravityToOpenAI), and
// translateRequest so a provider error surfaced while converting the
// request reaches an OpenAI-shaped client as *OpenAIError instead of
// the bare provider type. Translation refusals (*UnrepresentableError)
// are this package's own verdict, not the provider's error, and are
// never remapped.

// translateRequest converts a request in `from` format into a request
// in `to` format using the registered pair. A provider error raised
// during conversion is mapped through the pair's MapError so the
// client sees the provider's status/code/type/message in the client
// shape -- and, for openai-shaped clients, can still recover the
// provider error with errors.As. It panics on a type mismatch between
// req and the pair's expected concrete request type (a programming
// error, not a translatable failure).
func translateRequest(from, to Format, req any) (any, error) {
	if from == to {
		return req, nil
	}
	p, ok := PairForOf(from, to)
	if !ok {
		return nil, unrep("no translation pair %s -> %s", from, to)
	}
	// Strip the canonical request per the target format's config
	// before conversion, so the converter receives only the
	// parameters the target's policy allows.
	if from == FormatOpenAI {
		canonical, err := chatRequestValue(req)
		if err != nil {
			return nil, err
		}
		dep, err := applyRequestDepth(to, canonical)
		if err != nil {
			return nil, err
		}
		canonical = dep
		stripped, err := StripCanonical(to, canonical)
		if err != nil {
			return nil, err
		}
		req = stripped
	}
	out, err := p.Request(req)
	if err != nil {
		return nil, mapRequestError(p, err)
	}
	stripped, err := StripTarget(to, out)
	if err != nil {
		return nil, mapRequestError(p, err)
	}
	return stripped, nil
}

// mapRequestError maps a request-path error through the pair MapError
// so the client sees the provider error shape instead of the bare
// provider type. A translation refusal (*UnrepresentableError) is the
// hub's own verdict, not a provider failure: it keeps its classification so
// callers still treat it as a failover signal. Non-provider errors pass
// through unchanged -- every pair mapper errors.As-checks its provider
// type and returns the error untouched otherwise.
func mapRequestError(p *Pair, err error) error {
	if err == nil || p == nil || p.MapError == nil {
		return err
	}
	if IsUnrepresentable(err) {
		return err
	}
	if mapped := p.MapError(err); mapped != nil {
		return mapped
	}
	return err
}

// chatRequestValue unwraps the canonical OpenAI request value accepted
// by every openai -> target pair.
func chatRequestValue(req any) (wire.ChatCompletionRequest, error) {
	switch r := req.(type) {
	case wire.ChatCompletionRequest:
		return r, nil
	case *wire.ChatCompletionRequest:
		if r == nil {
			return wire.ChatCompletionRequest{}, fmt.Errorf("translate: nil *wire.ChatCompletionRequest")
		}
		return *r, nil
	default:
		return wire.ChatCompletionRequest{}, fmt.Errorf("translate: request is %T, want wire.ChatCompletionRequest", req)
	}
}

// translateResponse converts a response in `to` format back into a
// response in `from` format using the registered pair. It panics on a
// type mismatch between resp and the pair's expected concrete response
// type (a programming error, not a translatable failure).
func translateResponse(from, to Format, resp any) (any, error) {
	if from == to {
		return resp, nil
	}
	p, ok := PairForOf(from, to)
	if !ok {
		return nil, unrep("no translation pair %s -> %s", from, to)
	}
	out, err := p.Response(resp)
	if err != nil {
		return nil, err
	}
	return recoverTextToolCalls(to, out), nil
}

// translateStream converts the provider's streamed response for the
// From -> To pair into canonical OpenAI chat-completion chunks emitted
// via emit, returning the reassembled StreamResult. It routes through
// the pair's own stream translator (Pair.Stream): every registered pair
// sets one, so a stream always goes through its pair's translator --
// never a generic fallback, and never bare wire.TranslateStream for
// Anthropic pairs. Stream errors are mapped through the pair's own
// MapError before being returned. Returns *UnrepresentableError when no
// pair or no stream translator is registered for the direction.
func translateStream(from, to Format, r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
	p, ok := PairForOf(from, to)
	if !ok {
		return wire.StreamResult{}, unrep("no translation pair %s -> %s", from, to)
	}
	if p.Stream == nil {
		return wire.StreamResult{}, unrep("no stream translator registered for %s -> %s", from, to)
	}
	res, err := p.Stream(r, emit)
	if err != nil && p.MapError != nil {
		if mapped := p.MapError(err); mapped != nil {
			err = mapped
		}
	}
	return res, err
}

// TranslateOpenAIToClaudeStream is the streaming half of the openai ->
// claude pair: an OpenAI-format client served by a Claude provider. The
// provider's response is the documented Anthropic SSE event stream
// (message_start / content_block_* / message_delta / message_stop /
// error), reassembled into the canonical ChatChunk stream +
// StreamResult by wire.TranslateStream; the pair owns the contract
// surface and its error mapping (translateStream applies
// MapAnthropicToOpenAI, so an Anthropic rate_limit_error stream event
// becomes a 429-class *OpenAIError the router can fail over on) rather
// than calling the generic wire.TranslateStream bare.
func TranslateOpenAIToClaudeStream(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
	return wire.TranslateStream(r, emit)
}

// TranslateOpenAIToGeminiStream is the streaming half of the openai ->
// gemini pair: an OpenAI-format client served by a Gemini provider. The
// provider's response is the documented Gemini SSE stream, reassembled
// by wire.TranslateGeminiStream; the pair's error mapping
// (translateStream applies MapGeminiToOpenAI, so RESOURCE_EXHAUSTED
// becomes a 429-class *OpenAIError) is applied by translateStream.
func TranslateOpenAIToGeminiStream(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
	return wire.TranslateGeminiStream(r, emit)
}

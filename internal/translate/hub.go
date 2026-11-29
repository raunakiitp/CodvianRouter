package translate

import (
	"fmt"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// The translate hub: format-agnostic request/response conversion over
// the registry's registered directional pairs.
//
// Concrete value contract (what callers pass in and get back):
//
//	Format            Request in            Response in (provider -> client)
//	------            ----------            -------------------------------
//	openai            wire.ChatCompletionRequest    *wire.ChatCompletionResponse
//	claude            *wire.AnthropicRequest        *wire.AnthropicResponse
//	gemini            *wire.GeminiRequest           *wire.GeminiResponse
//	clova             *ClovaRequest                 *ClovaResponse
//	kiro              *KiroRequest                  *KiroAssistantResponseMessage
//	cursor            *CursorAgentCreateRequest   *CursorResultEvent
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

// translateRequest converts a request in `from` format into a request
// in `to` format using the registered pair. Before conversion the
// target format's strip config is applied to the canonical OpenAI
// request (drop / dropIfNull / clamp-to-model-max-output), and after
// conversion it is applied to the target-format value (target-field
// drops, dropIfNull cleanup, thinking-type mapping,
// drop-output-config-fields). Param stripping is config-driven per
// target format: no converter makes ad-hoc keep/drop/pass-through
// decisions. It panics on a type mismatch between req and the pair's
// expected concrete request type (a programming error, not a
// translatable failure).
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
		stripped, err := StripCanonical(to, canonical)
		if err != nil {
			return nil, err
		}
		req = stripped
	}
	out, err := p.Request(req)
	if err != nil {
		return nil, err
	}
	return StripTarget(to, out)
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
	return p.Response(resp)
}

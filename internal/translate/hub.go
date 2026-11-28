package translate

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
// in `to` format using the registered pair. It panics on a type
// mismatch between req and the pair's expected concrete request type
// (a programming error, not a translatable failure).
func translateRequest(from, to Format, req any) (any, error) {
	if from == to {
		return req, nil
	}
	p, ok := PairForOf(from, to)
	if !ok {
		return nil, unrep("no translation pair %s -> %s", from, to)
	}
	return p.Request(req)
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

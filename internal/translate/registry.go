package translate

import (
	"fmt"
	"io"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// ---------------------------------------------------------------------------
// Format registry: the named wire formats the hub can translate between.
// ---------------------------------------------------------------------------

// Format is a registered wire format name.
type Format string

const (
	// FormatOpenAI is the gateway's canonical chat-completions shape.
	FormatOpenAI Format = "openai"
	// FormatOpenAIResponses is OpenAI's Responses API surface.
	FormatOpenAIResponses Format = "openai-responses"
	// FormatOpenAIResponse is a registered format with no translator
	// pairs yet (reserved for the single-response variant of the
	// Responses surface).
	FormatOpenAIResponse Format = "openai-response"
	// FormatClaude is the Anthropic Messages wire shape.
	FormatClaude Format = "claude"
	// FormatGemini is the Gemini generateContent wire shape.
	FormatGemini Format = "gemini"
	// FormatClova is Naver CLOVA Studio's chat-completions shape.
	FormatClova Format = "clova"
	// FormatCodex is registered as a format only: no translator file
	// exists for it in this router or in the other router, so it is
	// patterns-only and needsTranslation reports false for every
	// pair involving it.
	FormatCodex Format = "codex"
	// FormatAntigravity is Google Antigravity / Cloud Code Assist.
	FormatAntigravity Format = "antigravity"
	// FormatKiro is AWS Kiro / CodeWhisperer generateAssistantResponse.
	FormatKiro Format = "kiro"
	// FormatCursor is Cursor's Cloud Agents API shape.
	FormatCursor Format = "cursor"
)

// AllFormats is every registered format, in a stable order.
var AllFormats = []Format{
	FormatOpenAI,
	FormatOpenAIResponses,
	FormatOpenAIResponse,
	FormatClaude,
	FormatGemini,
	FormatClova,
	FormatCodex,
	FormatAntigravity,
	FormatKiro,
	FormatCursor,
}

// FormatInfo describes one registered format.
type FormatInfo struct {
	Name Format
	// Supported is true when a translator exists for this format.
	Supported bool
	// SupportsThread is true when the format can carry an explicit
	// conversation thread ID (X-Codvian-Thread). No format supports
	// threads at this baseline; formats opt in as thread support lands.
	SupportsThread bool
	// Reason records why a format is not (yet) supported; empty when
	// Supported is true.
	Reason string
}

// ---------------------------------------------------------------------------
// Pair: one directional conversion From -> To.
//
// Request conversion turns a From-format request into a To-format
// request (client format -> provider format); response conversion
// turns a To-format response back into a From-format response
// (provider format -> client format).
// ---------------------------------------------------------------------------

// Pair is one registered directional conversion.
type Pair struct {
	From, To Format
	// Request converts a From-format request into a To-format request.
	Request func(any) (any, error)
	// Followup converts a follow-up request in the From format into a
	// To-format follow-up request: the continuation of a conversation the
	// provider already holds server-side (e.g. a Cursor create request's
	// follow-up turn). Nil means follow-up conversion is not supported on
	// this pair; callers must check before invoking it.
	Followup func(any) (any, error)
	// Response converts a To-format response back into a From-format
	// response.
	Response func(any) (any, error)

	// MapError maps an error from the To-format (provider) side into the
	// From-format (client) error shape, preserving the provider error
	// shape (HTTP status, code/type, message) in the mapped error. Nil
	// means the error passes through unchanged.
	MapError func(error) error
	// Stream translates the provider's streamed response for this pair
	// (To format -> the canonical chat-completion chunks), emitting
	// ChatChunk values via emit and returning the reassembled
	// StreamResult. Stream errors are raw provider errors; translateStream
	// maps them through this pair's own MapError, so every pair maps its
	// provider's stream errors into the client error shape and a stream
	// never falls back to a generic translator.
	Stream func(io.Reader, func(wire.ChatChunk) error) (wire.StreamResult, error)
}

// Registry knows the formats and the directional conversion pairs.
type Registry struct {
	formats map[Format]*FormatInfo
	pairs   map[[2]Format]*Pair
}

// NewRegistry builds an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		formats: make(map[Format]*FormatInfo),
		pairs:   make(map[[2]Format]*Pair),
	}
}

// RegisterFormat records a format. Registering the same name twice
// replaces the earlier info.
func (r *Registry) RegisterFormat(info *FormatInfo) {
	if info == nil {
		panic("translate: RegisterFormat(nil)")
	}
	r.formats[info.Name] = info
}

// RegisterPair records one directional pair. Panics on duplicate
// (From, To) so a silent second registration can't shadow the first.
func (r *Registry) RegisterPair(p *Pair) {
	if p == nil {
		panic("translate: RegisterPair(nil)")
	}
	key := [2]Format{p.From, p.To}
	if _, exists := r.pairs[key]; exists {
		panic(fmt.Sprintf("translate: duplicate pair %s -> %s", p.From, p.To))
	}
	r.pairs[key] = p
}

// FormatInfo returns the registered info for a format, or nil, false.
func (r *Registry) FormatInfo(name Format) (*FormatInfo, bool) {
	info, ok := r.formats[name]
	return info, ok
}

// PairFor returns the registered pair for From -> To, or nil, false.
func (r *Registry) PairFor(from, to Format) (*Pair, bool) {
	p, ok := r.pairs[[2]Format{from, to}]
	return p, ok
}

// defaultRegistry is the process-wide registry populated by register().
var defaultRegistry = NewRegistry()

// RegisterFormat registers on the default registry (used by tests that
// build isolated registries via NewRegistry).
func RegisterFormat(info *FormatInfo) { defaultRegistry.RegisterFormat(info) }

// RegisterPair registers on the default registry.
func RegisterPair(p *Pair) { defaultRegistry.RegisterPair(p) }

// FormatInfoOf returns the default registry's info for a format.
func FormatInfoOf(name Format) (*FormatInfo, bool) { return defaultRegistry.FormatInfo(name) }

// PairForOf returns the default registry's pair for From -> To.
func PairForOf(from, to Format) (*Pair, bool) { return defaultRegistry.PairFor(from, to) }

// NeedsTranslation reports whether a From -> To translation exists:
// both formats must be registered and supported, distinct, and a
// request+response pair must be registered for the direction.
func NeedsTranslation(from, to Format) bool {
	if from == to {
		return false
	}
	fi, ok := FormatInfoOf(from)
	if !ok || !fi.Supported {
		return false
	}
	ti, ok := FormatInfoOf(to)
	if !ok || !ti.Supported {
		return false
	}
	_, ok = PairForOf(from, to)
	return ok
}

// ---------------------------------------------------------------------------
// Registration of the A6.1 pair set.
//
// Direction of travel per pair: From-format request -> To-format
// request, To-format response -> From-format response. The canonical
// client format is OpenAI, so openai->X is the request direction and
// X->openai the response direction for every openai<->X pair; the
// claude<->gemini pair is registered in both request directions
// (both wire converters exist) plus both response directions.
//
// Conversions the wire package already owns are reused directly;
// conversions this package owns live in their pair files.
// ---------------------------------------------------------------------------

func init() {
	// Formats.
	for _, info := range []*FormatInfo{
		{Name: FormatOpenAI, Supported: true},
		{Name: FormatOpenAIResponses, Supported: true},
		{Name: FormatOpenAIResponse, Supported: false, Reason: "format registered; no translator exists yet"},
		{Name: FormatClaude, Supported: true},
		{Name: FormatGemini, Supported: true},
		{Name: FormatClova, Supported: true},
		{Name: FormatCodex, Supported: false, Reason: "patterns-only: no translator file exists for codex in this router or in the other router"},
		{Name: FormatAntigravity, Supported: true},
		{Name: FormatKiro, Supported: true},
		{Name: FormatCursor, Supported: true},
	} {
		RegisterFormat(info)
	}

	// Pairs: openai <-> claude (request + response, both owned by
	// the native Anthropic wire).
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatClaude,
		Request:  func(req any) (any, error) { return wire.ConvertRequest(mustChatRequest(req)) },
		Response: func(resp any) (any, error) { return wire.ConvertResponse(mustAnthropicResponsePtr(resp)) },
		MapError: MapAnthropicToOpenAI,
		Stream:   TranslateOpenAIToClaudeStream,
	})

	// Pairs: openai <-> gemini (both owned by the native Gemini wire).
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatGemini,
		Request:  func(req any) (any, error) { return wire.ConvertGeminiRequest(mustChatRequest(req)) },
		Response: func(resp any) (any, error) { return wire.ConvertGeminiResponse(mustGeminiResponsePtr(resp)) },
		MapError: MapGeminiToOpenAI,
		Stream:   TranslateOpenAIToGeminiStream,
	})

	// Pairs: claude <-> gemini (owned by this package; both request
	// directions exist, both response directions added below).
	RegisterPair(&Pair{
		From: FormatClaude, To: FormatGemini,
		Request:  func(req any) (any, error) { return ConvertClaudeRequestToGemini(mustAnthropicRequestPtr(req)) },
		Response: func(resp any) (any, error) { return geminiResponseToAnthropicResponse(mustGeminiResponsePtr(resp)) },
		MapError: MapGeminiToAnthropic,
		Stream:   TranslateClaudeToGeminiStream,
	})
	RegisterPair(&Pair{
		From: FormatGemini, To: FormatClaude,
		Request:  func(req any) (any, error) { return ConvertGeminiRequestToClaude(mustGeminiRequestPtr(req)) },
		Response: func(resp any) (any, error) { return anthropicResponseToGeminiResponse(mustAnthropicResponsePtr(resp)) },
		MapError: MapAnthropicToGemini,
		Stream:   TranslateGeminiToClaudeStream,
	})

	// Pairs: openai <-> clova / kiro / cursor / antigravity /
	// openai-responses (request openai->provider, response
	// provider->openai; converters live in their pair files).
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatClova,
		Request:  func(req any) (any, error) { return ConvertClovaRequest(mustChatRequest(req)) },
		Response: func(resp any) (any, error) { return ConvertClovaResponse(mustClovaResponsePtr(resp)) },
		MapError: MapClovaToOpenAI,
		Stream: func(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
			return TranslateClovaStream(r, "", emit)
		},
	})
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatKiro,
		Request:  func(req any) (any, error) { return ConvertKiroRequest(mustChatRequest(req), "") },
		Response: func(resp any) (any, error) { return ConvertKiroResponse(mustKiroResponseMsg(resp), "") },
		MapError: MapKiroToOpenAI,
		Stream: func(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
			return TranslateKiroStream(r, "", emit)
		},
	})
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatCursor,
		Request:  func(req any) (any, error) { return ConvertCursorCreateRequest(mustChatRequest(req)) },
		Followup: func(req any) (any, error) { return ConvertCursorFollowupRequest(mustChatRequest(req)) },
		Response: func(resp any) (any, error) { return ConvertCursorRunResult(mustCursorResultEvent(resp), "") },
		MapError: MapCursorToOpenAI,
		Stream: func(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
			return TranslateCursorStream(r, "", emit)
		},
	})
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatAntigravity,
		Request:  func(req any) (any, error) { return ConvertAntigravityRequest(mustChatRequest(req), "") },
		Response: func(resp any) (any, error) { return ConvertAntigravityResponse(mustAntigravityResponsePtr(resp)) },
		MapError: MapAntigravityToOpenAI,
		Stream:   TranslateAntigravityStream,
	})
	RegisterPair(&Pair{
		From: FormatOpenAI, To: FormatOpenAIResponses,
		Request:  func(req any) (any, error) { return ConvertResponsesRequest(mustChatRequest(req)) },
		Response: func(resp any) (any, error) { return ConvertResponsesResponse(mustResponsesResponsePtr(resp)) },
		MapError: MapResponsesToOpenAI,
		Stream: func(r io.Reader, emit func(wire.ChatChunk) error) (wire.StreamResult, error) {
			return TranslateResponsesStream(r, emit)
		},
	})
}

// ---------------------------------------------------------------------------
// Concrete value adapters: the hub works in `any`, each pair's converter
// works in its concrete wire type. These adapt between the two, accepting
// both values and pointers so callers are never forced into one shape.
// ---------------------------------------------------------------------------

func mustChatRequest(req any) wire.ChatCompletionRequest {
	switch r := req.(type) {
	case wire.ChatCompletionRequest:
		return r
	case *wire.ChatCompletionRequest:
		if r == nil {
			panic("translate: nil *wire.ChatCompletionRequest")
		}
		return *r
	default:
		panic(fmt.Sprintf("translate: request is %T, want wire.ChatCompletionRequest", req))
	}
}

func mustAnthropicRequestPtr(req any) *wire.AnthropicRequest {
	switch r := req.(type) {
	case *wire.AnthropicRequest:
		if r == nil {
			panic("translate: nil *wire.AnthropicRequest")
		}
		return r
	case wire.AnthropicRequest:
		return &r
	default:
		panic(fmt.Sprintf("translate: request is %T, want *wire.AnthropicRequest", req))
	}
}

func mustGeminiRequestPtr(req any) *wire.GeminiRequest {
	switch r := req.(type) {
	case *wire.GeminiRequest:
		if r == nil {
			panic("translate: nil *wire.GeminiRequest")
		}
		return r
	case wire.GeminiRequest:
		return &r
	default:
		panic(fmt.Sprintf("translate: request is %T, want *wire.GeminiRequest", req))
	}
}

func mustClovaResponsePtr(resp any) *ClovaResponse {
	switch r := resp.(type) {
	case *ClovaResponse:
		if r == nil {
			panic("translate: nil *ClovaResponse")
		}
		return r
	case ClovaResponse:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *ClovaResponse", resp))
	}
}

func mustAnthropicResponsePtr(resp any) *wire.AnthropicResponse {
	switch r := resp.(type) {
	case *wire.AnthropicResponse:
		if r == nil {
			panic("translate: nil *wire.AnthropicResponse")
		}
		return r
	case wire.AnthropicResponse:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *wire.AnthropicResponse", resp))
	}
}

func mustGeminiResponsePtr(resp any) *wire.GeminiResponse {
	switch r := resp.(type) {
	case *wire.GeminiResponse:
		if r == nil {
			panic("translate: nil *wire.GeminiResponse")
		}
		return r
	case wire.GeminiResponse:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *wire.GeminiResponse", resp))
	}
}

func mustKiroResponseMsg(resp any) *KiroAssistantResponseMessage {
	switch r := resp.(type) {
	case *KiroAssistantResponseMessage:
		if r == nil {
			panic("translate: nil *KiroAssistantResponseMessage")
		}
		return r
	case KiroAssistantResponseMessage:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *KiroAssistantResponseMessage", resp))
	}
}

func mustCursorResultEvent(resp any) *CursorResultEvent {
	switch r := resp.(type) {
	case *CursorResultEvent:
		if r == nil {
			panic("translate: nil *CursorResultEvent")
		}
		return r
	case CursorResultEvent:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *CursorResultEvent", resp))
	}
}

func mustAntigravityResponsePtr(resp any) *AntigravityResponse {
	switch r := resp.(type) {
	case *AntigravityResponse:
		if r == nil {
			panic("translate: nil *AntigravityResponse")
		}
		return r
	case AntigravityResponse:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *AntigravityResponse", resp))
	}
}

func mustResponsesResponsePtr(resp any) *ResponsesResponse {
	switch r := resp.(type) {
	case *ResponsesResponse:
		if r == nil {
			panic("translate: nil *ResponsesResponse")
		}
		return r
	case ResponsesResponse:
		return &r
	default:
		panic(fmt.Sprintf("translate: response is %T, want *ResponsesResponse", resp))
	}
}

// MapError maps err from the To-format (provider) error shape into the
// From-format (client) error shape using the registered pair's MapError,
// when one is declared. Pairs without a MapError and unknown pairs
// return err unchanged; a nil error stays nil. Mapping never replaces
// the provider's shape: mapped openai-shaped errors wrap the original
// provider error, so errors.As recovers it after translation.
func MapError(from, to Format, err error) error {
	if err == nil {
		return nil
	}
	p, ok := PairForOf(from, to)
	if !ok || p == nil || p.MapError == nil {
		return err
	}
	return p.MapError(err)
}

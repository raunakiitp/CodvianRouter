package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/translate"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// registerAntigravityIntakeRoutes mounts the Antigravity client intake
// edge: Antigravity-format requests are translated to the canonical
// OpenAI chat-completions shape at the server edge and served through
// the same engine (failover, budgets, guardrails, ledger) as an
// OpenAI client.
//
// Two routes are registered, mirroring the Gemini native surface's
// method dispatch (:generateContent / :streamGenerateContent):
//
//	POST /v1/antigravity/chat/completions           — non-streaming (generateContent)
//	POST /v1/antigravity/chat/completions:streamGenerateContent — streaming
func (s *Server) registerAntigravityIntakeRoutes(mux *http.ServeMux) {
	s.register(mux, "POST", "/v1/antigravity/chat/completions", s.handleAntigravityIntake)
	s.register(mux, "POST", "/v1/antigravity/chat/completions:streamGenerateContent", s.handleAntigravityIntakeStream)
}

// handleAntigravityIntake accepts an Antigravity Cloud Code Assist
// envelope, translates it to the canonical OpenAI chat-completions
// request, serves that request through the canonical chat path, and
// translates the canonical OpenAI response back into Antigravity shape
// before writing it to the client. The response is returned in
// Antigravity envelope form ({'response': {...Gemini...}}), not copied
// in OpenAI shape.
//
// Errors are returned in the OpenAI client error shape
// (translate.MapAntigravityToOpenAI via the pair's error mapping).
func (s *Server) handleAntigravityIntake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var env translate.AntigravityEnvelope
	if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	canonical, err := translate.ConvertAntigravityToOpenAIRequest(&env)
	if err != nil {
		s.writeAntigravityIntakeError(w, err)
		return
	}
	body, err := json.Marshal(canonical)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	inner := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
	inner.Header = r.Header.Clone()
	inner = inner.WithContext(r.Context())
	rec := httptest.NewRecorder()
	s.handleChatCompletions(rec, inner)
	// A canonical refusal (402 budget, 429 throttle, 502 upstream,
	// guardrail 403) is forwarded honestly: same status, same error
	// body, written exactly once. Back-translating an error body as
	// if it were a completion produced a bogus empty "no choices"
	// response under a second WriteHeader.
	if rec.Code != http.StatusOK {
		for k, vv := range rec.Header() {
			if strings.EqualFold(k, "Content-Length") {
				continue
			}
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
		return
	}
	// Back-translate the canonical OpenAI response into Antigravity
	// shape before writing to the client. No header has been written
	// yet, so a translation failure can still answer with one honest
	// 500.
	var openAIResp wire.ChatCompletionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &openAIResp); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	antigravityResp, err := translate.ConvertOpenAIResponseToAntigravity(&openAIResp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := json.Marshal(antigravityResp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// writeAntigravityIntakeError writes a translation failure in the
// OpenAI client error shape, preserving the Antigravity (Gemini-shaped)
// provider error through errors.As.
func (s *Server) writeAntigravityIntakeError(w http.ResponseWriter, err error) {
	merr := translate.MapError(translate.FormatAntigravity, translate.FormatOpenAI, err)
	status := http.StatusBadRequest
	oeType := "invalid_request_error"
	code := ""
	msg := merr.Error()
	if oe, ok := merr.(*translate.OpenAIError); ok {
		status = oe.StatusCode
		if status == 0 {
			status = http.StatusBadRequest
		}
		oeType = oe.Type
		code = oe.Code
		msg = oe.Message
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"message": msg, "type": oeType, "code": code},
	})
}

// handleAntigravityIntakeStream serves a streaming Antigravity intake
// request (the :streamGenerateContent variant). It translates the
// Antigravity envelope to a canonical OpenAI streaming request, serves
// it through the canonical chat path (handleChatCompletions →
// handleChatStream) which applies every existing gate (guardrails,
// budgets, traffic, throttle, sessions, readiness), and intercepts the
// OpenAI SSE output through a custom ResponseWriter that translates
// each event into Antigravity SSE envelope form
// ({'response': {...Gemini delta...}}) and writes it through the real
// ResponseWriter with per-event flush — never through an
// httptest.NewRecorder, which would buffer the whole SSE.
//
// The first SSE event is flushed before the handler returns, so a
// client that waits for the first event can drive an upstream engine
// that only continues once the client has observed it.
func (s *Server) handleAntigravityIntakeStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var env translate.AntigravityEnvelope
	if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	canonical, err := translate.ConvertAntigravityToOpenAIRequest(&env)
	if err != nil {
		s.writeAntigravityIntakeError(w, err)
		return
	}
	canonical.Stream = true

	body, err := json.Marshal(canonical)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	inner := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
	inner.Header = r.Header.Clone()
	inner = inner.WithContext(r.Context())

	// Wrap the real ResponseWriter so handleChatCompletions →
	// handleChatStream writes OpenAI SSE to us, and we translate each
	// event to Antigravity SSE and forward to the real writer with
	// per-event flush.
	// Honest degradation: a non-Flusher ResponseWriter (e.g. an
	// httptest recorder) must not take the handler down with a
	// failed type assertion. Per-event flush is a best-effort
	// optimisation; without it events still arrive, just buffered.
	var flusher http.Flusher
	if f, ok := w.(http.Flusher); ok {
		flusher = f
	}
	aw := &antigravityStreamWriter{
		ResponseWriter: w,
		flusher:        flusher,
	}
	s.handleChatCompletions(aw, inner)
	aw.flushPassthrough()
}

// antigravityStreamWriter intercepts OpenAI SSE events written by
// handleChatStream, translates each to Antigravity SSE envelope form,
// and forwards them to the real ResponseWriter with per-event flush.
type antigravityStreamWriter struct {
	http.ResponseWriter
	flusher http.Flusher
	// pending holds the incomplete tail of an SSE event: a Write can
	// split "data: {...}\n\n" anywhere, so an event whose terminating
	// blank line has not arrived yet stays buffered here and is
	// completed by the next Write. Without it a split event is
	// silently dropped.
	pending string
	// wroteHeader is true once a status has reached the real writer;
	// a second WriteHeader is a no-op (net/http semantics).
	wroteHeader bool
	// passthrough is true when the canonical status was not 200. The
	// status and body are then forwarded unchanged: a 402 budget
	// refusal must stay a 402 with its own error body, never be
	// rewritten to 200 + SSE.
	passthrough bool
	// passthroughBuf holds a refusal body that has not yet formed a
	// complete JSON value (a Write can split it at any byte). It is
	// re-encoded and forwarded once complete, or by flushPassthrough
	// when the canonical handler returns.
	passthroughBuf []byte
	// passthroughDropped is true once an oversized non-JSON refusal
	// body has been replaced with the generic error: later writes
	// are consumed and dropped rather than buffered without bound.
	passthroughDropped bool
}

// Header delegates to the real ResponseWriter so handleChatStream can
// set Content-Type etc. before WriteHeader is called.
func (aw *antigravityStreamWriter) Header() http.Header {
	return aw.ResponseWriter.Header()
}

// Unwrap exposes the embedded ResponseWriter so http.ResponseController
// and middleware can reach the real writer's Flush/SetWriteDeadline.
func (aw *antigravityStreamWriter) Unwrap() http.ResponseWriter {
	return aw.ResponseWriter
}

// WriteHeader forwards the canonical status honestly. A 200 gets the
// SSE preamble; any other status is a pre-stream refusal (budget,
// guardrail, upstream error) and passes through unchanged, with its own
// body and without SSE headers.
func (aw *antigravityStreamWriter) WriteHeader(code int) {
	if aw.wroteHeader {
		return
	}
	aw.wroteHeader = true
	if code != http.StatusOK {
		aw.passthrough = true
		h := aw.ResponseWriter.Header()
		// The refusal body is re-encoded JSON (see Write): pin the
		// type and forbid sniffing so no browser can reinterpret it
		// as HTML, and drop any Content-Length the canonical path
		// computed for the pre-encoding bytes.
		if h.Get("Content-Type") == "" {
			h.Set("Content-Type", "application/json")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Del("Content-Length")
		aw.ResponseWriter.WriteHeader(code)
		return
	}
	aw.writeSSEHeaders()
	aw.ResponseWriter.WriteHeader(http.StatusOK)
}

// writeSSEHeaders sets the streaming headers on the real writer.
func (aw *antigravityStreamWriter) writeSSEHeaders() {
	h := aw.ResponseWriter.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
}

// Write intercepts body writes from handleChatStream. OpenAI SSE
// events arrive as "data: {...}\n\n" writes that may be split across
// any byte boundary; only complete events are translated, the trailing
// fragment is kept in pending for the next call.
func (aw *antigravityStreamWriter) Write(p []byte) (int, error) {
	// A refused stream forwards its canonical error body, not SSE.
	// The body is never reflected byte-for-byte: it is buffered
	// until it forms a complete JSON value and then re-encoded
	// (reencodeJSON HTML-escapes <, > and & inside strings), so a
	// message carrying markup reaches the client as inert JSON
	// text under an application/json + nosniff header, never as
	// sniffable HTML. The JSON value itself is unchanged.
	if aw.passthrough {
		if aw.passthroughDropped {
			return len(p), nil
		}
		aw.passthroughBuf = append(aw.passthroughBuf, p...)
		if len(aw.passthroughBuf) > 1<<20 {
			// No canonical refusal body approaches 1 MiB; an
			// oversized body is not a shape this gateway produces,
			// so answer the generic error instead of buffering
			// without bound. The status already forwarded stands.
			aw.passthroughBuf = nil
			aw.passthroughDropped = true
			if _, err := aw.ResponseWriter.Write(genericGatewayErrorJSON); err != nil {
				return 0, err
			}
			return len(p), nil
		}
		trimmed := bytes.TrimSpace(aw.passthroughBuf)
		if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed) {
			body := reencodeJSON(trimmed)
			if bytes.HasSuffix(aw.passthroughBuf, []byte("\n")) {
				body = append(body, '\n')
			}
			aw.passthroughBuf = nil
			if _, err := aw.ResponseWriter.Write(body); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	}
	if !aw.wroteHeader {
		aw.WriteHeader(http.StatusOK)
	}
	aw.pending += string(p)
	for {
		idx := strings.Index(aw.pending, "\n\n")
		if idx < 0 {
			break
		}
		event := aw.pending[:idx]
		aw.pending = aw.pending[idx+2:]
		if err := aw.emit(event); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// emit translates one complete SSE event (without its terminating blank
// line) into an Antigravity envelope and writes it through with a flush.
// Non-data events (comments, [DONE]) emit nothing. Terminal error
// frames — an `event: error` event, or a data payload carrying an
// error object (guardrail refusal, mid-stream upstream failure) — are
// forwarded as an honest SSE error event, never silently dropped: a
// client whose stream was cut must see why, not a clean-looking end.
func (aw *antigravityStreamWriter) emit(event string) error {
	eventType, data := parseSSEEvent(event)
	if eventType == "error" {
		return aw.emitErrorFrame(data)
	}
	if data == "" || data == "[DONE]" {
		return nil
	}
	if isStreamErrorPayload(data) {
		return aw.emitErrorFrame(data)
	}
	var chunk wire.ChatChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		return nil
	}
	env := aw.translateChunk(chunk)
	if env == nil {
		return nil
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	if _, err := aw.ResponseWriter.Write([]byte("data: " + string(raw) + "\n\n")); err != nil {
		return err
	}
	if aw.flusher != nil {
		aw.flusher.Flush()
	}
	return nil
}

// parseSSEEvent splits one SSE event block into its event type and its
// joined data payload. Comment lines and unknown fields are ignored.
func parseSSEEvent(event string) (eventType, data string) {
	var dataLines []string
	for _, line := range strings.Split(event, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "event:"):
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	return eventType, strings.Join(dataLines, "\n")
}

// isStreamErrorPayload reports whether a canonical data payload is a
// terminal error frame rather than a completion chunk: either the
// gateway error body ({"error":{...}} — guardrail refusals and
// mid-stream upstream failures) or the typed error envelope
// ({"type":"error",...}).
func isStreamErrorPayload(data string) bool {
	var probe struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &probe); err != nil {
		return false
	}
	if probe.Type == "error" {
		return true
	}
	return len(probe.Error) > 0 && string(probe.Error) != "null"
}

// genericGatewayErrorJSON replaces a refusal or error payload that
// is not valid JSON: the client still sees an honest error under the
// already-forwarded status, never the unparseable bytes reflected.
var genericGatewayErrorJSON = []byte(`{"error":{"message":"gateway internal error","type":"server_error"}}`)

// reencodeJSON re-marshals a complete JSON value. json.Marshal
// HTML-escapes <, > and & inside strings (\u003c and friends), so
// markup in a message is inert when a browser or sniffer looks at
// the response, while the decoded JSON value — keys, numbers,
// message text — is exactly the value that was passed in. Input
// that is not valid JSON yields the generic gateway error.
func reencodeJSON(raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return append([]byte(nil), genericGatewayErrorJSON...)
	}
	out, err := json.Marshal(json.RawMessage(trimmed))
	if err != nil {
		return append([]byte(nil), genericGatewayErrorJSON...)
	}
	return out
}

// flushPassthrough forwards any refusal body still buffered when the
// canonical handler returns: a complete JSON value re-encoded, an
// incomplete or non-JSON remainder replaced with the generic error
// rather than reflected.
func (aw *antigravityStreamWriter) flushPassthrough() {
	if !aw.passthrough || aw.passthroughDropped || len(bytes.TrimSpace(aw.passthroughBuf)) == 0 {
		return
	}
	body := reencodeJSON(aw.passthroughBuf)
	if bytes.HasSuffix(aw.passthroughBuf, []byte("\n")) {
		body = append(body, '\n')
	}
	aw.passthroughBuf = nil
	_, _ = aw.ResponseWriter.Write(body)
}

// emitErrorFrame forwards a terminal error payload to the client as an
// SSE error event with a flush. The canonical error frames are
// gateway-generated (kind labels and status only, never prompt or
// response text), so message/type/code/reason reach the client
// exactly as the canonical path stated them — as a JSON value: the
// payload is re-encoded (reencodeJSON), never reflected
// byte-for-byte, so markup in a message stays inert. A payload that
// is not valid JSON is replaced with a generic gateway error rather
// than dropped.
func (aw *antigravityStreamWriter) emitErrorFrame(data string) error {
	body := reencodeJSON([]byte(data))
	if _, err := aw.ResponseWriter.Write([]byte("event: error\ndata: " + string(body) + "\n\n")); err != nil {
		return err
	}
	if aw.flusher != nil {
		aw.flusher.Flush()
	}
	return nil
}

// translateChunk maps one canonical chunk onto an Antigravity envelope.
// Parts accumulate: a chunk carrying text and tool calls yields one
// candidate holding all of them, so a later tool call never overwrites
// earlier text. chunk.Usage (the terminal usage chunk) maps onto
// usageMetadata.
func (aw *antigravityStreamWriter) translateChunk(chunk wire.ChatChunk) *translate.AntigravityResponse {
	var resp *wire.GeminiResponse
	if chunk.Usage != nil {
		resp = &wire.GeminiResponse{UsageMetadata: &wire.GeminiUsageMetadata{
			PromptTokenCount:        chunk.Usage.PromptTokens,
			CandidatesTokenCount:    chunk.Usage.CompletionTokens,
			TotalTokenCount:         chunk.Usage.TotalTokens,
			CachedContentTokenCount: chunk.Usage.CachedTokens,
			ThoughtsTokenCount:      chunk.Usage.ReasoningTokens,
		}}
	}
	for _, choice := range chunk.Choices {
		if resp == nil {
			resp = &wire.GeminiResponse{}
		}
		cand := wire.GeminiCandidate{}
		var parts []wire.GeminiPart
		if choice.Delta.Content != "" {
			parts = append(parts, wire.GeminiPart{Text: choice.Delta.Content})
		}
		for _, tc := range choice.Delta.ToolCalls {
			args := strings.TrimSpace(tc.Function.Arguments)
			if args == "" {
				args = "{}"
			}
			parts = append(parts, wire.GeminiPart{
				FunctionCall: &wire.GeminiFunctionCall{
					Name: tc.Function.Name,
					Args: json.RawMessage(args),
				},
			})
		}
		if len(parts) > 0 {
			cand.Content = &wire.GeminiContent{Role: "model", Parts: parts}
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			switch *choice.FinishReason {
			case "stop":
				cand.FinishReason = "STOP"
			case "length":
				cand.FinishReason = "MAX_TOKENS"
			case "tool_calls":
				cand.FinishReason = "TOOL_CALLS"
			case "content_filter":
				cand.FinishReason = "SAFETY"
			}
		}
		resp.Candidates = append(resp.Candidates, cand)
		resp.ModelVersion = chunk.Model
	}
	if resp == nil {
		return nil
	}
	return &translate.AntigravityResponse{Response: resp}
}

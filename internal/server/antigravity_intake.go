package server

import (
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
	for k, vv := range rec.Header() {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(rec.Code)
	// Back-translate the canonical OpenAI response into Antigravity
	// shape before writing to the client.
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
		emitted:        false,
	}
	s.handleChatCompletions(aw, inner)
}

// antigravityStreamWriter intercepts OpenAI SSE events written by
// handleChatStream, translates each to Antigravity SSE envelope form,
// and forwards them to the real ResponseWriter with per-event flush.
type antigravityStreamWriter struct {
	http.ResponseWriter
	flusher http.Flusher
	emitted bool
}

// Header delegates to the real ResponseWriter so handleChatStream can
// set Content-Type etc. before WriteHeader is called.
func (aw *antigravityStreamWriter) Header() http.Header {
	return aw.ResponseWriter.Header()
}

// WriteHeader captures the status and writes the SSE preamble to the
// real writer before any body data flows.
func (aw *antigravityStreamWriter) WriteHeader(code int) {
	if aw.emitted {
		return
	}
	aw.emitted = true
	h := aw.ResponseWriter.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	aw.ResponseWriter.WriteHeader(http.StatusOK)
}

// Write intercepts body writes from handleChatStream. OpenAI SSE
// events arrive as "data: {...}\n\n" lines. We translate each to
// Antigravity SSE envelope form and flush immediately.
func (aw *antigravityStreamWriter) Write(p []byte) (int, error) {
	content := string(p)
	// Process each SSE data event in the buffered chunk.
	for _, line := range strings.Split(content, "\n\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "" || data == "[DONE]" {
			continue
		}
		// Parse the OpenAI chunk.
		var chunk wire.ChatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		// Translate to Antigravity SSE envelope.
		antigravityResp := translate.AntigravityResponse{}
		for _, choice := range chunk.Choices {
			cand := wire.GeminiCandidate{}
			if choice.Delta.Content != "" {
				cand.Content = &wire.GeminiContent{
					Role:  "model",
					Parts: []wire.GeminiPart{{Text: choice.Delta.Content}},
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				args := strings.TrimSpace(tc.Function.Arguments)
				if args == "" {
					args = "{}"
				}
				cand.Content = &wire.GeminiContent{
					Role: "model",
					Parts: []wire.GeminiPart{{
						FunctionCall: &wire.GeminiFunctionCall{
							Name: tc.Function.Name,
							Args: json.RawMessage(args),
						},
					}},
				}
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
			antigravityResp.Response = &wire.GeminiResponse{
				Candidates:   []wire.GeminiCandidate{cand},
				ModelVersion: chunk.Model,
			}
		}
		if antigravityResp.Response == nil {
			continue
		}
		raw, err := json.Marshal(antigravityResp)
		if err != nil {
			continue
		}
		out := "data: " + string(raw) + "\n\n"
		if _, err := aw.ResponseWriter.Write([]byte(out)); err != nil {
			return 0, err
		}
		if aw.flusher != nil {
			aw.flusher.Flush()
		}
	}
	return len(p), nil
}

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"

	"github.com/raunakiitp/codvian-router/internal/translate"
)

// registerAntigravityIntakeRoutes mounts the Antigravity client intake
// edge: Antigravity-format requests are translated to the canonical
// OpenAI chat-completions shape at the server edge and served through
// the same engine (failover, budgets, guardrails, ledger) as an
// OpenAI client.
func (s *Server) registerAntigravityIntakeRoutes(mux *http.ServeMux) {
	s.register(mux, "POST", "/v1/antigravity/chat/completions", s.handleAntigravityIntake)
}

// handleAntigravityIntake accepts an Antigravity Cloud Code Assist
// envelope, translates it to the canonical OpenAI chat-completions
// request, and serves that request through the canonical chat path so
// an Antigravity-format client is served exactly like an OpenAI client.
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
	inner := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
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
	_, _ = io.Copy(w, rec.Body)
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

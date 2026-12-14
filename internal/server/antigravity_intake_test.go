package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/translate"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// TestAntigravityIntake proves the server-edge intake: an
// Antigravity-format request is translated to canonical OpenAI at the
// edge and served through the same chat path as an OpenAI client. The
// response is translated back into Antigravity shape before being sent
// to the client.
func TestAntigravityIntake(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{chatResp: provider.ChatResponse{Content: "antigravity answer", Model: "gemini-3.1-pro-low"}})

	env := translate.AntigravityEnvelope{
		Model: "gemini-3.1-pro-low",
		Request: &wire.GeminiRequest{
			Contents: []wire.GeminiContent{
				{Role: "user", Parts: []wire.GeminiPart{{Text: "hello"}}},
			},
		},
	}
	body, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rec := doReq(t, srv, http.MethodPost, "/v1/antigravity/chat/completions", string(body), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	// Response is in Antigravity envelope shape: {"response": {...Gemini...}}.
	var got translate.AntigravityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Response == nil {
		t.Fatalf("no response envelope: %+v", got)
	}
	if len(got.Response.Candidates) == 0 {
		t.Fatalf("no candidates: %+v", got.Response)
	}
	cand := got.Response.Candidates[0]
	if cand.Content == nil || len(cand.Content.Parts) == 0 {
		t.Fatalf("no content parts: %+v", cand)
	}
	var content string
	for _, p := range cand.Content.Parts {
		if p.Text != "" {
			content = p.Text
		}
	}
	if !strings.Contains(content, "antigravity answer") {
		t.Errorf("content = %q, want the fake engine's reply", content)
	}
}

// TestAntigravityIntakeAuth proves the intake edge is guarded like
// every other /v1 route: 401 keyless, 400 on an unrepresentable
// Antigravity request in the OpenAI client error shape.
func TestAntigravityIntakeAuth(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	body := `{"model":"m","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`
	if rec := doReq(t, srv, http.MethodPost, "/v1/antigravity/chat/completions", body, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("keyless status = %d, want 401", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPost, "/v1/antigravity/chat/completions", "{not json", "test-key-123"); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed status = %d, want 400", rec.Code)
	}
	// Empty contents is unrepresentable: an OpenAI-shaped 400, not a
	// silent degraded request.
	env := translate.AntigravityEnvelope{Model: "m", Request: &wire.GeminiRequest{}}
	envBody, _ := json.Marshal(env)
	rec := doReq(t, srv, http.MethodPost, "/v1/antigravity/chat/completions", string(envBody), "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("empty contents status = %d, want 400", rec.Code)
	}
	var shaped struct{ Error struct{ Type string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &shaped); err != nil || shaped.Error.Type != "invalid_request_error" {
		t.Errorf("error shape = %s, want OpenAI invalid_request_error", rec.Body.String())
	}
}

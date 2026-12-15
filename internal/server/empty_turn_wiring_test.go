package server

import (
	"net/http"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestEmptyTurnWiredIntoResponsePath: the empty-turn counter is
// incremented in the response path for turns with no usable content,
// keyed by model; non-empty turns are not counted.
func TestEmptyTurnWiredIntoResponsePath(t *testing.T) {
	eng := &fakeEngine{chatResp: provider.ChatResponse{Model: "m"}} // empty: no content, no tool calls
	srv := newTestServer(t, eng)

	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"m","messages":[{"role":"user","content":"hi"}]}`, mediaTestKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := srv.emptyTurns.Count("m"); got != 1 {
		t.Fatalf("empty-turn count = %d, want 1 for the empty turn", got)
	}

	eng.chatResp = provider.ChatResponse{Model: "m", Content: "hi"}
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"m","messages":[{"role":"user","content":"hi"}]}`, mediaTestKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := srv.emptyTurns.Count("m"); got != 1 {
		t.Fatalf("empty-turn count = %d, want 1 (non-empty turn not counted)", got)
	}
}

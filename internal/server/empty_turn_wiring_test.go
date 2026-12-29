package server

import (
	"encoding/json"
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

	// The counter is read in the health path, not write-only: GET
	// /v1/health/models reports the recorded count for the model.
	hrec := doReq(t, srv, http.MethodGet, "/v1/health/models", "", mediaTestKey)
	if hrec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200: %s", hrec.Code, hrec.Body.String())
	}
	var health struct {
		Models map[string]struct {
			Count int `json:"count"`
		} `json:"models"`
	}
	if err := json.Unmarshal(hrec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if got := health.Models["m"].Count; got != 1 {
		t.Errorf("health empty-turn count for m = %d, want 1 (health must read the counter)", got)
	}
}

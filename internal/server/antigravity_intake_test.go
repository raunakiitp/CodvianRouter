package server

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// TestAntigravityIntakeStreamNonFlusher proves the stream entry degrades
// honestly when the real writer does not implement http.Flusher: the
// unchecked w.(http.Flusher) assertion used to panic here; now events are
// still translated and delivered (buffered), just without per-event flush.
func TestAntigravityIntakeStreamNonFlusher(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{
		deltas:   []string{"Hel", "lo!"},
		chatResp: provider.ChatResponse{Content: "Hello!", Model: "gemini-3.1-pro-low"},
	})
	env := translate.AntigravityEnvelope{
		Model: "gemini-3.1-pro-low",
		Request: &wire.GeminiRequest{
			Contents: []wire.GeminiContent{
				{Role: "user", Parts: []wire.GeminiPart{{Text: "hello"}}},
			},
		},
	}
	envBody, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// doReq answers through httptest.ResponseRecorder: not a Flusher.
	// This must not panic (the old assertion did).
	rec := doReq(t, srv, http.MethodPost, "/v1/antigravity/chat/completions:streamGenerateContent", string(envBody), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	// Every event that arrived (buffered, no flush) must be in Antigravity
	// envelope shape: {"response": {...Gemini delta...}}.
	var events []translate.AntigravityResponse
	for _, line := range strings.Split(rec.Body.String(), "\n\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev translate.AntigravityResponse
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("event is not Antigravity envelope: %v (data=%s)", err, data)
		}
		if ev.Response == nil {
			t.Fatalf("event missing response envelope: %s", data)
		}
		events = append(events, ev)
	}
	if len(events) < 2 {
		t.Fatalf("got %d events, want at least 2 (one per delta)", len(events))
	}
	var got strings.Builder
	for _, ev := range events {
		for _, c := range ev.Response.Candidates {
			if c.Content != nil {
				for _, p := range c.Content.Parts {
					got.WriteString(p.Text)
				}
			}
		}
	}
	if got.String() != "Hello!" {
		t.Errorf("reassembled content = %q, want %q", got.String(), "Hello!")
	}
}

// TestAntigravityIntakeStreamFirstEventObserved drives a real HTTP
// connection to the stream entry and blocks until the client has
// received event 1, then continues to the end of the stream. The test
// proves first-event delivery over the real connection: an httptest
// recorder would buffer everything and the client would observe nothing
// until the handler returns, so only a live writer with per-event flush
// satisfies it. Every event is asserted in the Antigravity envelope
// shape ({"response": {...Gemini delta...}}), not raw OpenAI chunks.
func TestAntigravityIntakeStreamFirstEventObserved(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{
		deltas:   []string{"Hel", "lo!"},
		chatResp: provider.ChatResponse{Content: "Hello!", Model: "gemini-3.1-pro-low"},
	})
	// A real server on a real TCP connection: this is what makes
	// first-event-observed observable. httptest.NewRecorder cannot
	// prove it (it buffers the whole response).
	hs := httptest.NewServer(srv)
	defer hs.Close()

	env := translate.AntigravityEnvelope{
		Model: "gemini-3.1-pro-low",
		Request: &wire.GeminiRequest{
			Contents: []wire.GeminiContent{
				{Role: "user", Parts: []wire.GeminiPart{{Text: "hello"}}},
			},
		},
	}
	envBody, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, hs.URL+"/v1/antigravity/chat/completions:streamGenerateContent", strings.NewReader(string(envBody)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer test-key-123")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, readAll(resp.Body))
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("content-type = %q, want text/event-stream", resp.Header.Get("Content-Type"))
	}

	reader := bufio.NewReader(resp.Body)

	// BLOCK until the client has received event 1 over the real connection.
	var event1 []byte
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended before event 1: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		event1 = []byte(strings.TrimPrefix(line, "data: "))
		break
	}
	var ev1 translate.AntigravityResponse
	if err := json.Unmarshal(event1, &ev1); err != nil {
		t.Fatalf("event 1 is not an Antigravity envelope: %v (data=%s)", err, event1)
	}
	if ev1.Response == nil || len(ev1.Response.Candidates) == 0 {
		t.Fatalf("event 1 missing response envelope: %s", event1)
	}
	var got strings.Builder
	if c := ev1.Response.Candidates[0]; c.Content != nil {
		for _, p := range c.Content.Parts {
			got.WriteString(p.Text)
		}
	}
	if got.String() != "Hel" {
		t.Errorf("event 1 content = %q, want %q", got.String(), "Hel")
	}

	// Continue to the end of the stream: every remaining event must also
	// be Antigravity-envelope shaped, and the stream reassembles to the
	// full reply with a terminal STOP.
	finishSeen := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			break // EOF: the server closed the stream
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev translate.AntigravityResponse
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("event is not an Antigravity envelope: %v (data=%s)", err, data)
		}
		if ev.Response == nil {
			t.Fatalf("event missing response envelope: %s", data)
		}
		for _, c := range ev.Response.Candidates {
			if c.Content != nil {
				for _, p := range c.Content.Parts {
					got.WriteString(p.Text)
				}
			}
			if c.FinishReason != "" {
				finishSeen = true
				if c.FinishReason != "STOP" {
					t.Errorf("finish_reason = %q, want STOP", c.FinishReason)
				}
			}
		}
	}
	if got.String() != "Hello!" {
		t.Errorf("reassembled content = %q, want %q", got.String(), "Hello!")
	}
	if !finishSeen {
		t.Error("no terminal STOP event seen: stream ended without finish reason")
	}
}

func readAll(r io.Reader) string {
	b, _ := io.ReadAll(r)
	return string(b)
}

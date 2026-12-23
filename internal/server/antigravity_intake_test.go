package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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
	// The fixture must genuinely lack http.Flusher: httptest.ResponseRecorder
	// implements it, so it cannot serve as this fixture.
	w := &nonFlusherWriter{}
	if _, ok := any(w).(http.Flusher); ok {
		t.Fatal("nonFlusherWriter implements http.Flusher; the test premise would be false")
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/antigravity/chat/completions:streamGenerateContent", strings.NewReader(string(envBody)))
	req.Header.Set("Authorization", "Bearer test-key-123")
	// Call the stream entry directly: the server middleware chain may
	// wrap the writer in a Flusher implementation, which would hide the
	// fixture. The writer must reach the handler unchanged.
	srv.handleAntigravityIntakeStream(w, req)
	if w.status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.status, w.body.String())
	}
	// Every event that arrived (buffered, no flush) must be in Antigravity
	// envelope shape: {"response": {...Gemini delta...}}.
	var events []translate.AntigravityResponse
	for _, line := range strings.Split(w.body.String(), "\n\n") {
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

// nonFlusherWriter is an http.ResponseWriter that deliberately does not
// implement http.Flusher. httptest.ResponseRecorder does implement it, so
// it cannot be used to exercise the non-Flusher path.
type nonFlusherWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *nonFlusherWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *nonFlusherWriter) WriteHeader(code int) { w.status = code }

func (w *nonFlusherWriter) Write(p []byte) (int, error) { return w.body.Write(p) }

// httptest.ResponseRecorder implements http.Flusher, so it is not a valid
// fixture for the non-Flusher path; the runtime check above enforces it.
var _ http.Flusher = (*httptest.ResponseRecorder)(nil)

// TestAntigravityIntakeStreamFirstEventObserved drives a real HTTP
// connection to the stream entry and blocks until the client has
// received event 1, then continues to the end of the stream. The fake
// upstream is parked after its first delta, so event 1 must reach the
// client before the upstream completes: a writer that buffers the
// response (or a missing per-event flush) cannot make this test pass.
// Every event is asserted in the Antigravity envelope
// shape ({"response": {...Gemini delta...}}), not raw OpenAI chunks.
func TestAntigravityIntakeStreamFirstEventObserved(t *testing.T) {
	// Park the upstream after its first delta until the client has
	// observed event 1. If the response is buffered (or the per-event
	// flush is missing), event 1 cannot arrive before the upstream
	// completes and this test fails instead of passing.
	gate := make(chan struct{})
	gateReleased := false
	releaseGate := func() {
		if gateReleased {
			return
		}
		close(gate)
		gateReleased = true
	}
	defer releaseGate()

	eng := &fakeEngine{
		deltas:     []string{"Hel", "lo!"},
		chatResp:   provider.ChatResponse{Content: "Hello!", Model: "gemini-3.1-pro-low"},
		streamGate: gate,
	}
	srv := newTestServer(t, eng)
	// A real server on a real TCP connection: this is what makes
	// first-event-observed observable. httptest.NewRecorder cannot
	// prove it (it buffers the whole response).
	hs := httptest.NewServer(srv)
	defer func() {
		// Release the parked upstream before closing the test server so
		// Close cannot block on a handler still waiting for the gate.
		releaseGate()
		hs.Close()
	}()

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
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		var timeoutErr net.Error
		if errors.As(err, &timeoutErr) && timeoutErr.Timeout() {
			t.Fatalf("first event not observed before upstream completed: no response within %s while the upstream was still parked after its first delta (the response was buffered or not flushed)", client.Timeout)
		}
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

	// The upstream is parked after its first delta, so event 1 must be
	// flushed to the client before the upstream completes. Read it with
	// a deadline: a buffered response would otherwise block here until
	// the upstream finishes.
	event1, err := firstDataEvent(reader, 3*time.Second)
	if err != nil {
		t.Fatalf("first event not observed before upstream completed: the upstream was still blocked after its first delta, but no event arrived within 3s (the response was buffered or not flushed): %v", err)
	}
	if !eng.streamBlocked.Load() {
		t.Fatalf("first event arrived after the upstream completed: event 1 was not flushed before the upstream finished")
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

	// Release the parked upstream and read the rest of the stream.
	releaseGate()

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

// antigravityEnvFrom feeds one or more raw OpenAI SSE writes through a
// writer wrapping rec and returns the Antigravity envelopes the client
// actually received.
func antigravityEnvFrom(t *testing.T, rec *httptest.ResponseRecorder, writes ...string) []translate.AntigravityResponse {
	t.Helper()
	aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
	for _, w := range writes {
		if _, err := aw.Write([]byte(w)); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	var events []translate.AntigravityResponse
	for _, block := range strings.Split(rec.Body.String(), "\n\n") {
		block = strings.TrimSpace(block)
		if !strings.HasPrefix(block, "data: ") {
			continue
		}
		data := strings.TrimPrefix(block, "data: ")
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev translate.AntigravityResponse
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("event is not an Antigravity envelope: %v (data=%s)", err, data)
		}
		events = append(events, ev)
	}
	return events
}

// TestAntigravityStreamWriterSplitEvent proves a single SSE event split
// across two Write calls is delivered exactly once: the writer buffers
// the incomplete tail and completes it from the next write, instead of
// dropping a partial event on the floor.
func TestAntigravityStreamWriterSplitEvent(t *testing.T) {
	rec := httptest.NewRecorder()
	event := `data: {"id":"c1","model":"gemini-3.1-pro-low","choices":[{"index":0,"delta":{"content":"Hel"}}]}` + "\n\n"
	cut := len(event) / 2

	aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
	if _, err := aw.Write([]byte(event[:cut])); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if got := strings.Count(rec.Body.String(), "data: "); got != 0 {
		t.Fatalf("a partial event alone emitted %d events, want 0 (body=%q)", got, rec.Body.String())
	}
	if _, err := aw.Write([]byte(event[cut:])); err != nil {
		t.Fatalf("second write: %v", err)
	}
	events := antigravityEnvFrom(t, rec)
	if len(events) != 1 {
		t.Fatalf("got %d envelopes, want exactly 1 (body=%q)", len(events), rec.Body.String())
	}
	if events[0].Response == nil || len(events[0].Response.Candidates) != 1 {
		t.Fatalf("envelope missing candidate: %+v", events[0].Response)
	}
	c := events[0].Response.Candidates[0]
	if c.Content == nil || len(c.Content.Parts) != 1 || c.Content.Parts[0].Text != "Hel" {
		t.Fatalf("split event content = %+v, want text \"Hel\"", c.Content)
	}
}

// TestAntigravityStreamWriterStatusHonesty proves the writer forwards a
// canonical non-200 status honestly: a 402 budget refusal before any
// delta stays a 402 with its own error body and without SSE headers,
// while a 200 gets the SSE preamble.
func TestAntigravityStreamWriterStatusHonesty(t *testing.T) {
	body := `{"error":{"message":"budget exhausted","type":"budget_error"}}`
	cases := []struct {
		name     string
		code     int
		body     string
		wantCode int
		wantSSE  bool
		wantBody string
	}{
		{name: "200 becomes SSE", code: http.StatusOK, body: "", wantCode: http.StatusOK, wantSSE: true},
		{name: "402 passes through", code: http.StatusPaymentRequired, body: body, wantCode: http.StatusPaymentRequired, wantSSE: false, wantBody: body},
		{name: "429 passes through", code: http.StatusTooManyRequests, body: body, wantCode: http.StatusTooManyRequests, wantSSE: false, wantBody: body},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
			aw.WriteHeader(tc.code)
			if tc.body != "" {
				if _, err := aw.Write([]byte(tc.body)); err != nil {
					t.Fatalf("write body: %v", err)
				}
			}
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}
			isSSE := strings.Contains(rec.Header().Get("Content-Type"), "text/event-stream")
			if isSSE != tc.wantSSE {
				t.Fatalf("content-type = %q, want SSE=%v", rec.Header().Get("Content-Type"), tc.wantSSE)
			}
			if tc.wantBody != "" && rec.Body.String() != tc.wantBody {
				t.Fatalf("body = %q, want the canonical error body %q", rec.Body.String(), tc.wantBody)
			}
		})
	}
	// Markup in a refusal message must reach the client as inert
	// JSON text: re-encoded (HTML-escaped), under application/json
	// + nosniff, with the decoded message unchanged.
	t.Run("markup refusal is escaped, not reflected", func(t *testing.T) {
		rec := httptest.NewRecorder()
		aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
		aw.WriteHeader(http.StatusForbidden)
		msg := "<script>alert(1)</script>"
		body := `{"error":{"message":"` + msg + `","type":"policy_refusal"}}`
		if _, err := aw.Write([]byte(body)); err != nil {
			t.Fatalf("write body: %v", err)
		}
		aw.flushPassthrough()
		if strings.Contains(rec.Body.String(), "<script>") {
			t.Errorf("refusal body reflects raw markup: %q", rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `\u003cscript\u003e`) {
			t.Errorf("refusal body is not HTML-escaped JSON: %q", rec.Body.String())
		}
		var shaped struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &shaped); err != nil {
			t.Fatalf("refusal body is not JSON: %v (%q)", err, rec.Body.String())
		}
		if shaped.Error.Message != msg {
			t.Errorf("decoded message = %q, want %q", shaped.Error.Message, msg)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q, want application/json", ct)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("x-content-type-options = %q, want nosniff", got)
		}
	})
	// A refusal body split across writes is forwarded once, whole.
	t.Run("split refusal body", func(t *testing.T) {
		rec := httptest.NewRecorder()
		aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
		aw.WriteHeader(http.StatusPaymentRequired)
		if _, err := aw.Write([]byte(body[:20])); err != nil {
			t.Fatalf("first write: %v", err)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("partial refusal emitted early: %q", rec.Body.String())
		}
		if _, err := aw.Write([]byte(body[20:])); err != nil {
			t.Fatalf("second write: %v", err)
		}
		aw.flushPassthrough()
		if rec.Body.String() != body {
			t.Errorf("body = %q, want %q", rec.Body.String(), body)
		}
	})
	// A non-JSON refusal body is replaced, never reflected.
	t.Run("non-JSON refusal is replaced", func(t *testing.T) {
		rec := httptest.NewRecorder()
		aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
		aw.WriteHeader(http.StatusBadGateway)
		if _, err := aw.Write([]byte("<html><script>alert(1)</script>")); err != nil {
			t.Fatalf("write body: %v", err)
		}
		aw.flushPassthrough()
		if strings.Contains(rec.Body.String(), "<script>") {
			t.Errorf("non-JSON refusal reflected: %q", rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "gateway internal error") {
			t.Errorf("non-JSON refusal not replaced with generic error: %q", rec.Body.String())
		}
		if rec.Code != http.StatusBadGateway {
			t.Errorf("status = %d, want canonical 502 preserved", rec.Code)
		}
	})
}

// TestAntigravityStreamWriterAccumulatesParts proves a chunk carrying
// text AND tool calls yields all three parts: a later tool call must
// never overwrite the text that preceded it.
func TestAntigravityStreamWriterAccumulatesParts(t *testing.T) {
	rec := httptest.NewRecorder()
	chunk := `data: {"id":"c1","model":"gemini-3.1-pro-low","choices":[{"index":0,"delta":{"content":"calling tools","tool_calls":[` +
		`{"index":0,"id":"t1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}},` +
		`{"index":1,"id":"t2","type":"function","function":{"name":"list_files","arguments":"{\"dir\":\"b\"}"}}` +
		`]}}]}` + "\n\n"
	events := antigravityEnvFrom(t, rec, chunk)
	if len(events) != 1 {
		t.Fatalf("got %d envelopes, want 1", len(events))
	}
	parts := events[0].Response.Candidates[0].Content.Parts
	if len(parts) != 3 {
		t.Fatalf("got %d parts, want 3 (text + 2 tool calls): %+v", len(parts), parts)
	}
	if parts[0].Text != "calling tools" {
		t.Errorf("part 0 text = %q, want the text delta to survive", parts[0].Text)
	}
	names := []string{}
	for _, p := range parts[1:] {
		if p.FunctionCall == nil {
			t.Fatalf("part is not a function call: %+v", p)
		}
		names = append(names, p.FunctionCall.Name)
	}
	if len(names) != 2 || names[0] != "read_file" || names[1] != "list_files" {
		t.Errorf("tool call names = %v, want both calls in order", names)
	}
}

// TestAntigravityStreamWriterUsageMapping proves the terminal usage chunk
// maps onto the Antigravity usageMetadata block instead of being dropped.
func TestAntigravityStreamWriterUsageMapping(t *testing.T) {
	rec := httptest.NewRecorder()
	chunk := `data: {"id":"c1","model":"gemini-3.1-pro-low","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"cached_tokens":3,"reasoning_tokens":2}}` + "\n\n"
	events := antigravityEnvFrom(t, rec, chunk)
	if len(events) != 1 {
		t.Fatalf("got %d envelopes, want 1 (a usage-only chunk must still be delivered)", len(events))
	}
	um := events[0].Response.UsageMetadata
	if um == nil {
		t.Fatalf("usageMetadata is missing from the terminal envelope: %+v", events[0].Response)
	}
	if um.PromptTokenCount != 11 || um.CandidatesTokenCount != 7 || um.TotalTokenCount != 18 || um.CachedContentTokenCount != 3 || um.ThoughtsTokenCount != 2 {
		t.Errorf("usageMetadata = %+v, want 11/7/18/3/2", um)
	}
}

// TestAntigravityStreamWriterUnwrap proves the writer exposes the
// embedded ResponseWriter so middleware and http.ResponseController can
// reach the real writer.
func TestAntigravityStreamWriterUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
	if got := aw.Unwrap(); got != http.ResponseWriter(rec) {
		t.Fatalf("Unwrap = %T, want the embedded recorder", got)
	}
}

// firstDataEvent reads the first non-empty SSE data event from r,
// or fails after d. The read runs in a goroutine so a response that is
// buffered until the handler returns cannot hang the test: the caller
// turns the deadline into an explicit failure.
func firstDataEvent(r *bufio.Reader, d time.Duration) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				ch <- result{err: err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			data := strings.TrimPrefix(line, "data: ")
			if data == "" || data == "[DONE]" {
				continue
			}
			ch <- result{data: []byte(data)}
			return
		}
	}()
	select {
	case res := <-ch:
		return res.data, res.err
	case <-time.After(d):
		return nil, fmt.Errorf("no event within %s", d)
	}
}

func readAll(r io.Reader) string {
	b, _ := io.ReadAll(r)
	return string(b)
}

// TestAntigravityStreamWriterErrorFrames proves terminal error frames
// are surfaced to the client as honest SSE error events instead of
// being silently dropped: the guardrail refusal body, the typed
// {"type":"error"} envelope, and an `event: error` event all reach
// the client with their message intact, after the content that
// preceded them.
func TestAntigravityStreamWriterErrorFrames(t *testing.T) {
	chunk := `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\n"
	cases := []struct {
		name  string
		frame string
		want  string
	}{
		{
			name:  "guardrail refusal body",
			frame: `data: {"error":{"message":"guardrail blocked stream: pii","type":"policy_refusal","code":-32001,"reason":"pii"}}` + "\n\n",
			want:  "guardrail blocked stream: pii",
		},
		{
			name:  "typed error envelope",
			frame: `data: {"type":"error","error":{"type":"api_error","message":"upstream provider error"}}` + "\n\n",
			want:  "upstream provider error",
		},
		{
			name:  "markup in error message is escaped",
			frame: `data: {"error":{"message":"<script>alert(1)</script>","type":"policy_refusal"}}` + "\n\n",
			want:  `\u003cscript\u003ealert(1)\u003c/script\u003e`,
		},
		{
			name:  "event error frame",
			frame: "event: error\ndata: {\"error\":{\"message\":\"gateway internal error\",\"type\":\"server_error\"}}\n\n",
			want:  "gateway internal error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			aw := &antigravityStreamWriter{ResponseWriter: rec, flusher: rec}
			if _, err := aw.Write([]byte(chunk + tc.frame + "data: [DONE]\n\n")); err != nil {
				t.Fatalf("write: %v", err)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "partial") {
				t.Errorf("content before the error frame lost: %q", body)
			}
			if !strings.Contains(body, "event: error") {
				t.Errorf("no SSE error event surfaced: %q", body)
			}
			if !strings.Contains(body, tc.want) {
				t.Errorf("error message %q not surfaced: %q", tc.want, body)
			}
			if strings.Contains(body, "<script>") {
				t.Errorf("error frame reflects raw markup: %q", body)
			}
		})
	}
}

// TestAntigravityIntakeUpstreamErrorHonesty proves a canonical
// upstream failure on the non-streaming intake is forwarded as one
// honest error response — the canonical status and error body —
// never a bogus empty completion under a double WriteHeader.
func TestAntigravityIntakeUpstreamErrorHonesty(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{chatErr: errors.New("upstream exploded")})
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
	// The canonical path answers a generic upstream failure with
	// 502 server_error; the intake must forward exactly that, not
	// re-derive a 500 from back-translating the error body.
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d on upstream failure, want canonical 502, body = %s", rec.Code, rec.Body.String())
	}
	var shaped struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
		Response json.RawMessage `json:"response"`
	}
	dec := json.NewDecoder(rec.Body)
	if err := dec.Decode(&shaped); err != nil {
		t.Fatalf("body is not one JSON object: %v (%q)", err, rec.Body.String())
	}
	if dec.More() {
		t.Fatalf("body carries a second JSON value (double write): %q", rec.Body.String())
	}
	if shaped.Error == nil || shaped.Error.Message == "" {
		t.Errorf("no honest error body: %q", rec.Body.String())
	} else if shaped.Error.Type != "server_error" {
		t.Errorf("error type = %q, want canonical server_error: %q", shaped.Error.Type, rec.Body.String())
	}
	if len(shaped.Response) > 0 {
		t.Errorf("error response carries a fake completion envelope: %q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "no choices") {
		t.Errorf("bogus no-choices body: %q", rec.Body.String())
	}
}

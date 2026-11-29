package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/translate"
)

// TestThreadGateRejectsUnsupportedThread pins A6-D6: a chat request
// carrying an explicit conversation thread ID (X-Codvian-Thread) is
// refused with HTTP 400 and error code thread_unsupported_request,
// because no target wire format supports threads at this baseline.
func TestThreadGateRejectsUnsupportedThread(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	body := `{"model":"m","messages":[{"role":"user","content":"hello"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-key-123")
	req.Header.Set("X-Codvian-Thread", "thread-123")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()
	if !strings.Contains(got, "thread_unsupported_request") {
		t.Fatalf("body = %q, want it to name thread_unsupported_request", got)
	}
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if parsed.Error.Type != "invalid_request_error" {
		t.Errorf("error type = %q, want invalid_request_error", parsed.Error.Type)
	}
	code, ok := translate.ThreadCode(translate.ErrThreadUnsupported("thread-123", translate.FormatOpenAI, translate.FormatClaude))
	if !translate.IsThreadUnsupported(translate.ErrThreadUnsupported("thread-123", translate.FormatOpenAI, translate.FormatClaude)) || !ok || code != "thread_unsupported_request" {
		t.Fatalf("gate error does not carry thread_unsupported_request")
	}
}

// TestThreadGateIgnoresUnthreadedRequest: a request without a thread ID
// passes the gate and is served normally.
func TestThreadGateIgnoresUnthreadedRequest(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	body := `{"model":"m","messages":[{"role":"user","content":"hello"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-key-123")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "thread_unsupported_request") {
		t.Fatal("unthreaded request must not be refused as thread_unsupported_request")
	}
}

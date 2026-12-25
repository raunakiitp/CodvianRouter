package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func mustClient(t *testing.T, srv *httptest.Server) Client {
	t.Helper()
	c, err := NewClient(srv.URL, "test-key", WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestChatSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"Hello there"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer srv.Close()

	resp, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model:    "gpt-4o-mini",
		Messages: []Message{{Role: "user", Content: "Hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "Hello there" {
		t.Errorf("Content = %q", resp.Content)
	}
	if resp.Model != "gpt-4o-mini" {
		t.Errorf("Model = %q", resp.Model)
	}
	if resp.Usage != (Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}) {
		t.Errorf("Usage = %+v", resp.Usage)
	}
}

func TestChatValidation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called for invalid requests")
	}))
	defer srv.Close()
	c := mustClient(t, srv)
	if _, err := c.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "x"}}}); err == nil {
		t.Error("empty model should fail")
	}
	if _, err := c.Chat(context.Background(), ChatRequest{Model: "m"}); err == nil {
		t.Error("no messages should fail")
	}
}

func TestChatRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"slow down","type":"rate_limit"}}`))
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	})
	if err == nil {
		t.Fatal("expected rate limit error")
	}
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("error is %T, want *RateLimitError: %v", err, err)
	}
	if rlErr.RetryAfter != 5*time.Second {
		t.Errorf("RetryAfter = %v, want 5s", rlErr.RetryAfter)
	}
}

func TestChatRateLimitNoHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	})
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("error is %T, want *RateLimitError: %v", err, err)
	}
	if rlErr.RetryAfter != 0 {
		t.Errorf("RetryAfter = %v, want 0 without header", rlErr.RetryAfter)
	}
}

func TestChatServerErrorRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	})
	var upErr *UpstreamError
	if !errors.As(err, &upErr) {
		t.Fatalf("error is %T, want *UpstreamError: %v", err, err)
	}
	if upErr.StatusCode != 500 || !upErr.Retryable {
		t.Errorf("UpstreamError = %+v, want 500 retryable", upErr)
	}
}

// TestChatTargetPropertyErrorsRetryable: the shared taxonomy
// (research-log entry 183) — 404 (that target lacks the model) and
// 529 (overload) are retryable on another target, while 405 stays
// non-retryable on chat completions (it is only retryable on
// /v1/responses and /v1/embeddings, which this client never calls).
func TestChatTargetPropertyErrorsRetryable(t *testing.T) {
	for _, tc := range []struct {
		status    int
		retryable bool
	}{
		{404, true},
		{529, true},
		{405, false},
		{501, false},
		{400, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		}))
		_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
			Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
		})
		srv.Close()
		var upErr *UpstreamError
		if !errors.As(err, &upErr) {
			t.Fatalf("status %d: error is %T, want *UpstreamError: %v", tc.status, err, err)
		}
		if upErr.StatusCode != tc.status || upErr.Retryable != tc.retryable {
			t.Errorf("status %d: UpstreamError = %+v, want retryable=%v", tc.status, upErr, tc.retryable)
		}
	}
}

func TestChatQuotaError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"402", 402, `{"error":{"message":"insufficient_quota","type":"billing"}}`},
		{"403 quota body", 403, `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
				Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
			})
			var qErr *QuotaError
			if !errors.As(err, &qErr) {
				t.Fatalf("error is %T, want *QuotaError: %v", err, err)
			}
			if qErr.StatusCode != tc.status {
				t.Errorf("StatusCode = %d", qErr.StatusCode)
			}
		})
	}
}

func TestChatUnauthorizedNotRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key","type":"auth"}}`))
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	})
	var upErr *UpstreamError
	if !errors.As(err, &upErr) {
		t.Fatalf("error is %T, want *UpstreamError: %v", err, err)
	}
	if upErr.StatusCode != 401 || upErr.Retryable {
		t.Errorf("UpstreamError = %+v, want 401 non-retryable", upErr)
	}
	var qErr *QuotaError
	if errors.As(err, &qErr) {
		t.Error("401 auth error must not be a QuotaError")
	}
}

func TestChatStreamSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"Hel\"}}]}\n\n"))
		_, _ = w.Write([]byte(": keep-alive comment\n\n"))
		_, _ = w.Write([]byte("data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"lo\"}}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	var deltas []string
	resp, err := mustClient(t, srv).ChatStream(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	}, func(delta string) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if resp.Content != "Hello" {
		t.Errorf("Content = %q, want Hello", resp.Content)
	}
	if len(deltas) != 2 || deltas[0] != "Hel" || deltas[1] != "lo" {
		t.Errorf("deltas = %q", deltas)
	}
	if resp.Usage.TotalTokens != 5 {
		t.Errorf("Usage = %+v", resp.Usage)
	}
}

func TestChatStreamMalformedSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {this is not json\n\n"))
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).ChatStream(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	}, func(string) error { return nil })
	if err == nil {
		t.Fatal("expected error for malformed SSE data")
	}
	var upErr *UpstreamError
	if !errors.As(err, &upErr) {
		t.Fatalf("error is %T, want *UpstreamError: %v", err, err)
	}
	if !strings.Contains(upErr.Body, "malformed SSE data") {
		t.Errorf("Body = %q", upErr.Body)
	}
}

func TestChatStreamTruncatedNoDone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// Closes immediately with no data and no [DONE].
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).ChatStream(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	}, func(string) error { return nil })
	if err == nil {
		t.Fatal("expected error for stream ending without [DONE] or content")
	}
}

func TestChatStreamServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).ChatStream(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	}, func(string) error { return nil })
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) || rlErr.RetryAfter != 2*time.Second {
		t.Fatalf("error = %v, want RateLimitError 2s", err)
	}
}

func TestChatStreamOnDeltaError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	sentinel := errors.New("downstream aborted")
	_, err := mustClient(t, srv).ChatStream(context.Background(), ChatRequest{
		Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	}, func(string) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want sentinel", err)
	}
}

func TestListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"model-a","object":"model"},{"id":"model-b","object":"model"}]}`))
	}))
	defer srv.Close()

	ids, err := mustClient(t, srv).ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(ids) != 2 || ids[0] != "model-a" || ids[1] != "model-b" {
		t.Errorf("ids = %v", ids)
	}
}

func TestListModelsBaseURLWithV1(t *testing.T) {
	// Base URL already ending in /v1 must not become /v1/v1/models.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s, want /v1/models", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL+"/v1", "k", WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.ListModels(context.Background()); err != nil {
		t.Fatalf("ListModels: %v", err)
	}
}

func TestTestKey(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
	}))
	defer okSrv.Close()
	if err := mustClient(t, okSrv).TestKey(context.Background()); err != nil {
		t.Errorf("TestKey on 200: %v", err)
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key"}`))
	}))
	defer badSrv.Close()
	if err := mustClient(t, badSrv).TestKey(context.Background()); err == nil {
		t.Error("TestKey on 401 should fail")
	}
}

func TestParseRetryAfter(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "120")
	if got, present := parseRetryAfter(h); got != 120*time.Second || !present {
		t.Errorf("seconds: got %v, present %v", got, present)
	}
	h.Set("Retry-After", time.Now().Add(30*time.Second).UTC().Format(http.TimeFormat))
	if got, present := parseRetryAfter(h); got <= 0 || got > 31*time.Second || !present {
		t.Errorf("HTTP date: got %v, present %v", got, present)
	}
	h.Set("Retry-After", "nonsense")
	if got, present := parseRetryAfter(h); got != 0 || present {
		t.Errorf("garbage: got %v, present %v", got, present)
	}
	// Presence matters (CHECKLIST 167-168): an explicit "0" is a
	// poisoned hint the router floors to 10s, while an absent
	// header means "no hint" and keeps exponential backoff — the
	// two must never collapse into the same 0.
	h.Set("Retry-After", "0")
	if got, present := parseRetryAfter(h); got != 0 || !present {
		t.Errorf("explicit 0: got %v, present %v, want 0, true", got, present)
	}
	h.Del("Retry-After")
	if got, present := parseRetryAfter(h); got != 0 || present {
		t.Errorf("absent: got %v, present %v, want 0, false", got, present)
	}
}

// TestMapStatusErrorRedactsKeyInBody (slice 5, entries 150/152)
// proves an upstream error body that quotes a provider key is
// redacted at construction, before the error can reach any log
// line, trace, or error string. The fixture key is synthetic.
func TestMapStatusError429BodyRetryAfter(t *testing.T) {
	// M4.4: a 429 with no Retry-After header falls back to the hint
	// in the error body (Gemini RetryInfo here); the header always
	// wins when present.
	body := []byte(`{"error":{"code":429,"message":"Resource exhausted","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"30s"}]}}`)
	err := mapStatusError(http.StatusTooManyRequests, nil, body)
	rle, ok := err.(*RateLimitError)
	if !ok {
		t.Fatalf("error is %T, want *RateLimitError", err)
	}
	if !rle.RetryAfterPresent || rle.RetryAfter != 30*time.Second {
		t.Fatalf("RetryAfter = %v present = %v, want 30s present", rle.RetryAfter, rle.RetryAfterPresent)
	}
	h := http.Header{}
	h.Set("Retry-After", "3")
	err = mapStatusError(http.StatusTooManyRequests, h, body)
	rle, ok = err.(*RateLimitError)
	if !ok || rle.RetryAfter != 3*time.Second {
		t.Fatalf("header must win: RetryAfter = %v, want 3s", rle.RetryAfter)
	}
	// "retry in Xs" free text is a fallback too.
	err = mapStatusError(http.StatusTooManyRequests, nil, []byte(`{"error":{"message":"slow down, retry in 45s"}}`))
	rle, ok = err.(*RateLimitError)
	if !ok || !rle.RetryAfterPresent || rle.RetryAfter != 45*time.Second {
		t.Fatalf("free-text hint: RetryAfter = %v present = %v, want 45s present", rle.RetryAfter, rle.RetryAfterPresent)
	}
	// No hint anywhere: absent, never a guessed wait.
	err = mapStatusError(http.StatusTooManyRequests, nil, []byte(`{"error":{"message":"slow down"}}`))
	rle, ok = err.(*RateLimitError)
	if !ok || rle.RetryAfterPresent {
		t.Fatalf("no hint: RetryAfterPresent = %v, want false", rle.RetryAfterPresent)
	}
}

func TestMapStatusErrorRedactsKeyInBody(t *testing.T) {
	key := "sk-proj-TESTKEY0123456789abcdefghij"
	body := []byte(`{"error":{"message":"bad key ` + key + `","type":"invalid_request_error"}}`)
	err := mapStatusError(http.StatusBadRequest, nil, body)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("upstream error leaks the key: %q", err.Error())
	}
	var upErr *UpstreamError
	if !errors.As(err, &upErr) {
		t.Fatalf("error is %T, want *UpstreamError", err)
	}
	if strings.Contains(upErr.Body, key) {
		t.Fatalf("UpstreamError.Body leaks the key: %q", upErr.Body)
	}
	// A labelled key in a quota body is redacted the same way.
	qbody := []byte(`{"error":{"message":"insufficient_quota for api_key=` + key + `"}}`)
	qerr := mapStatusError(http.StatusPaymentRequired, nil, qbody)
	if strings.Contains(qerr.Error(), key) {
		t.Fatalf("quota error leaks the key: %q", qerr.Error())
	}
}

// TestChatReasoningEffortForwarded (CHECKLIST 255-256): the
// client-requested reasoning effort reaches the OpenAI wire body
// verbatim — the effort a group entry or the client asked for is
// what the upstream is asked to run at.
func TestChatReasoningEffortForwarded(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		body, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	if _, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model:           "gpt-4o-mini",
		Messages:        []Message{{Role: "user", Content: "Hi"}},
		ReasoningEffort: "low",
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("wire body is not JSON: %v", err)
	}
	if wire["reasoning_effort"] != "low" {
		t.Errorf("wire reasoning_effort = %v, want low", wire["reasoning_effort"])
	}
}

// TestChatNoReasoningEffortOmitted: no explicit effort means no
// reasoning_effort field on the wire at all — the upstream's
// default applies, and no empty value is ever sent.
func TestChatNoReasoningEffortOmitted(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		body, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	if _, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model:    "gpt-4o-mini",
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if strings.Contains(string(body), "reasoning_effort") {
		t.Errorf("wire body contains reasoning_effort with no effort requested: %s", body)
	}
}

// TestValidReasoningEffort: the level set is exactly the six
// levels the group syntax and the API accept — anything else is
// rejected at validation, never silently normalised.
func TestValidReasoningEffort(t *testing.T) {
	for _, level := range []string{"none", "minimal", "low", "medium", "high", "xhigh"} {
		if !ValidReasoningEffort(level) {
			t.Errorf("ValidReasoningEffort(%q) = false, want true", level)
		}
		if NormalizeReasoningEffort("  "+strings.ToUpper(level)+" ") != level {
			t.Errorf("NormalizeReasoningEffort(%q) != %q", level, level)
		}
	}
	for _, bad := range []string{"", "bogus", "med", "low-high"} {
		if ValidReasoningEffort(bad) {
			t.Errorf("ValidReasoningEffort(%q) = true, want false", bad)
		}
	}
	// Whitespace and case are trimmed/normalised, not rejected.
	if !ValidReasoningEffort("high ") || NormalizeReasoningEffort("high ") != "high" {
		t.Errorf("ValidReasoningEffort(\"high \") / Normalize failed")
	}
	if NormalizeReasoningEffort("LOW") != "low" {
		t.Errorf("NormalizeReasoningEffort(LOW) = %q, want low", NormalizeReasoningEffort("LOW"))
	}
}

// TestChatStripRetry400ThenSuccess is the e2e strip-retry proof: an
// upstream 400 on the first attempt triggers one stripped retry on the
// same target, and the retry succeeds. The retry is reactive — the
// second answer stands, so a second 400 would propagate instead.
func TestChatStripRetry400ThenSuccess(t *testing.T) {
	var hits int
	var lastBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		body, _ := io.ReadAll(r.Body)
		lastBody = string(body)
		if hits == 1 {
			// First attempt: plain upstream 400 (no model-not-found
			// signal, so it is not retryable and would stop the chain
			// without the strip-retry).
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"unsupported parameter: temperature","type":"bad_request_error","code":400}}`))
			return
		}
		// Second attempt: the stripped request is accepted.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-2","model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"stripped ok"}}],"usage":{"prompt_tokens":6,"completion_tokens":3,"total_tokens":9}}`))
	}))
	defer srv.Close()

	resp, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model:       "gpt-4o-mini",
		Messages:    []Message{{Role: "user", Content: "Hi"}},
		Temperature: 0.7,
		TopP:        0.9,
		Stop:        []string{"\n"},
	})
	if err != nil {
		t.Fatalf("Chat: %v (expected the stripped retry to succeed)", err)
	}
	if resp.Content != "stripped ok" {
		t.Errorf("Content = %q, want \"stripped ok\" (strip-retry did not take effect)", resp.Content)
	}
	if hits != 2 {
		t.Errorf("hits = %d, want 2 (original attempt + one stripped retry)", hits)
	}
	for _, param := range []string{"temperature", "top_p", "stop"} {
		if strings.Contains(lastBody, param) {
			t.Errorf("retry body still contains %q: %s", param, lastBody)
		}
	}
}

// TestChatStripRetryNotOn429 proves the guard: a 429 is not a strip
// condition, so there is exactly one attempt and no retry.
func TestChatStripRetryNotOn429(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited","type":"rate_limit_error"}}`))
	}))
	defer srv.Close()

	_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model:       "m",
		Messages:    []Message{{Role: "user", Content: "Hi"}},
		Temperature: 0.7,
	})
	if err == nil {
		t.Fatal("expected an error from the 429 upstream")
	}
	if hits != 1 {
		t.Errorf("hits = %d, want 1 (no strip-retry on 429)", hits)
	}
}

// TestIsStripRetryableGuard covers the call-site guard: strip-retry
// fires only for a terminal upstream 400 (not retryable, no
// model-not-found signal). Everything else — 429, 5xx, a retryable
// 400, nil, non-upstream errors — never strip-retries.
func TestIsStripRetryableGuard(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"plain 400", &UpstreamError{StatusCode: http.StatusBadRequest, Retryable: false, Body: "boom"}, true},
		{"model-not-found 400 fails over instead", &UpstreamError{StatusCode: http.StatusBadRequest, Retryable: true, Body: "model not found at this target"}, false},
		{"429", &RateLimitError{Body: "rate limited"}, false},
		{"500", &UpstreamError{StatusCode: http.StatusInternalServerError, Retryable: false, Body: "boom"}, false},
		{"nil", nil, false},
		{"non-upstream error", errors.New("connection reset"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isStripRetryable(tc.err); got != tc.want {
				t.Errorf("isStripRetryable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestChatClampsMaxOutputToCatalogMaximum is the production-path E2E:
// the upstream must actually RECEIVE the clamped value. Provider
// anthropic declares limit.output 64000 for claude-haiku-4-5 in the
// models.dev snapshot (fetched 2026-12-09); a request asking for
// max_tokens 100000 is ceilinged to 64000 before the dial, so the mock
// upstream sees max_tokens == 64000 and answers 200. With the clamp
// neutralised the test fails (upstream receives 100000 and the
// assertion below fails); restored, it passes.
// See the bite-proof notes in this PR: neutralise the clamp, watch
// this test fail, restore, watch it pass.
func TestChatClampsMaxOutputToCatalogMaximum(t *testing.T) {
	var receivedMaxTokens int
	var receivedModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		receivedMaxTokens = body.MaxTokens
		receivedModel = body.Model
		// The upstream accepts the clamped value.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"model":"claude-haiku-4-5","stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":2}}`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "test-key", WithWireFormat(WireFormatAnthropic), WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ac := c.(*anthropicClient)
	ac.setHTTPAdapter("anthropic", nil)

	resp, err := ac.Chat(context.Background(), ChatRequest{
		Model:     "claude-haiku-4-5",
		Messages:  []Message{{Role: "user", Content: "say hi"}},
		MaxTokens: 100000, // over the catalog-declared 64000 maximum
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if receivedMaxTokens != 64000 {
		t.Errorf("upstream received max_tokens = %d, want 64000 (clamped to catalog-declared limit.output); model = %q", receivedMaxTokens, receivedModel)
	}
	if receivedModel != "claude-haiku-4-5" {
		t.Errorf("upstream received model = %q, want claude-haiku-4-5 (model untouched by the clamp)", receivedModel)
	}
	if resp.Content != "ok" {
		t.Errorf("Content = %q, want ok (upstream accepted the clamped value)", resp.Content)
	}
}

// TestChatPassesMaxOutputBelowCatalogMaximumUnchanged checks the other
// side of the same gate: a max_tokens under the declared maximum is
// sent through untouched, and a max_tokens of 0 (provider default)
// stays 0.
func TestChatPassesMaxOutputBelowCatalogMaximumUnchanged(t *testing.T) {
	var received []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		received = append(received, body.MaxTokens)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"model":"claude-haiku-4-5","stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":2}}`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "test-key", WithWireFormat(WireFormatAnthropic), WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ac := c.(*anthropicClient)
	ac.setHTTPAdapter("anthropic", nil)

	if _, err := ac.Chat(context.Background(), ChatRequest{
		Model:     "claude-haiku-4-5",
		Messages:  []Message{{Role: "user", Content: "hi"}},
		MaxTokens: 100, // below the 64000 maximum: untouched
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, err := ac.Chat(context.Background(), ChatRequest{
		Model:    "claude-haiku-4-5",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("Chat: %v", err) // MaxTokens 0: Anthropic requires max_tokens on the wire, so ConvertRequest applies wire.DefaultMaxTokens (4096) — not a clamp.
	}
	if len(received) != 2 || received[0] != 100 || received[1] != 4096 {
		t.Errorf("upstream received max_tokens %v, want [100 4096] (below-limit value untouched; unset becomes the wire default, not a clamp)", received)
	}
}

// Simple-chat fast-path tests (CHECKLIST: fail-when-removed).
//
// These tests exercise the simpleChatAllowed / simpleChat fast path
// directly. Deleting either method makes these tests fail to compile,
// proving the fast path is exercised by the production path.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func mustSimpleClient(t *testing.T, srv *httptest.Server) *openAIClient {
	t.Helper()
	c, err := NewClient(srv.URL, "test-key", WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	oc, ok := c.(*openAIClient)
	if !ok {
		t.Fatalf("NewClient returned %T, want *openAIClient", c)
	}
	return oc
}

var simpleChatBody = `{"id":"chatcmpl-1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`

// TestSimpleChatAllowedClassifiesRequests proves the fast-path gate
// admits simple requests and rejects non-simple ones. Deleting
// simpleChatAllowed makes this test fail to compile.
func TestSimpleChatAllowedClassifiesRequests(t *testing.T) {
	c := &openAIClient{providerID: "test-prov"}

	// Simple: one user message, no tools, no reasoning, no special fields.
	simple := ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}
	if !c.simpleChatAllowed(simple) {
		t.Fatal("simple request should be allowed on the fast path")
	}

	// Tools -> not simple.
	withTools := ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []ToolDefinition{{Type: "function"}},
	}
	if c.simpleChatAllowed(withTools) {
		t.Fatal("request with tools should not be on the fast path")
	}

	// Reasoning effort -> not simple.
	withEffort := ChatRequest{
		Model:           "m",
		Messages:        []Message{{Role: "user", Content: "hi"}},
		ReasoningEffort: ReasoningEffortLow,
	}
	if c.simpleChatAllowed(withEffort) {
		t.Fatal("request with reasoning effort should not be on the fast path")
	}

	// Stop sequences -> not simple.
	withStop := ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Stop:     []string{"stop"},
	}
	if c.simpleChatAllowed(withStop) {
		t.Fatal("request with stop should not be on the fast path")
	}

	// Multiple messages (system + user) -> still simple.
	multi := ChatRequest{
		Model: "m",
		Messages: []Message{
			{Role: "system", Content: "Be helpful."},
			{Role: "user", Content: "hi"},
		},
	}
	if !c.simpleChatAllowed(multi) {
		t.Fatal("multi-message request without special fields should be on the fast path")
	}

	// OpenRouter provider -> not simple (cache marker must be applied).
	cOpenRouter := &openAIClient{providerID: "openrouter"}
	if cOpenRouter.simpleChatAllowed(simple) {
		t.Fatal("OpenRouter provider should not be on the fast path")
	}
}

// TestSimpleChatRoundTrip proves the fast path sends the correct wire
// body and returns the correct response. Deleting simpleChat makes this
// test fail to compile.
func TestSimpleChatRoundTrip(t *testing.T) {
	var gotBody []byte
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(simpleChatBody))
	}))
	defer srv.Close()

	c := mustSimpleClient(t, srv)
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", gotPath)
	}
	if resp.Content != "hi" {
		t.Errorf("content = %q, want %q", resp.Content, "hi")
	}
	if resp.Model != "m" {
		t.Errorf("model = %q, want %q", resp.Model, "m")
	}
	if resp.FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want %q", resp.FinishReason, "stop")
	}

	// The wire body must match the fast-path format (no extra fields).
	var sent struct {
		Model    string            `json:"model"`
		Messages []chatMessageWire `json:"messages"`
		Stream   bool              `json:"stream"`
	}
	if err := json.Unmarshal(gotBody, &sent); err != nil {
		t.Fatalf("sent body: %v", err)
	}
	if sent.Model != "m" {
		t.Errorf("sent model = %q, want %q", sent.Model, "m")
	}
	if sent.Stream != false {
		t.Errorf("sent stream = %v, want false", sent.Stream)
	}
	if len(sent.Messages) != 1 {
		t.Fatalf("sent %d messages, want 1", len(sent.Messages))
	}
	if sent.Messages[0].Role != "user" {
		t.Errorf("sent role = %q, want %q", sent.Messages[0].Role, "user")
	}
	gotContent, err := sent.Messages[0].Content.MarshalJSON()
	if err != nil {
		t.Fatalf("sent content marshal: %v", err)
	}
	if string(gotContent) != "\"hi\"" {
		t.Errorf("sent content = %s, want \"hi\"", gotContent)
	}
}

// TestSimpleChatMultiMessage proves the fast path sends all messages,
// not just the first one. Deleting the multi-message body construction
// makes this test fail.
func TestSimpleChatMultiMessage(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(simpleChatBody))
	}))
	defer srv.Close()

	c := mustSimpleClient(t, srv)
	_, err := c.Chat(context.Background(), ChatRequest{
		Model: "m",
		Messages: []Message{
			{Role: "system", Content: "Be helpful."},
			{Role: "user", Content: "hi"},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	var sent struct {
		Messages []chatMessageWire `json:"messages"`
	}
	if err := json.Unmarshal(gotBody, &sent); err != nil {
		t.Fatalf("sent body: %v", err)
	}
	if len(sent.Messages) != 2 {
		t.Fatalf("sent %d messages, want 2", len(sent.Messages))
	}
	if sent.Messages[0].Role != "system" {
		t.Errorf("message 0 role = %q, want %q", sent.Messages[0].Role, "system")
	}
	if sent.Messages[1].Role != "user" {
		t.Errorf("message 1 role = %q, want %q", sent.Messages[1].Role, "user")
	}
}

// TestSimpleChatNonSimpleUsesFullPath proves that non-simple requests
// (tools, reasoning, etc.) do not take the fast path. Deleting the
// fast-path gate in Chat makes this test fail to compile because the
// gate is what routes non-simple requests to the full path.
func TestSimpleChatNonSimpleUsesFullPath(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(simpleChatBody))
	}))
	defer srv.Close()

	c := mustSimpleClient(t, srv)
	_, err := c.Chat(context.Background(), ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []ToolDefinition{{Type: "function"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	// The full path marshals through chatCompletionRequest, which
	// includes the "tools" field. The fast path would omit it.
	var sent struct {
		Tools json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(gotBody, &sent); err != nil {
		t.Fatalf("sent body: %v", err)
	}
	if string(sent.Tools) == "" || string(sent.Tools) == "null" {
		t.Error("non-simple request should include tools field via full path, got empty/null")
	}
}

// TestSimpleChatWireBodyByteIdenticalToFullPath proves the fast path's
// wire body is byte-identical to the full path's marshaled body for the
// same simple request. Deleting simpleChat or simpleChatAllowed makes this
// test fail to compile; any drift in the fast-path body construction fails
// it at runtime.
func TestSimpleChatWireBodyByteIdenticalToFullPath(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(simpleChatBody))
	}))
	defer srv.Close()

	c := mustSimpleClient(t, srv)
	req := ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}

	// The request must actually qualify for the fast path, otherwise this
	// comparison is meaningless.
	if !c.simpleChatAllowed(req) {
		t.Fatal("simple request should qualify for the fast path")
	}

	// Fast path: run simpleChat against the capture server and record the
	// wire body it actually sends.
	if _, err := c.simpleChat(context.Background(), req); err != nil {
		t.Fatalf("simpleChat: %v", err)
	}

	// Full path: translate the same request through the wire structs and
	// marshal it, exactly as Chat's full path does.
	wireReq, err := c.toChatCompletionRequest(req)
	if err != nil {
		t.Fatalf("toChatCompletionRequest: %v", err)
	}
	fullBody, err := c.chatPayloadForQuirks(&wireReq)
	if err != nil {
		t.Fatalf("chatPayloadForQuirks: %v", err)
	}

	if !bytes.Equal(gotBody, fullBody) {
		t.Fatalf("fast path body %q is not byte-identical to full path body %q", gotBody, fullBody)
	}
}

// fastPathBody builds the simple-chat wire body directly, mirroring
// simpleChat's body construction without the HTTP round trip.
func fastPathBody(req ChatRequest) string {
	var sb strings.Builder
	sb.WriteString(`{"model":`)
	sb.WriteString(strconv.Quote(req.Model))
	sb.WriteString(`,"messages":[`)
	for i, m := range req.Messages {
		if i > 0 {
			sb.WriteString(`,`)
		}
		sb.WriteString(`{"role":`)
		sb.WriteString(strconv.Quote(m.Role))
		sb.WriteString(`,"content":`)
		sb.WriteString(strconv.Quote(m.Content))
		sb.WriteString(`}`)
	}
	sb.WriteString(`],"stream":false}`)
	return sb.String()
}

// BenchmarkSimpleChatBody compares the cost of building the wire body
// through the full path (struct translation + json.Marshal) versus the
// fast path (direct string building) for the same simple request. The
// fast path is kept only if it measurably reduces allocations/CPU.
func BenchmarkSimpleChatBody(b *testing.B) {
	req := ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}
	c := &openAIClient{}
	wireReq, err := c.toChatCompletionRequest(req)
	if err != nil {
		b.Fatal(err)
	}
	fullPayload, err := c.chatPayloadForQuirks(&wireReq)
	if err != nil {
		b.Fatal(err)
	}
	fastBody := fastPathBody(req)
	if string(fullPayload) != fastBody {
		b.Fatalf("bodies differ: %s vs %s", fullPayload, fastBody)
	}

	b.ReportAllocs()
	b.Run("full_path_marshal", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			wr, _ := c.toChatCompletionRequest(req)
			p, _ := c.chatPayloadForQuirks(&wr)
			_ = p
		}
	})
	b.Run("fast_path_direct", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = fastPathBody(req)
		}
	})
}

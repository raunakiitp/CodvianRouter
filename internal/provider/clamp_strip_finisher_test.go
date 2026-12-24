package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRegistryNoAdapterClientStillClamps is the identity bite: a
// client built by the registry with NO plugin HTTP adapter installed
// (the default production configuration) must still carry its
// provider ID, so the catalog max-output clamp fires. Before the
// fix, attachHTTPAdapter returned the client untouched when no
// adapter was installed, providerID stayed "", and the clamp was
// dead in production — the upstream received max_tokens 100000.
func TestRegistryNoAdapterClientStillClamps(t *testing.T) {
	var receivedMaxTokens int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		receivedMaxTokens = body.MaxTokens
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"model":"claude-haiku-4-5","stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":2}}`))
	}))
	defer srv.Close()

	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	enc, err := reg.encryptKey("test-key")
	if err != nil {
		t.Fatalf("encryptKey: %v", err)
	}
	reg.providers["anthropic"] = &Provider{
		ID:              "anthropic",
		Name:            "Anthropic",
		BaseURL:         srv.URL,
		APIKeyEncrypted: enc,
		WireFormat:      WireFormatAnthropic,
		Enabled:         true,
	}
	// Deliberately no reg.SetHTTPAdapter: identity must not depend on it.
	client, err := reg.ClientFor("anthropic")
	if err != nil {
		t.Fatalf("ClientFor: %v", err)
	}
	if _, err := client.Chat(context.Background(), ChatRequest{
		Model:     "claude-haiku-4-5",
		Messages:  []Message{{Role: "user", Content: "hi"}},
		MaxTokens: 100000, // over the catalog-declared 64000 maximum
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if receivedMaxTokens != 64000 {
		t.Errorf("upstream received max_tokens = %d, want 64000 (clamp must fire with no adapter installed)", receivedMaxTokens)
	}
}

// TestNativeWireClampBedrockCohereVertex proves the clamp is wired
// into the Bedrock, Cohere and Vertex production paths, not only
// OpenAI/Anthropic/Gemini: each upstream receives the
// catalog-declared maximum, not the over-limit request value.
func TestNativeWireClampBedrockCohereVertex(t *testing.T) {
	t.Run("bedrock", func(t *testing.T) {
		srv, mock := newBedrockMock(t)
		defer srv.Close()
		c := mustBedrockClient(t, srv)
		c.(*bedrockClient).setProviderID("bedrock")
		if _, err := c.Chat(context.Background(), ChatRequest{
			Model:     "anthropic.claude-haiku-4-5-20251001-v1:0",
			Messages:  []Message{{Role: "user", Content: "hi"}},
			MaxTokens: 100000,
		}); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		var body struct {
			InferenceConfig struct {
				MaxTokens int `json:"maxTokens"`
			} `json:"inferenceConfig"`
		}
		if err := json.Unmarshal(mock.lastBody, &body); err != nil {
			t.Fatalf("decode bedrock body: %v (%s)", err, mock.lastBody)
		}
		if body.InferenceConfig.MaxTokens != 64000 {
			t.Errorf("bedrock upstream received maxTokens = %d, want 64000", body.InferenceConfig.MaxTokens)
		}
	})
	t.Run("cohere", func(t *testing.T) {
		srv, mock := newCohereMock(t)
		defer srv.Close()
		c := mustCohereClient(t, srv)
		c.(*cohereClient).setProviderID("cohere")
		if _, err := c.Chat(context.Background(), ChatRequest{
			Model:     "command-a-03-2025",
			Messages:  []Message{{Role: "user", Content: "hi"}},
			MaxTokens: 100000,
		}); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.Unmarshal(mock.lastBody, &body); err != nil {
			t.Fatalf("decode cohere body: %v (%s)", err, mock.lastBody)
		}
		if body.MaxTokens != 8000 {
			t.Errorf("cohere upstream received max_tokens = %d, want 8000", body.MaxTokens)
		}
	})
	t.Run("vertex", func(t *testing.T) {
		_, mock, _, vc := vertexTestServers(t)
		vc.setProviderID("vertex")
		if _, err := vc.Chat(context.Background(), ChatRequest{
			Model:     "claude-haiku-4-5@20251001",
			Messages:  []Message{{Role: "user", Content: "hi"}},
			MaxTokens: 100000,
		}); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		var body struct {
			GenerationConfig struct {
				MaxOutputTokens int `json:"maxOutputTokens"`
			} `json:"generationConfig"`
		}
		if err := json.Unmarshal(mock.lastBody, &body); err != nil {
			t.Fatalf("decode vertex body: %v (%s)", err, mock.lastBody)
		}
		if body.GenerationConfig.MaxOutputTokens != 64000 {
			t.Errorf("vertex upstream received maxOutputTokens = %d, want 64000", body.GenerationConfig.MaxOutputTokens)
		}
	})
}

// TestStripRetryNativeWireChat proves the reactive strip-retry covers
// a native wire (Cohere), not only the OpenAI wire: a terminal 400
// triggers one stripped retry on the same target.
func TestStripRetryNativeWireChat(t *testing.T) {
	var hits int
	var lastBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		body, _ := io.ReadAll(r.Body)
		lastBody = string(body)
		if hits == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"unsupported parameter: temperature"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chat-2","finish_reason":"COMPLETE","message":{"role":"assistant","content":[{"type":"text","text":"stripped ok"}]},"usage":{"input_tokens":6,"output_tokens":3}}`))
	}))
	defer srv.Close()
	c := mustCohereClient(t, srv)
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:       "command-a-03-2025",
		Messages:    []Message{{Role: "user", Content: "hi"}},
		Temperature: 0.7,
		TopP:        0.9,
	})
	if err != nil {
		t.Fatalf("Chat: %v (expected the stripped retry to succeed)", err)
	}
	if resp.Content != "stripped ok" {
		t.Errorf("Content = %q, want stripped ok", resp.Content)
	}
	if hits != 2 {
		t.Errorf("hits = %d, want 2 (original + one stripped retry)", hits)
	}
	if strings.Contains(lastBody, "temperature") || strings.Contains(lastBody, `"p":`) {
		t.Errorf("retry body still carries stripped params: %s", lastBody)
	}
}

// TestStripRetryStreamBeforeFirstChunk proves the streaming scope: a
// terminal 400 before any chunk triggers one stripped retry; the
// stripped stream then delivers normally.
func TestStripRetryStreamBeforeFirstChunk(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = io.ReadAll(r.Body)
		if hits == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"unsupported parameter: temperature","type":"bad_request_error","code":400}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"x\",\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"streamed ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	c := mustClient(t, srv)
	streamer, ok := c.(ChunkStreamer)
	if !ok {
		t.Fatalf("client %T is not a ChunkStreamer", c)
	}
	var got strings.Builder
	resp, err := streamer.ChatStreamChunks(context.Background(), ChatRequest{
		Model:       "m",
		Messages:    []Message{{Role: "user", Content: "hi"}},
		Temperature: 0.7,
	}, func(chunk StreamChunk) error {
		got.WriteString(chunk.Content)
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStreamChunks: %v (expected the stripped retry to succeed)", err)
	}
	if hits != 2 {
		t.Errorf("hits = %d, want 2", hits)
	}
	if got.String() != "streamed ok" || resp.Content != "streamed ok" {
		t.Errorf("streamed %q / resp %q, want streamed ok", got.String(), resp.Content)
	}
}

// TestStripRetryStreamNoRetryAfterChunk proves the other side of the
// streaming scope: once a chunk has been emitted, a terminal 400
// stands — no re-dial, no duplicated output.
func TestStripRetryStreamNoRetryAfterChunk(t *testing.T) {
	attempts := 0
	_, err := stripRetryStream(
		ChatRequest{Model: "m", Temperature: 0.7},
		func(StreamChunk) error { return nil },
		func(req ChatRequest, onChunk func(StreamChunk) error) (*ChatResponse, error) {
			attempts++
			_ = onChunk(StreamChunk{Content: "partial"})
			return nil, &UpstreamError{StatusCode: http.StatusBadRequest, Retryable: false, Body: "boom"}
		},
	)
	if err == nil {
		t.Fatal("expected the 400 to stand after a chunk was emitted")
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1 (no retry after first chunk)", attempts)
	}
}

// TestStripRetryNotWhenNothingToStrip proves a 400 on a request with
// no temperature/top_p/stop is not retried with an identical body.
func TestStripRetryNotWhenNothingToStrip(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request","type":"bad_request_error","code":400}}`))
	}))
	defer srv.Close()
	_, err := mustClient(t, srv).Chat(context.Background(), ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		// MaxTokens keeps this off the simple-chat fast path; it is
		// not a strippable parameter.
		MaxTokens: 100,
	})
	if err == nil {
		t.Fatal("expected the 400 to propagate")
	}
	if hits != 1 {
		t.Errorf("hits = %d, want 1 (nothing to strip, no identical retry)", hits)
	}
}

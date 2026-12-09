package degrade

import (
	"context"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestReasoningReplayResponsesTarget proves lane G14: a /v1/responses
// request (EndpointResponses — a fresh create or a previous_response_id
// continuation) takes part in the reasoning replay flow exactly like a
// chat-completions request. Reasoning captured from a thinking response
// is injected onto the next matching Responses turn, and nothing is
// injected when there is no matching capture. Covers the non-streaming
// create, the streaming path, and a continuation. Sensitivity: with the
// old Responses-target exemption restored in storeReasoning and
// injectReasoning, every "injects" subtest fails (no reasoning stored /
// none injected).
func TestReasoningReplayResponsesTarget(t *testing.T) {
	ctx := context.Background()

	// responsesCreate is a fresh Responses create: the endpoint marks the
	// surface, no previous_response_id.
	responsesCreate := func(tenant string) provider.ChatRequest {
		return provider.ChatRequest{
			CallerID: tenant,
			Model:    "deepseek-chat",
			Endpoint: provider.EndpointResponses,
			Messages: []provider.Message{{Role: "user", Content: "what is 2+2?"}},
		}
	}
	// responsesFollowUp is the next Responses turn: the client replays the
	// transcript (with a tool call) but WITHOUT reasoning, as the DeepSeek/
	// Kimi contract expects the gateway to restore.
	responsesFollowUp := func(tenant string) provider.ChatRequest {
		req := m66FollowUpReq(tenant)
		req.Endpoint = provider.EndpointResponses
		return req
	}

	t.Run("create-hit-injects", func(t *testing.T) {
		f := &m66CapturingEngine{}
		se, _ := wrapTest(f, DefaultPolicy())
		se.SetReasoningCache(cache.NewReasoningCache())

		// Turn 1: a thinking response carrying reasoning + a tool call.
		f.chatResp = m66ThinkingResp()
		if _, err := se.Chat(ctx, responsesCreate("tenant-r")); err != nil {
			t.Fatalf("Responses create: %v", err)
		}
		if st := se.ReasoningCacheStats(); st.Entries == 0 {
			t.Fatalf("Responses reasoning not captured (entries=0), want stored like chat")
		}

		// Turn 2: the replay carries the transcript but no reasoning.
		f.chatResp = &provider.ChatResponse{Content: "the result is 4", Model: "deepseek-chat"}
		followUp := responsesFollowUp("tenant-r")
		origMsgs := followUp.Messages
		if _, err := se.Chat(ctx, followUp); err != nil {
			t.Fatalf("Responses follow-up: %v", err)
		}
		received := f.receivedChat()
		got := received.Messages[1].Reasoning
		if got == nil || got.ReasoningText() != "thinking about math" {
			t.Fatalf("Responses-target hit: engine received reasoning %v, want 'thinking about math' injected", got)
		}
		// Copy-on-write: the caller's own slice must be untouched.
		if origMsgs[1].Reasoning != nil {
			t.Fatalf("caller's Responses request slice mutated by injection (want copy-on-write)")
		}
	})

	t.Run("continuation-hit-injects", func(t *testing.T) {
		f := &m66CapturingEngine{}
		se, _ := wrapTest(f, DefaultPolicy())
		se.SetReasoningCache(cache.NewReasoningCache())

		f.chatResp = m66ThinkingResp()
		if _, err := se.Chat(ctx, responsesCreate("tenant-r")); err != nil {
			t.Fatalf("Responses create: %v", err)
		}

		f.chatResp = &provider.ChatResponse{Content: "the result is 4", Model: "deepseek-chat"}
		cont := responsesFollowUp("tenant-r")
		cont.PreviousResponseID = "resp_123"
		if _, err := se.Chat(ctx, cont); err != nil {
			t.Fatalf("Responses continuation: %v", err)
		}
		received := f.receivedChat()
		got := received.Messages[1].Reasoning
		if got == nil || got.ReasoningText() != "thinking about math" {
			t.Fatalf("Responses continuation: engine received reasoning %v, want it injected (continuations replay like chat)", got)
		}
	})

	t.Run("stream-hit-injects", func(t *testing.T) {
		f := &m66CapturingEngine{}
		se, _ := wrapTest(f, DefaultPolicy())
		se.SetReasoningCache(cache.NewReasoningCache())

		// Capture from a streaming thinking response.
		f.streamResp = m66ThinkingResp()
		if _, err := se.ChatStream(ctx, responsesCreate("tenant-r"), func(string) error { return nil }); err != nil {
			t.Fatalf("Responses create stream: %v", err)
		}
		if st := se.ReasoningCacheStats(); st.Entries == 0 {
			t.Fatalf("Responses streaming reasoning not captured (entries=0), want stored")
		}

		f.streamResp = &provider.ChatResponse{Content: "the result is 4", Model: "deepseek-chat"}
		if _, err := se.ChatStream(ctx, responsesFollowUp("tenant-r"), func(string) error { return nil }); err != nil {
			t.Fatalf("Responses follow-up stream: %v", err)
		}
		f.mu.Lock()
		received := f.lastStreamReq
		f.mu.Unlock()
		got := received.Messages[1].Reasoning
		if got == nil || got.ReasoningText() != "thinking about math" {
			t.Fatalf("Responses-target stream hit: engine received reasoning %v, want it injected", got)
		}
	})

	t.Run("miss-injects-nothing", func(t *testing.T) {
		f := &m66CapturingEngine{}
		se, _ := wrapTest(f, DefaultPolicy())
		se.SetReasoningCache(cache.NewReasoningCache())

		// No capture happened: a bare Responses follow-up must not pick up
		// any reasoning, and nothing may be stored.
		f.chatResp = &provider.ChatResponse{Content: "the result is 4", Model: "deepseek-chat"}
		if _, err := se.Chat(ctx, responsesFollowUp("tenant-r")); err != nil {
			t.Fatalf("Responses follow-up (miss): %v", err)
		}
		received := f.receivedChat()
		if received.Messages[1].Reasoning != nil {
			t.Fatalf("Responses-target miss: reasoning injected with no capture: %v", received.Messages[1].Reasoning)
		}
		if st := se.ReasoningCacheStats(); st.Entries != 0 {
			t.Fatalf("miss stored %d entries, want 0", st.Entries)
		}
	})
}

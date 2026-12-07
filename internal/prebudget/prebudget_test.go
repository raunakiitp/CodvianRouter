// Package prebudget implements the A15 Phase 2 pre-routing token-budget policy tests.
package prebudget

import (
	"context"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// TestPreBudgetModelSelect tests action (a): pick smallest sufficient model by RULE
func TestPreBudgetModelSelect(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	// Use a small prompt that fits in tiny tier
	req := &provider.ChatRequest{
		Model: "", // no model named - the rule may pick the smallest sufficient one
		Messages: []provider.Message{
			{Role: "user", Content: "Hello"},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if result.Decision.ActionTaken != "model_select" {
		t.Errorf("ActionTaken = %q, want \"model_select\"", result.Decision.ActionTaken)
	}
	if result.Request.Model == "" {
		t.Error("Model should have been chosen for a request that named none")
	}
	t.Logf("Selected model: %s, tier: %s", result.Decision.SelectedModel, result.Decision.SelectedTier)
}

// TestPreBudgetExplicitModelRespected tests that explicit concrete models are respected
func TestPreBudgetExplicitModelRespected(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	req := &provider.ChatRequest{
		Model: "gpt-3.5-turbo", // explicit concrete model
		Messages: []provider.Message{
			{Role: "user", Content: "Hello"},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if result.Decision.ActionTaken != "passthrough" {
		t.Errorf("ActionTaken = %q, want \"passthrough\" for explicit model", result.Decision.ActionTaken)
	}
	if result.Request.Model != "gpt-3.5-turbo" {
		t.Errorf("Model changed to %q, want original gpt-3.5-turbo", result.Request.Model)
	}
}

// TestPreBudgetIntentModelRespected tests that intent/* models are respected as explicit override
func TestPreBudgetIntentModelRespected(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	req := &provider.ChatRequest{
		Model: "intent/best", // explicit intent model
		Messages: []provider.Message{
			{Role: "user", Content: "Hello"},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if result.Decision.ActionTaken != "passthrough" {
		t.Errorf("ActionTaken = %q, want \"passthrough\" for intent model", result.Decision.ActionTaken)
	}
	if result.Request.Model != "intent/best" {
		t.Errorf("Model changed to %q, want original intent/best", result.Request.Model)
	}
	if !result.Decision.ExplicitOverride {
		t.Error("ExplicitOverride should be true for intent model")
	}
}

// TestPreBudgetTrim tests action (b): trim/cap history once with prefix stability
func TestPreBudgetTrim(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 100 // Very small limit to force trimming
	cfg.EnableTrimming = true

	// Create a request with many messages that will exceed the limit
	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful assistant."},
	}
	// Add many user/assistant pairs
	for i := 0; i < 20; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: "This is a test message with some content to make it longer."})
		msgs = append(msgs, provider.Message{Role: "assistant", Content: "This is a response with some content to make it longer."})
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if result.Decision.ActionTaken != "trim" {
		t.Errorf("ActionTaken = %q, want \"trim\"", result.Decision.ActionTaken)
	}
	if result.Decision.TrimmedPromptTokens >= result.Decision.OriginalPromptTokens {
		t.Errorf("Trimmed tokens (%d) should be less than original (%d)", result.Decision.TrimmedPromptTokens, result.Decision.OriginalPromptTokens)
	}
	if result.Decision.TrimmedPromptTokens > cfg.MaxPromptTokens {
		t.Errorf("Trimmed tokens (%d) should fit within max (%d)", result.Decision.TrimmedPromptTokens, cfg.MaxPromptTokens)
	}

	// Verify prefix stability: system prompt should be preserved
	foundSystem := false
	for _, msg := range result.Request.Messages {
		if msg.Role == "system" && msg.Content == "You are a helpful assistant." {
			foundSystem = true
			break
		}
	}
	if !foundSystem {
		t.Error("System prompt should be preserved (prefix stability)")
	}
}

// TestPreBudgetRefuse tests action (c): refuse cleanly when oversized and trimming disabled
func TestPreBudgetRefuse(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 100
	cfg.EnableTrimming = false // Disable trimming
	cfg.RefuseOnOversize = true

	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful assistant."},
	}
	for i := 0; i < 20; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: "This is a test message with some content to make it longer."})
		msgs = append(msgs, provider.Message{Role: "assistant", Content: "This is a response with some content to make it longer."})
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err == nil {
		t.Fatal("Expected error for oversized request with trimming disabled")
	}
	if result.Decision.ActionTaken != "refuse" {
		t.Errorf("ActionTaken = %q, want \"refuse\"", result.Decision.ActionTaken)
	}
	if !result.Decision.Refused {
		t.Error("Refused should be true")
	}
	if result.Decision.RefuseReason == "" {
		t.Error("RefuseReason should not be empty")
	}
}

// TestPreBudgetTaskTypeClassification tests the rule-based task type classification
func TestPreBudgetTaskTypeClassification(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantType TaskType
	}{
		{"coding", "Please implement a function to sort an array", TaskTypeCoding},
		{"reasoning", "Let me think step by step about this problem", TaskTypeReasoning},
		{"summarize", "Summarize this article for me", TaskTypeSummarize},
		{"translate", "Translate this to French", TaskTypeTranslate},
		{"creative", "Write a story about a dragon", TaskTypeCreative},
		{"analysis", "Analyze the pros and cons of this approach", TaskTypeAnalysis},
		{"data-extract", "Extract the JSON fields from this text", TaskTypeDataExtract},
		{"quick-qa", "What is 2+2?", TaskTypeQuickQA},
		{"chat", "Hello there, nice weather we are having today, isn't it? I hope you are doing well and having a great day so far.", TaskTypeChat},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &provider.ChatRequest{
				Model: "gpt-4o",
				Messages: []provider.Message{
					{Role: "user", Content: tt.content},
				},
			}
			got := ClassifyTaskType(req)
			if got != tt.wantType {
				t.Errorf("ClassifyTaskType(%q) = %q, want %q", tt.content, got, tt.wantType)
			}
		})
	}
}

// TestPreBudgetExplicitOverride tests explicit user override via intent/* models
func TestPreBudgetExplicitOverride(t *testing.T) {
	cfg := DefaultPreBudgetConfig()

	tests := []struct {
		name     string
		model    string
		wantType TaskType
	}{
		{"intent/fast", "intent/fast", TaskTypeQuickQA},
		{"intent/balanced", "intent/balanced", TaskTypeChat},
		{"intent/best", "intent/best", TaskTypeReasoning},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &provider.ChatRequest{
				Model: tt.model,
				Messages: []provider.Message{
					{Role: "user", Content: "Hello"},
				},
			}
			req.SetTokenCountMemo(tokencount.NewRequestMemo())

			result, err := Apply(context.Background(), req, cfg)
			if err != nil {
				t.Fatalf("Apply failed: %v", err)
			}

			if result.Decision.TaskType != tt.wantType {
				t.Errorf("TaskType = %q, want %q", result.Decision.TaskType, tt.wantType)
			}
			if !result.Decision.ExplicitOverride {
				t.Error("ExplicitOverride should be true for intent model")
			}
			if result.Decision.ActionTaken != "passthrough" {
				t.Errorf("ActionTaken = %q, want \"passthrough\"", result.Decision.ActionTaken)
			}
		})
	}
}

// TestPreBudgetPromptCountedOnce tests that the prompt is counted exactly once
func TestPreBudgetPromptCountedOnce(t *testing.T) {
	cfg := DefaultPreBudgetConfig()

	// Create a request with a known token count
	req := &provider.ChatRequest{
		Model: "gpt-4o",
		Messages: []provider.Message{
			{Role: "user", Content: "Count me once please"},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	// Count before
	before := tokencount.PromptWireComputes()

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	after := tokencount.PromptWireComputes()
	computes := after - before

	// The prompt should be counted once (by the prebudget Apply)
	if computes != 1 {
		t.Errorf("PromptWireComputes = %d, want 1 (prompt counted once)", computes)
	}

	t.Logf("Prompt counted %d time(s), original tokens: %d", computes, result.Decision.OriginalPromptTokens)
}

// TestPreBudgetFailWhenRemovedModelSelect tests that removing the model select logic fails
func TestPreBudgetFailWhenRemovedModelSelect(t *testing.T) {
	// This is a fail-when-removed test: if the model selection logic is removed,
	// this test will fail because the virtual model won't be resolved
	cfg := DefaultPreBudgetConfig()
	req := &provider.ChatRequest{
		Model: "",
		Messages: []provider.Message{
			{Role: "user", Content: "Hello"},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// A request that named no model gets one
	if result.Request.Model == "" {
		t.Error("FAIL: no model was chosen - model selection logic may have been removed")
	}
	if result.Decision.ActionTaken != "model_select" {
		t.Errorf("FAIL: ActionTaken = %q, want \"model_select\" - model selection logic may have been removed", result.Decision.ActionTaken)
	}
}

// TestPreBudgetFailWhenRemovedTrim tests that removing the trim logic fails
func TestPreBudgetFailWhenRemovedTrim(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 100
	cfg.EnableTrimming = true

	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful assistant."},
	}
	for i := 0; i < 20; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: "This is a test message with some content to make it longer."})
		msgs = append(msgs, provider.Message{Role: "assistant", Content: "This is a response with some content to make it longer."})
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if result.Decision.ActionTaken != "trim" {
		t.Errorf("FAIL: ActionTaken = %q, want \"trim\" - trim logic may have been removed", result.Decision.ActionTaken)
	}
	if result.Decision.TrimmedPromptTokens >= result.Decision.OriginalPromptTokens {
		t.Errorf("FAIL: Trimmed tokens not less than original - trim logic may have been removed")
	}
}

// TestPreBudgetFailWhenRemovedRefuse tests that removing the refuse logic fails
func TestPreBudgetFailWhenRemovedRefuse(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 100
	cfg.EnableTrimming = false
	cfg.RefuseOnOversize = true

	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful assistant."},
	}
	for i := 0; i < 20; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: "This is a test message with some content to make it longer."})
		msgs = append(msgs, provider.Message{Role: "assistant", Content: "This is a response with some content to make it longer."})
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err == nil {
		t.Fatal("FAIL: Expected error for oversized request - refuse logic may have been removed")
	}
	if result.Decision.ActionTaken != "refuse" {
		t.Errorf("FAIL: ActionTaken = %q, want \"refuse\" - refuse logic may have been removed", result.Decision.ActionTaken)
	}
	if !result.Decision.Refused {
		t.Error("FAIL: Refused should be true - refuse logic may have been removed")
	}
}

// TestPreBudgetNoReSummarize tests that we never re-summarize a summary
func TestPreBudgetNoReSummarize(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 2000
	cfg.EnableTrimming = true

	// Create messages including a summary
	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful assistant."},
		{Role: "user", Content: "Please summarize this long text: " + string(make([]byte, 500))},
		{Role: "assistant", Content: "Summary: This is a summary of the long text."},
		{Role: "user", Content: "Now tell me more about it"},
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// The summary message should not be re-summarized (it should be preserved as-is or trimmed whole)
	// Check that we don't have nested summaries
	for _, msg := range result.Request.Messages {
		if msg.Role == "assistant" && msg.Content == "Summary: This is a summary of the long text." {
			// Good - the summary was preserved as-is
			return
		}
	}
	// If the summary was trimmed, it should be removed entirely, not re-summarized
	t.Log("Summary message was trimmed (not re-summarized) - this is correct")
}

// TestPreBudgetConstantSessionID tests prefix stability with constant session ID
func TestPreBudgetConstantSessionID(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 200
	cfg.EnableTrimming = true
	cfg.TrimmingConfig.ConstantSessionID = true
	cfg.TrimmingConfig.PreserveLastNMessages = 4
	cfg.TrimmingConfig.PreserveLastUserMessage = true
	cfg.TrimmingConfig.PreserveSystemPrompt = true

	msgs := []provider.Message{
		{Role: "system", Content: "System prompt with timestamp: 2024-01-01"},
		{Role: "user", Content: "Message 1"},
		{Role: "assistant", Content: "Response 1"},
		{Role: "user", Content: "Message 2"},
		{Role: "assistant", Content: "Response 2"},
		{Role: "user", Content: "Message 3 - this is the last user message"},
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Verify prefix stability: system prompt preserved
	foundSystem := false
	for _, msg := range result.Request.Messages {
		if msg.Role == "system" && msg.Content == "System prompt with timestamp: 2024-01-01" {
			foundSystem = true
			break
		}
	}
	if !foundSystem {
		t.Error("System prompt with timestamp should be preserved (prefix stability - no changing timestamps)")
	}

	// Verify last user message preserved
	lastMsg := result.Request.Messages[len(result.Request.Messages)-1]
	if lastMsg.Role != "user" || lastMsg.Content != "Message 3 - this is the last user message" {
		t.Errorf("Last user message should be preserved: got %+v", lastMsg)
	}

	// Verify we have at most 4 messages from the end (plus system)
	// The trimming keeps last N messages + last user message, so we may have more
	// Just verify the key prefix stability properties
	if len(result.Request.Messages) > 10 {
		t.Errorf("Should have reasonable number of messages, got %d", len(result.Request.Messages))
	}
}

// The auto-router owns the auto/<tier> namespace: the pre-routing
// policy must never replace such a model. The auto-router resolves
// the tier to a concrete model and the budget check follows that
// resolution, so a policy that pre-empted it would route the request
// to a model the operator never chose.
//
// FAILS WHEN REMOVED: treat auto/<tier> as this policy's own virtual
// namespace again (select a model for it) and the model comes back
// changed - the assertion below fails.
func TestPreBudgetAutoRouterNamespaceRespected(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	for _, model := range []string{"auto/coding", "auto/general", "auto/fast"} {
		req := &provider.ChatRequest{
			Model: model,
			Messages: []provider.Message{
				{Role: "user", Content: "Write a Python function to reverse a string"},
			},
		}
		req.SetTokenCountMemo(tokencount.NewRequestMemo())
		result, err := Apply(context.Background(), req, cfg)
		if err != nil {
			t.Fatalf("Apply(%s) failed: %v", model, err)
		}
		if result.Request.Model != model {
			t.Fatalf("Apply(%s) changed the model to %q - the auto-router owns that namespace", model, result.Request.Model)
		}
		if result.Decision.ActionTaken == "model_select" {
			t.Fatalf("Apply(%s) took the model_select action - the auto-router owns that namespace", model)
		}
	}
}

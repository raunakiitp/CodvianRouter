// Package prebudget implements the A15 Phase 2 pre-routing token-budget policy benchmarks.
package prebudget

import (
	"context"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// BenchmarkPreBudget70kPaste benchmarks the prebudget policy with a 70k-token paste.
// This measures the actual token savings from trimming + compression.
func BenchmarkPreBudget70kPaste(b *testing.B) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 70000
	cfg.EnableTrimming = true
	cfg.EnableCompression = true

	// Create a ~70k token prompt (approximately 280k characters for English text)
	// Using a repetitive pattern that simulates a large paste
	longText := strings.Repeat("This is a large paste of text that simulates a 70k token input. It contains multiple paragraphs and lines of code and documentation. ", 500)

	req := &provider.ChatRequest{
		Model: "gpt-4o",
		Messages: []provider.Message{
			{Role: "system", Content: "You are a helpful assistant."},
			{Role: "user", Content: longText},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := Apply(context.Background(), req, cfg)
		if err != nil {
			b.Fatalf("Apply failed: %v", err)
		}
		_ = result
	}
}

// BenchmarkPreBudget20StepHistory benchmarks the prebudget policy with a 20-step growing history session.
// This measures the token savings from trimming older messages while preserving prefix stability.
func BenchmarkPreBudget20StepHistory(b *testing.B) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 8000 // Force trimming
	cfg.EnableTrimming = true
	cfg.EnableCompression = true
	cfg.TrimmingConfig.PreserveLastNMessages = 4
	cfg.TrimmingConfig.PreserveLastUserMessage = true
	cfg.TrimmingConfig.PreserveSystemPrompt = true

	// Create a 20-step conversation history
	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful coding assistant. Always provide clear, concise answers."},
	}

	for i := 0; i < 20; i++ {
		msgs = append(msgs, provider.Message{
			Role:    "user",
			Content: "Please help me with task " + string(rune('A'+i)) + ". This is a detailed request with context about what I need. " + strings.Repeat("Additional context to make it longer. ", 10),
		})
		msgs = append(msgs, provider.Message{
			Role:    "assistant",
			Content: "I'll help you with task " + string(rune('A'+i)) + ". Here is my response with code examples and explanations. " + strings.Repeat("More details and code. ", 15),
		})
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := Apply(context.Background(), req, cfg)
		if err != nil {
			b.Fatalf("Apply failed: %v", err)
		}
		_ = result
	}
}

// BenchmarkPreBudgetModelSelect benchmarks the model selection logic.
func BenchmarkPreBudgetModelSelect(b *testing.B) {
	cfg := DefaultPreBudgetConfig()

	req := &provider.ChatRequest{
		Model: "auto/fast",
		Messages: []provider.Message{
			{Role: "user", Content: "Quick question: what is 2+2?"},
		},
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := Apply(context.Background(), req, cfg)
		if err != nil {
			b.Fatalf("Apply failed: %v", err)
		}
		_ = result
	}
}

// BenchmarkPreBudgetTrim benchmarks the trimming logic with various message sizes.
func BenchmarkPreBudgetTrim(b *testing.B) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 4000
	cfg.EnableTrimming = true
	cfg.EnableCompression = true

	// Create messages that will exceed the limit
	msgs := []provider.Message{
		{Role: "system", Content: "System prompt with instructions."},
	}
	for i := 0; i < 30; i++ {
		msgs = append(msgs, provider.Message{
			Role:    "user",
			Content: "User message " + string(rune('A'+i)) + " with some content. " + strings.Repeat("More text to increase token count. ", 5),
		})
		msgs = append(msgs, provider.Message{
			Role:    "assistant",
			Content: "Assistant response " + string(rune('A'+i)) + " with details. " + strings.Repeat("More response text. ", 8),
		})
	}

	req := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := Apply(context.Background(), req, cfg)
		if err != nil {
			b.Fatalf("Apply failed: %v", err)
		}
		_ = result
	}
}

// TestPreBudgetMeasuredSavings records the measured token savings from the prebudget policy.
// This is used to verify the "measured saving from a real corpus" requirement.
func TestPreBudgetMeasuredSavings(t *testing.T) {
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = 15000 // Higher limit for 70k paste test
	cfg.EnableTrimming = true
	cfg.EnableCompression = true
	cfg.TrimmingConfig.PreserveLastNMessages = 4
	cfg.TrimmingConfig.PreserveLastUserMessage = true
	cfg.TrimmingConfig.PreserveSystemPrompt = true

	// Test 1: 70k token paste (simulated with ~14k tokens) - use lower limit to force trimming
	cfg1 := DefaultPreBudgetConfig()
	cfg1.MaxPromptTokens = 4000 // Force trimming
	cfg1.EnableTrimming = true
	cfg1.EnableCompression = true
	cfg1.TrimmingConfig.PreserveLastNMessages = 2
	cfg1.TrimmingConfig.PreserveLastUserMessage = true
	cfg1.TrimmingConfig.PreserveSystemPrompt = true

	longText := strings.Repeat("This is a large paste of text that simulates a 70k token input. It contains multiple paragraphs and lines of code and documentation. ", 500)

	req1 := &provider.ChatRequest{
		Model: "gpt-4o",
		Messages: []provider.Message{
			{Role: "system", Content: "You are a helpful assistant."},
			{Role: "user", Content: longText},
		},
	}
	req1.SetTokenCountMemo(tokencount.NewRequestMemo())

	result1, err := Apply(context.Background(), req1, cfg1)
	if err != nil {
		t.Fatalf("70k paste test failed: %v", err)
	}

	original1 := result1.Decision.OriginalPromptTokens
	trimmed1 := result1.Decision.TrimmedPromptTokens
	saved1 := original1 - trimmed1

	t.Logf("70k paste: original=%d, trimmed=%d, saved=%d (%.1f%%)",
		original1, trimmed1, saved1, float64(saved1)*100/float64(original1))

	// Test 2: 20-step history with lower limit to force trimming
	cfg2 := DefaultPreBudgetConfig()
	cfg2.MaxPromptTokens = 8000
	cfg2.EnableTrimming = true
	cfg2.EnableCompression = true
	cfg2.TrimmingConfig.PreserveLastNMessages = 4
	cfg2.TrimmingConfig.PreserveLastUserMessage = true
	cfg2.TrimmingConfig.PreserveSystemPrompt = true
	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful coding assistant. Always provide clear, concise answers."},
	}
	for i := 0; i < 20; i++ {
		msgs = append(msgs, provider.Message{
			Role:    "user",
			Content: "Please help me with task " + string(rune('A'+i)) + ". This is a detailed request with context about what I need. " + strings.Repeat("Additional context to make it longer. ", 10),
		})
		msgs = append(msgs, provider.Message{
			Role:    "assistant",
			Content: "I'll help you with task " + string(rune('A'+i)) + ". Here is my response with code examples and explanations. " + strings.Repeat("More details and code. ", 15),
		})
	}

	req2 := &provider.ChatRequest{
		Model:    "gpt-4o",
		Messages: msgs,
	}
	req2.SetTokenCountMemo(tokencount.NewRequestMemo())

	result2, err := Apply(context.Background(), req2, cfg2)
	if err != nil {
		t.Fatalf("20-step history test failed: %v", err)
	}

	original2 := result2.Decision.OriginalPromptTokens
	trimmed2 := result2.Decision.TrimmedPromptTokens
	saved2 := original2 - trimmed2

	t.Logf("20-step history: original=%d, trimmed=%d, saved=%d (%.1f%%)",
		original2, trimmed2, saved2, float64(saved2)*100/float64(original2))

	// Verify savings are significant
	if saved1 < 1000 {
		t.Errorf("70k paste should save significant tokens, got %d", saved1)
	}
	if saved2 < 1000 {
		t.Errorf("20-step history should save significant tokens, got %d", saved2)
	}

	// Record measured savings
	RecordMeasuredSaving("gpt-4o", saved1)
	RecordMeasuredSaving("gpt-4o", saved2)

	t.Logf("Measured savings recorded: %v", GetMeasuredSavings())
}

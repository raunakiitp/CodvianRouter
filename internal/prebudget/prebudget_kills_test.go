package prebudget

import (
	"context"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// Boundary and direction pins for the prebudget policy. Each test
// holds one exact edge of the rule table so a flipped comparison, a
// reversed scan or a negated suitability check changes the answer.

func TestClassifyScansFromTheLastMessageBackwards(t *testing.T) {
	// The LAST message is a system message; classification must walk
	// backwards past it to the user message before it.
	req := &provider.ChatRequest{Messages: []provider.Message{
		{Role: "user", Content: "please debug this code"},
		{Role: "system", Content: "you are a helpful assistant"},
	}}
	if got := ClassifyTaskType(req); got != TaskTypeCoding {
		t.Errorf("ClassifyTaskType = %q, want %q (the scan must reach the user message behind the system one)", got, TaskTypeCoding)
	}
}

func TestClassifyUsesAssistantMessageWhenItIsLast(t *testing.T) {
	// The last user/assistant message is the assistant's; its content
	// decides, not the earlier user message's.
	req := &provider.ChatRequest{Messages: []provider.Message{
		{Role: "user", Content: "hello there friend"},
		{Role: "assistant", Content: "let me debug the code for you"},
	}}
	if got := ClassifyTaskType(req); got != TaskTypeCoding {
		t.Errorf("ClassifyTaskType = %q, want %q (the last assistant message decides)", got, TaskTypeCoding)
	}
	// A trailing system message must not become the classified text:
	// with the assistant's coding message last-but-one, the answer is
	// still coding, never the system prompt's words.
	req2 := &provider.ChatRequest{Messages: []provider.Message{
		{Role: "assistant", Content: "let me debug the code for you"},
		{Role: "system", Content: "summarize everything briefly"},
	}}
	if got := ClassifyTaskType(req2); got != TaskTypeCoding {
		t.Errorf("ClassifyTaskType = %q, want %q (a system message is never the classified text)", got, TaskTypeCoding)
	}
}

func TestClassifyQuickQABoundaryAt100Chars(t *testing.T) {
	// Exactly 100 characters is NOT "very short": the boundary is
	// len < 100 for quick-qa, so 100 lands on chat and 99 on quick-qa.
	exact := strings.Repeat("a", 100)
	req := &provider.ChatRequest{Messages: []provider.Message{{Role: "user", Content: exact}}}
	if got := ClassifyTaskType(req); got != TaskTypeChat {
		t.Errorf("100-char message classified %q, want %q", got, TaskTypeChat)
	}
	under := strings.Repeat("a", 99)
	req2 := &provider.ChatRequest{Messages: []provider.Message{{Role: "user", Content: under}}}
	if got := ClassifyTaskType(req2); got != TaskTypeQuickQA {
		t.Errorf("99-char message classified %q, want %q", got, TaskTypeQuickQA)
	}
}

func TestClassifyKeywordPrecedenceCodingBeforeAnalysis(t *testing.T) {
	// Both a coding and an analysis keyword: coding is checked first.
	req := &provider.ChatRequest{Messages: []provider.Message{
		{Role: "user", Content: "analyze this code and compare the approaches"},
	}}
	if got := ClassifyTaskType(req); got != TaskTypeCoding {
		t.Errorf("ClassifyTaskType = %q, want %q (coding keywords win over analysis)", got, TaskTypeCoding)
	}
}

func TestClassifyUnknownIntentTierFallsThroughToContent(t *testing.T) {
	req := &provider.ChatRequest{
		Model:    "intent/turbo",
		Messages: []provider.Message{{Role: "user", Content: "translate this in french please"}},
	}
	if got := ClassifyTaskType(req); got != TaskTypeTranslate {
		t.Errorf("ClassifyTaskType = %q, want %q (an unknown intent tier falls through to content rules)", got, TaskTypeTranslate)
	}
}

func TestSelectModelByTierEmptyExplicitMappingIgnored(t *testing.T) {
	// A task-type mapping to the empty string is no mapping: the tier
	// rules decide instead of returning an empty "explicit" model.
	cfg := DefaultPreBudgetConfig()
	cfg.TaskTypeToModelMap[TaskTypeCoding] = ""
	model, tier, fits := selectModelByTier(cfg, 100, TaskTypeCoding)
	if !fits || model == "" || tier == "explicit" {
		t.Errorf("selectModelByTier = (%q, %q, %v), want a tier model with fits=true", model, tier, fits)
	}
}

func TestSelectModelByTierExactTierBoundary(t *testing.T) {
	// Tokens exactly at a tier's maximum fit that tier (<=, not <).
	cfg := DefaultPreBudgetConfig()
	model, tier, fits := selectModelByTier(cfg, 1024, TaskTypeQuickQA)
	if !fits || tier != "tiny" || model != "gpt-3.5-turbo" {
		t.Errorf("1024 tokens: got (%q, %q, %v), want (gpt-3.5-turbo, tiny, true)", model, tier, fits)
	}
	// One token over moves to the next suitable tier.
	_, tier2, fits2 := selectModelByTier(cfg, 1025, TaskTypeQuickQA)
	if !fits2 || tier2 != "small" {
		t.Errorf("1025 tokens: got tier %q fits %v, want (small, true)", tier2, fits2)
	}
}

func TestSelectModelByTierEmptyTaskTypesMeansAnyTask(t *testing.T) {
	// A tier with no task-type list is suitable for every task type.
	cfg := &PreBudgetConfig{
		TokenBudgetTiers:   []TokenBudgetTier{{Name: "any", MaxTokens: 100, Model: "m-any"}},
		TaskTypeToModelMap: map[TaskType]string{},
	}
	model, tier, fits := selectModelByTier(cfg, 50, TaskTypeCoding)
	if !fits || model != "m-any" || tier != "any" {
		t.Errorf("selectModelByTier = (%q, %q, %v), want (m-any, any, true)", model, tier, fits)
	}
}

func TestSelectModelByTierUnsuitableTierSkipped(t *testing.T) {
	// A tier that fits the tokens but not the task type is skipped.
	cfg := &PreBudgetConfig{
		TokenBudgetTiers: []TokenBudgetTier{
			{Name: "chat-only", MaxTokens: 1000, Model: "m-chat", TaskTypes: []TaskType{TaskTypeChat}},
			{Name: "coding", MaxTokens: 1000, Model: "m-code", TaskTypes: []TaskType{TaskTypeCoding}},
		},
		TaskTypeToModelMap: map[TaskType]string{},
	}
	model, tier, fits := selectModelByTier(cfg, 10, TaskTypeCoding)
	if !fits || model != "m-code" || tier != "coding" {
		t.Errorf("selectModelByTier = (%q, %q, %v), want (m-code, coding, true)", model, tier, fits)
	}
}

func TestSelectModelByTierNoTiersNoModel(t *testing.T) {
	cfg := &PreBudgetConfig{TaskTypeToModelMap: map[TaskType]string{}}
	model, tier, fits := selectModelByTier(cfg, 10, TaskTypeChat)
	if fits || model != "" || tier != "" {
		t.Errorf("selectModelByTier with no tiers = (%q, %q, %v), want (\"\", \"\", false)", model, tier, fits)
	}
}

func TestSelectModelByTierOverflowReturnsLargestUnfit(t *testing.T) {
	// No tier fits: the largest tier's model comes back with
	// fits=false, never a smaller tier's.
	cfg := DefaultPreBudgetConfig()
	model, tier, fits := selectModelByTier(cfg, 200000, TaskTypeCoding)
	if fits || tier != "xlarge" || model != "gpt-4o-128k" {
		t.Errorf("selectModelByTier overflow = (%q, %q, %v), want (gpt-4o-128k, xlarge, false)", model, tier, fits)
	}
}

func TestTrimMessagesExactFitIsNotTrimmed(t *testing.T) {
	// A prompt whose token count EQUALS the limit already fits
	// (<=, not <): every message survives untouched.
	msgs := []provider.Message{
		{Role: "system", Content: "you are helpful"},
		{Role: "user", Content: "first question here"},
		{Role: "assistant", Content: "first answer here"},
		{Role: "user", Content: "second question here"},
		{Role: "assistant", Content: "second answer here"},
		{Role: "user", Content: "third question here"},
		{Role: "assistant", Content: "third answer here"},
		{Role: "user", Content: "fourth question here"},
	}
	count, err := tokencount.CountPrompt("gpt-4o", msgs)
	if err != nil {
		t.Fatalf("CountPrompt: %v", err)
	}
	out, tokens, err := trimMessages(msgs, TrimmingConfig{PreserveSystemPrompt: true, PreserveLastNMessages: 2, PreserveLastUserMessage: true}, count.Tokens, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if tokens != count.Tokens || len(out) != len(msgs) {
		t.Errorf("exact fit: got %d messages / %d tokens, want %d messages / %d tokens (no trim at the boundary)", len(out), tokens, len(msgs), count.Tokens)
	}
}

func TestTrimMessagesEmptyInput(t *testing.T) {
	out, tokens, err := trimMessages(nil, TrimmingConfig{}, 100, "gpt-4o")
	if err != nil || tokens != 0 || len(out) != 0 {
		t.Errorf("trimMessages(nil) = (%v, %d, %v), want (empty, 0, nil)", out, tokens, err)
	}
}

func TestTrimMessagesToolResultCapBoundary(t *testing.T) {
	// A tool result exactly AT the cap is kept whole; one character
	// over is capped with the truncation marker.
	long := strings.Repeat("x", 500)
	msgs := []provider.Message{
		{Role: "user", Content: "run the tool please now"},
		{Role: "tool", Content: long, ToolCallID: "call-1"},
		{Role: "user", Content: strings.Repeat("y", 4000)},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 3, PreserveLastUserMessage: true, MaxToolResultChars: 500}
	out, _, err := trimMessages(msgs, cfg, 50, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	for _, m := range out {
		if m.Role == "tool" && m.Content != long {
			t.Errorf("tool result at exactly the cap was modified: len=%d, want %d untruncated", len(m.Content), len(long))
		}
	}
	over := strings.Repeat("x", 501)
	msgs[1].Content = over
	out2, _, err := trimMessages(msgs, cfg, 50, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	found := false
	for _, m := range out2 {
		if m.Role == "tool" {
			found = true
			if !strings.HasSuffix(m.Content, "[...truncated]") || len(m.Content) != 500+len("[...truncated]") {
				t.Errorf("tool result one over the cap: len=%d, want capped at 500 + marker", len(m.Content))
			}
		}
	}
	if !found {
		t.Error("tool message missing from trimmed output")
	}
}

func TestTrimMessagesPreservesLastUserMessage(t *testing.T) {
	// The last user message is early, followed by assistant turns.
	// PreserveLastUserMessage must keep it even when PreserveLastN
	// alone would drop it.
	big := strings.Repeat("word ", 400)
	msgs := []provider.Message{
		{Role: "user", Content: "the important question " + big},
		{Role: "assistant", Content: "answer one " + big},
		{Role: "assistant", Content: "answer two " + big},
		{Role: "assistant", Content: "answer three " + big},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 1, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 100, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	found := false
	for _, m := range out {
		if strings.HasPrefix(m.Content, "the important question") {
			found = true
		}
	}
	if !found {
		t.Errorf("last user message dropped by trimming (out=%d messages)", len(out))
	}
}

func TestTrimMessagesNoUserMessageKeepsOnlyLastN(t *testing.T) {
	// With no user message at all, PreserveLastUserMessage must not
	// widen the keep set: only the last N survive.
	big := strings.Repeat("word ", 400)
	msgs := []provider.Message{
		{Role: "assistant", Content: "one " + big},
		{Role: "assistant", Content: "two " + big},
		{Role: "assistant", Content: "three " + big},
		{Role: "assistant", Content: "four " + big},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 1, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 100, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if len(out) != 1 || !strings.HasPrefix(out[0].Content, "four") {
		t.Errorf("no-user trim kept %d messages, want only the last one", len(out))
	}
}

func TestTrimMessagesSystemPromptPreservedOnceAtFront(t *testing.T) {
	// The first system message is preserved exactly once, at the
	// front; a second system message is not promoted, and the
	// preserved one is not duplicated by the tail pass.
	big := strings.Repeat("word ", 400)
	msgs := []provider.Message{
		{Role: "system", Content: "the system prompt"},
		{Role: "user", Content: "question " + big},
		{Role: "system", Content: "a later system note"},
		{Role: "assistant", Content: "answer " + big},
		{Role: "user", Content: "follow up " + big},
	}
	cfg := TrimmingConfig{PreserveSystemPrompt: true, PreserveLastNMessages: 2, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 100, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if len(out) == 0 || out[0].Content != "the system prompt" {
		t.Fatalf("trimmed output does not start with the preserved system prompt: %v", out)
	}
	count := 0
	for _, m := range out {
		if m.Content == "the system prompt" {
			count++
		}
		if m.Content == "a later system note" {
			t.Error("the second system message survived trimming as if preserved")
		}
	}
	if count != 1 {
		t.Errorf("system prompt appears %d times, want exactly 1", count)
	}
}

func TestTrimMessagesSystemPromptNotPreservedWhenDisabled(t *testing.T) {
	// PreserveSystemPrompt=false: the system message is ordinary
	// history and falls out of the keep window like any other.
	big := strings.Repeat("word ", 400)
	msgs := []provider.Message{
		{Role: "system", Content: "the system prompt"},
		{Role: "user", Content: "question " + big},
		{Role: "assistant", Content: "answer " + big},
		{Role: "user", Content: "follow up " + big},
	}
	cfg := TrimmingConfig{PreserveSystemPrompt: false, PreserveLastNMessages: 1, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 100, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	for _, m := range out {
		if m.Content == "the system prompt" {
			t.Error("system prompt preserved even though PreserveSystemPrompt is false")
		}
	}
}

func TestTrimMessagesExactLimitAfterTrimIsNotTruncated(t *testing.T) {
	// When the kept messages land EXACTLY on the limit, no message
	// is truncated: truncation starts only strictly over the limit.
	big := strings.Repeat("word ", 400)
	msgs := []provider.Message{
		{Role: "user", Content: "dropped " + big},
		{Role: "assistant", Content: "kept answer " + big},
		{Role: "user", Content: "kept question " + big},
	}
	kept := msgs[1:]
	count, err := tokencount.CountPrompt("gpt-4o", kept)
	if err != nil {
		t.Fatalf("CountPrompt: %v", err)
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 2, PreserveLastUserMessage: true}
	out, tokens, err := trimMessages(msgs, cfg, count.Tokens, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if tokens != count.Tokens {
		t.Errorf("tokens = %d, want exactly the limit %d", tokens, count.Tokens)
	}
	for _, m := range out {
		if strings.Contains(m.Content, "[...truncated by prebudget]") {
			t.Errorf("message truncated at exactly the limit: %q...", m.Content[:40])
		}
	}
	if len(out) != 2 {
		t.Errorf("kept %d messages, want 2", len(out))
	}
}

func TestTrimMessagesNeverTruncatesPreservedSystemPrompt(t *testing.T) {
	// Still over the limit after keeping: the longest message is
	// truncated, but a preserved system prompt is never the victim -
	// the user message is truncated instead.
	msgs := []provider.Message{
		{Role: "system", Content: strings.Repeat("sys ", 1500)},
		{Role: "user", Content: strings.Repeat("ask ", 800)},
	}
	cfg := TrimmingConfig{PreserveSystemPrompt: true, PreserveLastNMessages: 2, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 200, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("out = %d messages, want 2", len(out))
	}
	if out[0].Content != msgs[0].Content {
		t.Error("preserved system prompt was truncated")
	}
	if !strings.Contains(out[1].Content, "[...truncated by prebudget]") {
		t.Error("user message was not truncated to fit")
	}
}

func TestTrimMessagesPrefersTruncatingNonLastUser(t *testing.T) {
	// The last user message is the longest, but an assistant message
	// can be truncated instead: the last user message stays whole.
	msgs := []provider.Message{
		{Role: "assistant", Content: strings.Repeat("ans ", 400)},
		{Role: "user", Content: strings.Repeat("ask ", 600)},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 2, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 150, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("out = %d messages, want 2", len(out))
	}
	if out[1].Content != msgs[1].Content {
		t.Error("last user message truncated while an assistant message could be truncated instead")
	}
	if !strings.Contains(out[0].Content, "[...truncated by prebudget]") {
		t.Error("assistant message was not truncated to fit")
	}
}

func TestTrimMessagesShortLongestMessageNotTruncated(t *testing.T) {
	// Still over the limit, but the longest message is at most 1000
	// chars: nothing is truncated (the caller then refuses) - the
	// result comes back over the limit but unmodified.
	msgs := []provider.Message{
		{Role: "user", Content: strings.Repeat("a", 1000)},
		{Role: "assistant", Content: strings.Repeat("b", 900)},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 2, PreserveLastUserMessage: true}
	out, tokens, err := trimMessages(msgs, cfg, 10, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if tokens <= 10 {
		t.Fatalf("tokens = %d, want still over the 10-token limit", tokens)
	}
	for _, m := range out {
		if strings.Contains(m.Content, "[...truncated by prebudget]") {
			t.Errorf("message of <=1000 chars truncated: len=%d", len(m.Content))
		}
	}
}

func TestTrimMessagesZeroToolCapMeansNoCap(t *testing.T) {
	// MaxToolResultChars 0 means NO cap: a tool result passes
	// through whole even when trimming runs.
	tool := strings.Repeat("t", 2000)
	msgs := []provider.Message{
		{Role: "tool", Content: tool, ToolCallID: "call-1"},
		{Role: "assistant", Content: strings.Repeat("word ", 900)},
		{Role: "user", Content: "short question"},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 3, PreserveLastUserMessage: true, MaxToolResultChars: 0}
	out, _, err := trimMessages(msgs, cfg, 100, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	for _, m := range out {
		if m.Role == "tool" && m.Content != tool {
			t.Errorf("tool result modified with cap disabled: len=%d, want %d", len(m.Content), len(tool))
		}
	}
}

func TestTrimMessagesTiePicksFirstLongest(t *testing.T) {
	// Two messages tie for longest: the FIRST is truncated, the
	// second stays whole.
	a := strings.Repeat("a", 2000)
	b := strings.Repeat("b", 2000)
	msgs := []provider.Message{
		{Role: "assistant", Content: a},
		{Role: "assistant", Content: b},
		{Role: "user", Content: "short question"},
	}
	cfg := TrimmingConfig{PreserveLastNMessages: 3, PreserveLastUserMessage: true}
	out, _, err := trimMessages(msgs, cfg, 100, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("out = %d messages, want 3", len(out))
	}
	if !strings.Contains(out[0].Content, "[...truncated by prebudget]") {
		t.Error("first of the tied longest messages was not truncated")
	}
	if out[1].Content != b {
		t.Error("second of the tied longest messages was truncated instead of the first")
	}
}

func TestTrimMessagesTruncatesProportionallyNotToFloor(t *testing.T) {
	// Truncation targets the limit proportionally: a 70k-char paste
	// trimmed to a 4000-token limit keeps most of its length, it is
	// not cut to the 100-char floor.
	paste := strings.Repeat("This is a large paste of text. ", 2200)
	msgs := []provider.Message{
		{Role: "system", Content: "You are a helpful assistant."},
		{Role: "user", Content: paste},
	}
	cfg := TrimmingConfig{PreserveSystemPrompt: true, PreserveLastNMessages: 2, PreserveLastUserMessage: true}
	out, tokens, err := trimMessages(msgs, cfg, 4000, "gpt-4o")
	if err != nil {
		t.Fatalf("trimMessages: %v", err)
	}
	if tokens > 4000 {
		t.Errorf("trimmed tokens = %d, want <= 4000", tokens)
	}
	if len(out) != 2 || len(out[1].Content) < 10000 {
		t.Errorf("paste truncated to %d chars, want proportional truncation (>10000 chars kept)", len(out[1].Content))
	}
}

func TestApplyKeepsExistingTokenCountMemo(t *testing.T) {
	// Apply attaches a memo only when the request has none: an
	// existing memo (the count-once record) is never replaced.
	cfg := DefaultPreBudgetConfig()
	req := &provider.ChatRequest{Model: "gpt-4o", Messages: []provider.Message{{Role: "user", Content: "hello"}}}
	memo := tokencount.NewRequestMemo()
	req.SetTokenCountMemo(memo)
	if _, err := Apply(context.Background(), req, cfg); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if req.TokenCountMemo() != memo {
		t.Error("Apply replaced the request's existing token-count memo")
	}
}

func TestApplyPromptExactlyAtLimitIsNotRefused(t *testing.T) {
	// A prompt whose token count EQUALS MaxPromptTokens fits: the
	// model-select path runs, never the refuse path.
	req := &provider.ChatRequest{Model: "", Messages: []provider.Message{{Role: "user", Content: "hello there"}}}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())
	count, err := tokencount.CountPromptWire("gpt-4o", "", *req)
	if err != nil {
		t.Fatalf("CountPromptWire: %v", err)
	}
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = count.Tokens
	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply at exactly the limit refused: %v", err)
	}
	if result.Decision.Refused {
		t.Error("prompt exactly at the limit was refused")
	}
}

func TestApplyTrimLandingExactlyOnLimitIsAccepted(t *testing.T) {
	// Trimming that lands EXACTLY on the limit is a successful
	// trim, not a refusal.
	big := strings.Repeat("word ", 400)
	msgs := []provider.Message{
		{Role: "user", Content: "dropped " + big},
		{Role: "assistant", Content: "kept answer " + big},
		{Role: "user", Content: "kept question " + big},
	}
	kept := msgs[1:]
	count, err := tokencount.CountPrompt("gpt-4o", kept)
	if err != nil {
		t.Fatalf("CountPrompt: %v", err)
	}
	cfg := DefaultPreBudgetConfig()
	cfg.MaxPromptTokens = count.Tokens
	cfg.TrimmingConfig.PreserveLastNMessages = 2
	cfg.TrimmingConfig.PreserveLastUserMessage = true
	req := &provider.ChatRequest{Model: "gpt-4o", Messages: msgs}
	req.SetTokenCountMemo(tokencount.NewRequestMemo())
	result, err := Apply(context.Background(), req, cfg)
	if err != nil {
		t.Fatalf("Apply refused a trim landing exactly on the limit: %v", err)
	}
	if result.Decision.ActionTaken != "trim" || result.Decision.TrimmedPromptTokens != count.Tokens {
		t.Errorf("decision = (%q, %d), want (trim, %d)", result.Decision.ActionTaken, result.Decision.TrimmedPromptTokens, count.Tokens)
	}
}

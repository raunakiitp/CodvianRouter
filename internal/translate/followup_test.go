package translate

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// TestTranslateFollowupCursorThroughHub routes a Cursor follow-up through
// the live registered pair (PairForOf -> Pair.Followup via the hub seam):
// the follow-up carries only the new user turn.
func TestTranslateFollowupCursorThroughHub(t *testing.T) {
	out, err := TranslateFollowup(FormatOpenAI, FormatCursor, wire.ChatCompletionRequest{
		Model:    "composer-2",
		Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("also add a license section")}},
	})
	if err != nil {
		t.Fatalf("TranslateFollowup: %v", err)
	}
	fu, ok := out.(*CursorAgentFollowupRequest)
	if !ok {
		t.Fatalf("follow-up = %T, want *CursorAgentFollowupRequest", out)
	}
	if fu.Prompt.Text != "also add a license section" {
		t.Errorf("prompt.text = %q", fu.Prompt.Text)
	}
}

// TestTranslateFollowupRefusesCarriedHistory asserts the hub does not
// smuggle prior turns into a follow-up body: the agent holds the
// conversation server-side, so anything but the last user turn is
// refused.
func TestTranslateFollowupRefusesCarriedHistory(t *testing.T) {
	_, err := TranslateFollowup(FormatOpenAI, FormatCursor, wire.ChatCompletionRequest{
		Model: "composer-2",
		Messages: []wire.ChatMessage{
			{Role: "user", Content: mustJSON("add a readme")},
			{Role: "assistant", Content: mustJSON("done, added README.md")},
			{Role: "user", Content: mustJSON("also add a license section")},
		},
	})
	if !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable (follow-up carries only the new turn)", err)
	}
}

// TestTranslateFollowupMissingPair asserts a direction with no pair at
// all refuses loudly instead of passing the request through.
func TestTranslateFollowupMissingPair(t *testing.T) {
	_, err := TranslateFollowup(FormatOpenAI, FormatClova, wire.ChatCompletionRequest{
		Model:    "claude-3",
		Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}},
	})
	if !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable (no follow-up pair openai -> clova)", err)
	}
}

// TestTranslateFollowupNilConverter asserts a pair whose Followup
// converter was removed (nil) fails instead of converting.
func TestTranslateFollowupNilConverter(t *testing.T) {
	_, err := TranslateFollowup(FormatOpenAI, FormatClova, wire.ChatCompletionRequest{
		Model:    "claude-3",
		Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}},
	})
	if !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable (nil Followup converter on openai -> clova)", err)
	}
}

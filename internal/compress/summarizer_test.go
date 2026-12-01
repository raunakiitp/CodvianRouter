package compress

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestSummarizeMessageExtractive proves the summariser is genuinely
// extractive: every kept word is a real word from the input, wrapped
// in a [COMPRESSED: ...] marker, and the result is strictly shorter
// than the input.
func TestSummarizeMessageExtractive(t *testing.T) {
	long := strings.Repeat("This is a genuine sentence that carries real information and context. ", 8)
	got, ok := SummarizeMessage(long, 1.0)
	if !ok {
		t.Fatalf("SummarizeMessage returned ok=false for a long message")
	}
	if !strings.HasPrefix(got, compressMarkerPrefix) {
		t.Fatalf("summary lacks marker prefix: %q", got)
	}
	if !strings.HasSuffix(got, compressMarkerSuffix) {
		t.Fatalf("summary lacks marker suffix: %q", got)
	}
	if len([]rune(got)) >= len([]rune(long)) {
		t.Fatalf("summary %d runes >= original %d runes (extractive honesty)", len([]rune(got)), len([]rune(long)))
	}
	// The closing marker binds to the last word's punctuation
	// ("context.]" — Fields splits on whitespace, not on "]"),
	// so strip both marker bounds before checking words.
	inner := strings.TrimSuffix(strings.TrimPrefix(got, compressMarkerPrefix), compressMarkerSuffix)
	for _, w := range strings.Fields(inner) {
		if !strings.Contains(long, w) {
			t.Fatalf("summary invents word %q not in original", w)
		}
	}
}

// TestSummarizeMessageTooShort leaves short messages untouched.
func TestSummarizeMessageTooShort(t *testing.T) {
	short := "A short message with fewer words."
	if c, ok := SummarizeMessage(short, 1.0); ok || c != short {
		t.Fatalf("SummarizeMessage(short) = %q, %v; want unchanged", c, ok)
	}
}

// TestSummarizeMessagePinned leaves system messages untouched.
func TestSummarizeMessagePinned(t *testing.T) {
	long := strings.Repeat("This is a genuine sentence that carries real information and context. ", 8)
	msgs := []provider.Message{
		{Role: "system", Content: long},
		{Role: "user", Content: "hi"},
	}
	out, n := SummarizeMessages(msgs)
	if n != 0 {
		t.Fatalf("SummarizeMessages changed %d, want 0 (system pinned)", n)
	}
	if out[0].Content != long {
		t.Fatalf("pinned system message was rewritten")
	}
}

// TestSummarizeMessagesShrinks proves the list-level step actually
// shortens a droppable non-pinned long message.
func TestSummarizeMessagesShrinks(t *testing.T) {
	long := strings.Repeat("This is a genuine sentence that carries real information and context. ", 8)
	msgs := []provider.Message{
		{Role: "assistant", Content: long},
		{Role: "user", Content: "question"},
	}
	out, n := SummarizeMessages(msgs)
	if n != 1 {
		t.Fatalf("SummarizeMessages changed %d, want 1", n)
	}
	if len([]rune(out[0].Content)) >= len([]rune(long)) {
		t.Fatalf("summarised message %d runes not shorter than %d", len([]rune(out[0].Content)), len([]rune(long)))
	}
}

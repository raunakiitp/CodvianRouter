package compress

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// longRoleText returns a deterministic long plain-text block unique to
// marker, sized so the context-image profitability gate renders it on
// the pre-fix code path (text cost above the estimated image cost).
// The text is a single line with no trailing space, so the lossless
// whitespace step leaves it byte-identical.
func longRoleText(marker string) string {
	return strings.TrimSpace(strings.Repeat(marker+" ", 400))
}

// TestContextImageNoImagePartsOutsideUserRole is the wire-shape guard
// for the context-image engine: image_url parts may only ever ride on
// user-role messages. Real providers reject image parts in system,
// assistant and tool messages (the Anthropic wire refuses non-text
// content in system/tool messages outright, and assistant image
// blocks are not accepted), so a rendered context must keep its
// original role as text and place the image where providers accept
// it. System text must survive verbatim, and a tool result must keep
// its tool_call_id pairing.
func TestContextImageNoImagePartsOutsideUserRole(t *testing.T) {
	systemText := longRoleText("systemrule")
	assistantText := longRoleText("assistantnote")
	toolText := longRoleText("toolresult")
	msgs := []provider.Message{
		{Role: "system", Content: systemText},
		{Role: "assistant", Content: assistantText},
		{Role: "tool", Content: toolText, ToolCallID: "call-1"},
		{Role: "user", Content: "next question"},
	}
	out, _ := Apply("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil)
	for i, m := range out {
		if m.Role != "user" && imagePartPresent(m) {
			t.Fatalf("message %d (role %q) carries an image_url part outside the user role", i, m.Role)
		}
	}
	if len(out) == 0 || out[0].Role != "system" || out[0].Content != systemText {
		t.Fatalf("system message must survive verbatim as text, got %+v", out)
	}
	toolSeen := false
	for _, m := range out {
		if m.Role == "tool" {
			toolSeen = true
			if m.ToolCallID != "call-1" {
				t.Fatalf("tool result lost its tool_call_id pairing: %+v", m)
			}
			if len(m.Parts) > 0 {
				t.Fatalf("tool result carries content parts: %+v", m)
			}
		}
	}
	if !toolSeen {
		t.Fatalf("tool result message disappeared: %+v", out)
	}
}

// TestContextImageDefaultApplyDoesNotRenderWithoutVision is the
// vision-gate guard at the public Apply surface: Apply carries no
// affirmative vision-capability evidence for the target, so the
// context-image engine must keep long context as text instead of
// rendering image parts a text-only target would reject. Rendering
// requires caller-supplied affirmative capability (ApplyWithOptions).
func TestContextImageDefaultApplyDoesNotRenderWithoutVision(t *testing.T) {
	text := longRoleText("assistantnote")
	msgs := []provider.Message{{Role: "assistant", Content: text}}
	out, _ := Apply("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil)
	for i, m := range out {
		if imagePartPresent(m) {
			t.Fatalf("message %d (role %q) carries an image part with no vision-capability evidence", i, m.Role)
		}
	}
	if len(out) != 1 || out[0].Content != text {
		t.Fatalf("without vision evidence the text must be kept verbatim, got %+v", out)
	}
}

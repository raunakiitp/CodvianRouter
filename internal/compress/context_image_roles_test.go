package compress

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/wire"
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

// countImageParts returns how many image_url parts m carries.
func countImageParts(m provider.Message) int {
	n := 0
	for _, p := range m.Parts {
		if p.Type == "image_url" && p.ImageURL != nil && p.ImageURL.URL != "" {
			n++
		}
	}
	return n
}

// TestContextImageVisionGateOpenRendersAsUserImagePair proves the
// production wire shape with the vision gate open: system text is
// never rendered, an assistant turn becomes a rendered marker
// followed by a user-role image message, an assistant turn
// carrying tool calls is never rendered, and tool results become
// markers keeping their tool_call_id pairing with their images
// flushed after the whole tool-result run in one user message.
func TestContextImageVisionGateOpenRendersAsUserImagePair(t *testing.T) {
	systemText := longRoleText("systemrule")
	assistantText := longRoleText("assistantnote")
	callTurnText := longRoleText("callturn")
	firstResult := longRoleText("firstresult")
	secondResult := longRoleText("secondresult")
	msgs := []provider.Message{
		{Role: "system", Content: systemText},
		{Role: "assistant", Content: assistantText},
		{Role: "assistant", Content: callTurnText, ToolCalls: []provider.ToolCall{
			{ID: "call-1", Type: "function", Function: provider.ToolCallFunction{Name: "read", Arguments: "{}"}},
			{ID: "call-2", Type: "function", Function: provider.ToolCallFunction{Name: "read", Arguments: "{}"}},
		}},
		{Role: "tool", Content: firstResult, ToolCallID: "call-1"},
		{Role: "tool", Content: secondResult, ToolCallID: "call-2"},
		{Role: "user", Content: "next question"},
	}
	out, _ := ApplyWithOptions("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil, ApplyOptions{VisionCapable: true})
	for i, m := range out {
		if m.Role != "user" && imagePartPresent(m) {
			t.Fatalf("message %d (role %q) carries an image part outside the user role", i, m.Role)
		}
	}
	if len(out) != 8 {
		t.Fatalf("expected 8 messages (system, marker, image, call turn, 2 tool markers, images, user), got %d: %+v", len(out), out)
	}
	if out[0].Content != systemText {
		t.Fatalf("system text must never be rendered, got %q", out[0].Content)
	}
	sha, ok := parseContextImageRendered(out[1].Content)
	if !ok || out[1].Role != "assistant" || sha != dedupContentSHA("assistant", assistantText)[:16] {
		t.Fatalf("assistant turn is not a rendered marker bound to its text: %+v", out[1])
	}
	// The assistant fixture wraps to 70 lines, so pagination
	// renders it as two page images in the one user message.
	if out[2].Role != "user" || countImageParts(out[2]) != 2 {
		t.Fatalf("expected one user image message with two page images after the assistant marker, got %+v", out[2])
	}
	if out[3].Content != callTurnText || len(out[3].ToolCalls) != 2 {
		t.Fatalf("assistant turn carrying tool calls must never be rendered, got %+v", out[3])
	}
	for i, want := range []struct{ id, text string }{{"call-1", firstResult}, {"call-2", secondResult}} {
		m := out[4+i]
		sha, ok := parseContextImageRendered(m.Content)
		if m.Role != "tool" || m.ToolCallID != want.id || !ok || sha != dedupContentSHA("tool", want.text)[:16] {
			t.Fatalf("tool marker %d lost pairing or sha binding: %+v", i, m)
		}
	}
	// The first tool fixture wraps to 60 lines (one page), the
	// second to 65 lines (two pages): three page images total.
	if out[6].Role != "user" || countImageParts(out[6]) != 3 {
		t.Fatalf("expected one user message with three tool page images after the tool run, got %+v", out[6])
	}
	if out[7].Role != "user" || out[7].Content != "next question" {
		t.Fatalf("final user turn changed: %+v", out[7])
	}
}

// TestContextImageVisionGateClosedKeepsTextAndDedup proves the
// closed gate keeps every long block as text while the text-only
// dedup markers still work: rendering is the only thing the gate
// controls.
func TestContextImageVisionGateClosedKeepsTextAndDedup(t *testing.T) {
	text := longRoleText("assistantnote")
	other := longRoleText("othernote")
	msgs := []provider.Message{
		{Role: "assistant", Content: text},
		{Role: "assistant", Content: text},
		{Role: "assistant", Content: other},
	}
	out, _ := ApplyWithOptions("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil, ApplyOptions{VisionCapable: false})
	for i, m := range out {
		if imagePartPresent(m) {
			t.Fatalf("message %d carries an image part with the vision gate closed", i)
		}
	}
	if len(out) != 3 || out[0].Content != text || out[2].Content != other {
		t.Fatalf("closed gate must keep unique text verbatim, got %+v", out)
	}
	if _, ok := parseContextImageRef(out[1].Content); !ok {
		t.Fatalf("duplicate block must still collapse to a dedup marker with the gate closed, got %q", out[1].Content)
	}
}

// TestContextImageRenderedPairPassesFidelityGate proves the M7.2
// fidelity gate accepts a verified rendered pair — marker sha
// bound to the original text, image byte-identical to the
// deterministic re-render — including when the pair ends the
// conversation, and rejects tampered images, wrong sha bindings
// and the old image-in-assistant shape.
func TestContextImageRenderedPairPassesFidelityGate(t *testing.T) {
	orig := []provider.Message{
		{Role: "assistant", Content: longAssistantText(300)},
		{Role: "user", Content: "question"},
	}
	rendered := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if len(rendered) != 3 || !imagePartPresent(rendered[1]) {
		t.Fatalf("fixture did not render as marker + image + user: %+v", rendered)
	}
	if ok, reasons := CheckLossy(orig, rendered); !ok {
		t.Fatalf("fidelity gate refused a verified rendered pair: %v", reasons)
	}
	// Pair ending the conversation: the last-message rule must
	// accept the verified pair.
	origTail := []provider.Message{
		{Role: "user", Content: "question"},
		{Role: "assistant", Content: longAssistantText(300)},
	}
	renderedTail := runContextImage(origTail, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if ok, reasons := CheckLossy(origTail, renderedTail); !ok {
		t.Fatalf("fidelity gate refused a verified tail rendered pair: %v", reasons)
	}
	// Tampered image bytes: the gate re-derives the render.
	tampered := append([]provider.Message(nil), rendered...)
	wrongURL, ok := contextImageDataURL("completely different text", contextImageRenderCfg)
	if !ok {
		t.Fatal("could not build tamper fixture")
	}
	parts := append([]provider.ContentPart(nil), tampered[1].Parts...)
	for i := range parts {
		if parts[i].Type == "image_url" {
			parts[i].ImageURL = &wire.ImageURLPart{URL: wrongURL}
		}
	}
	tampered[1].Parts = parts
	if ok, _ := CheckLossy(orig, tampered); ok {
		t.Fatal("fidelity gate accepted a tampered rendered image")
	}
	// Wrong sha binding on the marker.
	wrongSHA := append([]provider.Message(nil), rendered...)
	wrongSHA[0].Content = contextImageRenderedMarker("0000000000000000")
	if ok, _ := CheckLossy(orig, wrongSHA); ok {
		t.Fatal("fidelity gate accepted a rendered marker with a wrong sha binding")
	}
	// Old shape: image part directly on the assistant message.
	part, ok := renderPNGPart(orig[0].Content, contextImageRenderCfg)
	if !ok {
		t.Fatal("could not build old-shape fixture")
	}
	oldShape := []provider.Message{
		{Role: "assistant", Parts: []provider.ContentPart{part}},
		{Role: "user", Content: "question"},
	}
	if ok, _ := CheckLossy(orig, oldShape); ok {
		t.Fatal("fidelity gate accepted the old image-in-assistant shape")
	}
}

// TestContextImageStackedVisionGate proves the stacked pipeline
// honours the same gate: with VisionCapable set the G16 stage
// renders (and the whole-pipeline fidelity gate verifies the
// pair instead of refusing the stacked result); without it no
// image parts appear.
func TestContextImageStackedVisionGate(t *testing.T) {
	msgs := []provider.Message{
		{Role: "assistant", Content: longAssistantText(1200)},
		{Role: "user", Content: "summarize"},
	}
	cfg := DefaultStackedConfig()
	cfg.VisionCapable = true
	res := RunStacked(msgs, cfg)
	if res.Refused {
		t.Fatalf("stacked pipeline refused a verified rendered pair: %s", res.RefusalReason)
	}
	found := false
	for _, m := range res.Messages {
		if m.Role != "user" && imagePartPresent(m) {
			t.Fatalf("stacked output carries an image part outside the user role: %+v", m)
		}
		if m.Role == "user" && imagePartPresent(m) {
			found = true
		}
	}
	if !found {
		t.Fatal("stacked pipeline with the vision gate open did not render")
	}
	cfg.VisionCapable = false
	res = RunStacked(msgs, cfg)
	for _, m := range res.Messages {
		if imagePartPresent(m) {
			t.Fatalf("stacked pipeline rendered with the vision gate closed: %+v", m)
		}
	}
}

package compress

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strconv"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// TestContextImageNonASCIIStaysText is the representability guard
// for the context-image engine: the built-in 5x7 bitmap font only
// has real glyphs for printable ASCII, so text carrying runes the
// font cannot represent must stay text. Rendering it would replace
// those runes with solid blocks — information destroyed while the
// token-cost-only profitability gate still calls the render a win.
// A single unrepresentable rune anywhere in the block refuses the
// render for the whole block.
func TestContextImageNonASCIIStaysText(t *testing.T) {
	text := strings.TrimSpace(strings.Repeat("café résumé naïve über ", 300))
	msgs := []provider.Message{{Role: "assistant", Content: text}}
	out, _ := ApplyWithOptions("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil, ApplyOptions{VisionCapable: true})
	for i, m := range out {
		if imagePartPresent(m) {
			t.Fatalf("message %d (role %q) carries an image part for non-ASCII text the bitmap font cannot represent", i, m.Role)
		}
	}
	if len(out) != 1 || out[0].Content != text {
		t.Fatalf("non-ASCII text must be kept verbatim as text, got %+v", out)
	}
	// Mixed: one unrepresentable rune refuses the whole block.
	mixed := longRoleText("plainascii") + " —"
	outMixed := runContextImage([]provider.Message{{Role: "assistant", Content: mixed}}, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if len(outMixed) != 1 || outMixed[0].Content != mixed || imagePartPresent(outMixed[0]) {
		t.Fatalf("text with one unrepresentable rune must stay verbatim text, got %+v", outMixed)
	}
}

// TestContextImageASCIIStillRenders guards the representability
// refusal against overreach: plain printable-ASCII context that
// wins the profitability gate still renders, and the rendered pair
// still passes the fidelity gate.
func TestContextImageASCIIStillRenders(t *testing.T) {
	text := longRoleText("plainascii")
	orig := []provider.Message{{Role: "assistant", Content: text}}
	out := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if len(out) != 2 {
		t.Fatalf("expected rendered marker + user image message, got %+v", out)
	}
	if _, ok := parseContextImageRendered(out[0].Content); !ok || out[0].Role != "assistant" {
		t.Fatalf("assistant message is not a rendered marker: %+v", out[0])
	}
	if out[1].Role != "user" || countImageParts(out[1]) != 1 {
		t.Fatalf("expected one user-role image message, got %+v", out[1])
	}
	if ok, reasons := CheckLossy(orig, out); !ok {
		t.Fatalf("fidelity gate refused a verified rendered pair: %v", reasons)
	}
}

// paginatedFixtureText returns a deterministic multi-line block of
// the given line count, each line short enough to survive the
// 80-char wrap unchanged and distinct from its neighbours.
func paginatedFixtureText(lines int) string {
	var sb strings.Builder
	for i := 0; i < lines; i++ {
		sb.WriteString("line ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString(" of the rendered context block carrying enough plain text to matter\n")
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// imageHeights decodes every image_url part of m and returns the
// pixel height of each, in part order.
func imageHeights(t *testing.T, m provider.Message) []int {
	t.Helper()
	var heights []int
	for _, p := range m.Parts {
		if p.Type != "image_url" || p.ImageURL == nil {
			continue
		}
		const prefix = "data:image/png;base64,"
		if !strings.HasPrefix(p.ImageURL.URL, prefix) {
			t.Fatalf("image part is not a PNG data URL: %.40q", p.ImageURL.URL)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(p.ImageURL.URL, prefix))
		if err != nil {
			t.Fatalf("decode image part base64: %v", err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("decode image part PNG config: %v", err)
		}
		heights = append(heights, cfg.Height)
	}
	return heights
}

// TestContextImagePaginatesLongMessages is the pagination guard: a
// long message must render as multiple page images, each bounded
// to one page of lines (64 lines at the engine's 9px line height
// plus padding = 584px), with each caption naming its page, so a
// very long context never becomes one illegible tall image that
// providers downscale into unreadability. The fidelity gate must
// verify the paginated pair page by page and refuse a tampered
// page image.
func TestContextImagePaginatesLongMessages(t *testing.T) {
	orig := []provider.Message{{Role: "assistant", Content: paginatedFixtureText(300)}}
	out := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if len(out) != 2 {
		t.Fatalf("expected rendered marker + user image message, got %+v", out)
	}
	if _, ok := parseContextImageRendered(out[0].Content); !ok {
		t.Fatalf("assistant message is not a rendered marker: %+v", out[0])
	}
	images := countImageParts(out[1])
	if images < 2 {
		t.Fatalf("300-line context rendered as %d image(s); pagination must split it into multiple page images", images)
	}
	if images != 5 {
		t.Fatalf("300 lines at 64 lines per page must render as 5 page images, got %d", images)
	}
	heights := imageHeights(t, out[1])
	if len(heights) != images {
		t.Fatalf("decoded %d image heights for %d image parts", len(heights), images)
	}
	for i, h := range heights {
		if h > 584 {
			t.Fatalf("page %d image height %dpx exceeds the 64-line page bound of 584px", i+1, h)
		}
	}
	// Parts alternate caption, image; each caption names its page.
	if len(out[1].Parts) != 2*images {
		t.Fatalf("expected %d parts (caption + image per page), got %d", 2*images, len(out[1].Parts))
	}
	for i := 0; i < images; i++ {
		caption := out[1].Parts[2*i]
		want := "page " + strconv.Itoa(i+1) + "/5"
		if caption.Type != "text" || !strings.Contains(caption.Text, want) {
			t.Fatalf("caption for page %d does not name %q: %+v", i+1, want, caption)
		}
		if out[1].Parts[2*i+1].Type != "image_url" {
			t.Fatalf("part after caption %d is not an image part: %+v", i+1, out[1].Parts[2*i+1])
		}
	}
	if ok, reasons := CheckLossy(orig, out); !ok {
		t.Fatalf("fidelity gate refused a verified paginated pair: %v", reasons)
	}
	// Tamper the second page image: the gate re-derives every page.
	tampered := append([]provider.Message(nil), out...)
	wrongURL, ok := contextImageDataURL("completely different text", contextImageRenderCfg)
	if !ok {
		t.Fatal("could not build tamper fixture")
	}
	parts := append([]provider.ContentPart(nil), tampered[1].Parts...)
	seen := 0
	for i := range parts {
		if parts[i].Type == "image_url" {
			seen++
			if seen == 2 {
				parts[i].ImageURL = &wire.ImageURLPart{URL: wrongURL}
			}
		}
	}
	tampered[1].Parts = parts
	if ok, _ := CheckLossy(orig, tampered); ok {
		t.Fatal("fidelity gate accepted a tampered page image in a paginated pair")
	}
}

// TestContextImageStaleReadChangedContentNotCollapsed is the
// stale-Read guard: a tool message re-reading an already-seen path
// whose content CHANGED carries new information and must be
// transmitted — rendered bound to its own content when rendering
// wins, kept verbatim when the vision gate is closed — never
// collapsed to a reference marker naming content that was never
// transmitted.
func TestContextImageStaleReadChangedContentNotCollapsed(t *testing.T) {
	first := longRoleText("firstread")
	second := longRoleText("secondread")
	orig := []provider.Message{
		{Role: "tool", Name: "src/main.go", Content: first, ToolCallID: "call-1"},
		{Role: "tool", Name: "src/main.go", Content: second, ToolCallID: "call-2"},
	}
	out := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if len(out) != 3 {
		t.Fatalf("expected two tool markers + one user image message, got %+v", out)
	}
	for i, want := range []struct{ id, text string }{{"call-1", first}, {"call-2", second}} {
		m := out[i]
		if _, isRef := parseContextImageRef(m.Content); isRef {
			t.Fatalf("tool message %d collapsed to a reference marker although its content is new: %+v", i, m)
		}
		sha, ok := parseContextImageRendered(m.Content)
		if m.Role != "tool" || m.ToolCallID != want.id || !ok || sha != dedupContentSHA("tool", want.text)[:16] {
			t.Fatalf("tool message %d is not a rendered marker bound to its own content: %+v", i, m)
		}
	}
	if out[2].Role != "user" || countImageParts(out[2]) != 2 {
		t.Fatalf("expected one user message with both tool images after the tool run, got %+v", out[2])
	}
	if ok, reasons := CheckLossy(orig, out); !ok {
		t.Fatalf("fidelity gate refused the changed re-read pair: %v", reasons)
	}
	// Vision gate closed: the changed re-read stays verbatim text.
	outClosed := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: false})
	if len(outClosed) != 2 || outClosed[0].Content != first || outClosed[1].Content != second {
		t.Fatalf("changed re-read must stay verbatim text with the vision gate closed, got %+v", outClosed)
	}
}

// TestContextImageStaleReadSameContentStillCollapses guards the
// stale-Read fix against overreach: a re-read of the same path
// with byte-identical content still collapses to a reference
// marker, so unchanged context is still transmitted once.
func TestContextImageStaleReadSameContentStillCollapses(t *testing.T) {
	text := longRoleText("firstread")
	orig := []provider.Message{
		{Role: "tool", Name: "src/main.go", Content: text, ToolCallID: "call-1"},
		{Role: "tool", Name: "src/main.go", Content: text, ToolCallID: "call-2"},
	}
	out := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: true})
	if len(out) != 3 {
		t.Fatalf("expected rendered marker + reference marker + user image message, got %+v", out)
	}
	if _, ok := parseContextImageRendered(out[0].Content); !ok {
		t.Fatalf("first read is not a rendered marker: %+v", out[0])
	}
	sha, ok := parseContextImageRef(out[1].Content)
	if !ok || sha != dedupContentSHA("tool", text)[:16] {
		t.Fatalf("identical re-read must collapse to a reference marker bound to the transmitted content: %+v", out[1])
	}
	if out[1].ToolCallID != "call-2" {
		t.Fatalf("collapsed re-read lost its tool_call_id pairing: %+v", out[1])
	}
	if out[2].Role != "user" || countImageParts(out[2]) != 1 {
		t.Fatalf("expected one user message with the single rendered image, got %+v", out[2])
	}
}

// TestContextImageTabAndCRLFCodeStillRenders guards the
// representability refusal against refusing ordinary code: tabs
// and CRLF line endings are representable (tabs expand, CR is
// dropped with its LF) and must not block a profitable render.
func TestContextImageTabAndCRLFCodeStillRenders(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 90; i++ {
		sb.WriteString("\tif requestReady {\n")
		sb.WriteString("\t\tserve(request, responseWriter, logger) // handle one request\n")
		sb.WriteString("\t}\n")
	}
	text := strings.TrimSuffix(sb.String(), "\n")
	for _, variant := range []struct{ name, text string }{
		{"tabs", text},
		{"crlf", strings.ReplaceAll(text, "\n", "\r\n")},
	} {
		orig := []provider.Message{{Role: "assistant", Content: variant.text}}
		out := runContextImage(orig, EngineContext{Model: "gpt-4o", VisionCapable: true})
		if len(out) != 2 {
			t.Fatalf("%s: expected rendered marker + user image message, got %+v", variant.name, out)
		}
		if _, ok := parseContextImageRendered(out[0].Content); !ok {
			t.Fatalf("%s: assistant message is not a rendered marker: %+v", variant.name, out[0])
		}
		if ok, reasons := CheckLossy(orig, out); !ok {
			t.Fatalf("%s: fidelity gate refused a verified rendered pair: %v", variant.name, reasons)
		}
	}
}

package translate

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func TestAspectRatioForOpenAISize(t *testing.T) {
	cases := []struct {
		size string
		want string
		ok   bool
	}{
		{"1024x1024", "1:1", true},
		{"1792x1024", "16:9", true},
		{"1024x1792", "9:16", true},
		{"256x256", "1:1", true},
		{"512x512", "1:1", true},
		{"1024x1536", "2:3", true},
		{"1536x1024", "3:2", true},
		{"auto", "", false},
		{"1024x1024 ", "", false},
		{"", "", false},
		{"bogus", "", false},
	}
	for _, c := range cases {
		got, ok := AspectRatioForOpenAISize(c.size)
		if ok != c.ok {
			t.Errorf("AspectRatioForOpenAISize(%q) ok = %v, want %v", c.size, ok, c.ok)
		}
		if got != c.want {
			t.Errorf("AspectRatioForOpenAISize(%q) = %q, want %q", c.size, got, c.want)
		}
	}
}

func TestOpenAISizeForAspectRatio(t *testing.T) {
	cases := []struct {
		ratio string
		want  string
		ok    bool
	}{
		{"1:1", "1024x1024", true},
		{"16:9", "1792x1024", true},
		{"9:16", "1024x1792", true},
		{"2:3", "1024x1536", true},
		{"3:2", "1536x1024", true},
		{"21:9", "", false},
		{"4:3", "", false},
		{"auto", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := OpenAISizeForAspectRatio(c.ratio)
		if ok != c.ok {
			t.Errorf("OpenAISizeForAspectRatio(%q) ok = %v, want %v", c.ratio, ok, c.ok)
		}
		if got != c.want {
			t.Errorf("OpenAISizeForAspectRatio(%q) = %q, want %q", c.ratio, got, c.want)
		}
	}
}

func TestAspectRatioRoundTrip(t *testing.T) {
	for size, ratio := range knownOpenAISizes {
		if ratio == "" {
			// "auto" is a literal with no aspect ratio: it must not be
			// mappable in either direction.
			if _, ok := OpenAISizeForAspectRatio(size); ok {
				t.Errorf("OpenAISizeForAspectRatio(%q) = _, true, want ok=false", size)
			}
			continue
		}
		back, ok := OpenAISizeForAspectRatio(ratio)
		if !ok {
			t.Errorf("OpenAISizeForAspectRatio(%q) not recognised, want %q", ratio, size)
			continue
		}
		if backRatio, ok := AspectRatioForOpenAISize(back); !ok || backRatio != ratio {
			t.Errorf("size %q -> ratio %q -> size %q -> ratio %q (ok=%v), want ratio %q",
				size, ratio, back, backRatio, ok, ratio)
		}
	}
}

// TestSupportedOpenAISizesFullDocumentedSet pins the exact supported
// set: every documented size plus the "auto" literal, with 640x480 and
// bogus sizes still refused. Removing any entry from knownOpenAISizes
// fails this test.
func TestSupportedOpenAISizesFullDocumentedSet(t *testing.T) {
	want := []string{
		"1024x1024",
		"1024x1536",
		"1024x1792",
		"1536x1024",
		"1792x1024",
		"256x256",
		"512x512",
		"auto",
	}
	if got := SupportedOpenAISizes(); !slices.Equal(got, want) {
		t.Errorf("SupportedOpenAISizes() = %v, want %v", got, want)
	}
	for _, size := range want {
		if !IsSupportedOpenAISize(size) {
			t.Errorf("IsSupportedOpenAISize(%q) = false, want true", size)
		}
	}
	for _, size := range []string{"640x480", "200x100", "bogus", "16:9"} {
		if IsSupportedOpenAISize(size) {
			t.Errorf("IsSupportedOpenAISize(%q) = true, want false", size)
		}
	}
}

// TestAutoIsSupportedLiteralWithoutRatioMapping pins that "auto" is a
// supported literal that passes through unchanged: it is not a size
// with a ratio and it is not a ratio, in either direction.
func TestAutoIsSupportedLiteralWithoutRatioMapping(t *testing.T) {
	if !IsSupportedOpenAISize("auto") {
		t.Error(`IsSupportedOpenAISize("auto") = false, want true (auto is a supported literal)`)
	}
	if ratio, ok := AspectRatioForOpenAISize("auto"); ok {
		t.Errorf(`AspectRatioForOpenAISize("auto") = %q, true, want "", false (auto has no ratio)`, ratio)
	}
	if size, ok := OpenAISizeForAspectRatio("auto"); ok {
		t.Errorf(`OpenAISizeForAspectRatio("auto") = %q, true, want "", false (auto is not a ratio)`, size)
	}
}

func TestParseOpenAISize(t *testing.T) {
	cases := []struct {
		size string
		w, h int
		ok   bool
	}{
		{"1024x1024", 1024, 1024, true},
		{"1792x1024", 1792, 1024, true},
		{"1x1", 1, 1, true},
		{"1024x1024x", 0, 0, false},
		{"x1024", 0, 0, false},
		{"1024x", 0, 0, false},
		{"abcxdef", 0, 0, false},
		{"", 0, 0, false},
		{"-1x1024", 0, 0, false},
		{"0x1024", 0, 0, false},
	}
	for _, c := range cases {
		w, h, ok := ParseOpenAISize(c.size)
		if ok != c.ok {
			t.Errorf("ParseOpenAISize(%q) ok = %v, want %v", c.size, ok, c.ok)
			continue
		}
		if ok && (w != c.w || h != c.h) {
			t.Errorf("ParseOpenAISize(%q) = %dx%d, want %dx%d", c.size, w, h, c.w, c.h)
		}
	}
}

func TestValidateImageMedia(t *testing.T) {
	validB64 := "QUJD"
	invalidB64 := "!!!not-base64!!!"
	cases := []struct {
		name string
		ref  ImageRef
		want bool
	}{
		{"valid inline png", ImageRef{MimeType: "image/png", Data: validB64}, false},
		{"valid inline jpeg", ImageRef{MimeType: "image/jpeg", Data: validB64}, false},
		{"empty mime", ImageRef{Data: validB64}, true},
		{"unknown mime", ImageRef{MimeType: "application/pdf", Data: validB64}, true},
		{"invalid base64", ImageRef{MimeType: "image/png", Data: invalidB64}, true},
		{"both data and url", ImageRef{MimeType: "image/png", Data: validB64, URL: "https://example.com/a.png"}, true},
		{"neither data nor url", ImageRef{MimeType: "image/png"}, true},
		{"valid https url", ImageRef{URL: "https://example.com/a.png"}, false},
		{"ftp url", ImageRef{URL: "ftp://example.com/a.png"}, true},
		{"valid data url", ImageRef{URL: "data:image/png;base64,QUJD"}, false},
		{"data url unknown mime", ImageRef{URL: "data:application/pdf;base64,QUJD"}, true},
		{"data url invalid base64", ImageRef{URL: "data:image/png;base64,!!!"}, true},
		{"data url missing comma", ImageRef{URL: "data:image/png"}, true},
	}
	for _, c := range cases {
		err := ValidateImageMedia(c.ref)
		if (err != nil) != c.want {
			t.Errorf("%s: ValidateImageMedia err = %v, wantErr = %v", c.name, err, c.want)
			continue
		}
		if c.want && !IsUnrepresentable(err) {
			t.Errorf("%s: err = %v, want *UnrepresentableError", c.name, err)
		}
	}
}

func TestImagesInToolResult(t *testing.T) {
	if refs, err := ImagesInToolResult(nil); err != nil || len(refs) != 0 {
		t.Errorf("ImagesInToolResult(nil) = %v, %v, want empty, nil", refs, err)
	}
	if refs, err := ImagesInToolResult("just text"); err != nil || len(refs) != 0 {
		t.Errorf("ImagesInToolResult(string) = %v, %v, want empty, nil", refs, err)
	}
	content := []any{
		map[string]any{"type": "text", "text": "hello"},
		map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": "image/png", "data": "QUJD",
		}},
	}
	refs, err := ImagesInToolResult(content)
	if err != nil {
		t.Fatalf("ImagesInToolResult: %v", err)
	}
	if len(refs) != 1 || refs[0].MimeType != "image/png" || refs[0].Data != "QUJD" {
		t.Errorf("refs = %+v, want one image/png image with data QUJD", refs)
	}
	content = []any{map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": "https://example.com/a.png"}}}
	refs, err = ImagesInToolResult(content)
	if err != nil {
		t.Fatalf("ImagesInToolResult: %v", err)
	}
	if len(refs) != 1 || refs[0].URL != "https://example.com/a.png" {
		t.Errorf("refs = %+v, want one url image", refs)
	}
	_, err = ImagesInToolResult([]any{map[string]any{"type": "image"}})
	if err == nil || !IsUnrepresentable(err) {
		t.Errorf("image without source: err = %v, want unrepresentable", err)
	}
	_, err = ImagesInToolResult([]any{map[string]any{"type": "image", "source": map[string]any{"type": "inline"}}})
	if err == nil || !IsUnrepresentable(err) {
		t.Errorf("bad source type: err = %v, want unrepresentable", err)
	}
	_, err = ImagesInToolResult([]any{"not a map"})
	if err == nil || !IsUnrepresentable(err) {
		t.Errorf("non-map block: err = %v, want unrepresentable", err)
	}
}

func claudeToolResultReq() *wire.AnthropicRequest {
	return &wire.AnthropicRequest{
		MaxTokens: 64,
		Messages: []wire.AnthropicMessage{
			{Role: "user", Content: []wire.AnthropicBlock{{Type: "text", Text: "x"}}},
			{Role: "assistant", Content: []wire.AnthropicBlock{{
				Type: "tool_use", ID: "toolu_1", Name: "get_weather",
				Input: json.RawMessage(`{}`),
			}}},
		},
	}
}

func TestToolResultNestedImagesRefusedHonestly(t *testing.T) {
	req := claudeToolResultReq()
	req.Messages = append(req.Messages, wire.AnthropicMessage{
		Role: "user",
		Content: []wire.AnthropicBlock{{
			Type: "tool_result", ToolUseID: "toolu_1",
			Content: []any{
				map[string]any{"type": "image", "source": map[string]any{
					"type": "base64", "media_type": "image/png", "data": "QUJD",
				}},
			},
		}},
	})
	if _, err := ConvertClaudeRequestToGemini(req); !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable (image nested in tool result)", err)
	} else if !strings.Contains(err.Error(), "image block nested in a tool result") {
		t.Errorf("err = %v, want it to name the nested image", err)
	}
}

func TestToolResultNestedImagesInvalidMedia(t *testing.T) {
	req := claudeToolResultReq()
	req.Messages = append(req.Messages, wire.AnthropicMessage{
		Role: "user",
		Content: []wire.AnthropicBlock{{
			Type: "tool_result", ToolUseID: "toolu_1",
			Content: []any{
				map[string]any{"type": "image", "source": map[string]any{
					"type": "base64", "media_type": "image/png", "data": "!!!not-base64!!!",
				}},
			},
		}},
	})
	if _, err := ConvertClaudeRequestToGemini(req); !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable (invalid image media)", err)
	}
}

func TestMessageLevelImageMediaIntegrity(t *testing.T) {
	_, err := claudeBlockToGeminiParts(wire.AnthropicBlock{Type: "image", Source: &wire.AnthropicImageSource{
		Type: "base64", MediaType: "image/png", Data: "!!!not-base64!!!"},
	}, 0, 0, nil)
	if err == nil || !IsUnrepresentable(err) {
		t.Errorf("claudeBlockToGeminiParts invalid image: err = %v, want unrepresentable", err)
	}
	parts, err := claudeBlockToGeminiParts(wire.AnthropicBlock{Type: "image", Source: &wire.AnthropicImageSource{
		Type: "base64", MediaType: "image/png", Data: "QUJD",
	}}, 0, 0, nil)
	if err != nil {
		t.Fatalf("claudeBlockToGeminiParts valid image: %v", err)
	}
	if len(parts) != 1 || parts[0].InlineData == nil || parts[0].InlineData.Data != "QUJD" {
		t.Errorf("parts = %+v, want inlineData with data QUJD", parts)
	}
	_, err = geminiPartToAnthropicBlock(wire.GeminiPart{InlineData: &wire.GeminiInlineData{
		MimeType: "image/png", Data: "!!!not-base64!!!",
	}})
	if err == nil || !IsUnrepresentable(err) {
		t.Errorf("geminiPartToAnthropicBlock invalid inline: err = %v, want unrepresentable", err)
	}
	_, err = anthropicBlockToGeminiPart(wire.AnthropicBlock{Type: "image", Source: &wire.AnthropicImageSource{
		Type: "base64", MediaType: "image/png", Data: "!!!not-base64!!!"},
	})
	if err == nil || !IsUnrepresentable(err) {
		t.Errorf("anthropicBlockToGeminiPart invalid image: err = %v, want unrepresentable", err)
	}
}

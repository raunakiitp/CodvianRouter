package wire

import (
	"encoding/json"
	"errors"
	"testing"
)

// G20: the video-part rule now lives in the OpenAI -> Gemini
// conversion itself (VideoPartToGeminiPart, called by
// ConvertGeminiRequest's parts switch). These tests were relocated
// from the dead translate helper of the same name and extended with
// the live-path case.

func TestVideoPartToGeminiPartBase64(t *testing.T) {
	p := ContentPart{
		Type:     "video",
		VideoURL: &ImageURLPart{URL: "data:video/mp4;base64,AAAA"},
	}
	part, err := VideoPartToGeminiPart(p)
	if err != nil {
		t.Fatalf("VideoPartToGeminiPart: %v", err)
	}
	if part.VideoData == nil {
		t.Fatalf("expected a Gemini video part, got %+v", part)
	}
	if part.VideoData.MimeType != "video/mp4" || part.VideoData.Data != "AAAA" {
		t.Errorf("video payload = %+v, want mime video/mp4 data AAAA", part.VideoData)
	}
}

func TestVideoPartToGeminiPartRejectsUnsupported(t *testing.T) {
	p := ContentPart{
		Type:     "video",
		VideoURL: &ImageURLPart{URL: "https://example.com/video.mp4"},
	}
	_, err := VideoPartToGeminiPart(p)
	if err == nil {
		t.Fatal("expected an http(s) video url to be unrepresentable")
	}
	var unrepresentable *UnrepresentableError
	if !errors.As(err, &unrepresentable) {
		t.Fatalf("expected *wire.UnrepresentableError, got %T %v", err, err)
	}
}

// The live path: a chat request whose message carries a base64 video
// part converts to a Gemini request with the video part attached.
// Removing the "video" case from ConvertGeminiRequest's parts switch
// fails this test.
func TestConvertGeminiRequestAcceptsVideoPart(t *testing.T) {
	req := ChatCompletionRequest{
		Model: "gemini-2.5-pro",
		Messages: []ChatMessage{{
			Role:    "user",
			Content: json.RawMessage(`[{"type":"video","video_url":{"url":"data:video/mp4;base64,QUJD"}}]`),
		}},
	}
	out, err := ConvertGeminiRequest(req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest refused a video part: %v", err)
	}
	if len(out.Contents) != 1 || len(out.Contents[0].Parts) != 1 {
		t.Fatalf("contents = %+v, want one content with one part", out.Contents)
	}
	part := out.Contents[0].Parts[0]
	if part.VideoData == nil || part.VideoData.MimeType != "video/mp4" || part.VideoData.Data != "QUJD" {
		t.Fatalf("part = %+v, want the video part with mime video/mp4 data QUJD", part)
	}
}

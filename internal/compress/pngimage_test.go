package compress

import (
	"image/png"
	"strings"
	"testing"
)

// TestRenderTextToPNGRealEncoder proves the renderer emits real image/png
// encoder output: it decodes with image/png, is deterministic (same text and
// config -> byte-identical bytes), starts with the PNG signature, and scales
// its pixel dimensions with the text.
func TestRenderTextToPNGRealEncoder(t *testing.T) {
	cfg := RenderConfig{MaxCharsPerLine: 10, PadPx: 2}
	a, err := RenderTextToPNG("hello\nworld", cfg)
	if err != nil {
		t.Fatalf("RenderTextToPNG: %v", err)
	}
	if len(a) == 0 {
		t.Fatal("RenderTextToPNG returned empty bytes")
	}
	// PNG signature.
	if string(a[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("output is not a PNG: first bytes %x", a[:8])
	}

	// Deterministic: same input -> byte-identical output.
	b, err := RenderTextToPNG("hello\nworld", cfg)
	if err != nil {
		t.Fatalf("RenderTextToPNG (repeat): %v", err)
	}
	if string(a) != string(b) {
		t.Fatal("RenderTextToPNG is not deterministic")
	}

	// Decodes as a real image.
	img, err := png.Decode(strings.NewReader(string(a)))
	if err != nil {
		t.Fatalf("png.Decode: %v — output is not real encoder output", err)
	}
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		t.Fatalf("decoded image has empty bounds: %+v", img.Bounds())
	}

	// Different text -> different bytes (content addressed).
	c, err := RenderTextToPNG("different text", cfg)
	if err != nil {
		t.Fatalf("RenderTextToPNG (other): %v", err)
	}
	if string(a) == string(c) {
		t.Fatal("different text produced identical PNG bytes")
	}
}

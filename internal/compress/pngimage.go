// Package compress — G16 context-as-PNG render engine.
//
// render.go renders plain-text context into a deterministic PNG image using a
// built-in 5x7 bitmap font and the standard library's image/png encoder. No
// system font, no network, no external dependency: the same text always
// produces byte-identical PNG bytes.
//
// The renderer is used by the context-image engine (g16_engines.go), which
// consults the paginated profitability gate
// (renderPagesProfitableWithOverhead) before replacing text with page
// image parts: it renders only when the estimated image token cost is
// measurably below the real tokencount BPE text cost, and only for text
// the bitmap font can actually represent (textRenderable).
package compress

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"unicode/utf8"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// fontCell is the size of one glyph cell in pixels: 5 px glyph + 1 px spacing
// wide, 7 px glyph + 2 px spacing tall.
const (
	fontGlyphW = 5
	fontGlyphH = 7
	fontCellW  = 6
	fontCellH  = 9
)

// font5x7 is a built-in bitmap font for ASCII 32..126. Each entry holds 7
// rows; each row's low 5 bits are the glyph pixels (bit 0 = leftmost pixel).
// Undefined code points (and anything below space) render as the solid-block
// fallback glyph. The table is deterministic and compiled in — no font file is
// read at runtime.
var font5x7 = [128][7]uint8{
	0x00: {}, // 32 space: blank

	0x21: {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04}, // 33 !
	0x22: {0x0a, 0x0a, 0x00, 0x00, 0x00, 0x00, 0x00}, // 34 "
	0x23: {0x0e, 0x1f, 0x0e, 0x1f, 0x0e, 0x1f, 0x0e}, // 35 #
	0x24: {0x0c, 0x1f, 0x0c, 0x1f, 0x0c, 0x1f, 0x0c}, // 36 $
	0x25: {0x15, 0x0a, 0x1f, 0x0a, 0x15, 0x00, 0x00}, // 37 %
	0x26: {0x0e, 0x11, 0x0e, 0x11, 0x11, 0x0e, 0x00}, // 38 &
	0x27: {0x02, 0x04, 0x08, 0x00, 0x00, 0x00, 0x00}, // 39 '
	0x28: {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02}, // 40 (
	0x29: {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08}, // 41 )
	0x2a: {0x04, 0x0a, 0x1f, 0x0a, 0x04, 0x00, 0x00}, // 42 *
	0x2b: {0x00, 0x04, 0x04, 0x1f, 0x04, 0x04, 0x00}, // 43 +
	0x2c: {0x00, 0x00, 0x00, 0x00, 0x04, 0x04, 0x08}, // 44 ,
	0x2d: {0x00, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00}, // 45 -
	0x2e: {0x00, 0x00, 0x00, 0x00, 0x04, 0x00, 0x00}, // 46 .
	0x2f: {0x10, 0x08, 0x04, 0x02, 0x01, 0x00, 0x00}, // 47 /

	0x30: {0x0e, 0x11, 0x11, 0x11, 0x11, 0x0e, 0x00}, // 48 0
	0x31: {0x04, 0x0c, 0x04, 0x04, 0x04, 0x0e, 0x00}, // 49 1
	0x32: {0x0e, 0x11, 0x01, 0x0e, 0x10, 0x1f, 0x00}, // 50 2
	0x33: {0x0e, 0x11, 0x01, 0x0e, 0x01, 0x11, 0x0e}, // 51 3
	0x34: {0x02, 0x06, 0x0a, 0x12, 0x1f, 0x02, 0x02}, // 52 4
	0x35: {0x1f, 0x10, 0x1e, 0x01, 0x11, 0x0e, 0x00}, // 53 5
	0x36: {0x0e, 0x11, 0x10, 0x1e, 0x11, 0x11, 0x0e}, // 54 6
	0x37: {0x1f, 0x01, 0x02, 0x04, 0x08, 0x08, 0x00}, // 55 7
	0x38: {0x0e, 0x11, 0x11, 0x0e, 0x11, 0x11, 0x0e}, // 56 8
	0x39: {0x0e, 0x11, 0x11, 0x0e, 0x01, 0x11, 0x0e}, // 57 9

	0x3a: {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00}, // 58 :
	0x3b: {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x08}, // 59 ;
	0x3c: {0x08, 0x04, 0x02, 0x00, 0x02, 0x04, 0x08}, // 60 <
	0x3d: {0x00, 0x00, 0x1f, 0x00, 0x1f, 0x00, 0x00}, // 61 =
	0x3e: {0x02, 0x04, 0x08, 0x00, 0x08, 0x04, 0x02}, // 62 >
	0x3f: {0x0e, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04}, // 63 ?
	0x40: {0x0e, 0x11, 0x11, 0x11, 0x11, 0x0e, 0x00}, // 64 @ (placeholder)

	0x41: {0x0e, 0x11, 0x11, 0x1f, 0x11, 0x11, 0x00}, // 65 A
	0x42: {0x1e, 0x11, 0x11, 0x1e, 0x11, 0x11, 0x1e}, // 66 B
	0x43: {0x0e, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0e}, // 67 C
	0x44: {0x1c, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1c}, // 68 D
	0x45: {0x1f, 0x10, 0x10, 0x1e, 0x10, 0x10, 0x1f}, // 69 E
	0x46: {0x1f, 0x10, 0x10, 0x1e, 0x10, 0x10, 0x10}, // 70 F
	0x47: {0x0e, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0e}, // 71 G
	0x48: {0x11, 0x11, 0x11, 0x1f, 0x11, 0x11, 0x00}, // 72 H
	0x49: {0x0e, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0e}, // 73 I
	0x4a: {0x1f, 0x01, 0x01, 0x01, 0x11, 0x11, 0x0e}, // 74 J
	0x4b: {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11}, // 75 K
	0x4c: {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1f}, // 76 L
	0x4d: {0x11, 0x1b, 0x15, 0x15, 0x11, 0x11, 0x00}, // 77 M
	0x4e: {0x11, 0x11, 0x13, 0x15, 0x19, 0x11, 0x00}, // 78 N
	0x4f: {0x0e, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0e}, // 79 O
	0x50: {0x1e, 0x11, 0x11, 0x1e, 0x10, 0x10, 0x10}, // 80 P
	0x51: {0x0e, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0d}, // 81 Q
	0x52: {0x1e, 0x11, 0x11, 0x1e, 0x14, 0x12, 0x11}, // 82 R
	0x53: {0x0e, 0x11, 0x10, 0x0e, 0x01, 0x11, 0x0e}, // 83 S
	0x54: {0x1f, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04}, // 84 T
	0x55: {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0e}, // 85 U
	0x56: {0x11, 0x11, 0x11, 0x11, 0x11, 0x0a, 0x04}, // 87 V
	0x57: {0x11, 0x11, 0x11, 0x15, 0x15, 0x1a, 0x11}, // 88 W
	0x58: {0x11, 0x11, 0x0a, 0x04, 0x0a, 0x11, 0x11}, // 89 X
	0x59: {0x11, 0x11, 0x0a, 0x04, 0x04, 0x04, 0x04}, // 90 Y
	0x5a: {0x1f, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1f}, // 91 Z

	0x5b: {0x1f, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1f}, // 92 [
	0x5c: {0x01, 0x02, 0x04, 0x08, 0x10, 0x00, 0x00}, // 93 backslash (placeholder)
	0x5d: {0x1f, 0x01, 0x01, 0x01, 0x01, 0x01, 0x1f}, // 94 ]
	0x5e: {0x04, 0x0a, 0x11, 0x00, 0x00, 0x00, 0x00}, // 95 ^
	0x5f: {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1f}, // 96 _

	0x60: {0x04, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00}, // 97 `
	0x61: {0x00, 0x00, 0x0e, 0x11, 0x11, 0x11, 0x0e}, // 98 a
	0x62: {0x10, 0x10, 0x1e, 0x11, 0x11, 0x11, 0x1e}, // 99 b
	0x63: {0x00, 0x00, 0x0e, 0x11, 0x10, 0x11, 0x0e}, // 100 c
	0x64: {0x01, 0x01, 0x0e, 0x11, 0x11, 0x11, 0x0e}, // 101 d
	0x65: {0x00, 0x00, 0x0e, 0x11, 0x1e, 0x10, 0x0e}, // 102 e
	0x66: {0x04, 0x04, 0x0e, 0x11, 0x1e, 0x10, 0x10}, // 103 f
	0x67: {0x00, 0x00, 0x0e, 0x11, 0x11, 0x11, 0x0e}, // 104 g (placeholder)
	0x68: {0x10, 0x10, 0x1e, 0x11, 0x11, 0x11, 0x00}, // 105 h
	0x69: {0x04, 0x00, 0x0e, 0x04, 0x04, 0x04, 0x0e}, // 106 i
	0x6a: {0x01, 0x00, 0x11, 0x11, 0x11, 0x11, 0x0e}, // 107 j
	0x6b: {0x10, 0x10, 0x12, 0x14, 0x18, 0x14, 0x12}, // 108 k
	0x6c: {0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0e}, // 109 l
	0x6d: {0x00, 0x00, 0x1a, 0x15, 0x15, 0x11, 0x00}, // 110 m
	0x6e: {0x00, 0x00, 0x1e, 0x11, 0x11, 0x11, 0x00}, // 111 n
	0x6f: {0x00, 0x00, 0x0e, 0x11, 0x11, 0x11, 0x0e}, // 112 o
	0x70: {0x00, 0x00, 0x1e, 0x11, 0x11, 0x1e, 0x10}, // 113 p
	0x71: {0x00, 0x00, 0x0e, 0x11, 0x11, 0x0e, 0x01}, // 114 q
	0x72: {0x00, 0x00, 0x1e, 0x10, 0x10, 0x10, 0x00}, // 115 r
	0x73: {0x00, 0x00, 0x0e, 0x10, 0x0e, 0x01, 0x11}, // 116 s (placeholder)
	0x74: {0x10, 0x10, 0x0e, 0x11, 0x01, 0x01, 0x0e}, // 117 t
	0x75: {0x00, 0x00, 0x11, 0x11, 0x11, 0x11, 0x0e}, // 118 u
	0x76: {0x00, 0x00, 0x11, 0x11, 0x11, 0x0a, 0x04}, // 119 v
	0x77: {0x00, 0x00, 0x11, 0x11, 0x15, 0x15, 0x1a}, // 120 w
	0x78: {0x00, 0x00, 0x11, 0x0a, 0x04, 0x0a, 0x11}, // 121 x
	0x79: {0x00, 0x00, 0x11, 0x11, 0x0e, 0x04, 0x0e}, // 122 y
	0x7a: {0x00, 0x00, 0x1e, 0x01, 0x0e, 0x10, 0x1f}, // 123 z

	0x7b: {0x04, 0x02, 0x11, 0x11, 0x11, 0x02, 0x04}, // 124 {
	0x7c: {0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04}, // 125 |
	0x7d: {0x02, 0x04, 0x11, 0x11, 0x11, 0x04, 0x02}, // 126 }
	0x7e: {0x00, 0x00, 0x00, 0x0e, 0x00, 0x00, 0x00}, // 127 ~

	// solid block for undefined code points
	0x7f: {0x1f, 0x1f, 0x1f, 0x1f, 0x1f, 0x1f, 0x1f},
}

// fontGlyph returns the 7-row bitmap for code point r, or the solid block for
// anything undefined / out of range.
func fontGlyph(r rune) [7]uint8 {
	if r < 32 || r > 126 {
		return font5x7[0x7f]
	}
	return font5x7[r]
}

// textRenderable reports whether every rune of text has a real
// glyph in the built-in font: printable ASCII (32-126) plus the
// whitespace the wrapper normalises (newline, carriage return,
// tab). Anything else — accented letters, CJK, emoji, control
// characters, invalid UTF-8 — would render as the solid-block
// fallback glyph, destroying the information the image is meant
// to carry, so the context-image engine keeps such text as text
// instead of rendering it.
func textRenderable(text string) bool {
	for _, r := range text {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
		case r >= 32 && r <= 126:
		default:
			return false
		}
	}
	return true
}

// RenderConfig controls how text is rendered to PNG.
type RenderConfig struct {
	// MaxCharsPerLine wraps text at this many characters per line (0 = no wrap).
	MaxCharsPerLine int
	// LineHeightPx is the pixel height of each text line (default fontCellH).
	LineHeightPx int
	// PadPx is the border padding around the rendered block (default 4).
	PadPx int
	// MaxLinesPerPage bounds one page image to this many wrapped
	// lines (default 64). Longer text renders as multiple page
	// images (RenderTextToPNGPages) so no single image grows tall
	// enough for providers to downscale it into illegibility.
	MaxLinesPerPage int
}

func (cfg RenderConfig) effective() RenderConfig {
	if cfg.MaxCharsPerLine <= 0 {
		cfg.MaxCharsPerLine = 80
	}
	if cfg.LineHeightPx <= 0 {
		cfg.LineHeightPx = fontCellH
	}
	if cfg.PadPx < 0 {
		cfg.PadPx = 0
	}
	if cfg.MaxLinesPerPage <= 0 {
		cfg.MaxLinesPerPage = 64
	}
	return cfg
}

// RenderTextToPNG renders text into a single PNG image and returns
// the encoded bytes. The output is deterministic: identical input
// text and config produce byte-identical PNG bytes (image/png
// embeds no timestamp). Glyphs are black on a white background;
// text wraps at MaxCharsPerLine; every line is fontCellH pixels
// tall. Long text belongs in RenderTextToPNGPages, which bounds
// each image to MaxLinesPerPage lines; this single-image form is
// kept for direct callers that render short blocks.
func RenderTextToPNG(text string, cfg RenderConfig) ([]byte, error) {
	cfg = cfg.effective()
	return renderLinesPNG(wrapLines(text, cfg.MaxCharsPerLine), cfg)
}

// RenderTextToPNGPages renders text as a sequence of page images,
// each holding at most MaxLinesPerPage wrapped lines, in reading
// order. Pagination keeps every image short enough to stay legible
// through provider-side downscaling: a single image thousands of
// pixels tall would be shrunk until its 5x7 glyphs blur away.
// Output is deterministic per page, like RenderTextToPNG.
func RenderTextToPNGPages(text string, cfg RenderConfig) ([][]byte, error) {
	cfg = cfg.effective()
	pages := paginateLines(wrapLines(text, cfg.MaxCharsPerLine), cfg.MaxLinesPerPage)
	out := make([][]byte, 0, len(pages))
	for _, page := range pages {
		b, err := renderLinesPNG(page, cfg)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// paginateLines splits wrapped lines into pages of at most
// maxPerPage lines, preserving order. Empty input yields one
// empty page, matching the single-image render of empty text.
func paginateLines(lines []string, maxPerPage int) [][]string {
	if maxPerPage <= 0 {
		maxPerPage = 64
	}
	if len(lines) == 0 {
		return [][]string{{""}}
	}
	var pages [][]string
	for len(lines) > maxPerPage {
		pages = append(pages, lines[:maxPerPage])
		lines = lines[maxPerPage:]
	}
	return append(pages, lines)
}

// linesWidthPx returns the pixel width of the widest line in
// lines under cfg, padding included.
func linesWidthPx(lines []string, cfg RenderConfig) int {
	maxW := 0
	for _, ln := range lines {
		if w := utf8.RuneCountInString(ln) * fontCellW; w > maxW {
			maxW = w
		}
	}
	return maxW + 2*cfg.PadPx
}

// renderLinesPNG renders already-wrapped lines into one PNG image.
func renderLinesPNG(lines []string, cfg RenderConfig) ([]byte, error) {
	if len(lines) == 0 {
		lines = []string{""}
	}

	pad := cfg.PadPx
	width := linesWidthPx(lines, cfg)
	height := len(lines)*cfg.LineHeightPx + 2*pad

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	white := color.NRGBA{255, 255, 255, 255}
	black := color.NRGBA{0, 0, 0, 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, white)
		}
	}

	for li, ln := range lines {
		baseY := pad + li*cfg.LineHeightPx
		curX := pad
		for _, r := range ln {
			glyph := fontGlyph(r)
			for gy := 0; gy < fontGlyphH; gy++ {
				row := glyph[gy]
				for gx := 0; gx < fontGlyphW; gx++ {
					if row&(1<<uint(gx)) != 0 {
						img.SetNRGBA(curX+gx, baseY+gy, black)
					}
				}
			}
			curX += fontCellW
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("compress: encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// wrapLines splits text into lines of at most maxChars runes,
// preserving explicit newlines. Carriage returns are dropped (CRLF
// renders as LF) and tabs expand to four spaces so indented code
// keeps its shape instead of collapsing to block glyphs. Trailing
// whitespace on each line is otherwise preserved (it is meaningful
// in context); empty lines are kept as empty strings. Wrapping is
// rune-based so a multibyte rune is never split across lines.
func wrapLines(text string, maxChars int) []string {
	if maxChars <= 0 {
		maxChars = 80
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		para = strings.ReplaceAll(para, "\r", "")
		para = strings.ReplaceAll(para, "\t", "    ")
		if para == "" {
			out = append(out, "")
			continue
		}
		runes := []rune(para)
		for len(runes) > maxChars {
			out = append(out, string(runes[:maxChars]))
			runes = runes[maxChars:]
		}
		out = append(out, string(runes))
	}
	return out
}

// estimateImageTokens estimates the token cost of rendering text as an image of
// the given pixel dimensions. It is a local estimate (not a provider count):
// vision encoders bill roughly per 512x512 tile (~85 tokens per tile plus one
// tile for the image itself). Larger images cost more tokens; this is what lets
// the profitability gate decide honestly whether rendering wins.
//
// The estimate scales with pixel area so longer text (bigger image) costs more,
// matching the principle that only context whose image is cheaper than its text
// is rendered.
func estimateImageTokens(width, height int) int {
	if width <= 0 || height <= 0 {
		return 0
	}
	tilesW := (width + 511) / 512
	tilesH := (height + 511) / 512
	return tilesW*tilesH*85 + 85
}

// renderPNGPart renders text as a PNG image_url content part
// carrying a base64 data: PNG URL (the shape the provider wires
// accept). The part is role-neutral: the caller places it on a
// user-role message, the only role real providers accept image
// parts in. The caller must have already decided rendering is
// profitable.
func renderPNGPart(text string, cfg RenderConfig) (provider.ContentPart, bool) {
	pngBytes, err := RenderTextToPNG(text, cfg)
	if err != nil || len(pngBytes) == 0 {
		return provider.ContentPart{}, false
	}
	return provider.ContentPart{Type: "image_url", ImageURL: &wire.ImageURLPart{URL: "data:image/png;base64," + encodeBase64(pngBytes)}}, true
}

// contextImageDataURL returns the exact data: URL a single-image
// render of text produces under cfg. Rendering is deterministic,
// so a verifier can re-derive this value to check that an image
// is byte-identical to the render of the text it claims to
// replace.
func contextImageDataURL(text string, cfg RenderConfig) (string, bool) {
	part, ok := renderPNGPart(text, cfg)
	if !ok {
		return "", false
	}
	return part.ImageURL.URL, true
}

// renderPNGParts renders text as one PNG image_url content part
// per page (RenderTextToPNGPages), in reading order. The parts
// are role-neutral: the caller places them on a user-role
// message, the only role real providers accept image parts in.
// The caller must have already decided rendering is profitable.
func renderPNGParts(text string, cfg RenderConfig) ([]provider.ContentPart, bool) {
	pages, err := RenderTextToPNGPages(text, cfg)
	if err != nil || len(pages) == 0 {
		return nil, false
	}
	parts := make([]provider.ContentPart, 0, len(pages))
	for _, b := range pages {
		if len(b) == 0 {
			return nil, false
		}
		parts = append(parts, provider.ContentPart{Type: "image_url", ImageURL: &wire.ImageURLPart{URL: "data:image/png;base64," + encodeBase64(b)}})
	}
	return parts, true
}

// contextImageDataURLs returns the exact data: URLs a paginated
// render of text produces under cfg, one per page in reading
// order. Rendering is deterministic, so the fidelity gate
// re-derives these values to verify that every page image is
// byte-identical to the render of the original text it claims to
// replace.
func contextImageDataURLs(text string, cfg RenderConfig) ([]string, bool) {
	parts, ok := renderPNGParts(text, cfg)
	if !ok {
		return nil, false
	}
	urls := make([]string, 0, len(parts))
	for _, p := range parts {
		urls = append(urls, p.ImageURL.URL)
	}
	return urls, true
}

// encodeBase64 encodes b as standard base64 with no line breaks.
func encodeBase64(b []byte) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var sb strings.Builder
	sb.Grow(len(b) * 4 / 3)
	i := 0
	for i+3 <= len(b) {
		v := uint32(b[i])<<16 | uint32(b[i+1])<<8 | uint32(b[i+2])
		sb.WriteByte(alphabet[v>>18&0x3f])
		sb.WriteByte(alphabet[v>>12&0x3f])
		sb.WriteByte(alphabet[v>>6&0x3f])
		sb.WriteByte(alphabet[v&0x3f])
		i += 3
	}
	switch len(b) - i {
	case 1:
		v := uint32(b[i]) << 16
		sb.WriteByte(alphabet[v>>18&0x3f])
		sb.WriteByte(alphabet[v>>12&0x3f])
		sb.WriteByte('=')
		sb.WriteByte('=')
	case 2:
		v := uint32(b[i])<<16 | uint32(b[i+1])<<8
		sb.WriteByte(alphabet[v>>18&0x3f])
		sb.WriteByte(alphabet[v>>12&0x3f])
		sb.WriteByte(alphabet[v>>6&0x3f])
		sb.WriteByte('=')
	}
	return sb.String()
}

// contextImagePageSizes estimates the pixel dimensions of every
// page image a paginated render of text produces under cfg, in
// reading order, so the profitability gate can charge the true
// paginated cost (each page carries its own per-image base cost)
// before rendering.
func contextImagePageSizes(text string, cfg RenderConfig) [][2]int {
	cfg = cfg.effective()
	pages := paginateLines(wrapLines(text, cfg.MaxCharsPerLine), cfg.MaxLinesPerPage)
	sizes := make([][2]int, 0, len(pages))
	for _, page := range pages {
		sizes = append(sizes, [2]int{linesWidthPx(page, cfg), len(page)*cfg.LineHeightPx + 2*cfg.PadPx})
	}
	return sizes
}

// renderPagesProfitableWithOverhead is the paginated profitability
// gate: the summed image-token estimate of every page plus the
// rendered marker and caption text must stay below the real BPE
// text cost, so a paginated render only happens when the whole
// rendered form is cheaper than the text it replaces.
func renderPagesProfitableWithOverhead(textTokens int, pageSizes [][2]int, overheadTokens int) bool {
	if textTokens <= 0 || len(pageSizes) == 0 {
		return false
	}
	est := overheadTokens
	for _, s := range pageSizes {
		est += estimateImageTokens(s[0], s[1])
	}
	return est < textTokens
}

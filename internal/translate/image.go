package translate

import (
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
)

// knownOpenAISizes maps a recognised OpenAI image-generation size ("WxH")
// to its aspect ratio. The set is the full documented size set: the
// squares 1024x1024 / 512x512 / 256x256, the landscape/portrait
// 1792x1024 / 1024x1792, and the 2:3 / 3:2 pair. "auto" is a supported
// literal that is forwarded unchanged; it has no aspect ratio, so its
// value is "" and AspectRatioForOpenAISize refuses it (no ratio mapping
// in either direction).
var knownOpenAISizes = map[string]string{
	"1024x1024": "1:1",
	"1792x1024": "16:9",
	"1024x1792": "9:16",
	"256x256":   "1:1",
	"512x512":   "1:1",
	"1024x1536": "2:3",
	"1536x1024": "3:2",
	"auto":      "",
}

// knownOpenAIRatios is the inverse of knownOpenAISizes: aspect ratio ->
// canonical OpenAI size. A ratio maps to its canonical size, not to
// every size that shares it (1:1 stays 1024x1024 even though 256x256
// and 512x512 are also 1:1).
var knownOpenAIRatios = map[string]string{
	"1:1":  "1024x1024",
	"16:9": "1792x1024",
	"9:16": "1024x1792",
	"2:3":  "1024x1536",
	"3:2":  "1536x1024",
}

// AspectRatioForOpenAISize maps a known OpenAI image-generation size to its
// aspect ratio. Unknown sizes, and the ratio-less literal "auto", return
// ("", false).
func AspectRatioForOpenAISize(size string) (ratio string, ok bool) {
	ratio, ok = knownOpenAISizes[size]
	if !ok || ratio == "" {
		return "", false
	}
	return ratio, true
}

// IsSupportedOpenAISize reports whether size is a literal the gateway
// supports and forwards unchanged: a canonical "WxH" size or "auto".
// It is the shared predicate for the generations and edits paths, so
// "auto" is accepted on both and never interpreted as a ratio.
func IsSupportedOpenAISize(size string) bool {
	_, ok := knownOpenAISizes[size]
	return ok
}

// OpenAISizeForAspectRatio maps a known aspect ratio back to its canonical
// OpenAI image-generation size. Unknown ratios return ("", false).
func OpenAISizeForAspectRatio(ratio string) (size string, ok bool) {
	size, ok = knownOpenAIRatios[ratio]
	return size, ok
}

// SupportedOpenAISizes returns the canonical OpenAI image sizes the
// router recognises, sorted. It is the single source the router's
// honest refusals name, so a refusal can never advertise a size the
// router does not actually map.
func SupportedOpenAISizes() []string {
	out := make([]string, 0, len(knownOpenAISizes))
	for size := range knownOpenAISizes {
		out = append(out, size)
	}
	sort.Strings(out)
	return out
}

// SupportedOpenAIRatios returns the aspect ratios the router
// recognises, sorted.
func SupportedOpenAIRatios() []string {
	out := make([]string, 0, len(knownOpenAIRatios))
	for ratio := range knownOpenAIRatios {
		out = append(out, ratio)
	}
	sort.Strings(out)
	return out
}

// ParseOpenAISize parses a "WxH" size into width and height.
func ParseOpenAISize(size string) (w, h int, ok bool) {
	parts := strings.SplitN(size, "x", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// ImageRef is one image found during translation: either inline base64
// data or a URL source.
type ImageRef struct {
	MimeType string
	Data     string
	URL      string
}

// knownImageMimeTypes is the set of image MIME types the router accepts.
var knownImageMimeTypes = map[string]bool{
	"image/png":     true,
	"image/jpeg":    true,
	"image/gif":     true,
	"image/webp":    true,
	"image/bmp":     true,
	"image/tiff":    true,
	"image/svg+xml": true,
}

// ValidateImageMedia checks an image reference's integrity.
func ValidateImageMedia(ref ImageRef) error {
	if ref.Data != "" && ref.URL != "" {
		return unrep("image media sets both inline data and a URL; set exactly one")
	}
	if ref.Data != "" {
		if ref.MimeType == "" {
			return unrep("inline image media has no media type")
		}
		if !knownImageMimeTypes[ref.MimeType] {
			return unrep("inline image media type %q is not a supported image type", ref.MimeType)
		}
		if _, err := base64.StdEncoding.DecodeString(ref.Data); err != nil {
			return unrep("inline image data is not valid base64: %v", err)
		}
		return nil
	}
	if ref.URL != "" {
		return validateImageURL(ref.URL)
	}
	return unrep("image media has neither inline data nor a URL")
}

func validateImageURL(u string) error {
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return nil
	}
	if strings.HasPrefix(u, "data:") {
		return validateDataURL(u)
	}
	return unrep("image URL %q is not an http(s) URL or a data: URL", u)
}

func validateDataURL(u string) error {
	body, ok := strings.CutPrefix(u, "data:")
	if !ok {
		return unrep("data URL is malformed: %q", u)
	}
	meta, data, ok := strings.Cut(body, ",")
	if !ok {
		return unrep("data URL is malformed: missing comma separator in %q", u)
	}
	if strings.HasSuffix(meta, ";base64") {
		mime := strings.TrimSuffix(meta, ";base64")
		if mime != "" && !knownImageMimeTypes[mime] {
			return unrep("data URL media type %q is not a supported image type", mime)
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			return unrep("data URL data is not valid base64: %v", err)
		}
		return nil
	}
	if meta != "" && !knownImageMimeTypes[meta] {
		return unrep("data URL media type %q is not a supported image type", meta)
	}
	return nil
}

// ImagesInToolResult extracts the image references nested inside one
// tool-result content value.
func ImagesInToolResult(content any) ([]ImageRef, error) {
	if content == nil {
		return nil, nil
	}
	switch c := content.(type) {
	case string:
		return nil, nil
	case []any:
		refs := make([]ImageRef, 0, len(c))
		for i, item := range c {
			obj, ok := item.(map[string]any)
			if !ok {
				return nil, unrep("content[%d] has an unsupported shape", i)
			}
			if t, _ := obj["type"].(string); t != "image" {
				continue
			}
			ref, err := imageRefFromClaudeBlock(obj, i)
			if err != nil {
				return nil, err
			}
			refs = append(refs, ref)
		}
		return refs, nil
	default:
		return nil, unrep("tool-result content of type %T is not supported", content)
	}
}

func imageRefFromClaudeBlock(obj map[string]any, index int) (ImageRef, error) {
	src, ok := obj["source"].(map[string]any)
	if !ok {
		return ImageRef{}, unrep("content[%d] is an image block with no source", index)
	}
	st, _ := src["type"].(string)
	var ref ImageRef
	switch st {
	case "base64":
		ref.MimeType, _ = src["media_type"].(string)
		ref.Data, _ = src["data"].(string)
	case "url":
		ref.URL, _ = src["url"].(string)
	default:
		return ImageRef{}, unrep("content[%d] image source type %q is not supported", index, st)
	}
	return ref, nil
}

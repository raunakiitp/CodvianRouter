// Package compress — G16 lane engines: context-image, read-lifecycle, llm.
//
// All three engines are lossless, deterministic and content-addressed:
// they remove redundancy that carries no new information (repeated
// message blocks, repeated consecutive lines, repeated content across
// roles) and replace what they remove with a content-addressed marker so
// the model can still see the original earlier in the request. No model
// is called and no network is used — an operator-configured LLM tier
// (EngineSLMTier, tier.go) is a separate concern, and this file does not
// pretend otherwise.
//
// Each engine is safe to run inside the stacked pipeline (pipeline.go):
// applyStage skips any stage that would inflate, and finalGates run the
// M7.2 fidelity gate and M7.3 inflation guard on the whole result, so a
// G16 engine can never ship a corrupted or more expensive prompt.

package compress

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// Engine ids, registered in DefaultRegistry. Exactly these strings.
const (
	// EngineContextImage is the context-image engine: repeated message
	// blocks (same role + content) within one request are replaced by a
	// [context-image:ref sha=...] marker naming the first occurrence, so
	// repeated context is not transmitted twice, and long assistant or
	// tool context is rendered as a PNG image when the target is
	// affirmatively vision-capable and rendering measurably wins (see
	// runContextImage). Client-supplied image parts are left untouched
	// — the engine never guesses at multimodal content.
	EngineContextImage = "context-image"
	// EngineReadLifecycle is the read-lifecycle engine: consecutive
	// duplicate lines within a plain-text message are collapsed to a
	// single occurrence — a line re-read carries no new information.
	EngineReadLifecycle = "read-lifecycle"
	// EngineLLM is the llm engine: repeated content (same text, any
	// non-user role) within one request is replaced by a
	// [llm:ref sha=...] marker naming the first occurrence.
	EngineLLM = "llm"
)

// Step names reported by the registry/apply path for the G16 engines.
const (
	StepContextImage  = "context_image_dedup"
	StepReadLifecycle = "read_lifecycle_compact"
	StepLLM           = "llm_context_dedup"
)

// contextImageRefMarker renders the context-image reference marker for a
// content SHA (first 16 hex chars travel, as with dedup/CCR markers).
func contextImageRefMarker(sha string) string {
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "[context-image:ref sha=" + sha + "]"
}

// parseContextImageRef reports whether s is exactly a context-image
// reference marker and returns its sha.
func parseContextImageRef(s string) (string, bool) {
	const prefix = "[context-image:ref sha="
	if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, "]") {
		return "", false
	}
	sha := s[len(prefix) : len(s)-1]
	if sha == "" {
		return "", false
	}
	return sha, true
}

// readLifecycleCompactionMarker ... not used: read-lifecycle removes the
// duplicate lines outright rather than marking them, since nothing is
// replaced by a pointer — the removed lines were byte-identical repeats.

// llmRefMarker renders the llm reference marker for a content SHA.
func llmRefMarker(sha string) string {
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "[llm:ref sha=" + sha + "]"
}

// parseLLMRef reports whether s is exactly an llm reference marker and
// returns its sha.
func parseLLMRef(s string) (string, bool) {
	const prefix = "[llm:ref sha="
	if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, "]") {
		return "", false
	}
	sha := s[len(prefix) : len(s)-1]
	if sha == "" {
		return "", false
	}
	return sha, true
}

// sha16 returns the first 16 hex chars of the SHA-256 of s.
func sha16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

// contextImageRenderCfg is the deterministic render config used by the
// context-image engine: compact 80-char lines paginated at 64 lines per
// page image, no timestamps in the PNG, so the same text always produces
// byte-identical image bytes.
var contextImageRenderCfg = RenderConfig{
	MaxCharsPerLine: 80,
	LineHeightPx:    fontCellH,
	PadPx:           4,
	MaxLinesPerPage: 64,
}

// readPath extracts a file-path hint from a Read-tool result message. A Read
// result is a tool message (role "tool"); the path is m.Name when set, else the
// first whitespace-delimited token of the content when it looks like a path
// (contains '/' or '.'). Empty when not a Read or no path can be determined.
func readPath(m provider.Message) string {
	if m.Role != "tool" {
		return ""
	}
	if m.Name != "" {
		return m.Name
	}
	for _, tok := range strings.Fields(m.Content) {
		if strings.ContainsAny(tok, "/.") {
			return tok
		}
	}
	return ""
}

// contextImageRenderedMarker renders the marker a rendered message
// keeps in its original role: the message's text was rendered as a
// PNG image carried by a following user-role message (image parts
// only ever ride on user messages — real providers reject them in
// system, assistant and tool messages). The sha is the first 16 hex
// chars of dedupContentSHA(role, original content), binding the
// marker to the exact text that was rendered; the fidelity gate
// re-derives the render from that binding.
func contextImageRenderedMarker(sha string) string {
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "[context-image:rendered sha=" + sha + "]"
}

// parseContextImageRendered reports whether s is exactly a
// context-image rendered marker and returns its sha.
func parseContextImageRendered(s string) (string, bool) {
	const prefix = "[context-image:rendered sha="
	if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, "]") {
		return "", false
	}
	sha := s[len(prefix) : len(s)-1]
	if sha == "" {
		return "", false
	}
	return sha, true
}

// contextImageCaption is the text part that precedes a rendered
// image in its user-role message, naming the role and content hash
// of the message the image renders.
func contextImageCaption(role, sha string) string {
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "[context-image: rendered " + role + " context sha=" + sha + "]"
}

// contextImagePageCaption is the caption for one page of a
// paginated render: page i of n, 1-based. A single-page render
// keeps the plain caption, so short renders read exactly as
// before pagination existed.
func contextImagePageCaption(role, sha string, page, pages int) string {
	if pages <= 1 {
		return contextImageCaption(role, sha)
	}
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "[context-image: rendered " + role + " context sha=" + sha + " page " + strconv.Itoa(page) + "/" + strconv.Itoa(pages) + "]"
}

// contextImageRenderable reports whether m may be rendered under
// ctx: the vision gate must be affirmatively open, the role must be
// assistant or tool (system/developer instructions keep their
// privilege and text form, user turns are never rendered), an
// assistant turn carrying tool calls is never rendered (its
// following tool results must answer it directly), and the text
// must be representable in the bitmap font — text carrying runes
// with no real glyph would render as solid blocks, destroying
// information while looking like a token saving, so it stays
// text.
func contextImageRenderable(m provider.Message, ctx EngineContext) bool {
	if !ctx.VisionCapable {
		return false
	}
	if !textRenderable(m.Content) {
		return false
	}
	switch m.Role {
	case "assistant":
		return len(m.ToolCalls) == 0
	case "tool":
		return true
	default:
		return false
	}
}

// contextImageOverheadTokens counts the real BPE cost of the
// rendered marker plus every page caption: the text a render adds
// back, charged against the profitability gate so a render only
// wins when images + marker + captions together cost less than
// the original text.
func contextImageOverheadTokens(model, marker string, captions ...string) (int, error) {
	total, err := textTokenCount(model, marker)
	if err != nil {
		return 0, err
	}
	for _, caption := range captions {
		n, err := textTokenCount(model, caption)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// runContextImage runs the context-image engine. Each eligible
// message block is either kept as text, rendered as a PNG image, or
// — for a duplicate block or a stale re-read of an already-seen
// path — collapsed to a reference marker so the same context is
// not transmitted twice.
//
// Wire shape: image parts only ever ride on user-role messages.
// Real providers reject image_url parts in system, assistant and
// tool messages (the Anthropic wire refuses non-text content in
// system/tool messages outright, and assistant image blocks are
// not accepted), so a rendered assistant or tool message keeps its
// original role, tool_call_id and tool calls as a
// [context-image:rendered sha=...] text marker, and the PNG itself
// travels in a user-role message inserted after it — after the
// whole tool-result run, so tool pairing order is preserved, with
// a caption naming each rendered message. User messages are never
// touched; part-carrying messages are left alone; already-marked
// messages are left alone (idempotent).
//
// Vision gate: rendering happens only when ctx.VisionCapable
// affirmatively reports that every target that could serve the
// request accepts image input. Without that evidence the engine
// keeps text — a text-only target would reject the image parts.
// Text the bitmap font cannot represent also stays text: rendering
// it would substitute solid blocks for real glyphs. The
// profitability gate still applies on top: render only when the
// estimated paginated image token cost plus the marker and page
// caption text is below the real tokencount BPE text cost. Long
// messages render as multiple page images (64 lines per page),
// each captioned with its page number.
func runContextImage(in []provider.Message, ctx EngineContext) []provider.Message {
	if len(in) == 0 {
		return in
	}
	out := make([]provider.Message, 0, len(in))
	// seenPathSHA records, per Read path, the content sha last
	// transmitted for that path. A re-read collapses only when its
	// content is byte-identical to what was transmitted; changed
	// content is new information and is transmitted again. Paths
	// are recorded after transmission, never before, so a collapse
	// can never reference content that was not sent.
	seenPathSHA := map[string]string{}
	seenContent := map[string]bool{}
	type pendingImage struct {
		caption string
		part    provider.ContentPart
	}
	var pending []pendingImage
	flush := func() {
		if len(pending) == 0 {
			return
		}
		msg := provider.Message{Role: "user"}
		captions := make([]string, 0, len(pending))
		for _, p := range pending {
			msg.Parts = append(msg.Parts, provider.ContentPart{Type: "text", Text: p.caption}, p.part)
			captions = append(captions, p.caption)
		}
		msg.Content = strings.Join(captions, "\n")
		out = append(out, msg)
		pending = nil
	}
	for _, m := range in {
		if m.Role != "tool" {
			// Rendered images queued from a tool-result run ride
			// immediately after that run, before the next non-tool
			// message, so tool pairing order is preserved.
			flush()
		}
		if m.Role == "user" || len(m.Parts) > 0 || m.Content == "" {
			out = append(out, m)
			continue
		}
		if _, isMarker := parseContextImageRef(m.Content); isMarker {
			out = append(out, m)
			continue
		}
		if _, isRendered := parseContextImageRendered(m.Content); isRendered {
			out = append(out, m)
			continue
		}
		sha := dedupContentSHA(m.Role, m.Content)
		if seenContent[sha] {
			marked := m
			marked.Content = contextImageRefMarker(sha)
			out = append(out, marked)
			continue
		}
		seenContent[sha] = true
		// Path-aware stale-Read collapse: a tool message that
		// re-reads a path whose transmitted content is
		// byte-identical to this content collapses to a reference
		// marker instead of being re-transmitted. Changed content
		// for a seen path falls through and is transmitted: it is
		// new information, and collapsing it would silently drop
		// the change while naming a hash that was never sent.
		path := readPath(m)
		if path != "" {
			if prevSHA, ok := seenPathSHA[path]; ok && prevSHA == sha {
				marked := m
				marked.Content = contextImageRefMarker(sha)
				out = append(out, marked)
				continue
			}
		}
		// transmit appends m as text and records its content as
		// the path's transmitted content.
		transmit := func(msg provider.Message) {
			if path != "" {
				seenPathSHA[path] = sha
			}
			out = append(out, msg)
		}
		if !contextImageRenderable(m, ctx) {
			transmit(m)
			continue
		}
		textTokens, err := textTokenCount(ctx.Model, m.Content)
		if err != nil {
			transmit(m)
			continue
		}
		marker := contextImageRenderedMarker(sha)
		pageSizes := contextImagePageSizes(m.Content, contextImageRenderCfg)
		captions := make([]string, 0, len(pageSizes))
		for i := range pageSizes {
			captions = append(captions, contextImagePageCaption(m.Role, sha, i+1, len(pageSizes)))
		}
		overhead, err := contextImageOverheadTokens(ctx.Model, marker, captions...)
		if err != nil {
			transmit(m)
			continue
		}
		if !renderPagesProfitableWithOverhead(textTokens, pageSizes, overhead) {
			transmit(m)
			continue
		}
		parts, ok := renderPNGParts(m.Content, contextImageRenderCfg)
		if !ok || len(parts) != len(captions) {
			transmit(m)
			continue
		}
		marked := m
		marked.Content = marker
		marked.Parts = nil
		if path != "" {
			seenPathSHA[path] = sha
		}
		out = append(out, marked)
		for i, part := range parts {
			pending = append(pending, pendingImage{caption: captions[i], part: part})
		}
	}
	flush()
	return out
}

// textTokenCount returns the local BPE token count of text under model.
func textTokenCount(model, text string) (int, error) {
	c, err := tokencount.CountPrompt(model, []provider.Message{{Role: "user", Content: text}})
	if err != nil {
		return 0, err
	}
	return c.Tokens, nil
}

// contextImageCallSite is the call-site seam used by ApplyWithOptions to invoke
// the context-image engine. Tests may replace it to neutralise the call site
// (see the bite-proof test), then restore it. It defaults to runContextImage.
var contextImageCallSite = runContextImage

// runReadLifecycle runs the read-lifecycle engine. Within each plain-text
// message, runs of consecutive identical lines are collapsed to a single
// occurrence. Messages carrying fenced code or parts are left untouched
// (a fence or an image must never be collapsed mid-structure). Lossless:
// a repeated consecutive line carries no new information.
func runReadLifecycle(in []provider.Message, _ EngineContext) []provider.Message {
	out := make([]provider.Message, len(in))
	copy(out, in)
	for i, m := range out {
		if len(m.Parts) > 0 || m.Content == "" {
			continue
		}
		if strings.Contains(m.Content, "```") || strings.Contains(m.Content, "~~~") {
			continue
		}
		if compacted := collapseConsecutiveLines(m.Content); compacted != m.Content {
			out[i].Content = compacted
		}
	}
	return out
}

// collapseConsecutiveLines removes consecutive duplicate lines from s,
// keeping the first occurrence of each run.
func collapseConsecutiveLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if len(out) > 0 && out[len(out)-1] == ln {
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// runLLM runs the llm engine. A message block whose content snapshot was
// already seen earlier in this request (any non-user role) is replaced by
// its reference marker; the first occurrence is kept. User messages are
// never deduped. Part-carrying messages are left alone. Lossless: every
// removed block's bytes survive in its first occurrence.
//
// The key is content only (not role + content): the llm engine treats the
// same substance repeated under a different role as the same context,
// whereas context-image keys on role + content.
func runLLM(in []provider.Message, _ EngineContext) []provider.Message {
	out := make([]provider.Message, len(in))
	copy(out, in)
	seen := map[string]bool{}
	for i, m := range out {
		if m.Role == "user" || len(m.Parts) > 0 || m.Content == "" {
			continue
		}
		if _, ok := parseLLMRef(m.Content); ok {
			continue
		}
		sha := sha16(m.Content)
		if seen[sha] {
			out[i].Content = llmRefMarker(sha)
			continue
		}
		seen[sha] = true
	}
	return out
}

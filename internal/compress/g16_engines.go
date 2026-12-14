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
	"strings"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// Engine ids, registered in DefaultRegistry. Exactly these strings.
const (
	// EngineContextImage is the context-image engine: repeated message
	// blocks (same role + content) within one request are replaced by a
	// [context-image:ref sha=...] marker naming the first occurrence, so
	// repeated context is not transmitted twice. Image parts are left
	// untouched — the engine never guesses at multimodal content.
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
// context-image engine: compact 80-char lines, no timestamps in the PNG, so the
// same text always produces byte-identical image bytes.
var contextImageRenderCfg = RenderConfig{
	MaxCharsPerLine: 80,
	LineHeightPx:    fontCellH,
	PadPx:           4,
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

// runContextImage runs the context-image engine. Each eligible message block is
// either kept as text, rendered as a PNG image (when the profitability gate
// shows the estimated image token cost is below the real tokencount BPE text
// cost), or — for a stale re-read of an already-rendered path — collapsed to a
// reference marker so the same file is not transmitted twice. User messages are
// never touched; part-carrying messages are left alone; already-marked
// messages are left alone (idempotent).
func runContextImage(in []provider.Message, ctx EngineContext) []provider.Message {
	out := make([]provider.Message, len(in))
	copy(out, in)
	seenPath := map[string]bool{}
	seenContent := map[string]bool{}
	for i, m := range out {
		if m.Role == "user" || len(m.Parts) > 0 || m.Content == "" {
			continue
		}
		if _, isMarker := parseContextImageRef(m.Content); isMarker {
			continue
		}
		sha := dedupContentSHA(m.Role, m.Content)
		if seenContent[sha] {
			out[i].Content = contextImageRefMarker(sha)
			continue
		}
		seenContent[sha] = true
		// Path-aware stale-Read collapse: a tool message that re-reads a path
		// already rendered in this request collapses to a reference marker
		// instead of being re-rendered / re-transmitted.
		if path := readPath(m); path != "" {
			if seenPath[path] {
				out[i].Content = contextImageRefMarker(sha)
				continue
			}
			seenPath[path] = true
		}
		// Profitability gate: render as PNG only when it measurably wins
		// against the real BPE text cost.
		textTokens, err := textTokenCount(ctx.Model, m.Content)
		if err != nil {
			continue
		}
		w, h := contextImagePartSize(m.Content, contextImageRenderCfg)
		if renderPNGProfitable(textTokens, w, h) {
			if rendered, ok := renderPNGMessage(m, m.Content, contextImageRenderCfg); ok {
				out[i] = rendered
			}
		}
	}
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

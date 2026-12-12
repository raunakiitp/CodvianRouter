// Package compress — G64 lane: the lean-context engine.
//
// lean-context is a tool-output-heavy compressor. Where the other
// content engines treat every message the same, lean-context takes
// the shape of the request into account: it compacts tool output
// hard (ANSI strip, volatile-line drop, duplicate collapse, head+tail
// truncation) and skeletonises prose, while preserving tool-call
// structure and tool-call argument fidelity byte-for-byte. A
// tool-heavy request therefore compresses harder than a plain-text
// request at the same fidelity: the tool outputs carry the bulk of a
// tool-heavy prompt, and they are exactly what this engine removes.
//
// Safety contract (what LeanContextMessages guarantees):
//
//   - Roles, names, tool-call ids, tool-call argument JSON and
//     multimodal parts are never touched. The assistant's ToolCalls
//     survive byte-identical (structure + argument fidelity), and a
//     tool message keeps its ToolCallID.
//   - Fenced code blocks, complete JSON values and URLs are kept
//     byte-identical or removed whole — never cut mid-unit (the M7.2
//     fidelity gate, CheckLossy, owns the check; this engine is built
//     to pass it).
//   - The last message keeps its role and identifiers (only its
//     plain-text body may shrink).
//
// The engine is deterministic and calls no model and no network. An
// optional operator-configured sidecar endpoint may offload the heavy
// step; when no sidecar is configured — or the sidecar is
// unreachable — the engine runs the identical in-process compaction
// and NEVER fails the request for the missing sidecar. The sidecar is
// an optimisation, never a dependency (see sidecar.go).
package compress

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// EngineLeanContext is the registry id of the lean-context engine.
// Exactly this string.
const EngineLeanContext = "lean-context"

// StepLeanContext is the step name Apply/registry reports when the
// lean-context engine changed anything.
const StepLeanContext = "lean_context_tool_compaction"

// PriorityLeanContext places lean-context after the G16 lossless dedup
// engines (24-26) so it sees already-deduplicated input. It is the
// last content engine.
const PriorityLeanContext = 27

// Lean-context tuning. These are CHOSEN defaults, not measurements:
// they set how hard the engine compacts. They were tuned so the
// engine measures at or below the 0.48 target (output/input, real BPE
// counts) on the fixed 13-case corpus in
// internal/compress/evalharness — see TestLeanContext, which measures
// the live number rather than trusting this comment.
const (
	// leanProseKeepSentences caps how many sentences of a prose
	// (non-fenced, non-tool) message survive: first + last + the
	// longest middle sentences, up to this count.
	leanProseKeepSentences = 2
	// leanProseMaxRunes caps a prose message's surviving body.
	leanProseMaxRunes = 32
	// leanToolMaxRunes caps a tool-output message's surviving body.
	leanToolMaxRunes = 40
	// leanTrimFraction is the rune-budget fraction the lean trim
	// chases by dropping whole low-value messages (oldest first).
	// Kept just below the token target so the token factor lands
	// at or under 0.48.
	leanTrimFraction = 0.44
	// leanMinCompactRunes is the smallest body the compaction will
	// touch. Below it the body is left byte-identical: compacting a
	// tiny body cannot save meaningful tokens and risks inflating it
	// (a cut word plus a marker may retokenise larger).
	leanMinCompactRunes = 64
	// leanElideMinRunes is the size at which a protected payload (a
	// fenced code block or a complete JSON value) is elided to a
	// compact marker instead of travelling in full. The M7.2 fidelity
	// gate permits this: a unit is kept byte-identical or removed
	// whole, never cut — and an elided unit leaves no fragment, so the
	// gate passes. A message that is nothing BUT the unit keeps it
	// whole (a payload is only elided when the message carries other
	// content too).
	leanElideMinRunes = 96
)

// placeholder delimiters for masked protected units.
const (
	leanMaskOpen  = "\x00\x1f"
	leanMaskClose = "\x1f\x00"
)

// LeanContextMessages runs the lean-context compaction. It is lossy
// (it removes content) and deterministic. It never errors and never
// returns an empty slice for a non-empty input.
func LeanContextMessages(msgs []provider.Message) []provider.Message {
	if len(msgs) == 0 {
		return msgs
	}
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)

	// 1. Per-message body compaction: protected units (fences, JSON,
	//    URLs) stay whole; tool output is compacted hard, prose is
	//    skeletonised.
	for i := range out {
		m := &out[i]
		if len(m.Parts) > 0 || m.Content == "" {
			continue
		}
		budget := leanProseMaxRunes
		elideMin := leanElideMinRunes
		if m.Role == "tool" {
			budget = leanToolMaxRunes
			// A tool result is exactly what this engine is built to
			// compact: a tool payload (JSON or plain text) is elided /
			// reduced regardless of position, so a tool-heavy request
			// compresses hardest.
			elideMin = 0
		}
		compact := leanCompactContent(m.Content, budget, elideMin)
		// Never grow a message: a compaction that does not shorten the
		// body is discarded (the inflation guard owns the check at the
		// request level; this engine also refuses to enlarge a single
		// body).
		if leanRuneLen(compact) < leanRuneLen(m.Content) {
			m.Content = compact
		}
	}

	// 2. Repeated-block dedup: a non-user (role, content) block seen
	//    earlier in the request is replaced by a marker (system-heavy
	//    prompts collapse to one copy).
	out = leanDedupBlocks(out)

	// 3. Tool-link compaction: when several tool messages answer the
	//    same tool_call id, only the latest result survives.
	out = leanKeepLatestToolResults(out)

	// 4. Lean trim: drop whole low-value messages (oldest first) until
	//    the surviving rune total is under the lean fraction. The last
	//    message is never dropped.
	out = leanTrim(out)

	return out
}

// leanCompactContent compacts one message body. Fenced blocks,
// complete JSON values and URLs are masked out first so the prose pass
// can never cut them; they are restored whole afterwards.
func leanCompactContent(content string, maxRunes, elideMin int) string {
	if leanRuneLen(content) < leanMinCompactRunes {
		return content
	}
	masked, restore := leanMaskUnits(content, elideMin)
	parts := strings.Split(masked, "\n")
	var b strings.Builder
	var prose strings.Builder
	flushProse := func() {
		if prose.Len() == 0 {
			return
		}
		b.WriteString(leanSkeletonProse(prose.String(), maxRunes))
		prose.Reset()
	}
	for _, ln := range parts {
		if strings.HasPrefix(ln, leanMaskOpen) {
			flushProse()
			b.WriteString(ln)
			b.WriteString("\n")
			continue
		}
		prose.WriteString(ln)
		prose.WriteString("\n")
	}
	flushProse()
	out := b.String()
	// Collapse blank lines while protected units are still masked, so
	// nothing inside a restored fence or JSON value is ever altered.
	out = leanCollapseBlankLines(out)
	out = leanRestoreUnits(out, restore)
	return out
}

// leanRestoreUnits puts every masked unit back: block units isolated by
// newlines, inline units in place.
func leanRestoreUnits(s string, restore map[string]leanUnit) string {
	for tok, u := range restore {
		rep := u.val
		if u.isolate {
			rep = "\n" + u.val + "\n"
		}
		s = strings.ReplaceAll(s, tok, rep)
	}
	return s
}

// leanSkeletonProse is the prose pass: strip ANSI, drop volatile
// progress lines, collapse consecutive duplicate lines, then keep the
// first and last sentence plus the longest middle sentences up to
// maxRunes. Fence/JSON/URL units are absent (masked out).
func leanSkeletonProse(s string, maxRunes int) string {
	s = StripANSI(s)
	s = leanCleanLines(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if len([]rune(s)) <= maxRunes {
		return s
	}
	sents := leanSentences(s)
	if len(sents) <= 1 {
		// A single-sentence body is only worth cutting when it is
		// clearly oversized — cutting a body that barely exceeds
		// maxRunes can inflate the token count (the cut word plus the
		// ellipsis may retokenise larger), so it is left alone.
		if len([]rune(s)) < maxRunes*2 {
			return s
		}
		return leanHeadTail(s, maxRunes)
	}
	return leanPickSentences(sents, maxRunes)
}

// leanCleanLines drops volatile progress lines and collapses runs of
// consecutive duplicate lines and blank lines.
func leanCleanLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if leanIsVolatileLine(ln) {
			continue
		}
		if len(out) > 0 && out[len(out)-1] == ln {
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

func leanCollapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, strings.TrimRight(ln, " \t"))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// leanVolatileMarkers / leanVolatilePrefixes name tool-output lines
// that carry no information a model needs: progress spinners, percent
// bars, timestamps and carriage-return repaint frames.
var leanVolatilePrefixes = []string{
	"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏",
	"Progress:", "Running ", "Downloading ", "Uploading ", "Installing ",
	"Waiting", "Loading",
}

var leanVolatileMarkers = []string{"\r", "[█", "[▓", "[░", "[▒"}

// leanIsVolatileLine reports whether a line is a progress/status line.
func leanIsVolatileLine(ln string) bool {
	trimmed := strings.TrimSpace(ln)
	if trimmed == "" {
		return false
	}
	for _, p := range leanVolatilePrefixes {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	for _, mk := range leanVolatileMarkers {
		if strings.Contains(trimmed, mk) {
			return true
		}
	}
	if strings.HasSuffix(trimmed, "%") && (strings.Contains(trimmed, "[") || strings.Contains(trimmed, "…")) {
		return true
	}
	return false
}

// leanSentences splits prose into sentences.
func leanSentences(s string) []string {
	raw := sentenceSplitter.FindAllString(s, -1)
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if t := strings.TrimSpace(x); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// leanPickSentences keeps the first + last sentences and the longest
// middle sentences, up to maxRunes total.
func leanPickSentences(sents []string, maxRunes int) string {
	if len(sents) <= 1 {
		return strings.Join(sents, " ")
	}
	keep := map[int]bool{0: true, len(sents) - 1: true}
	mid := make([]int, 0, len(sents))
	for i := 1; i < len(sents)-1; i++ {
		mid = append(mid, i)
	}
	sort.SliceStable(mid, func(a, b int) bool {
		return leanRuneLen(sents[mid[a]]) > leanRuneLen(sents[mid[b]])
	})
	used := leanRuneLen(sents[0]) + leanRuneLen(sents[len(sents)-1])
	kept := 0
	for _, i := range mid {
		if kept >= leanProseKeepSentences-1 {
			break
		}
		if used+leanRuneLen(sents[i]) > maxRunes {
			break
		}
		keep[i] = true
		used += leanRuneLen(sents[i])
		kept++
	}
	out := make([]string, 0, len(keep))
	for i, s := range sents {
		if keep[i] {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// leanHeadTail keeps the first and last maxRunes/2 runes of s.
func leanHeadTail(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	half := maxRunes / 2
	return string(r[:half]) + "…" + string(r[len(r)-half:])
}

func leanRuneLen(s string) int { return len([]rune(s)) }

// leanUnit is a masked protected unit. Block units (fences, JSON
// values) are restored isolated by newlines so they are never spliced
// onto neighbouring text; inline units (URLs) are restored in place.
type leanUnit struct {
	val     string
	isolate bool
}

// leanMaskUnits replaces every complete JSON value, fenced block and
// URL in content with an opaque placeholder, returning the masked
// text and a token→unit map. A JSON value at least elideMin runes long
// is elided to a marker instead (elideMin 0 elides any JSON, used for
// tool results — the payload this engine targets).
func leanMaskUnits(content string, elideMin int) (string, map[string]leanUnit) {
	restore := map[string]leanUnit{}
	work := content
	n := 0
	mask := func(units []string, isolate bool, kind string) {
		us := append([]string(nil), units...)
		sort.SliceStable(us, func(i, j int) bool { return len(us[i]) > len(us[j]) })
		for _, u := range us {
			if u == "" || strings.Contains(u, leanMaskOpen) {
				continue
			}
			if !strings.Contains(work, u) {
				continue
			}
			// A structured-data payload is elided to a marker. Fenced
			// code is kept byte-identical: it is the content a coding
			// request asks about. A non-tool payload is only elided
			// when the message carries other content, so an isolated
			// data message is never gutted; a tool result (elideMin 0)
			// is elided outright — it is exactly what this engine
			// compacts.
			if kind == "JSON" && leanRuneLen(u) >= elideMin &&
				(elideMin == 0 || strings.TrimSpace(strings.Replace(work, u, "", 1)) != "") {
				work = strings.ReplaceAll(work, u, leanElideMarker(kind, leanRuneLen(u)))
				continue
			}
			tok := fmt.Sprintf("%sU%d%s", leanMaskOpen, n, leanMaskClose)
			n++
			work = strings.ReplaceAll(work, u, tok)
			restore[tok] = leanUnit{val: u, isolate: isolate}
		}
	}
	blocks, unclosed, hasUnclosed := extractFences(content)
	units := append([]string(nil), blocks...)
	if hasUnclosed && unclosed != "" {
		units = append(units, unclosed)
	}
	mask(units, true, "code block")
	mask(extractJSONValues(work), true, "JSON")
	mask(extractURLs(work), false, "URL")
	return work, restore
}

// leanElideMarker renders the compact marker that replaces an elided
// protected payload. It contains no fragment of the payload, so the
// M7.2 fidelity gate sees the unit as removed whole.
func leanElideMarker(kind string, n int) string {
	return "[lean-context: elided " + kind + ", " + strconv.Itoa(n) + " chars]"
}

// leanDedupBlocks replaces a non-user (role, content) block already
// seen earlier in the request with a marker. User messages are never
// deduped.
func leanDedupBlocks(msgs []provider.Message) []provider.Message {
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)
	seen := map[string]bool{}
	for i := range out {
		m := &out[i]
		if m.Role == "user" || len(m.Parts) > 0 || m.Content == "" {
			continue
		}
		key := m.Role + "\x00" + m.Content
		if seen[key] {
			m.Content = "[lean-context: deduped " + m.Role + " block]"
			continue
		}
		seen[key] = true
	}
	return out
}

// leanKeepLatestToolResults drops a tool message whose tool_call id is
// answered again later in the request, so only the freshest result per
// tool_call survives.
func leanKeepLatestToolResults(msgs []provider.Message) []provider.Message {
	lastByID := map[string]int{}
	for i, m := range msgs {
		if m.Role == "tool" && m.ToolCallID != "" {
			lastByID[m.ToolCallID] = i
		}
	}
	out := make([]provider.Message, 0, len(msgs))
	for i, m := range msgs {
		if m.Role == "tool" && m.ToolCallID != "" && lastByID[m.ToolCallID] != i {
			continue
		}
		out = append(out, m)
	}
	return out
}

// leanTrim drops whole low-value messages (oldest first) until the
// surviving rune total is at or under leanTrimFraction of the original.
// The last message is never dropped; a leading system message is kept.
func leanTrim(msgs []provider.Message) []provider.Message {
	orig := leanTotalRunes(msgs)
	if orig == 0 {
		return msgs
	}
	target := int(float64(orig) * leanTrimFraction)
	if leanTotalRunes(msgs) <= target {
		return msgs
	}
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)
	for i := 0; i < len(out)-1; i++ {
		if leanTotalRunes(out) <= target {
			break
		}
		if i == 0 && out[i].Role == "system" {
			continue // keep the leading system instruction
		}
		if len(out[i].Parts) > 0 {
			continue
		}
		// Never drop a message that carries tool-call structure or a
		// tool result: the assistant's calls and their results are the
		// structure this engine is built to preserve.
		if len(out[i].ToolCalls) > 0 || out[i].Role == "tool" || out[i].ToolCallID != "" {
			continue
		}
		out[i] = provider.Message{}
	}
	compacted := make([]provider.Message, 0, len(out))
	for _, m := range out {
		if m.Role == "" && m.Content == "" && len(m.Parts) == 0 && len(m.ToolCalls) == 0 && m.ToolCallID == "" {
			continue
		}
		compacted = append(compacted, m)
	}
	if len(compacted) == 0 {
		return msgs[len(msgs)-1:]
	}
	return compacted
}

func leanTotalRunes(msgs []provider.Message) int {
	total := 0
	for _, m := range msgs {
		total += len([]rune(m.Content))
		for _, p := range m.Parts {
			total += len([]rune(p.Text))
		}
		for _, tc := range m.ToolCalls {
			total += len([]rune(tc.Function.Arguments))
		}
	}
	return total
}

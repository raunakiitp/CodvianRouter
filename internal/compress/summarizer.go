// B4-34 Extractive summarisation (aggressive mode).
//
// SummarizeMessages is the extractive summarisation step for the
// aggressive mode: a long plain-text message is replaced by the few
// sentences that carry the most information, wrapped in a
// [COMPRESSED: ...] marker so the model can see it was shortened.
//
// This is GENUINELY extractive - the output is a subset of the
// input's own sentences, selected by a deterministic scoring function
// (position + length). It never invents a word, never paraphrases, and
// never lets a model's reply masquerade as a summary.
package compress

import (
	"strings"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

const compressMarkerPrefix = "[COMPRESSED: "
const compressMarkerSuffix = "]"

const summarizerMinRunes = 200
const summarizerKeepRunes = 160
const summarizerMaxSentenceRunes = 96

type scored struct {
	idx int
	s   string
	sc  float64
}

func sentenceBreak(s string) []string {
	runes := []rune(s)
	var out []string
	inFence := false
	start := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '`' {
			if i+2 < len(runes) && runes[i+1] == '`' && runes[i+2] == '`' {
				inFence = !inFence
				i += 2
				continue
			}
			continue
		}
		if inFence {
			continue
		}
		if (r == '.' || r == '!' || r == '?') &&
			(i+1 == len(runes) || isSpaceOrEnd(runes[i+1])) {
			out = append(out, string(runes[start:i+1]))
			start = i + 1
			for start < len(runes) && isSpaceOrEnd(runes[start]) {
				start++
			}
			i = start - 1
		}
	}
	if start < len(runes) {
		tail := strings.TrimSpace(string(runes[start:]))
		if tail != "" {
			out = append(out, tail)
		}
	}
	return out
}

func isSpaceOrEnd(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

func summaryScore(runes []rune) float64 {
	length := float64(len(runes))
	var lengthTerm float64
	switch {
	case length >= 8 && length <= summarizerMaxSentenceRunes:
		lengthTerm = 1.0
	case length < 8:
		lengthTerm = 0.1
	default:
		lengthTerm = 0.9
	}
	return lengthTerm
}

func SummarizeMessage(content string, position float64) (string, bool) {
	if content == "" || len([]rune(content)) < summarizerMinRunes {
		return content, false
	}
	if strings.HasPrefix(content, compressMarkerPrefix) {
		return content, false
	}
	sents := sentenceBreak(content)
	if len(sents) < 2 {
		return content, false
	}
	scoredSents := make([]scored, 0, len(sents))
	for i, s := range sents {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		posBonus := 1.0
		if i > 0 {
			posBonus = 0.6
		}
		scoredSents = append(scoredSents, scored{idx: i, s: s, sc: summaryScore([]rune(s)) * posBonus * position})
	}
	if len(scoredSents) == 0 {
		return content, false
	}
	sortSentences(scoredSents)
	var kept []string
	used := 0
	for _, ss := range scoredSents {
		if used >= summarizerKeepRunes {
			break
		}
		kept = append(kept, ss.s)
		used += len([]rune(ss.s))
	}
	var b strings.Builder
	b.WriteString(compressMarkerPrefix)
	for i, s := range kept {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(s)
	}
	b.WriteString(compressMarkerSuffix)
	keptContent := b.String()
	if len([]rune(keptContent)) >= len([]rune(content)) {
		return content, false
	}
	return keptContent, true
}

func sortSentences(scored []scored) {
	for i := 1; i < len(scored); i++ {
		j := i
		for j > 0 && scored[j].sc > scored[j-1].sc {
			scored[j], scored[j-1] = scored[j-1], scored[j]
			j--
		}
	}
}

func SummarizeMessages(msgs []provider.Message) ([]provider.Message, int) {
	if len(msgs) == 0 {
		return msgs, 0
	}
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)
	pinned := pinnedIndices(msgs)
	changed := 0
	for i, m := range out {
		if pinned[i] || len(m.Parts) > 0 || m.Content == "" {
			continue
		}
		if c, ok := SummarizeMessage(m.Content, 1.0); ok {
			out[i].Content = c
			changed++
		}
	}
	return out, changed
}

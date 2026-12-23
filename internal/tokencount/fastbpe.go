package tokencount

import (
	"fmt"
	"math"
	"sync"

	"github.com/dlclark/regexp2"
)

// fastBPE is a heap-merge BPE encoder producing exactly the
// token sequence the vendored tiktoken-go EncodeOrdinary
// produces for the same text and encoding, at a fraction of
// the cost. The vendored bytePairMerge rescans the whole
// piece for the minimum rank on every merge (O(n^2) per regex
// piece; profiled at 95% of CPU on a 1 MiB distinct-letter
// input, and the reason large inputs needed piece caps). This
// encoder keeps the same pre-tokenizer (the same regexp2
// patterns the vendored library compiles for cl100k_base and
// o200k_base, applied the same way: rune-indexed matches,
// whole-piece rank hit first) and the same merge rule —
// repeatedly merge the lowest-rank adjacent pair, leftmost on
// ties, exactly the vendored scan's order — but finds each
// minimum with a priority queue over a doubly linked list of
// spans: O(n log n) per piece. Equivalence with the vendored
// encoder is pinned by TestFastEncodeMatchesVendored over a
// broad corpus; the vendored path remains the fallback if a
// fast encoder cannot be built.
type fastBPE struct {
	ranks map[string]int
	regex *regexp2.Regexp
	// maxTokenBytes is the longest token in ranks: a pair
	// spanning more bytes can never be a token, so pairRank
	// answers -1 without hashing a long span.
	maxTokenBytes int
	// pair2 is the rank of every two-byte token (-1 = not a
	// token): the merge's hottest lookup (every initial pair
	// and most recomputes start two bytes wide) without
	// hashing into the 100k-entry ranks map.
	pair2 [256][256]int32
}

// fastPatterns are the pre-tokenizer patterns the vendored
// tiktoken-go v0.1.8 compiles for the two vendored encodings
// (encoding.go cl100k_base / o200k_base). They must stay
// byte-identical to the vendored strings or token boundaries
// drift; TestFastEncodeMatchesVendored fails if they diverge
// in effect.
var fastPatterns = map[string]string{
	"cl100k_base": `(?i:'s|'t|'re|'ve|'m|'ll|'d)|[^\r\n\p{L}\p{N}]?\p{L}+|\p{N}{1,3}| ?[^\s\p{L}\p{N}]+[\r\n]*|\s*[\r\n]+|\s+(?!\S)|\s+`,
	"o200k_base":  `[^\r\n\p{L}\p{N}]?[\p{Lu}\p{Lt}\p{Lm}\p{Lo}\p{M}]*[\p{Ll}\p{Lm}\p{Lo}\p{M}]+(?i:'s|'t|'re|'ve|'m|'ll|'d)?|[^\r\n\p{L}\p{N}]?[\p{Lu}\p{Lt}\p{Lm}\p{Lo}\p{M}]+[\p{Ll}\p{Lm}\p{Lo}\p{M}]*(?i:'s|'t|'re|'ve|'m|'ll|'d)?|\p{N}{1,3}| ?[^\s\p{L}\p{N}]+[\r\n/]*|\s*[\r\n]+|\s+(?!\S)|\s+`,
}

var (
	fastMu       sync.Mutex
	fastEncoders = map[string]*fastBPE{}
	fastErrs     = map[string]error{}
)

// getFastEncoder returns the cached fast encoder for encoding,
// building it from the same embedded rank table the vendored
// loader serves. A build failure is cached as an error and
// the caller falls back to the vendored encoder.
func getFastEncoder(encoding string) (*fastBPE, error) {
	fastMu.Lock()
	defer fastMu.Unlock()
	if enc, ok := fastEncoders[encoding]; ok {
		return enc, nil
	}
	if err, ok := fastErrs[encoding]; ok {
		return nil, err
	}
	pattern, ok := fastPatterns[encoding]
	if !ok {
		err := fmt.Errorf("tokencount: no fast pattern for %q", encoding)
		fastErrs[encoding] = err
		return nil, err
	}
	url := "https://openaipublic.blob.core.windows.net/encodings/" + encoding + ".tiktoken"
	ranks, err := embeddedLoader{}.LoadTiktokenBpe(url)
	if err != nil {
		fastErrs[encoding] = err
		return nil, err
	}
	re, err := regexp2.Compile(pattern, regexp2.None)
	if err != nil {
		err = fmt.Errorf("tokencount: compile fast pattern for %s: %w", encoding, err)
		fastErrs[encoding] = err
		return nil, err
	}
	enc, err := buildFastEncoder(ranks, re)
	if err != nil {
		err = fmt.Errorf("tokencount: build fast encoder for %s: %w", encoding, err)
		fastErrs[encoding] = err
		return nil, err
	}
	fastEncoders[encoding] = enc
	return enc, nil
}

// buildFastEncoder indexes ranks for the merge loop. A rank outside
// int32 range is a build error (the caller falls back to the
// vendored encoder): pair2 stores two-byte ranks as int32, and a
// truncated rank would silently change merge order instead of
// failing honestly. Real tables rank well under the bound
// (cl100k_base/o200k_base stay below 200,000).
func buildFastEncoder(ranks map[string]int, re *regexp2.Regexp) (*fastBPE, error) {
	maxToken := 0
	enc := &fastBPE{ranks: ranks, regex: re}
	for i := range enc.pair2 {
		for j := range enc.pair2[i] {
			enc.pair2[i][j] = -1
		}
	}
	for token, rank := range ranks {
		if rank < 0 || rank > math.MaxInt32 {
			return nil, fmt.Errorf("BPE rank %d out of int32 range", rank)
		}
		if len(token) > maxToken {
			maxToken = len(token)
		}
		if len(token) == 2 {
			enc.pair2[token[0]][token[1]] = int32(rank)
		}
	}
	enc.maxTokenBytes = maxToken
	return enc, nil
}

// encodeOrdinary returns the token ids for text, identical to
// the vendored EncodeOrdinary: regex matches are rune-indexed
// spans (regexp2 reports rune indices, as the vendored
// cutRunes relies on), a whole-piece rank hit is one token,
// otherwise the piece is byte-pair merged.
func (f *fastBPE) encodeOrdinary(text string) []int {
	runes := []rune(text)
	var out []int
	m, _ := f.regex.FindStringMatch(text)
	for m != nil {
		piece := string(runes[m.Index : m.Index+m.Length])
		if token, ok := f.ranks[piece]; ok {
			out = append(out, token)
		} else {
			out = append(out, f.bytePairEncode([]byte(piece))...)
		}
		m, _ = f.regex.FindNextMatch(m)
	}
	return out
}

// countOrdinary returns len(encodeOrdinary(text)) without
// materialising the token slice's ids beyond the merge spans.
func (f *fastBPE) countOrdinary(text string) int {
	runes := []rune(text)
	total := 0
	m, _ := f.regex.FindStringMatch(text)
	for m != nil {
		piece := string(runes[m.Index : m.Index+m.Length])
		if _, ok := f.ranks[piece]; ok {
			total++
		} else {
			total += len(f.bytePairEncode([]byte(piece)))
		}
		m, _ = f.regex.FindNextMatch(m)
	}
	return total
}

// spanNode is one span of the merge list: piece[start:end].
// Nodes live in one slice and link by index, so a piece costs
// two allocations (nodes + heap) instead of one per byte.
type spanNode struct {
	start, end int
	prev, next int // indices into the node slice; -1 = none
	rank       int // rank of the pair (this span + next span); -1 = none
	version    int // bumped whenever rank changes; stale heap entries carry an old version
	alive      bool
}

type mergeCandidate struct {
	rank    int
	start   int // leftmost tie-break, matching the vendored scan
	node    int
	version int
}

// mergeHeap is a binary heap of merge candidates ordered by
// (rank, start): lowest rank first, leftmost on ties — the
// vendored scan's order. Hand-rolled over a concrete slice
// (no interface boxing in the hot loop).
type mergeHeap []mergeCandidate

func (h *mergeHeap) push(c mergeCandidate) {
	*h = append(*h, c)
	for i := len(*h) - 1; i > 0; {
		parent := (i - 1) / 2
		if !mergeLess((*h)[i], (*h)[parent]) {
			break
		}
		(*h)[i], (*h)[parent] = (*h)[parent], (*h)[i]
		i = parent
	}
}

func (h *mergeHeap) pop() mergeCandidate {
	old := *h
	top := old[0]
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	if len(*h) > 0 {
		(*h)[0] = last
		for i := 0; ; {
			left, right, smallest := 2*i+1, 2*i+2, i
			if left < len(*h) && mergeLess((*h)[left], (*h)[smallest]) {
				smallest = left
			}
			if right < len(*h) && mergeLess((*h)[right], (*h)[smallest]) {
				smallest = right
			}
			if smallest == i {
				break
			}
			(*h)[i], (*h)[smallest] = (*h)[smallest], (*h)[i]
			i = smallest
		}
	}
	return top
}

func mergeLess(a, b mergeCandidate) bool {
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	return a.start < b.start
}

// pairRank returns the rank of the pair spanning nodes[i] and
// its successor, or -1 when the pair is not a token.
func (f *fastBPE) pairRank(piece []byte, nodes []spanNode, i int) int {
	node := &nodes[i]
	if node.next < 0 {
		return -1
	}
	next := &nodes[node.next]
	if next.end-node.start > f.maxTokenBytes {
		return -1
	}
	return f.tokenRank(piece[node.start:next.end])
}

// tokenRank returns the rank of span as a token, or -1.
func (f *fastBPE) tokenRank(span []byte) int {
	if len(span) == 2 {
		return int(f.pair2[span[0]][span[1]])
	}
	if rank, ok := f.ranks[string(span)]; ok {
		return rank
	}
	return -1
}

// bytePairEncode merges piece exactly as the vendored
// bytePairMerge does — lowest rank first, leftmost on ties —
// and returns the token ids of the final spans.
func (f *fastBPE) bytePairEncode(piece []byte) []int {
	if len(piece) == 0 {
		return nil
	}
	if len(piece) == 1 {
		return []int{f.ranks[string(piece)]}
	}
	nodes := make([]spanNode, len(piece))
	for i := range piece {
		nodes[i] = spanNode{start: i, end: i + 1, prev: i - 1, next: i + 1, rank: -1, alive: true}
	}
	nodes[len(piece)-1].next = -1
	h := make(mergeHeap, 0, len(piece))
	push := func(i int) {
		nodes[i].rank = f.pairRank(piece, nodes, i)
		nodes[i].version++
		if nodes[i].rank >= 0 {
			h.push(mergeCandidate{rank: nodes[i].rank, start: nodes[i].start, node: i, version: nodes[i].version})
		}
	}
	for i := range nodes {
		push(i)
	}
	for len(h) > 0 {
		cand := h.pop()
		node := &nodes[cand.node]
		if !node.alive || node.version != cand.version || node.next < 0 {
			continue
		}
		// Merge node with its successor.
		next := &nodes[node.next]
		node.end = next.end
		node.next = next.next
		if next.next >= 0 {
			nodes[next.next].prev = cand.node
		}
		next.alive = false
		push(cand.node)
		if node.prev >= 0 {
			push(node.prev)
		}
	}
	out := make([]int, 0, len(piece)/2)
	for i := 0; i >= 0; i = nodes[i].next {
		out = append(out, f.tokenRank(piece[nodes[i].start:nodes[i].end]))
	}
	return out
}

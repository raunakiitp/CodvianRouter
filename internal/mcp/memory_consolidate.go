// Consolidation engine for the durable facts store in
// memory_facts.go.
//
// Trigger, in production:
//   - Request path: the memory_add tool handler calls Consolidator.Request
//     for the caller immediately after the write, so a memory the
//     operator just stored is consolidated without waiting for a tick.
//   - Periodic pass: Start runs a ticker (default 5m, operator
//     configurable, negative disables) that sweeps every caller, so
//     memories added by any other path and merges that landed while a
//     pass was running are picked up.
//
// Request is non-blocking and coalesces: a burst of memory_add calls
// for one caller produces one pass per drain, not one per write. The
// worker owns the pending set and the signal channel, so no caller
// can be dropped when the channel is full — the map is the queue and
// the channel only wakes the worker.
package mcp

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Consolidator promotes durable facts from a MemoryStore into a
// FactStore. The zero value is unusable; use NewConsolidator.
// Start is idempotent; Close is idempotent and waits for the
// worker/goroutines to exit.
type Consolidator struct {
	mem      *MemoryStore
	facts    *FactStore
	interval time.Duration

	mu        sync.Mutex
	pending   map[string]struct{}
	signal    chan struct{}
	cancel    chan struct{}
	wg        sync.WaitGroup
	started   bool
	closeOnce sync.Once
}

// NewConsolidator builds the consolidator for mem, writing facts to
// factsPath. interval > 0 enables the periodic pass; interval < 0
// disables it (the request path still fires); interval == 0 means
// the default (defaultMemoryConsolidationInterval). A nil mem or a
// facts path that cannot be prepared returns an error — the caller
// (production wiring) logs it and runs without consolidation
// rather than pretending memory was consolidated.
func NewConsolidator(mem *MemoryStore, factsPath string, interval time.Duration) (*Consolidator, error) {
	if mem == nil {
		return nil, fmt.Errorf("memcons: nil memory store")
	}
	facts, err := OpenFactStore(factsPath)
	if err != nil {
		return nil, err
	}
	if interval == 0 {
		interval = defaultMemoryConsolidationInterval
	}
	return &Consolidator{
		mem:      mem,
		facts:    facts,
		interval: interval,
		pending:  map[string]struct{}{},
		signal:   make(chan struct{}, 1),
		cancel:   make(chan struct{}),
	}, nil
}

// FactsPath returns the facts file backing the consolidator.
func (c *Consolidator) FactsPath() string { return c.facts.Path() }

// Start begins the request worker and, when interval > 0, the
// periodic sweep. It is idempotent and safe before or after Close
// is not required: call Close to stop. A zero-value Consolidator
// must not be used.
func (c *Consolidator) Start() {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()
	c.wg.Add(1)
	go c.requestWorker()
	if c.interval > 0 {
		c.wg.Add(1)
		go c.periodicLoop()
	}
}

// Close stops the worker/periodic goroutines and waits for them. It
// is idempotent. In-flight passes are allowed to finish their
// current Upsert (the store is atomic), then the goroutines exit.
func (c *Consolidator) Close() error {
	c.closeOnce.Do(func() {
		close(c.cancel)
	})
	c.wg.Wait()
	return nil
}

// Request schedules a consolidation pass for caller. It is
// non-blocking and safe for concurrent use from any goroutine,
// including the request path. An empty caller is a no-op (there is
// no caller namespace to consolidate). If the consolidator was not
// Start-ed, the request is still recorded and processed by the next
// Start? — no: an unstarted Consolidator has no worker, so Request
// only marks pending and the pass happens when Start is called; in
// production Start happens in the server constructor before serving.
func (c *Consolidator) Request(caller string) {
	caller = strings.TrimSpace(caller)
	if caller == "" {
		return
	}
	c.mu.Lock()
	c.pending[caller] = struct{}{}
	select {
	case c.signal <- struct{}{}:
	default:
	}
	c.mu.Unlock()
}

// RunOnce consolidates one caller now: reads every raw memory entry
// for the caller, extracts facts, and upserts them. It returns the
// first store error; a caller with no memories is a successful no-op.
// ctx cancellation is checked between entries and aborts before any
// further Upsert (already-written facts are durable and valid).
func (c *Consolidator) RunOnce(ctx context.Context, caller string) error {
	caller = strings.TrimSpace(caller)
	if caller == "" {
		return nil
	}
	entries, err := c.mem.All(caller)
	if err != nil {
		return err
	}
	// Every entry is upserted, with no per-pass dedup: the store
	// counts distinct source entries, so two entries stating the
	// same fact count as two statements, while a re-pass over the
	// same entries is idempotent at the store. The entry's
	// CreatedAt is the statement time, so recency ranking reflects
	// when a fact was stated, not when a pass happened to run.
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, fact := range ExtractFacts(e.Text) {
			if err := c.facts.Upsert(Fact{Caller: caller, Fact: fact, Source: e.ID, UpdatedAt: e.CreatedAt}); err != nil {
				return err
			}
		}
	}
	return nil
}

// RunAll consolidates every caller present in the memory store. It
// is the periodic pass. A failure on one caller does not stop the
// others; the first error is returned after the sweep.
func (c *Consolidator) RunAll(ctx context.Context) error {
	callers, err := c.mem.Callers()
	if err != nil {
		return err
	}
	var first error
	for _, caller := range callers {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.RunOnce(ctx, caller); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Facts returns the caller's consolidated facts matching query
// (case-insensitive substring), ranked by Hits (distinct
// statements) then latest statement time. It is the read path
// behind memory_search facts_only=true.
func (c *Consolidator) Facts(caller, query string) ([]Fact, error) {
	return c.facts.Search(caller, query)
}

// requestWorker drains the pending set and consolidates each caller
// once per drain. It exits when Close closes cancel.
func (c *Consolidator) requestWorker() {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		if len(c.pending) == 0 {
			c.mu.Unlock()
			select {
			case <-c.signal:
			case <-c.cancel:
				return
			}
			continue
		}
		callers := make([]string, 0, len(c.pending))
		for caller := range c.pending {
			callers = append(callers, caller)
		}
		c.pending = map[string]struct{}{}
		c.mu.Unlock()
		for _, caller := range callers {
			if err := c.RunOnce(context.Background(), caller); err != nil {
				// A failed pass must not block later requests: the
				// caller stays in the memory store and the next
				// request or the periodic pass retries.
				c.mu.Lock()
				c.pending[caller] = struct{}{}
				select {
				case c.signal <- struct{}{}:
				default:
				}
				c.mu.Unlock()
			}
		}
	}
}

// periodicLoop sweeps all callers every interval until Close.
func (c *Consolidator) periodicLoop() {
	defer c.wg.Done()
	t := time.NewTicker(c.interval)
	defer t.Stop()
	for {
		select {
		case <-c.cancel:
			return
		case <-t.C:
			_ = c.RunAll(context.Background())
		}
	}
}

// --- extractor -------------------------------------------------------------
//
// The extractor is deliberately conservative: a false negative leaves
// text in raw memory (still searchable), a false positive writes a
// wrong durable fact (recall could surface a non-fact). Only explicit
// first-person attribute/preference statements and explicit
// "remember" statements are promoted.
//
// Promoted shapes (sentence, terminal punctuation stripped for the
// match but the original wording is stored):
//
//   - "<my|our> <noun> is/are/was/were <value>"  -> the sentence
//   - "i am <value>"                            -> the sentence
//   - "i <prefer|like|love|use|want|need|run|deploy|build|work|code|write|test|keep> <object>" -> the sentence
//   - "remember [that] <content>" / "please remember [that] <content>" -> <content>
//
// Rejected: questions (any "?"), interjections (thanks/ok/yes/no/
// hi/hello/sure/bye/...), URLs, sentences shorter than
// minFactRunes, and anything longer than MaxFactRunes. No other
// inference (no "therefore", no coreference, no LLM) is performed.

const (
	minFactRunes = 12
)

var (
	rememberRE = regexp.MustCompile(`(?i)^(?:please\s+)?remember\s+(?:that\s+)?(?P<content>.+)$`)
	iAmRE      = regexp.MustCompile(`(?i)^i\s+am\s+(?P<value>.+)$`)
	iVerbRE    = regexp.MustCompile(`(?i)^i\s+(?P<verb>prefer|like|love|use|want|need|run|deploy|build|work|code|write|test|keep)\s+(?P<object>.+)$`)
	myRE       = regexp.MustCompile(`(?i)^(?P<owner>my|our)\s+(?P<noun>[a-z][a-z0-9 _-]{1,40}?)\s+(?P<be>is|are|was|were)\s+(?P<value>.+)$`)
)

var questionStart = map[string]bool{
	"why": true, "how": true, "what": true, "when": true, "where": true,
	"who": true, "which": true, "is": true, "are": true, "do": true,
	"does": true, "did": true, "can": true, "could": true, "should": true,
	"would": true, "will": true, "have": true, "has": true,
}

var interjectionStart = map[string]bool{
	"thanks": true, "thank": true, "ok": true, "okay": true, "yes": true,
	"no": true, "hi": true, "hello": true, "hey": true, "sure": true,
	"bye": true, "goodbye": true, "lol": true, "rmst": true, "cheers": true,
	"please": true, // "please thanks ..." style; a bare please is not a fact
}

// ExtractFacts returns the durable facts the extractor promotes from
// text, in order, deduplicated by normalized key, at most
// maxFactsPerPass. It never returns an error: unparseable text
// yields zero facts, and the raw text remains in memory.
func ExtractFacts(text string) []string {
	out := make([]string, 0, 8)
	seen := make(map[string]struct{}, 16)
	for _, raw := range splitSentences(text) {
		if len(out) >= maxFactsPerPass {
			break
		}
		s := strings.TrimSpace(raw)
		if !extractableSentence(s) {
			continue
		}
		fact, ok := extractSentence(s)
		if !ok {
			continue
		}
		key := strings.ToLower(string(factMergeKey(fact)))
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, fact)
	}
	return out
}

// extractableSentence applies the cheap rejects before the pattern
// match: length, URL, question, interjection.
func extractableSentence(s string) bool {
	n := runeCount(s)
	if n < minFactRunes || n > MaxFactRunes {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "www.") {
		return false
	}
	if strings.Contains(s, "?") {
		return false
	}
	first := strings.Fields(lower)
	if len(first) == 0 {
		return false
	}
	if questionStart[first[0]] || interjectionStart[first[0]] {
		return false
	}
	return true
}

// extractSentence matches one of the promoted shapes. The returned
// fact is the stored wording: the full sentence for attribute and
// preference statements, the content after "remember" for remember
// statements.
func extractSentence(s string) (string, bool) {
	trim := strings.TrimSpace(strings.TrimRight(s, ".!?"))
	if trim == "" {
		return "", false
	}
	if m := rememberRE.FindStringSubmatch(trim); m != nil {
		content := strings.TrimSpace(m[1])
		if !usableFactText(content) {
			return "", false
		}
		return content, true
	}
	if iAmRE.MatchString(trim) || iVerbRE.MatchString(trim) || myRE.MatchString(trim) {
		if !usableFactText(trim) {
			return "", false
		}
		return trim, true
	}
	return "", false
}

// usableFactText applies the length/URL/question guards to a fact
// body (used for the remember content, which may be short-ish but
// still must be a real statement).
func usableFactText(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if n := runeCount(s); n < minFactRunes || n > MaxFactRunes {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "www.") {
		return false
	}
	if strings.Contains(s, "?") {
		return false
	}
	first := strings.Fields(lower)
	if len(first) == 0 {
		return false
	}
	if questionStart[first[0]] || interjectionStart[first[0]] {
		return false
	}
	return true
}

// splitSentences splits on terminal punctuation followed by
// whitespace or end-of-line, and on newlines. It is a small
// hand-rolled splitter because Go's regexp has no lookbehind and the
// extractor must not depend on a third-party tokenizer.
func splitSentences(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var out []string
	for _, line := range strings.Split(text, "\n") {
		start := 0
		for i := 0; i < len(line); i++ {
			if line[i] != '.' && line[i] != '!' && line[i] != '?' {
				continue
			}
			if i+1 < len(line) && line[i+1] != ' ' && line[i+1] != '\t' {
				continue
			}
			out = append(out, strings.TrimSpace(line[start:i+1]))
			start = i + 1
			for start < len(line) && (line[start] == ' ' || line[start] == '\t') {
				start++
			}
			i = start - 1
		}
		if rest := strings.TrimSpace(line[start:]); rest != "" {
			out = append(out, rest)
		}
	}
	return out
}

// runeCount counts runes, matching the memory store's length
// semantics (characters, not bytes).
func runeCount(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

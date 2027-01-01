// M13 memory consolidation — durable facts extracted from the
// per-caller memory store (internal/mcp/memory_store.go).
//
// Why this exists: memory_add stores free text verbatim and
// memory_search does substring search over that raw text. That is
// faithful but it does not consolidate: ten memories that all say
// "my backend is Go" stay ten entries, and a later search has to
// guess which of them is the durable fact. Consolidation promotes
// explicit, durable statements into a separate facts file:
// <data-dir>/mcp/memory-facts.jsonl, one JSON object per fact,
// namespaced by caller. Facts are what the memory_search
// facts_only=true path recalls; raw memories stay untouched, so
// nothing a caller stored is ever destroyed by consolidation.
//
// What the extractor is, honestly: a rule-based extractor, not an
// LLM and not a model call. It promotes sentences that state a
// durable preference or attribute explicitly — "my backend is Go",
// "I prefer dark mode", "I use Rust", "remember the deploy runs at
// 03:00" — and leaves everything else (questions, chatter, URLs,
// commands, code) in raw memory. It deduplicates and merges by a
// normalized lowercase key, so repeated statements update one fact
// instead of accumulating. The extractor's exact behaviour is
// pinned in memory_facts_test.go so a "smartening" cannot silently
// change what counts as a fact.
package mcp

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Memory consolidation limits. The facts file is a derived index:
// it must stay bounded independently of the raw memory file, which
// is capped per caller at MaxMemoryEntriesPerCaller. 1,000 facts
// per caller is far more than any conversation needs and still
// bounds the file (each fact is a short sentence, capped by
// MaxFactRunes).
const (
	// MaxFactsPerCaller is the per-caller hard cap on consolidated
	// facts. Adding a fact beyond the cap evicts the caller's oldest
	// facts (by CreatedAt/UpdatedAt), same policy as the memory
	// store's per-caller entry cap — a busy caller cannot grow the
	// facts file without bound, and other callers are untouched.
	MaxFactsPerCaller = 1000
	// MaxFactRunes bounds one promoted fact: 500 characters. A
	// longer "fact" is almost always a pasted document, and a
	// document is not a durable fact; it stays in raw memory.
	// Longer text is dropped by the extractor, never silently
	// truncated (a truncated fact would misremember).
	MaxFactRunes = 500
	// maxFactsPerPass bounds how many facts one consolidation pass
	// promotes from one memory entry, so a single enormous memory
	// cannot dominate a pass. The rest stays raw.
	maxFactsPerPass = 20
	// defaultMemoryConsolidationInterval is the periodic pass
	// period when the operator does not override it. The request
	// path (memory_add) consolidates immediately and independently
	// of this ticker; the ticker sweeps memories added by other
	// paths and merges that landed while a pass was running.
	defaultMemoryConsolidationInterval = 5 * time.Minute
)

// Fact is one consolidated, durable fact. It is a derived view:
// the same fact stated in several memories is one Fact, not
// several rows. Hits counts statements, not consolidation passes:
// it is the number of distinct memory entries that state the fact
// (the Sources set), so re-running a pass over unchanged entries
// changes neither Hits nor UpdatedAt, and a stale fact cannot
// outrank a fresher one merely by being re-consolidated often.
// UpdatedAt is the latest statement time (the CreatedAt of the
// newest contributing entry), CreatedAt the earliest.
//
// Source is the memory entry id that most recently produced the
// fact (the latest statement's source wins on merge); Sources is
// every contributing entry id, in first-seen order. An upsert with
// an empty Source cannot be attributed to a statement, so it never
// raises Hits on merge; production always passes the entry id.
type Fact struct {
	ID        string    `json:"id"`
	Caller    string    `json:"caller"`
	Fact      string    `json:"fact"`
	Source    string    `json:"source"`
	Sources   []string  `json:"sources,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Hits      int       `json:"hits"`
}

// factRecord is the on-disk shape. Caller is persisted because the
// file is shared across callers; Fact carries it too so callers do
// not have to pass it twice.
type factRecord struct {
	ID        string    `json:"id"`
	Caller    string    `json:"caller"`
	Fact      string    `json:"fact"`
	Source    string    `json:"source"`
	Sources   []string  `json:"sources,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Hits      int       `json:"hits"`
}

// FactStore is the file-backed durable-facts store: one JSON
// object per line under the data dir. The zero value is unusable;
// use OpenFactStore. All methods are safe for concurrent use.
//
// Writes are read-modify-write under the store mutex and replaced
// atomically (temp file in the same directory + rename), so a
// crash mid-write cannot leave a half-written facts file that the
// next process reads as truncated JSON. A malformed line is
// skipped on read rather than failing the whole store: a single
// corrupt row must not disable recall for every caller, and the
// row is derivable from raw memory anyway.
type FactStore struct {
	mu    sync.Mutex
	path  string
	limit int // per-caller cap; OpenFactStore sets MaxFactsPerCaller
}

// OpenFactStore opens (or creates) the facts file at path with the
// default per-caller cap (MaxFactsPerCaller). The directory is
// created 0700 and the file, when first written, is 0600 — same
// posture as the memory and audit files. Opening does not create
// the file; the first Upsert does.
func OpenFactStore(path string) (*FactStore, error) {
	return OpenFactStoreWithLimit(path, MaxFactsPerCaller)
}

// OpenFactStoreWithLimit is OpenFactStore with an explicit
// per-caller cap. Tests use a small limit to prove eviction without
// writing 1,000 facts; production uses the default. A limit <= 0
// falls back to MaxFactsPerCaller.
func OpenFactStoreWithLimit(path string, limit int) (*FactStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("memcons: facts path is empty")
	}
	if limit <= 0 {
		limit = MaxFactsPerCaller
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("memcons: create facts directory: %w", err)
		}
	}
	return &FactStore{path: path, limit: limit}, nil
}

// Path returns the facts file path (tests and diagnostics).
func (s *FactStore) Path() string { return s.path }

type factKey string

// factMergeKey is the merge identity: the fact text, trimmed, with
// surrounding punctuation removed, whitespace collapsed, and
// lower-cased. "My backend is Go" and "my backend is go." are one
// fact. Case and punctuation are not part of identity; the wording
// is.
func factMergeKey(fact string) factKey {
	return factKey(strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(strings.TrimRight(fact, ".!?"))), " ")))
}

func newFactID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("memcons: fact id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *FactStore) readLocked() ([]factRecord, error) {
	f, err := os.Open(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("memcons: open facts: %w", err)
	}
	defer f.Close()
	var out []factRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec factRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// A corrupt row is skipped, not fatal: the facts file is
			// derived and the raw memory still holds the source.
			continue
		}
		if rec.Caller == "" || strings.TrimSpace(rec.Fact) == "" {
			continue
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("memcons: read facts: %w", err)
	}
	return out, nil
}

func (s *FactStore) writeLocked(recs []factRecord) error {
	dir := filepath.Dir(s.path)
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("memcons: create facts directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".memory-facts-*.tmp")
	if err != nil {
		return fmt.Errorf("memcons: create facts temp: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("memcons: chmod facts temp: %w", err)
	}
	enc := json.NewEncoder(tmp)
	for _, rec := range recs {
		if err := enc.Encode(rec); err != nil {
			tmp.Close()
			return fmt.Errorf("memcons: encode facts: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("memcons: sync facts: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("memcons: close facts temp: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("memcons: replace facts: %w", err)
	}
	return nil
}

// Upsert inserts f or merges it into the existing fact with the
// same normalized key for the same caller. Hits is statement-level:
// it equals the number of distinct source entries that state the
// fact, so upserting an already-recorded source (a consolidation
// re-pass over the same entry) changes neither Hits nor UpdatedAt,
// while a new source raises Hits by one and moves UpdatedAt to that
// statement's time. f.UpdatedAt, when set, is the statement time
// (the source entry's CreatedAt); when zero, the upsert time is
// used. CreatedAt tracks the earliest statement time. The latest
// statement's wording and Source win. Records written before the
// Sources field existed carry a pass-counted Hits; their recorded
// Source seeds the source set on the first merge, so Hits is
// recomputed as the distinct-statement count from then on. The
// per-caller cap evicts that caller's oldest facts (by CreatedAt,
// then UpdatedAt) after the write, so the cap is never exceeded.
func (s *FactStore) Upsert(f Fact) error {
	if strings.TrimSpace(f.Caller) == "" || strings.TrimSpace(f.Fact) == "" {
		return fmt.Errorf("memcons: upsert requires caller and fact")
	}
	f.Caller = strings.TrimSpace(f.Caller)
	f.Fact = strings.TrimSpace(strings.TrimRight(f.Fact, ".!?"))
	f.Source = strings.TrimSpace(f.Source)
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.readLocked()
	if err != nil {
		return err
	}
	key := factMergeKey(f.Fact)
	stmtAt := f.UpdatedAt
	if stmtAt.IsZero() {
		stmtAt = time.Now().UTC()
	}
	merged := false
	for i := range recs {
		if recs[i].Caller != f.Caller || factMergeKey(recs[i].Fact) != key {
			continue
		}
		sources := recs[i].Sources
		if len(sources) == 0 && recs[i].Source != "" {
			// Legacy record: seed the source set from the one
			// source it recorded, discarding its pass-counted Hits.
			sources = []string{recs[i].Source}
		}
		isNewStatement := f.Source != "" && !containsSource(sources, f.Source)
		if isNewStatement {
			sources = append(sources, f.Source)
			recs[i].Fact = f.Fact
			recs[i].Source = f.Source
			if stmtAt.After(recs[i].UpdatedAt) {
				recs[i].UpdatedAt = stmtAt
			}
			if recs[i].CreatedAt.IsZero() || stmtAt.Before(recs[i].CreatedAt) {
				recs[i].CreatedAt = stmtAt
			}
		} else if f.Source != "" && f.Source == recs[i].Source {
			// Same latest statement re-upserted: refresh wording
			// only; count and times describe statements, and this
			// is not a new one.
			recs[i].Fact = f.Fact
		}
		recs[i].Sources = sources
		if len(sources) > 0 {
			recs[i].Hits = len(sources)
		} else if recs[i].Hits < 1 {
			recs[i].Hits = 1
		}
		merged = true
		break
	}
	if !merged {
		id, err := newFactID()
		if err != nil {
			return err
		}
		var sources []string
		hits := 1
		if f.Source != "" {
			sources = []string{f.Source}
		}
		recs = append(recs, factRecord{
			ID:        id,
			Caller:    f.Caller,
			Fact:      f.Fact,
			Source:    f.Source,
			Sources:   sources,
			CreatedAt: stmtAt,
			UpdatedAt: stmtAt,
			Hits:      hits,
		})
	}
	recs = evictFactsLocked(recs, f.Caller, s.limit)
	return s.writeLocked(recs)
}

// containsSource reports whether id is already a recorded source.
func containsSource(sources []string, id string) bool {
	for _, s := range sources {
		if s == id {
			return true
		}
	}
	return false
}

// evictFactsLocked removes the oldest facts for caller until at
// most max remain, keeping the most recently created/updated ones.
// Other callers are untouched. Called with s.mu held.
func evictFactsLocked(recs []factRecord, caller string, max int) []factRecord {
	if max <= 0 {
		return recs
	}
	kept := make([]factRecord, 0, len(recs))
	var mine []factRecord
	for _, rec := range recs {
		if rec.Caller == caller {
			mine = append(mine, rec)
			continue
		}
		kept = append(kept, rec)
	}
	if len(mine) <= max {
		return append(kept, mine...)
	}
	sorted := append([]factRecord(nil), mine...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].CreatedAt.Equal(sorted[j].CreatedAt) {
			return sorted[i].CreatedAt.Before(sorted[j].CreatedAt)
		}
		return sorted[i].UpdatedAt.Before(sorted[j].UpdatedAt)
	})
	out := make([]factRecord, 0, len(kept)+max)
	out = append(out, kept...)
	out = append(out, sorted[len(sorted)-max:]...)
	return out
}

// List returns the caller's facts, most recently updated first.
func (s *FactStore) List(caller string) ([]Fact, error) {
	if strings.TrimSpace(caller) == "" {
		return nil, fmt.Errorf("memcons: List requires a caller")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.readLocked()
	if err != nil {
		return nil, err
	}
	out := make([]Fact, 0, len(recs))
	for _, rec := range recs {
		if rec.Caller != caller {
			continue
		}
		out = append(out, Fact(rec))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// Search returns the caller's facts whose text contains query as a
// case-insensitive substring, ranked by Hits (distinct statements)
// then latest statement time, so a fresher fact outranks a stale
// one with the same statement count. An empty
// query is rejected (returning everything would leak the store's
// size and contents to a fishing caller, same rule as memory_search).
func (s *FactStore) Search(caller, query string) ([]Fact, error) {
	if strings.TrimSpace(caller) == "" {
		return nil, fmt.Errorf("memcons: Search requires a caller")
	}
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("memcons: Search requires a non-empty query")
	}
	needle := strings.ToLower(query)
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.readLocked()
	if err != nil {
		return nil, err
	}
	out := make([]Fact, 0, len(recs))
	for _, rec := range recs {
		if rec.Caller != caller {
			continue
		}
		if strings.Count(strings.ToLower(rec.Fact), needle) == 0 {
			continue
		}
		out = append(out, Fact(rec))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Hits != out[j].Hits {
			return out[i].Hits > out[j].Hits
		}
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].Fact < out[j].Fact
	})
	return out, nil
}

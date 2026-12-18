// Unit tests for memory_facts.go + memory_consolidate.go: the
// extractor, the facts store, and the consolidator.
//
// These tests are fast (no network, no process spawning) and pin
// the exact extractor behaviour so a "smartening" cannot silently
// change what counts as a durable fact.
package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- extractor tests -------------------------------------------------------

// TestExtractFactsPromotesDurableStatements: the extractor promotes
// explicit first-person attribute/preference and remember statements
// and rejects questions, interjections, URLs, and short text.
func TestExtractFactsPromotesDurableStatements(t *testing.T) {
	text := `My backend is Go. I prefer dark mode. Remember the deploy runs at 03:00. What is your name? Thanks!`
	facts := ExtractFacts(text)
	if len(facts) != 3 {
		t.Fatalf("ExtractFacts(%q) = %d facts, want 3: %v", text, len(facts), facts)
	}
	want := []string{
		"My backend is Go",
		"I prefer dark mode",
		"the deploy runs at 03:00",
	}
	for i, w := range want {
		if i >= len(facts) {
			t.Errorf("missing fact %q", w)
			continue
		}
		if facts[i] != w {
			t.Errorf("fact %d: got %q, want %q", i, facts[i], w)
		}
	}
}

// TestExtractFactsRejectsChatterAndShort: interjections, URLs, very
// short text, and questions produce no facts.
func TestExtractFactsRejectsChatterAndShort(t *testing.T) {
	cases := []string{
		"ok",
		"yes",
		"hi",
		"hello",
		"thanks",
		"please",
		"why?",
		"http://example.com",
		"https://example.com/page",
		"www.example.com",
		"short",
		"I am",      // too short after "am"
		"my x is y", // 10 runes (below min 12)
		"i prefer",  // 10 runes
	}
	for _, c := range cases {
		f := ExtractFacts(c)
		if len(f) != 0 {
			t.Errorf("ExtractFacts(%q) = %v, want empty", c, f)
		}
	}
}

// TestExtractFactsDeduplicatesWithinText: same fact stated twice
// (case/punctuation diff) yields one fact.
func TestExtractFactsDeduplicatesWithinText(t *testing.T) {
	text := `My backend is Go. my backend is go.`
	f := ExtractFacts(text)
	if len(f) != 1 {
		t.Errorf("ExtractFacts(%q) = %d facts, want 1: %v", text, len(f), f)
	}
	if f[0] != "My backend is Go" {
		t.Errorf("fact text = %q, want \"My backend is Go\" (original casing kept)", f[0])
	}
}

// TestExtractFactsLongDocumentDropped: a sentence longer than
// MaxFactRunes is dropped, not truncated (a truncated "fact" would
// misremember).
func TestExtractFactsLongDocumentDropped(t *testing.T) {
	long := "I prefer " + strings.Repeat("a ", MaxFactRunes/2) + "very long indeed."
	f := ExtractFacts(long)
	if len(f) != 0 {
		t.Errorf("ExtractFacts(long) = %d facts, want 0 (over MaxFactRunes)", len(f))
	}
}

// TestExtractFactsRememberStripsLeadIn: "remember that X" returns X.
func TestExtractFactsRememberStripsLeadIn(t *testing.T) {
	text := `Remember that the key is under the mat.`
	f := ExtractFacts(text)
	if len(f) != 1 || f[0] != "the key is under the mat" {
		t.Errorf("remember fact = %v, want [\"the key is under the mat\"]", f)
	}
}

// TestExtractFactsIAmsAndIVerbs: "i am X" and "i prefer/use X" promoted.
func TestExtractFactsIAmsAndIVerbs(t *testing.T) {
	cases := map[string]string{
		"I am a developer":         "I am a developer",
		"I prefer Rust":            "I prefer Rust",
		"I use Go for the backend": "I use Go for the backend",
		"I want a coffee":          "I want a coffee",
		"I need more RAM":          "I need more RAM",
		"I run the tests":          "I run the tests",
		"I deploy on Fridays":      "I deploy on Fridays",
		"I build the project":      "I build the project",
		"I work remotely":          "I work remotely",
		"I code in Vim":            "I code in Vim",
		"I write docs":             "I write docs",
		"I test everything":        "I test everything",
		"I keep it simple":         "I keep it simple",
	}
	for in, want := range cases {
		f := ExtractFacts(in)
		if len(f) != 1 || f[0] != want {
			t.Errorf("ExtractFacts(%q) = %v, want [%q]", in, f, want)
		}
	}
}

// --- FactStore tests -------------------------------------------------------

// TestFactStoreUpsertMergesAndHits: same normalized fact updates
// Hits, Source, UpdatedAt; CreatedAt is preserved.
func TestFactStoreUpsertMergesAndHits(t *testing.T) {
	fs, _ := OpenFactStoreWithLimit(filepath.Join(t.TempDir(), "facts.jsonl"), 1000)
	now := time.Now().UTC().Add(-time.Hour)
	// First upsert: fact from memory entry "mem-1"
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "My backend is Go", Source: "mem-1"}); err != nil {
		t.Fatal(err)
	}
	// Second upsert: same normalized fact from different memory entry
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "my backend is go.", Source: "mem-2"}); err != nil {
		t.Fatal(err)
	}
	// Third upsert: different fact
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "I prefer dark mode", Source: "mem-3"}); err != nil {
		t.Fatal(err)
	}
	list, err := fs.List("c1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("List = %d facts, want 2: %v", len(list), list)
	}
	// Find the merged fact
	var merged *Fact
	for _, f := range list {
		if strings.EqualFold(f.Fact, "my backend is go") {
			merged = &f
			break
		}
	}
	if merged == nil {
		t.Fatal("merged fact not found")
	}
	if merged.Hits != 2 {
		t.Errorf("Hits = %d, want 2", merged.Hits)
	}
	if merged.Source != "mem-2" {
		t.Errorf("Source = %q, want \"mem-2\" (latest writer wins)", merged.Source)
	}
	if merged.CreatedAt.Equal(merged.UpdatedAt) {
		t.Error("UpdatedAt should be after CreatedAt after merge")
	}
	if !merged.UpdatedAt.After(now) {
		t.Error("UpdatedAt should be recent")
	}
}

// TestFactStoreCallerIsolation: facts for caller A are not visible to B.
func TestFactStoreCallerIsolation(t *testing.T) {
	fs, _ := OpenFactStoreWithLimit(filepath.Join(t.TempDir(), "facts.jsonl"), 1000)
	if err := fs.Upsert(Fact{Caller: "A", Fact: "A secret", Source: "m1"}); err != nil {
		t.Fatal(err)
	}
	if err := fs.Upsert(Fact{Caller: "B", Fact: "B secret", Source: "m2"}); err != nil {
		t.Fatal(err)
	}
	listA, _ := fs.List("A")
	listB, _ := fs.List("B")
	if len(listA) != 1 || listA[0].Fact != "A secret" {
		t.Errorf("A list = %v", listA)
	}
	if len(listB) != 1 || listB[0].Fact != "B secret" {
		t.Errorf("B list = %v", listB)
	}
	// Search for "secret" on A should not return B's fact
	searchA, _ := fs.Search("A", "secret")
	if len(searchA) != 1 || searchA[0].Fact != "A secret" {
		t.Errorf("A search = %v", searchA)
	}
}

// TestFactStoreCapEvictsOldestPerCaller: small limit evicts oldest.
func TestFactStoreCapEvictsOldestPerCaller(t *testing.T) {
	fs, _ := OpenFactStoreWithLimit(filepath.Join(t.TempDir(), "facts.jsonl"), 2) // cap 2
	for i := 0; i < 4; i++ {
		if err := fs.Upsert(Fact{Caller: "c1", Fact: fmt.Sprintf("fact %d", i), Source: fmt.Sprintf("s%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := fs.List("c1")
	if len(list) != 2 {
		t.Fatalf("cap 2 -> List = %d, want 2: %v", len(list), list)
	}
	// Oldest (0,1) evicted; newest (2,3) kept
	if list[0].Fact != "fact 3" || list[1].Fact != "fact 2" {
		t.Errorf("kept facts = %v, want [fact 3, fact 2]", list)
	}
	// Other callers unaffected
	if err := fs.Upsert(Fact{Caller: "c2", Fact: "other", Source: "s0"}); err != nil {
		t.Fatal(err)
	}
	list2, _ := fs.List("c2")
	if len(list2) != 1 || list2[0].Fact != "other" {
		t.Errorf("c2 list = %v, want [other]", list2)
	}
}

// TestFactStoreSearchCaseInsensitiveSubstring: search matches
// substring case-insensitively.
func TestFactStoreSearchCaseInsensitiveSubstring(t *testing.T) {
	fs, _ := OpenFactStoreWithLimit(filepath.Join(t.TempDir(), "facts.jsonl"), 1000)
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "My backend is Go", Source: "s1"}); err != nil {
		t.Fatal(err)
	}
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "I prefer dark mode", Source: "s2"}); err != nil {
		t.Fatal(err)
	}
	res, _ := fs.Search("c1", "backend")
	if len(res) != 1 || res[0].Fact != "My backend is Go" {
		t.Errorf("search backend = %v", res)
	}
	res, _ = fs.Search("c1", "GO")
	if len(res) != 1 || res[0].Fact != "My backend is Go" {
		t.Errorf("search GO = %v", res)
	}
	res, _ = fs.Search("c1", "dark")
	if len(res) != 1 || res[0].Fact != "I prefer dark mode" {
		t.Errorf("search dark = %v", res)
	}
}

// --- Consolidator tests ----------------------------------------------------

// TestConsolidatorRunOncePromotesAndPersists: RunOnce reads raw
// memory, promotes facts, writes them, and a new store instance sees
// the same facts (persistence across process restart).
func TestConsolidatorRunOncePromotesAndPersists(t *testing.T) {
	dataDir := t.TempDir()
	mem := NewMemoryStore(filepath.Join(dataDir, "mcp", "memory.jsonl"))
	factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
	// Seed raw memories
	if _, err := mem.Add("c1", "My backend is Go. I prefer dark mode."); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Add("c1", "Remember the key is secret."); err != nil {
		t.Fatal(err)
	}
	// First consolidator instance
	c, err := NewConsolidator(mem, factsPath, -1) // no periodic
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RunOnce(context.Background(), "c1"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	// Second instance (simulate process restart) reads the same facts file
	mem2 := NewMemoryStore(filepath.Join(dataDir, "mcp", "memory.jsonl"))
	c2, err := NewConsolidator(mem2, factsPath, -1)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := c2.Facts("c1", "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 || facts[0].Fact != "My backend is Go" {
		t.Errorf("facts after restart = %v, want [My backend is Go]", facts)
	}
	res, _ := c2.Facts("c1", "key")
	if len(res) != 1 || res[0].Fact != "the key is secret" {
		t.Errorf("remember fact after restart = %v", res)
	}
	_ = c2.Close()
}

// TestConsolidatorPeriodicSweep: with a positive interval, the
// periodic loop picks up memories added after Start without a
// Request call.
func TestConsolidatorPeriodicSweep(t *testing.T) {
	dataDir := t.TempDir()
	mem := NewMemoryStore(filepath.Join(dataDir, "mcp", "memory.jsonl"))
	factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
	// Seed raw memory before Start (simulates a write that bypassed Request)
	if _, err := mem.Add("c1", "I use Rust for the CLI."); err != nil {
		t.Fatal(err)
	}
	c, err := NewConsolidator(mem, factsPath, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	defer c.Close()
	// Wait for at least one periodic pass (poll with deadline)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		facts, _ := c.Facts("c1", "rust")
		if len(facts) == 1 && facts[0].Fact == "I use Rust for the CLI" {
			return // PASS
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("periodic pass did not consolidate the pre-seeded memory within deadline")
}

// TestConsolidatorRequestCoalesces: multiple Request calls for the
// same caller before the worker drains produce one pass, not one per call.

// TestConsolidatorCloseIdempotent: Close called multiple times is a no-op.
func TestConsolidatorCloseIdempotent(t *testing.T) {
	dataDir := t.TempDir()
	mem := NewMemoryStore(filepath.Join(dataDir, "mcp", "memory.jsonl"))
	factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
	c, err := NewConsolidator(mem, factsPath, -1)
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal("second Close returned error")
	}
}

// --- MemoryStore All/Callers tests ----------------------------------------

// TestMemoryStoreAllReturnsCallerEntriesInOrder: All returns only
// the caller's entries in file (insertion) order.
func TestMemoryStoreAllReturnsCallerEntriesInOrder(t *testing.T) {
	mem := NewMemoryStore(filepath.Join(t.TempDir(), "mcp", "memory.jsonl"))
	if _, err := mem.Add("A", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Add("B", "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Add("A", "second"); err != nil {
		t.Fatal(err)
	}
	allA, _ := mem.All("A")
	if len(allA) != 2 || allA[0].Text != "first" || allA[1].Text != "second" {
		t.Errorf("All(A) = %v", allA)
	}
	allB, _ := mem.All("B")
	if len(allB) != 1 || allB[0].Text != "other" {
		t.Errorf("All(B) = %v", allB)
	}
}

// TestMemoryStoreCallersReturnsUniqueSortedCallers: Callers lists
// every caller with at least one entry, sorted.
func TestMemoryStoreCallersReturnsUniqueSortedCallers(t *testing.T) {
	mem := NewMemoryStore(filepath.Join(t.TempDir(), "mcp", "memory.jsonl"))
	if _, err := mem.Add("z", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Add("a", "2"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Add("m", "3"); err != nil {
		t.Fatal(err)
	}
	callers, _ := mem.Callers()
	if len(callers) != 3 || callers[0] != "a" || callers[1] != "m" || callers[2] != "z" {
		t.Errorf("Callers = %v, want [a m z]", callers)
	}
}

// --- Hits semantics: statements, not passes --------------------------------

// TestConsolidatorHitsCountStatementsNotPasses: Hits counts the
// distinct memory entries (statements) that state a fact, not the
// number of consolidation passes that saw it. Two entries stating
// the same fact give Hits=2 after one pass, and re-running the pass
// over the same entries changes neither Hits nor UpdatedAt.
func TestConsolidatorHitsCountStatementsNotPasses(t *testing.T) {
	dataDir := t.TempDir()
	mem := NewMemoryStore(filepath.Join(dataDir, "mcp", "memory.jsonl"))
	factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
	if _, err := mem.Add("c1", "My backend is Go."); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Add("c1", "my backend is go."); err != nil {
		t.Fatal(err)
	}
	c, err := NewConsolidator(mem, factsPath, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.RunOnce(context.Background(), "c1"); err != nil {
		t.Fatal(err)
	}
	facts, err := c.Facts("c1", "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 {
		t.Fatalf("facts = %v, want exactly 1 merged fact", facts)
	}
	if facts[0].Hits != 2 {
		t.Errorf("Hits after 1 pass over 2 statements = %d, want 2", facts[0].Hits)
	}
	updated := facts[0].UpdatedAt
	// Re-pass over the identical entries: no new statement, so Hits
	// and UpdatedAt must not move.
	for i := 0; i < 2; i++ {
		if err := c.RunOnce(context.Background(), "c1"); err != nil {
			t.Fatal(err)
		}
	}
	facts, err = c.Facts("c1", "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 || facts[0].Hits != 2 {
		t.Errorf("Hits after re-passes = %v, want 1 fact with Hits=2", facts)
	}
	if !facts[0].UpdatedAt.Equal(updated) {
		t.Errorf("UpdatedAt moved on re-pass: %v -> %v (a re-pass is not a new statement)", updated, facts[0].UpdatedAt)
	}
}

// TestFactStoreUpsertSameSourceIsIdempotent: upserting the same
// source entry twice is one statement, not two.
func TestFactStoreUpsertSameSourceIsIdempotent(t *testing.T) {
	fs, _ := OpenFactStoreWithLimit(filepath.Join(t.TempDir(), "facts.jsonl"), 1000)
	stmtAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := fs.Upsert(Fact{Caller: "c1", Fact: "My backend is Go", Source: "mem-1", UpdatedAt: stmtAt}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := fs.List("c1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("List = %v, want 1 fact", list)
	}
	if list[0].Hits != 1 {
		t.Errorf("Hits = %d, want 1 (one source statement, upserted 3 times)", list[0].Hits)
	}
	if !list[0].UpdatedAt.Equal(stmtAt) {
		t.Errorf("UpdatedAt = %v, want statement time %v", list[0].UpdatedAt, stmtAt)
	}
}

// TestFactSearchFreshStatementOutranksStaleAfterRepasses: a stale
// fact re-consolidated many times must not outrank a fresher fact
// with the same statement count. Ranking is Hits (statements), then
// the latest statement time.
func TestFactSearchFreshStatementOutranksStaleAfterRepasses(t *testing.T) {
	fs, _ := OpenFactStoreWithLimit(filepath.Join(t.TempDir(), "facts.jsonl"), 1000)
	old := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	fresh := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	// Stale fact: one statement, upserted by three passes.
	for i := 0; i < 3; i++ {
		if err := fs.Upsert(Fact{Caller: "c1", Fact: "I use Go for the backend", Source: "mem-old", UpdatedAt: old}); err != nil {
			t.Fatal(err)
		}
	}
	// Fresh fact: one statement, stated later.
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "I use Rust for the CLI", Source: "mem-new", UpdatedAt: fresh}); err != nil {
		t.Fatal(err)
	}
	res, err := fs.Search("c1", "use")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("Search = %v, want 2 facts", res)
	}
	if res[0].Fact != "I use Rust for the CLI" {
		t.Errorf("Search order = [%q, %q], want fresh Rust first (stale Go Hits=%d must not outrank it)", res[0].Fact, res[1].Fact, res[1].Hits)
	}
	if res[1].Hits != 1 {
		t.Errorf("stale fact Hits = %d, want 1", res[1].Hits)
	}
}

// TestFactStoreLegacyHitsRecomputedFromSources: a facts file written
// by the pass-counting code (Hits inflated, no source list) is
// corrected on the next upserts: the recorded Source seeds the
// source set, so Hits becomes the distinct-statement count.
func TestFactStoreLegacyHitsRecomputedFromSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facts.jsonl")
	legacy := `{"id":"abc","caller":"c1","fact":"My backend is Go","source":"mem-1","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z","hits":3}` + "\n"
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	fs, _ := OpenFactStoreWithLimit(path, 1000)
	stmtAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "My backend is Go", Source: "mem-1", UpdatedAt: stmtAt}); err != nil {
		t.Fatal(err)
	}
	list, err := fs.List("c1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Hits != 1 {
		t.Errorf("after same-source upsert List = %v, want 1 fact with Hits=1 (legacy pass-count 3 corrected)", list)
	}
	if err := fs.Upsert(Fact{Caller: "c1", Fact: "My backend is Go", Source: "mem-2", UpdatedAt: stmtAt.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	list, err = fs.List("c1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Hits != 2 {
		t.Errorf("after second statement List = %v, want Hits=2", list)
	}
}

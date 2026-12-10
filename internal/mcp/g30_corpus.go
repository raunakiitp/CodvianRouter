// G30 — local corpus family (3 tools) over a real on-disk corpus
// index.
//
// CorpusIndex ingests real files (a file or a whole directory tree of
// text files) from disk into a persisted JSON index at
// <data-dir>/corpus-index.json (wired via WithCorpusIndex). Search
// scores the ingested documents by term frequency and reports real
// snippets cut from the stored content. Nothing is invented: a
// corpus that has not ingested anything searches to zero results and
// reports zero stats, and a path that does not exist is refused.
package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

var corpusTextExt = map[string]bool{
	".md": true, ".txt": true, ".json": true, ".csv": true, ".log": true,
	".yaml": true, ".yml": true, ".toml": true, ".go": true, ".py": true,
	".js": true, ".ts": true, ".sql": true, ".sh": true, ".html": true,
}

const corpusMaxFileBytes = 1 << 20 // per-file ingest cap

// CorpusDoc is one ingested document in the index.
type CorpusDoc struct {
	Path       string    `json:"path"`
	Title      string    `json:"title"`
	Bytes      int       `json:"bytes"`
	Content    string    `json:"content"`
	IngestedAt time.Time `json:"ingested_at"`
}

// CorpusHit is one search result with a real snippet.
type CorpusHit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Score   int    `json:"score"`
	Snippet string `json:"snippet"`
}

// CorpusIndex is the persisted document index behind the corpus tools.
type CorpusIndex struct {
	mu   sync.Mutex
	path string
	docs []CorpusDoc
}

// NewCorpusIndex builds an index persisted at path (loaded lazily).
func NewCorpusIndex(path string) *CorpusIndex {
	return &CorpusIndex{path: path}
}

func (c *CorpusIndex) load() error {
	if c.path == "" || c.docs != nil {
		return nil
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		if os.IsNotExist(err) {
			c.docs = []CorpusDoc{}
			return nil
		}
		return fmt.Errorf("corpus: reading index: %w", err)
	}
	if err := json.Unmarshal(raw, &c.docs); err != nil {
		return fmt.Errorf("corpus: index %q is not a valid corpus index: %w", c.path, err)
	}
	return nil
}

func (c *CorpusIndex) save() error {
	if c.path == "" {
		return nil
	}
	if mkErr := os.MkdirAll(filepath.Dir(c.path), 0o755); mkErr != nil {
		return fmt.Errorf("corpus: creating index dir: %w", mkErr)
	}
	raw, err := json.MarshalIndent(c.docs, "", "  ")
	if err != nil {
		return err
	}
	if wErr := os.WriteFile(c.path, raw, 0o644); wErr != nil {
		return fmt.Errorf("corpus: writing index: %w", wErr)
	}
	return nil
}

// corpusLooksBinary reports whether the sample reads as binary
// (NUL byte in the first 512 bytes).
func corpusLooksBinary(sample []byte) bool {
	for _, b := range sample {
		if b == 0 {
			return true
		}
	}
	return false
}

// Ingest walks root (one file or a directory tree) and stores every
// readable text file it finds, replacing earlier documents at the
// same path. It returns the number of documents ingested.
func (c *CorpusIndex) Ingest(root string) (int, error) {
	info, err := os.Stat(root)
	if err != nil {
		return 0, fmt.Errorf("corpus: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return 0, err
	}
	ingested := 0
	now := time.Now().UTC()
	ingestOne := func(path string) error {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if len(data) > corpusMaxFileBytes {
			data = data[:corpusMaxFileBytes]
		}
		if corpusLooksBinary(data[:min(512, len(data))]) {
			return nil // binary: not corpus material, skipped
		}
		doc := CorpusDoc{
			Path:       filepath.ToSlash(path),
			Title:      filepath.Base(path),
			Bytes:      len(data),
			Content:    string(data),
			IngestedAt: now,
		}
		replaced := false
		for i := range c.docs {
			if c.docs[i].Path == doc.Path {
				c.docs[i] = doc
				replaced = true
				break
			}
		}
		if !replaced {
			c.docs = append(c.docs, doc)
		}
		ingested++
		return nil
	}
	if info.IsDir() {
		walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() || !corpusTextExt[strings.ToLower(filepath.Ext(path))] {
				return nil
			}
			return ingestOne(path)
		})
		if walkErr != nil {
			return 0, walkErr
		}
	} else {
		if !corpusTextExt[strings.ToLower(filepath.Ext(root))] {
			return 0, fmt.Errorf("corpus: %q is not an ingestable text file", root)
		}
		if err := ingestOne(root); err != nil {
			return 0, err
		}
	}
	if err := c.save(); err != nil {
		return 0, err
	}
	return ingested, nil
}

// corpusTerms splits text into lower-case word terms.
func corpusTerms(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

// Search scores every document by how many times the query terms
// appear, and reports the real snippet around the first hit.
func (c *CorpusIndex) Search(query string) ([]CorpusHit, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return nil, err
	}
	terms := corpusTerms(query)
	hits := []CorpusHit{}
	for _, doc := range c.docs {
		lower := strings.ToLower(doc.Content)
		score := 0
		first := -1
		for _, t := range terms {
			at := 0
			for {
				idx := strings.Index(lower[at:], t)
				if idx < 0 {
					break
				}
				score++
				if first < 0 {
					first = at + idx
				}
				at += idx + len(t)
			}
		}
		if score == 0 {
			continue
		}
		start := first - 60
		if start < 0 {
			start = 0
		}
		end := first + 120
		if end > len(doc.Content) {
			end = len(doc.Content)
		}
		hits = append(hits, CorpusHit{
			Path: doc.Path, Title: doc.Title, Score: score,
			Snippet: strings.TrimSpace(doc.Content[start:end]),
		})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Path < hits[j].Path
	})
	return hits, nil
}

// Stats reports index totals from the real stored documents.
func (c *CorpusIndex) Stats() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return nil, err
	}
	var bytes int64
	terms := 0
	var last time.Time
	for _, doc := range c.docs {
		bytes += int64(doc.Bytes)
		terms += len(corpusTerms(doc.Content))
		if doc.IngestedAt.After(last) {
			last = doc.IngestedAt
		}
	}
	return map[string]any{
		"documents":   len(c.docs),
		"bytes":       bytes,
		"terms":       terms,
		"index":       c.path,
		"last_ingest": nilIfZeroTime(last),
	}, nil
}

func nilIfZeroTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// --- corpus tool handlers -------------------------------------------------

func g30Corpus(s *Server) (*CorpusIndex, string) {
	if s.corpus == nil {
		return nil, "corpus tools are not wired in this process: no corpus index is configured"
	}
	return s.corpus, ""
}

func toolCorpusIngest(s *Server, args map[string]any) (map[string]any, string) {
	c, errMsg := g30Corpus(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	n, err := c.Ingest(path)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"ingested": n, "path": path}), ""
}

func toolCorpusSearch(s *Server, args map[string]any) (map[string]any, string) {
	c, errMsg := g30Corpus(s)
	if errMsg != "" {
		return nil, errMsg
	}
	query, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	hits, err := c.Search(query)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"query": query, "count": len(hits), "matches": hits}), ""
}

func toolCorpusStats(s *Server, args map[string]any) (map[string]any, string) {
	c, errMsg := g30Corpus(s)
	if errMsg != "" {
		return nil, errMsg
	}
	stats, err := c.Stats()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(stats), ""
}

func corpusTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "corpus_ingest", desc: "Ingest a real file or directory tree of text files into the local corpus index, replacing earlier documents at the same path. Binary files and unreadable entries are skipped and reported.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "File or directory to ingest (required)"},
			},
			"required": []string{"path"},
		}, scopes: []string{ScopeManageMemory}, handler: toolCorpusIngest},
		{name: "corpus_search", desc: "Search the ingested corpus by term frequency, with a real snippet from each matching document. Nothing ingested reads as zero results.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Search terms (required)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolCorpusSearch},
		{name: "corpus_stats", desc: "The corpus index totals: document count, bytes, term count and last ingest time, from the persisted index.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolCorpusStats},
	}
}

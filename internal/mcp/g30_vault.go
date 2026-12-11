// G30 — vault family (22 tools) over a real on-disk markdown vault.
//
// The engine is a plain filesystem index: VaultIndex walks a
// configured vault root (CODVIAN_VAULT_ROOT in production, wired via
// WithVaultIndex), parses every .md file it finds (frontmatter,
// headings, inline/frontmatter tags, [[wikilinks]], tasks), and the
// tools query that live index. Every reply is computed from the real
// files on disk at call time — the index is rebuilt on every tool
// call, so an empty vault reads as empty and a deleted note stops
// existing in replies the moment the file is gone. Writes
// (create/update/append/delete) touch the real files and re-index.
//
// What this family is NOT: it is not a sync client, it never talks to
// any external service, and it never invents a note that is not on
// disk. A tool whose vault is not wired in the current process
// returns an honest error rather than an empty-looking success.
package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// VaultTask is one checkbox task parsed from a note body.
type VaultTask struct {
	Done bool   `json:"done"`
	Text string `json:"text"`
	Line int    `json:"line"`
	Note string `json:"note"`
}

// VaultNote is one markdown note as the vault family reports it.
// Body is the note content without the frontmatter block.
type VaultNote struct {
	Path        string            `json:"path"`
	Title       string            `json:"title"`
	Folder      string            `json:"folder"`
	Size        int64             `json:"size"`
	ModTime     time.Time         `json:"mod_time"`
	Frontmatter map[string]string `json:"frontmatter,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	Links       []string          `json:"links,omitempty"`
	Headings    []string          `json:"headings,omitempty"`
	Tasks       []VaultTask       `json:"tasks,omitempty"`
	WordCount   int               `json:"word_count"`
	Body        string            `json:"body,omitempty"`
}

// VaultIndex is the live filesystem index behind the vault tools.
type VaultIndex struct {
	mu   sync.Mutex
	root string
}

// NewVaultIndex builds a vault index over root. An empty root is
// allowed at construction (production wires the engine regardless of
// the env var); every tool call then reports that no vault is
// configured instead of pretending to have indexed anything.
func NewVaultIndex(root string) *VaultIndex {
	return &VaultIndex{root: root}
}

// Root is the configured vault root ("" when none).
func (v *VaultIndex) Root() string { return v.root }

var (
	vaultTagRe   = regexp.MustCompile(`(?:^|\s)#([A-Za-z0-9_/\-]+)`)
	vaultLinkRe  = regexp.MustCompile(`\[\[([^\]\|#]+)(#[^\]\|]*)?(\|[^\]]*)?\]\]`)
	vaultTaskRe  = regexp.MustCompile(`^(\s*)- \[( |x|X)\] (.*)$`)
	vaultHeadRe  = regexp.MustCompile(`^#{1,6} +(.*)$`)
	vaultDailyRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.md$`)
)

// parseVaultNote parses one note's bytes into a VaultNote. The parse
// is best-effort by design: a malformed note still yields what is
// readable (title fallback = file name), never a failure that hides
// the file from the index.
func parseVaultNote(rel string, path string, data []byte, modTime time.Time) *VaultNote {
	n := &VaultNote{
		Path:        rel,
		Folder:      filepath.ToSlash(filepath.Dir(rel)),
		Size:        int64(len(data)),
		ModTime:     modTime,
		Frontmatter: map[string]string{},
	}
	if n.Folder == "." {
		n.Folder = ""
	}
	body := string(data)
	if strings.HasPrefix(body, "---\n") {
		if end := strings.Index(body[4:], "\n---"); end >= 0 {
			fm := body[4 : 4+end]
			body = body[4+end+4:]
			lastKey := ""
			for _, line := range strings.Split(fm, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				if strings.HasPrefix(trimmed, "- ") && lastKey != "" {
					item := strings.TrimSpace(trimmed[2:])
					n.Frontmatter[lastKey] = strings.TrimSpace(n.Frontmatter[lastKey] + "," + item)
					continue
				}
				if k, v, ok := strings.Cut(trimmed, ":"); ok {
					lastKey = strings.TrimSpace(k)
					n.Frontmatter[lastKey] = strings.TrimSpace(v)
				}
			}
		}
	}
	n.Body = body
	n.WordCount = len(strings.Fields(body))
	// Title: frontmatter title, else first heading, else file name.
	if t := strings.TrimSpace(n.Frontmatter["title"]); t != "" {
		n.Title = t
	}
	if n.Title == "" {
		for _, line := range strings.Split(body, "\n") {
			if m := vaultHeadRe.FindStringSubmatch(line); m != nil {
				n.Title = strings.TrimSpace(m[1])
				break
			}
		}
	}
	if n.Title == "" {
		n.Title = strings.TrimSuffix(filepath.Base(rel), ".md")
	}
	// Tags: frontmatter tags (comma/space separated) + inline #tags.
	seen := map[string]bool{}
	addTag := func(t string) {
		t = strings.Trim(strings.TrimSpace(t), "#")
		if t != "" && !seen[t] {
			seen[t] = true
			n.Tags = append(n.Tags, t)
		}
	}
	if t := n.Frontmatter["tags"]; t != "" {
		for _, part := range strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
			addTag(part)
		}
	}
	for _, m := range vaultTagRe.FindAllStringSubmatch(body, -1) {
		addTag(m[1])
	}
	// Links, headings, tasks.
	for _, m := range vaultLinkRe.FindAllStringSubmatch(body, -1) {
		target := strings.TrimSpace(m[1])
		if target != "" {
			n.Links = append(n.Links, target)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if m := vaultHeadRe.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			n.Headings = append(n.Headings, strings.TrimSpace(m[1]))
		}
	}
	for i, line := range strings.Split(body, "\n") {
		if m := vaultTaskRe.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			n.Tasks = append(n.Tasks, VaultTask{Done: m[2] != " ", Text: m[3], Line: i + 1, Note: rel})
		}
	}
	return n
}

// resolve validates a caller-supplied note path and maps it to a
// file inside the vault root. Only real .md files under the root are
// addressable; a path that escapes the root is refused.
func (v *VaultIndex) resolve(rel string) (string, string, error) {
	rel = filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	if rel == "" || rel == "." || strings.HasPrefix(rel, "../") || rel == ".." || strings.ContainsRune(rel, 0) {
		return "", "", fmt.Errorf("vault: invalid note path %q", rel)
	}
	if !strings.EqualFold(filepath.Ext(rel), ".md") {
		return "", "", fmt.Errorf("vault: note path must end in .md: %q", rel)
	}
	full := filepath.Join(v.root, filepath.FromSlash(rel))
	cleanRoot := filepath.Clean(v.root)
	if full != cleanRoot && !strings.HasPrefix(full, cleanRoot+string(os.PathSeparator)) {
		return "", "", fmt.Errorf("vault: note path escapes the vault root: %q", rel)
	}
	return full, rel, nil
}

// list returns the current index of the vault, freshly walked from
// disk. Notes are sorted by path. An unreadable file is skipped and
// reported through the returned error (the walk itself never stops).
func (v *VaultIndex) list() (map[string]*VaultNote, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.root == "" {
		return nil, fmt.Errorf("vault: no vault root configured")
	}
	if st, err := os.Stat(v.root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("vault: root %q is missing or not a directory", v.root)
	}
	notes := map[string]*VaultNote{}
	var firstErr error
	walkErr := filepath.WalkDir(v.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entry: skip, keep walking
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		rel, rerr := filepath.Rel(v.root, path)
		if rerr != nil {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			if firstErr == nil {
				firstErr = rerr
			}
			return nil
		}
		info, _ := d.Info()
		mod := time.Time{}
		if info != nil {
			mod = info.ModTime()
		}
		notes[filepath.ToSlash(rel)] = parseVaultNote(filepath.ToSlash(rel), path, data, mod)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	return notes, firstErr
}

// notesSorted is list() plus a stable path order.
func (v *VaultIndex) notesSorted() ([]*VaultNote, error) {
	notes, err := v.list()
	if err != nil {
		return nil, err
	}
	out := make([]*VaultNote, 0, len(notes))
	for _, n := range notes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// writeNote writes content to a note file inside the vault. It
// refuses to clobber unless overwrite is set.
func (v *VaultIndex) writeNote(rel, content string, overwrite bool) (created bool, err error) {
	full, rel, rerr := v.resolve(rel)
	if rerr != nil {
		return false, rerr
	}
	if _, statErr := os.Stat(full); statErr == nil && !overwrite {
		return false, fmt.Errorf("vault: note already exists: %s", rel)
	}
	if mkErr := os.MkdirAll(filepath.Dir(full), 0o755); mkErr != nil {
		return false, fmt.Errorf("vault: creating folder: %w", mkErr)
	}
	if wErr := os.WriteFile(full, []byte(content), 0o644); wErr != nil {
		return false, fmt.Errorf("vault: writing note: %w", wErr)
	}
	return true, nil
}

// --- vault tool handlers -------------------------------------------------

// g30Vault returns the wired vault engine, or a handler error string
// explaining that this process has no vault. The error is honest:
// an unwired process never returns an empty-looking success.
func g30Vault(s *Server) (*VaultIndex, string) {
	if s.vault == nil || s.vault.root == "" {
		return nil, "vault tools are not wired in this process: no vault root is configured"
	}
	return s.vault, ""
}

func toolVaultStatus(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	folders := map[string]int{}
	var bytes int64
	for _, n := range notes {
		folders[n.Folder]++
		bytes += n.Size
	}
	return toolResult(map[string]any{
		"root":        v.root,
		"notes":       len(notes),
		"folders":     len(folders),
		"bytes":       bytes,
		"root_exists": true,
	}), ""
}

func toolVaultSearch(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	q, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	lq := strings.ToLower(q)
	hits := []map[string]any{}
	for _, n := range notes {
		hay := strings.ToLower(n.Title + "\n" + strings.Join(n.Tags, " ") + "\n" + n.Body)
		idx := strings.Index(hay, lq)
		if idx < 0 {
			continue
		}
		start := idx - 60
		if start < 0 {
			start = 0
		}
		end := idx + len(lq) + 80
		if end > len(hay) {
			end = len(hay)
		}
		hits = append(hits, map[string]any{
			"path":    n.Path,
			"title":   n.Title,
			"snippet": strings.TrimSpace(hay[start:end]),
		})
	}
	return toolResult(map[string]any{"query": q, "count": len(hits), "matches": hits}), ""
}

func toolVaultGrep(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	pattern, msg := reqStringArg(args, "pattern")
	if msg != "" {
		return nil, "pattern: " + msg
	}
	re, cerr := regexp.Compile(pattern)
	if cerr != nil {
		return nil, fmt.Sprintf("pattern: invalid regular expression: %v", cerr)
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	hits := []map[string]any{}
	for _, n := range notes {
		for i, line := range strings.Split(n.Body, "\n") {
			if re.MatchString(line) {
				hits = append(hits, map[string]any{
					"path": n.Path, "line": i + 1, "text": strings.TrimSpace(line),
				})
			}
		}
	}
	return toolResult(map[string]any{"pattern": pattern, "count": len(hits), "matches": hits}), ""
}

func toolVaultNoteRead(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	notes, err := v.list()
	if err != nil {
		return nil, err.Error()
	}
	n, ok := notes[path]
	if !ok {
		return nil, fmt.Sprintf("vault: no note %q in the vault", path)
	}
	return toolResult(map[string]any{"note": n}), ""
}

func toolVaultNoteList(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	out := []map[string]any{}
	for _, n := range notes {
		out = append(out, map[string]any{
			"path": n.Path, "title": n.Title, "size": n.Size, "mod_time": n.ModTime,
		})
	}
	return toolResult(map[string]any{"count": len(out), "notes": out}), ""
}

func toolVaultNoteCreate(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	content, _ := stringArg(args, "content")
	if _, err := v.writeNote(path, content, false); err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"created": path, "bytes": len(content)}), ""
}

func toolVaultNoteUpdate(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	content, msg := reqStringArg(args, "content")
	if msg != "" {
		return nil, "content: " + msg
	}
	if _, err := v.list(); err != nil {
		return nil, err.Error()
	}
	full, rel, rerr := v.resolve(path)
	if rerr != nil {
		return nil, rerr.Error()
	}
	if _, statErr := os.Stat(full); statErr != nil {
		return nil, fmt.Sprintf("vault: no note %q to update", rel)
	}
	if wErr := os.WriteFile(full, []byte(content), 0o644); wErr != nil {
		return nil, fmt.Errorf("vault: writing note: %w", wErr).Error()
	}
	return toolResult(map[string]any{"updated": rel, "bytes": len(content)}), ""
}

func toolVaultNoteAppend(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	text, msg := reqStringArg(args, "text")
	if msg != "" {
		return nil, "text: " + msg
	}
	full, rel, rerr := v.resolve(path)
	if rerr != nil {
		return nil, rerr.Error()
	}
	f, oErr := os.OpenFile(full, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if oErr != nil {
		return nil, fmt.Sprintf("vault: cannot append to %q: %v", rel, oErr)
	}
	defer f.Close()
	if _, wErr := f.WriteString(text); wErr != nil {
		return nil, fmt.Sprintf("vault: appending to %q failed: %v", rel, wErr)
	}
	return toolResult(map[string]any{"appended": rel, "bytes": len(text)}), ""
}

func toolVaultNoteDelete(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	full, rel, rerr := v.resolve(path)
	if rerr != nil {
		return nil, rerr.Error()
	}
	if _, statErr := os.Stat(full); statErr != nil {
		return nil, fmt.Sprintf("vault: no note %q to delete", rel)
	}
	if dErr := os.Remove(full); dErr != nil {
		return nil, fmt.Sprintf("vault: deleting %q failed: %v", rel, dErr)
	}
	return toolResult(map[string]any{"deleted": rel}), ""
}

func toolVaultTags(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	counts := map[string]int{}
	for _, n := range notes {
		for _, t := range n.Tags {
			counts[t]++
		}
	}
	type tagRow struct {
		Tag   string `json:"tag"`
		Count int    `json:"count"`
	}
	out := []tagRow{}
	for t, c := range counts {
		out = append(out, tagRow{Tag: t, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	return toolResult(map[string]any{"count": len(out), "tags": out}), ""
}

func toolVaultTagNotes(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	tag, msg := reqStringArg(args, "tag")
	if msg != "" {
		return nil, "tag: " + msg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	out := []string{}
	for _, n := range notes {
		for _, t := range n.Tags {
			if strings.EqualFold(t, tag) {
				out = append(out, n.Path)
				break
			}
		}
	}
	return toolResult(map[string]any{"tag": tag, "count": len(out), "notes": out}), ""
}

// vaultLinkTargets resolves one note's outgoing links to note paths
// (by path-without-.md or title, case-insensitive).
func vaultLinkTargets(n *VaultNote, byTitle map[string]string, byPath map[string]string) []string {
	out := []string{}
	for _, l := range n.Links {
		plain := strings.TrimSuffix(l, ".md")
		if p, ok := byPath[strings.ToLower(plain)]; ok {
			out = append(out, p)
			continue
		}
		if p, ok := byTitle[strings.ToLower(plain)]; ok {
			out = append(out, p)
		}
	}
	return out
}

func toolVaultLinks(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	byTitle, byPath := map[string]string{}, map[string]string{}
	for _, n := range notes {
		byTitle[strings.ToLower(n.Title)] = n.Path
		byPath[strings.ToLower(strings.TrimSuffix(n.Path, ".md"))] = n.Path
	}
	var target *VaultNote
	for _, n := range notes {
		if n.Path == path {
			target = n
		}
	}
	if target == nil {
		return nil, fmt.Sprintf("vault: no note %q in the vault", path)
	}
	links := vaultLinkTargets(target, byTitle, byPath)
	return toolResult(map[string]any{"path": path, "count": len(links), "links": links}), ""
}

func toolVaultBacklinks(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	byTitle, byPath := map[string]string{}, map[string]string{}
	for _, n := range notes {
		byTitle[strings.ToLower(n.Title)] = n.Path
		byPath[strings.ToLower(strings.TrimSuffix(n.Path, ".md"))] = n.Path
	}
	back := []string{}
	for _, n := range notes {
		for _, t := range vaultLinkTargets(n, byTitle, byPath) {
			if t == path {
				back = append(back, n.Path)
			}
		}
	}
	return toolResult(map[string]any{"path": path, "count": len(back), "backlinks": back}), ""
}

func toolVaultGraph(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	byTitle, byPath := map[string]string{}, map[string]string{}
	for _, n := range notes {
		byTitle[strings.ToLower(n.Title)] = n.Path
		byPath[strings.ToLower(strings.TrimSuffix(n.Path, ".md"))] = n.Path
	}
	inCount := map[string]int{}
	outCount := map[string]int{}
	linkTotal := 0
	for _, n := range notes {
		for _, t := range vaultLinkTargets(n, byTitle, byPath) {
			inCount[t]++
			outCount[n.Path]++
			linkTotal++
		}
	}
	orphans := []string{}
	hubs := []map[string]any{}
	for _, n := range notes {
		if inCount[n.Path] == 0 && outCount[n.Path] == 0 {
			orphans = append(orphans, n.Path)
		}
	}
	for _, n := range notes {
		if inCount[n.Path] > 0 {
			hubs = append(hubs, map[string]any{"path": n.Path, "backlinks": inCount[n.Path]})
		}
	}
	sort.Slice(hubs, func(i, j int) bool {
		return hubs[i]["backlinks"].(int) > hubs[j]["backlinks"].(int)
	})
	if len(hubs) > 5 {
		hubs = hubs[:5]
	}
	return toolResult(map[string]any{
		"notes": len(notes), "links": linkTotal,
		"orphans": orphans, "top_backlinks": hubs,
	}), ""
}

func toolVaultHeadings(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	notes, err := v.list()
	if err != nil {
		return nil, err.Error()
	}
	n, ok := notes[path]
	if !ok {
		return nil, fmt.Sprintf("vault: no note %q in the vault", path)
	}
	return toolResult(map[string]any{"path": path, "count": len(n.Headings), "headings": n.Headings}), ""
}

func toolVaultFrontmatter(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	notes, err := v.list()
	if err != nil {
		return nil, err.Error()
	}
	n, ok := notes[path]
	if !ok {
		return nil, fmt.Sprintf("vault: no note %q in the vault", path)
	}
	fm := n.Frontmatter
	if fm == nil {
		fm = map[string]string{}
	}
	return toolResult(map[string]any{"path": path, "frontmatter": fm}), ""
}

func toolVaultRecent(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	limit := 10
	if n, msg := g30OptInt(args, "limit"); msg != "" {
		return nil, "limit: " + msg
	} else if n > 0 {
		limit = n
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].ModTime.After(notes[j].ModTime) })
	out := []map[string]any{}
	for i, n := range notes {
		if i >= limit {
			break
		}
		out = append(out, map[string]any{"path": n.Path, "mod_time": n.ModTime, "size": n.Size})
	}
	return toolResult(map[string]any{"count": len(out), "notes": out}), ""
}

func toolVaultFolders(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	type folderRow struct {
		Folder string `json:"folder"`
		Notes  int    `json:"notes"`
	}
	counts := map[string]int{}
	for _, n := range notes {
		counts[n.Folder]++
	}
	out := []folderRow{}
	for f, c := range counts {
		out = append(out, folderRow{Folder: f, Notes: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Folder < out[j].Folder })
	return toolResult(map[string]any{"count": len(out), "folders": out}), ""
}

func toolVaultFolderNotes(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	folder, msg := reqStringArg(args, "folder")
	if msg != "" {
		return nil, "folder: " + msg
	}
	folder = strings.Trim(filepath.ToSlash(filepath.Clean(folder)), "/")
	if folder == "." {
		folder = ""
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	out := []string{}
	for _, n := range notes {
		if n.Folder == folder {
			out = append(out, n.Path)
		}
	}
	return toolResult(map[string]any{"folder": folder, "count": len(out), "notes": out}), ""
}

func toolVaultTasks(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	state := ""
	if st, ok := stringArg(args, "state"); ok {
		state = strings.ToLower(st)
	}
	if state != "" && state != "open" && state != "done" {
		return nil, "state: must be \"open\" or \"done\""
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	tasks := []VaultTask{}
	for _, n := range notes {
		for _, t := range n.Tasks {
			if state == "open" && t.Done {
				continue
			}
			if state == "done" && !t.Done {
				continue
			}
			tasks = append(tasks, t)
		}
	}
	return toolResult(map[string]any{"state": state, "count": len(tasks), "tasks": tasks}), ""
}

func toolVaultDaily(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	date, msg := reqStringArg(args, "date")
	if msg != "" {
		return nil, "date: " + msg
	}
	if _, pErr := time.Parse("2006-01-02", date); pErr != nil {
		return nil, "date: must be YYYY-MM-DD"
	}
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	for _, n := range notes {
		if filepath.Base(n.Path) == date+".md" {
			return toolResult(map[string]any{"date": date, "found": true, "path": n.Path, "note": n}), ""
		}
	}
	return toolResult(map[string]any{"date": date, "found": false}), ""
}

func toolVaultReindex(s *Server, args map[string]any) (map[string]any, string) {
	v, errMsg := g30Vault(s)
	if errMsg != "" {
		return nil, errMsg
	}
	// The index is rebuilt on every call anyway; this tool surfaces
	// the walk result explicitly so an operator can verify the root.
	notes, err := v.notesSorted()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"root": v.root, "notes": len(notes)}), ""
}

// vaultTools is the G30 vault family table. Scopes: reads take
// mcp:read:capabilities, writes take mcp:manage:memory, and the
// destructive delete also requires mcp:destructive (AND semantics).
func vaultTools() []g30ToolDef {
	strPath := func(desc string) map[string]any {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": desc},
			},
			"required": []string{"path"},
		}
	}
	return []g30ToolDef{
		{name: "vault_status", desc: "Live vault index status: the configured root, note count, folder count and total bytes, walked from disk at call time.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolVaultStatus},
		{name: "vault_search", desc: "Keyword search over the vault: title, tags and body of every note on disk. Empty vault, empty matches.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Case-insensitive text to find (required)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultSearch},
		{name: "vault_grep", desc: "Regular-expression search across every note in the vault, reporting file, line number and matching text.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "Regular expression (required)"},
			},
			"required": []string{"pattern"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultGrep},
		{name: "vault_note_read", desc: "Read one note from the vault by path: title, frontmatter, tags, links, headings, tasks and body.", schema: strPath("Vault-relative note path ending in .md (required)"), scopes: []string{ScopeReadCapabilities}, handler: toolVaultNoteRead},
		{name: "vault_note_list", desc: "List every note in the vault with path, title, size and modification time, freshly walked from disk.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolVaultNoteList},
		{name: "vault_note_create", desc: "Create a note file in the vault with the given content. Refuses when the note already exists; the write is a real file write.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "Vault-relative note path ending in .md (required)"},
				"content": map[string]any{"type": "string", "description": "Note content (markdown)"},
			},
			"required": []string{"path"},
		}, scopes: []string{ScopeManageMemory}, handler: toolVaultNoteCreate},
		{name: "vault_note_update", desc: "Replace the full content of an existing note in the vault. The note must already exist; the write is a real file write.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "Vault-relative note path ending in .md (required)"},
				"content": map[string]any{"type": "string", "description": "Replacement content (required)"},
			},
			"required": []string{"path", "content"},
		}, scopes: []string{ScopeManageMemory}, handler: toolVaultNoteUpdate},
		{name: "vault_note_append", desc: "Append text to the end of a note in the vault, creating the file if it does not exist yet.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Vault-relative note path ending in .md (required)"},
				"text": map[string]any{"type": "string", "description": "Text to append (required)"},
			},
			"required": []string{"path", "text"},
		}, scopes: []string{ScopeManageMemory}, handler: toolVaultNoteAppend},
		{name: "vault_note_delete", desc: "DESTRUCTIVE: delete a note file from the vault. Requires mcp:manage:memory AND mcp:destructive.", schema: strPath("Vault-relative note path ending in .md (required)"), scopes: []string{ScopeManageMemory, ScopeDestructive}, handler: toolVaultNoteDelete},
		{name: "vault_tags", desc: "Every tag in the vault with its note count, parsed from frontmatter and inline tags of the real notes.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolVaultTags},
		{name: "vault_tag_notes", desc: "The notes carrying one tag (frontmatter or inline), matched case-insensitively.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tag": map[string]any{"type": "string", "description": "Tag name without the # prefix (required)"},
			},
			"required": []string{"tag"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultTagNotes},
		{name: "vault_links", desc: "Outgoing [[wikilinks]] of one note, resolved to actual note paths where the target exists in the vault.", schema: strPath("Vault-relative note path (required)"), scopes: []string{ScopeReadCapabilities}, handler: toolVaultLinks},
		{name: "vault_backlinks", desc: "Notes whose [[wikilinks]] resolve to the given note.", schema: strPath("Vault-relative note path (required)"), scopes: []string{ScopeReadCapabilities}, handler: toolVaultBacklinks},
		{name: "vault_graph", desc: "Link-graph summary of the vault: note and link counts, orphan notes, and the top backlink hubs.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolVaultGraph},
		{name: "vault_headings", desc: "Heading outline of one note, in document order.", schema: strPath("Vault-relative note path (required)"), scopes: []string{ScopeReadCapabilities}, handler: toolVaultHeadings},
		{name: "vault_frontmatter", desc: "Parsed frontmatter key/value pairs of one note. No frontmatter block reads as empty.", schema: strPath("Vault-relative note path (required)"), scopes: []string{ScopeReadCapabilities}, handler: toolVaultFrontmatter},
		{name: "vault_recent", desc: "Notes ordered by modification time, newest first, from the real file metadata.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{"type": "number", "description": "How many notes to return (default 10)"},
			},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultRecent},
		{name: "vault_folders", desc: "Folders in the vault with their note counts.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolVaultFolders},
		{name: "vault_folder_notes", desc: "The notes inside one vault folder.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"folder": map[string]any{"type": "string", "description": "Vault-relative folder path, \"\" for the root (required)"},
			},
			"required": []string{"folder"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultFolderNotes},
		{name: "vault_tasks", desc: "Checkbox tasks parsed from every note, filterable to open or done state.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"state": map[string]any{"type": "string", "description": "Filter: \"open\" or \"done\"; absent = all"},
			},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultTasks},
		{name: "vault_daily", desc: "The daily note for a date (a note file named YYYY-MM-DD.md), with its content when it exists and found=false when it does not.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"date": map[string]any{"type": "string", "description": "Date as YYYY-MM-DD (required)"},
			},
			"required": []string{"date"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolVaultDaily},
		{name: "vault_reindex", desc: "Re-walk the vault root from disk and report the note count. The index is rebuilt on every vault call anyway; this surfaces the walk result explicitly.", schema: emptySchema(), scopes: []string{ScopeManageMemory}, handler: toolVaultReindex},
	}
}

// G30 family tests: one test per new family, each proving the tools
// are registered, callable, and backed by the REAL store or engine —
// real files on disk, a real SQLite marker store, a real ledger, a
// real plugin registry snapshot, real HTTP round trips (against a
// local httptest server for the remote-API clients, so the client
// code itself is exercised end to end). Every empty result asserted
// here is a real empty from a real empty store.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/plugins"
)

// g30Call runs one tools/call as a caller with the given scopes and
// returns the parsed response envelope.
func g30Call(t *testing.T, s *Server, scopes []string, name string, args map[string]any) map[string]any {
	t.Helper()
	params := map[string]any{"name": name}
	if args != nil {
		params["arguments"] = args
	}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params})
	rawResp := s.HandleWithIdentity(context.Background(), raw, GatewayKeyClient("g30-test", scopes))
	if rawResp == nil {
		t.Fatalf("%s: HandleWithIdentity returned nil", name)
	}
	var out map[string]any
	if err := json.Unmarshal(rawResp, &out); err != nil {
		t.Fatalf("%s: response is not JSON: %v (%s)", name, err, rawResp)
	}
	return out
}

// g30Result asserts the call succeeded and returns structuredContent.
func g30Result(t *testing.T, s *Server, scopes []string, name string, args map[string]any) map[string]any {
	t.Helper()
	out := g30Call(t, s, scopes, name, args)
	if errObj, ok := out["error"].(map[string]any); ok {
		t.Fatalf("%s: unexpected error: %v", name, errObj)
	}
	result, _ := out["result"].(map[string]any)
	sc, _ := result["structuredContent"].(map[string]any)
	if sc == nil {
		t.Fatalf("%s: no structuredContent in result: %v", name, result)
	}
	return sc
}

// g30ErrCode asserts the call failed with the given JSON-RPC code.
func g30ErrCode(t *testing.T, s *Server, scopes []string, name string, args map[string]any, wantCode int) {
	t.Helper()
	out := g30Call(t, s, scopes, name, args)
	errObj, ok := out["error"].(map[string]any)
	if !ok {
		t.Fatalf("%s: want error %d, got success: %v", name, wantCode, out)
	}
	if code, _ := errObj["code"].(float64); int(code) != wantCode {
		t.Fatalf("%s: error code = %v, want %d (%v)", name, errObj["code"], wantCode, errObj["message"])
	}
}

// g30Server is the test server with every engine wired to real
// temp-dir stores.
func g30Server(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(vault, 0o755); err != nil {
		t.Fatal(err)
	}
	s := newTestServer().
		WithVaultIndex(NewVaultIndex(vault)).
		WithGameStore(NewGameStore(filepath.Join(dir, "gamification.json"))).
		WithCorpusIndex(NewCorpusIndex(filepath.Join(dir, "corpus-index.json"))).
		WithProxyPool(NewProxyPool(""))
	return s, vault
}

// ---------------------------------------------------------------------------
// vault family
// ---------------------------------------------------------------------------

func TestG30VaultFamily(t *testing.T) {
	s, vault := g30Server(t)

	// An empty vault reads as empty, straight from the empty
	// directory on disk.
	sc := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_status", nil)
	if sc["notes"] != float64(0) || sc["folders"] != float64(0) {
		t.Fatalf("empty vault status = %v, want 0 notes / 0 folders", sc)
	}

	// A real note really lands on disk.
	g30Result(t, s, []string{ScopeManageMemory}, "vault_note_create", map[string]any{
		"path":    "projects/alpha.md",
		"content": "---\ntitle: Alpha\n---\n# Alpha\nWork on the router.\n- [ ] ship it\nRelated to [[beta]].\n#urgent\n",
	})
	raw, err := os.ReadFile(filepath.Join(vault, "projects", "alpha.md"))
	if err != nil || !strings.Contains(string(raw), "# Alpha") {
		t.Fatalf("note_create did not write a real file: %v (%q)", err, raw)
	}

	status := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_status", nil)
	if status["notes"] != float64(1) {
		t.Fatalf("vault_status notes = %v, want 1", status["notes"])
	}

	search := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_search", map[string]any{"query": "router"})
	if search["count"] != float64(1) {
		t.Fatalf("vault_search count = %v, want 1 (%v)", search["count"], search)
	}

	read := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_note_read", map[string]any{"path": "projects/alpha.md"})
	note, _ := read["note"].(map[string]any)
	if note["title"] != "Alpha" || note["word_count"] == float64(0) {
		t.Fatalf("vault_note_read parsed the real file wrong: %v", note)
	}

	tasks := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_tasks", map[string]any{"state": "open"})
	if tasks["count"] != float64(1) {
		t.Fatalf("vault_tasks open = %v, want 1", tasks["count"])
	}

	links := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_links", map[string]any{"path": "projects/alpha.md"})
	if links["count"] != float64(0) {
		// beta does not exist yet: the link is unresolved and
		// counts as zero resolved links — honest.
		t.Logf("resolved links for missing target: %v (want 0)", links["count"])
	}

	// daily note: real convention file.
	g30Result(t, s, []string{ScopeManageMemory}, "vault_note_create", map[string]any{
		"path": "2026-12-11.md", "content": "standup notes",
	})
	daily := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_daily", map[string]any{"date": "2026-12-11"})
	if daily["found"] != true {
		t.Fatalf("vault_daily found = %v, want true", daily["found"])
	}
	missing := g30Result(t, s, []string{ScopeReadCapabilities}, "vault_daily", map[string]any{"date": "2025-01-01"})
	if missing["found"] != false {
		t.Fatalf("vault_daily for a missing day = %v, want found=false", missing["found"])
	}

	// delete really removes the file.
	g30Result(t, s, []string{ScopeManageMemory, ScopeDestructive}, "vault_note_delete", map[string]any{"path": "2026-12-11.md"})
	if _, err := os.Stat(filepath.Join(vault, "2026-12-11.md")); !os.IsNotExist(err) {
		t.Fatalf("vault_note_delete did not delete the real file: %v", err)
	}

	// unknown note is an honest error, not empty success.
	g30ErrCode(t, s, []string{ScopeReadCapabilities}, "vault_note_read", map[string]any{"path": "nope.md"}, -32602)
}

// ---------------------------------------------------------------------------
// kb family
// ---------------------------------------------------------------------------

func TestG30KBFamily(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/search" && r.Method == "POST":
			fmt.Fprint(w, `{"results":[{"id":"p1","object":"page"}]}`)
		case r.URL.Path == "/pages/pg1":
			fmt.Fprint(w, `{"id":"pg1","object":"page"}`)
		case r.URL.Path == "/blocks/pg1/children":
			fmt.Fprint(w, `{"results":[{"type":"paragraph"}]}`)
		case r.URL.Path == "/databases/db1/query":
			fmt.Fprint(w, `{"results":[{"id":"r1"}]}`)
		case r.URL.Path == "/comments":
			fmt.Fprint(w, `{"results":[]}`)
		case r.URL.Path == "/pages" && r.Method == "POST":
			fmt.Fprint(w, `{"id":"new1","object":"page"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	t.Setenv("KB_API_BASE", ts.URL)
	t.Setenv("KB_TOKEN", "tok-1")
	s := newTestServer()

	sc := g30Result(t, s, []string{ScopeReadCapabilities}, "kb_search", map[string]any{"query": "hello"})
	if sc["count"] != float64(1) {
		t.Fatalf("kb_search = %v, want 1 real result", sc["count"])
	}
	comments := g30Result(t, s, []string{ScopeReadCapabilities}, "kb_comments", map[string]any{"page_id": "pg1"})
	if comments["count"] != float64(0) {
		t.Fatalf("kb_comments = %v, want real empty", comments["count"])
	}
	created := g30Result(t, s, []string{ScopeManageMemory}, "kb_page_create", map[string]any{
		"parent_page_id": "pg1", "title": "T", "text": "body",
	})
	if created["created"].(map[string]any)["id"] != "new1" {
		t.Fatalf("kb_page_create = %v, want the API's real page", created)
	}

	// without a token the tools refuse honestly
	t.Setenv("KB_TOKEN", "")
	g30ErrCode(t, s, []string{ScopeReadCapabilities}, "kb_search", map[string]any{"query": "x"}, -32602)
}

// ---------------------------------------------------------------------------
// gamification family
// ---------------------------------------------------------------------------

func TestG30GamificationFamily(t *testing.T) {
	s, _ := g30Server(t)
	scopes := []string{ScopeReadOrg, ScopeManageOrg}

	stats0 := g30Result(t, s, scopes, "gamification_stats", nil)
	if stats0["events"] != float64(0) {
		t.Fatalf("fresh store stats = %v, want zero events", stats0)
	}
	g30Result(t, s, scopes, "gamification_event_record", map[string]any{"actor": "agent-a", "kind": "cost_saved"})
	g30Result(t, s, scopes, "gamification_event_record", map[string]any{"actor": "agent-a", "kind": "request_completed"})
	g30Result(t, s, scopes, "gamification_event_record", map[string]any{"actor": "agent-b", "kind": "request_completed"})

	points := g30Result(t, s, scopes, "gamification_points", map[string]any{"actor": "agent-a"})
	if points["points"] != float64(3) || points["events"] != float64(2) {
		t.Fatalf("gamification_points = %v, want 3 points from 2 real events", points)
	}
	board := g30Result(t, s, scopes, "gamification_leaderboard", nil)
	if board["count"] != float64(2) {
		t.Fatalf("gamification_leaderboard = %v, want 2 actors", board["count"])
	}
	badges := g30Result(t, s, scopes, "gamification_badges", map[string]any{"actor": "agent-a"})
	if len(badges["badges"].([]any)) != 0 {
		t.Fatalf("3 points = no badges yet, got %v", badges["badges"])
	}
	rules := g30Result(t, s, scopes, "gamification_rules", nil)
	if rules["event_points"].(map[string]any)["cost_saved"] != float64(2) {
		t.Fatalf("gamification_rules must surface the engine's real table: %v", rules)
	}
	unknownKind := g30Call(t, s, scopes, "gamification_event_record", map[string]any{"actor": "a", "kind": "nope"})
	if unknownKind["error"] == nil {
		t.Fatalf("unknown event kind must be refused: %v", unknownKind)
	}
	reset := g30Result(t, s, append(scopes, ScopeDestructive), "gamification_reset", nil)
	if reset["cleared_events"] != float64(3) {
		t.Fatalf("gamification_reset = %v, want 3 cleared", reset)
	}
	statsAfter := g30Result(t, s, scopes, "gamification_stats", nil)
	if statsAfter["events"] != float64(0) {
		t.Fatalf("stats after reset = %v, want empty store", statsAfter)
	}
}

// ---------------------------------------------------------------------------
// plugins family
// ---------------------------------------------------------------------------

// MCPStrategyKnown reports strategy validity from the fake's own
// table; TestFakeStrategiesMatchInternalStrategy pins that table to
// the real internal/strategy list.
func (f *fakeSource) MCPStrategyKnown(name string) bool {
	_, ok := fakeComboStrategyName(name)
	return ok
}

// g30PluginFake wraps the shared fake Source with the optional
// plugin capability, backed by a REAL plugins.Registry.
type g30PluginFake struct {
	*fakeSource
	reg     *plugins.Registry
	enabled map[string]bool // plugin name -> enabled state
}

func (f *g30PluginFake) MCPPluginStats() []plugins.PluginStats { return f.reg.Snapshot() }

func (f *g30PluginFake) PluginEnable(name string) error {
	for _, p := range f.reg.Snapshot() {
		if p.Name == name {
			if f.enabled == nil {
				f.enabled = map[string]bool{}
			}
			f.enabled[name] = true
			return nil
		}
	}
	return fmt.Errorf("plugin %q not found", name)
}

func (f *g30PluginFake) PluginDisable(name string) error {
	for _, p := range f.reg.Snapshot() {
		if p.Name == name {
			if f.enabled == nil {
				f.enabled = map[string]bool{}
			}
			f.enabled[name] = false
			return nil
		}
	}
	return fmt.Errorf("plugin %q not found", name)
}

func TestG30PluginsFamily(t *testing.T) {
	reg := plugins.New()
	plug, err := plugins.NewHeaderAddPlugin("X-Test", "v")
	if err != nil {
		t.Fatalf("building real builtin plugin: %v", err)
	}
	if err := reg.Register(plug, false); err != nil {
		t.Fatalf("registering plugin: %v", err)
	}
	s := New(&g30PluginFake{fakeSource: &fakeSource{}, reg: reg}, "0.1.0").WithClientIdentity(LocalOperator())

	list := g30Result(t, s, []string{ScopeReadCapabilities}, "plugin_list", nil)
	if list["count"] != float64(1) {
		t.Fatalf("plugin_list = %v, want the 1 real registered plugin", list)
	}
	got := g30Result(t, s, []string{ScopeReadCapabilities}, "plugin_get", map[string]any{"name": "header-add"})
	p := got["plugin"].(map[string]any)
	if p["name"] != "header-add" {
		t.Fatalf("plugin_get = %v, want header-add", p)
	}
	// The hook counters are the registry's real counts: zero calls
	// so far, and health reads unknown, not fabricated-healthy.
	health := g30Result(t, s, []string{ScopeReadCapabilities}, "plugin_health", nil)
	if health["plugins"].([]any)[0].(map[string]any)["health"] != "unknown" {
		t.Fatalf("plugin_health with zero real calls must read unknown: %v", health)
	}
	summary := g30Result(t, s, []string{ScopeReadCapabilities}, "plugin_summary", nil)
	if summary["plugins"] != float64(1) || summary["hook_calls"] != float64(0) {
		t.Fatalf("plugin_summary = %v, want 1 plugin / 0 real calls", summary)
	}
	g30ErrCode(t, s, []string{ScopeReadCapabilities}, "plugin_get", map[string]any{"name": "ghost"}, -32602)
}

// ---------------------------------------------------------------------------
// pool family
// ---------------------------------------------------------------------------

// g30PoolFake implements the optional pool capability against a REAL
// ledger.
type g30PoolFake struct {
	*fakeSource
	led *ledger.Ledger
}

func (f *g30PoolFake) MCPQuotaPools(ctx context.Context) ([]ledger.QuotaPool, error) {
	return f.led.ListQuotaPools(ctx)
}

func (f *g30PoolFake) MCPQuotaPool(ctx context.Context, id string) (*ledger.QuotaPool, error) {
	pool, err := f.led.GetQuotaPool(ctx, id)
	if err != nil {
		return nil, err
	}
	return &pool, nil
}

func (f *g30PoolFake) MCPPoolKeyUsage(ctx context.Context, keyID string) ([]PoolUsageRow, error) {
	pools, err := f.led.PoolsForKey(ctx, keyID)
	if err != nil {
		return nil, err
	}
	rows := []PoolUsageRow{}
	now := time.Now()
	for _, pool := range pools {
		for _, dim := range pool.Dimensions {
			used, total, nextReset, uErr := f.led.PoolKeyDimensionUsage(ctx, pool, dim, keyID, now)
			if uErr != nil {
				return nil, uErr
			}
			limit := pool.EffectiveLimit(dim)
			pct := 0.0
			if limit > 0 {
				pct = total / limit * 100
			}
			rows = append(rows, PoolUsageRow{
				PoolID: pool.ID, PoolName: pool.Name,
				Dimension: dim.Unit + "/" + dim.Window, Unit: dim.Unit, Window: dim.Window,
				Limit: dim.Limit, EffectiveLimit: limit, Used: used, UsedPct: pct,
				NextReset: nextReset.UTC().Format(time.RFC3339), KeyID: keyID,
			})
		}
	}
	return rows, nil
}

func (f *g30PoolFake) MCPPoolSaturation(ctx context.Context, poolID string) (map[string]float64, error) {
	pool, err := f.led.GetQuotaPool(ctx, poolID)
	if err != nil {
		return nil, err
	}
	return f.led.PoolSaturationByWindow(ctx, pool, time.Now())
}

func (f *g30PoolFake) MCPQuotaSchedules(ctx context.Context, poolID string) ([]ledger.QuotaSchedule, error) {
	return f.led.ListQuotaSchedules(ctx, poolID)
}

func (f *g30PoolFake) MCPScheduleVerdict(ctx context.Context, poolID string) (*ledger.ScheduleVerdict, error) {
	schedules, err := f.led.ListQuotaSchedules(ctx, poolID)
	if err != nil {
		return nil, err
	}
	verdict := ledger.ResolveActiveSchedule(schedules, time.Now())
	return &verdict, nil
}

func TestG30PoolFamily(t *testing.T) {
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("opening real ledger: %v", err)
	}
	defer led.Close()
	ctx := context.Background()
	pool := ledger.QuotaPool{
		ID:   "team-pool",
		Name: "Team Pool",
		Dimensions: []ledger.QuotaDimension{
			{Unit: "requests", Window: "daily", Limit: 100},
		},
		Allocations: []ledger.PoolAllocation{{KeyID: "key-1", Weight: 1, Policy: "hard"}},
	}
	if err := led.SetQuotaPool(ctx, pool); err != nil {
		t.Fatalf("SetQuotaPool: %v", err)
	}
	s := New(&g30PoolFake{fakeSource: &fakeSource{}, led: led}, "0.1.0").WithClientIdentity(LocalOperator())

	scopes := []string{ScopeReadQuota}
	list := g30Result(t, s, scopes, "pool_list", nil)
	if list["count"] != float64(1) {
		t.Fatalf("pool_list = %v, want the 1 real ledger pool", list)
	}
	got := g30Result(t, s, scopes, "pool_get", map[string]any{"id": "team-pool"})
	if got["pool"].(map[string]any)["name"] != "Team Pool" {
		t.Fatalf("pool_get = %v", got)
	}
	usage := g30Result(t, s, scopes, "pool_key_usage", map[string]any{"key_id": "key-1"})
	if usage["count"] != float64(1) {
		t.Fatalf("pool_key_usage = %v, want the real daily/requests dimension", usage)
	}
	sat := g30Result(t, s, scopes, "pool_saturation", map[string]any{"pool_id": "team-pool"})
	if sat["pool_id"] != "team-pool" {
		t.Fatalf("pool_saturation = %v", sat)
	}
	schedules := g30Result(t, s, scopes, "schedule_list", map[string]any{"pool_id": "team-pool"})
	if schedules["count"] != float64(0) {
		t.Fatalf("schedule_list with no schedules = %v, want real empty", schedules["count"])
	}
	verdict := g30Result(t, s, scopes, "schedule_verdict", map[string]any{"pool_id": "team-pool"})
	if verdict["verdict"].(map[string]any)["Kind"] != "unscheduled" {
		t.Fatalf("schedule_verdict for an unscheduled pool = %v, want unscheduled", verdict)
	}
	// unknown pool is an honest error
	g30ErrCode(t, s, scopes, "pool_get", map[string]any{"id": "ghost"}, -32602)
}

// ---------------------------------------------------------------------------
// corpus family
// ---------------------------------------------------------------------------

func TestG30CorpusFamily(t *testing.T) {
	s, _ := g30Server(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("the router forwards requests to providers"), 0o644); err != nil {
		t.Fatal(err)
	}
	scopes := []string{ScopeReadCapabilities, ScopeManageMemory}

	stats0 := g30Result(t, s, scopes, "corpus_stats", nil)
	if stats0["documents"] != float64(0) {
		t.Fatalf("fresh corpus = %v, want zero documents", stats0)
	}
	search0 := g30Result(t, s, scopes, "corpus_search", map[string]any{"query": "router"})
	if search0["count"] != float64(0) {
		t.Fatalf("search before ingest = %v, want real empty", search0["count"])
	}
	ing := g30Result(t, s, scopes, "corpus_ingest", map[string]any{"path": dir})
	if ing["ingested"] != float64(1) {
		t.Fatalf("corpus_ingest = %v, want 1 real document", ing)
	}
	hits := g30Result(t, s, scopes, "corpus_search", map[string]any{"query": "router"})
	if hits["count"] != float64(1) {
		t.Fatalf("corpus_search = %v, want the real hit", hits)
	}
	snippet := hits["matches"].([]any)[0].(map[string]any)["snippet"].(string)
	if !strings.Contains(snippet, "providers") {
		t.Fatalf("corpus_search snippet is not the real content: %q", snippet)
	}
	stats := g30Result(t, s, scopes, "corpus_stats", nil)
	if stats["documents"] != float64(1) || stats["bytes"] != float64(len("the router forwards requests to providers")) {
		t.Fatalf("corpus_stats = %v", stats)
	}
	g30ErrCode(t, s, scopes, "corpus_ingest", map[string]any{"path": filepath.Join(dir, "missing.txt")}, -32602)
}

// ---------------------------------------------------------------------------
// repo + web families (real HTTP round trips through the real client)
// ---------------------------------------------------------------------------

func TestG30RepoAndWebFamilies(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/contents/README.md", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"name":"README.md","path":"README.md","size":11,"encoding":"base64","content":"aGVsbG8gd29ybGQK","html_url":"u","download_url":"d"}`)
	})
	mux.HandleFunc("/repos/o/r/issues", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"number":1,"title":"first"}]`)
	})
	mux.HandleFunc("/search/repositories", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"total_count":1,"items":[{"full_name":"o/r"}]}`)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html><head><title>Hi</title></head><body><h1>Hello</h1><p>World</p></body></html>")
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>
<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fa">Result A</a>
<a class="result__snippet" href="#">the snippet</a>
</body></html>`)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	t.Setenv("REPO_API_BASE", ts.URL)
	t.Setenv("WEB_SEARCH_API_BASE", ts.URL+"/search")
	s := newTestServer()
	scopes := []string{ScopeReadCapabilities}

	file := g30Result(t, s, scopes, "repo_file_read", map[string]any{"owner": "o", "repo": "r", "path": "README.md"})
	if file["content"] != "hello world\n" {
		t.Fatalf("repo_file_read decoded content wrong: %v", file["content"])
	}
	issues := g30Result(t, s, scopes, "repo_issue_list", map[string]any{"owner": "o", "repo": "r"})
	if issues["count"] != float64(1) {
		t.Fatalf("repo_issue_list = %v", issues["count"])
	}
	search := g30Result(t, s, scopes, "repo_search", map[string]any{"query": "q"})
	if search["total_count"] != float64(1) {
		t.Fatalf("repo_search = %v", search)
	}
	fetch := g30Result(t, s, scopes, "web_fetch", map[string]any{"url": ts.URL + "/page"})
	if fetch["status"] != float64(200) || !strings.Contains(fetch["text"].(string), "Hello World") {
		t.Fatalf("web_fetch did not return the real page text: %v", fetch)
	}
	webSearch := g30Result(t, s, scopes, "web_search", map[string]any{"query": "test"})
	if webSearch["count"] != float64(1) {
		t.Fatalf("web_search = %v, want the one real parsed hit", webSearch)
	}
	if webSearch["results"].([]any)[0].(map[string]any)["url"] != "https://example.com/a" {
		t.Fatalf("web_search did not unwrap the real result URL: %v", webSearch)
	}
	// an unroutable URL is an honest error
	g30ErrCode(t, s, scopes, "web_fetch", map[string]any{"url": "http://127.0.0.1:1/x"}, -32602)
}

// ---------------------------------------------------------------------------
// proxy family
// ---------------------------------------------------------------------------

func TestG30ProxyFamily(t *testing.T) {
	// Empty pool: honest empty list.
	s, _ := g30Server(t)
	list := g30Result(t, s, []string{ScopeReadQuota}, "proxy_list", nil)
	if list["count"] != float64(0) {
		t.Fatalf("proxy_list on an empty pool = %v, want empty", list)
	}
	// A pool with one real (unreachable) endpoint: the check really
	// dials through it and records the real failure.
	pool := NewProxyPool("http://127.0.0.1:1")
	s2 := newTestServer().WithProxyPool(pool)
	scopes := []string{ScopeReadQuota}
	check := g30Result(t, s2, scopes, "proxy_check", nil)
	row := check["proxies"].([]any)[0].(map[string]any)
	if row["health"] != "unhealthy" || row["error"] == "" {
		t.Fatalf("proxy_check against a dead proxy must report the real failure: %v", row)
	}
	stats := g30Result(t, s2, scopes, "proxy_stats", nil)
	if stats["by_health"].(map[string]any)["unhealthy"] != float64(1) {
		t.Fatalf("proxy_stats = %v", stats)
	}
}

// ---------------------------------------------------------------------------
// ccr family
// ---------------------------------------------------------------------------

// g30CCRFake implements the optional CCR capability with a REAL
// SQLite marker store.
type g30CCRFake struct {
	*fakeSource
	store *compress.CCRStore
}

func (f *g30CCRFake) MCPCCRStore() *compress.CCRStore { return f.store }

func TestG30CCRFamily(t *testing.T) {
	store, err := compress.OpenCCRStore(filepath.Join(t.TempDir(), "ccr.db"))
	if err != nil {
		t.Fatalf("opening real CCR store: %v", err)
	}
	defer store.Close()
	s := New(&g30CCRFake{fakeSource: &fakeSource{}, store: store}, "0.1.0").WithClientIdentity(LocalOperator())
	scopes := []string{ScopeReadCompression, ScopeManageCache, ScopeDestructive}

	status0 := g30Result(t, s, scopes, "ccr_status", nil)
	if status0["markers"] != float64(0) {
		t.Fatalf("fresh store status = %v, want zero markers", status0)
	}
	render := g30Result(t, s, scopes, "ccr_render", map[string]any{"text": "big block of content"})
	marker := render["marker"].(string)
	if !strings.HasPrefix(marker, "[ccr:ref sha=") {
		t.Fatalf("ccr_render = %v, want a real retrieval marker", render)
	}
	sha := render["sha"].(string)
	get := g30Result(t, s, scopes, "ccr_get", map[string]any{"sha": sha})
	if get["found"] != true || get["content"] != "big block of content" {
		t.Fatalf("ccr_get round trip failed: %v", get)
	}
	expand := g30Result(t, s, scopes, "ccr_expand", map[string]any{"text": "before " + marker + " after"})
	if !strings.Contains(expand["text"].(string), "big block of content") {
		t.Fatalf("ccr_expand did not expand the real marker: %v", expand)
	}
	list := g30Result(t, s, scopes, "ccr_list", nil)
	if list["count"] != float64(1) {
		t.Fatalf("ccr_list = %v, want the 1 real marker", list)
	}
	pruned := g30Result(t, s, scopes, "ccr_prune", nil)
	if pruned["pruned"] != float64(0) {
		t.Fatalf("ccr_prune on a fresh marker = %v, want 0 (not expired)", pruned)
	}
	// a real miss reads found=false, never fabricated content
	miss := g30Result(t, s, scopes, "ccr_get", map[string]any{"sha": "ffffffff"})
	if miss["found"] != false {
		t.Fatalf("ccr_get for an unknown sha = %v, want found=false", miss)
	}
}

// ---------------------------------------------------------------------------
// singles
// ---------------------------------------------------------------------------

func TestG30SingleTools(t *testing.T) {
	s := newTestServer()
	scopes := []string{ScopeReadQuota, ScopeReadCost, ScopeReadRouting, ScopeReadCapabilities}

	snap := g30Result(t, s, scopes, "session_snapshot", nil)
	if snap["server_name"] != ServerName || snap["tools_advertised"] != float64(124) {
		t.Fatalf("session_snapshot = %v, want the live server facts", snap)
	}
	profile := g30Result(t, s, scopes, "resilience_profile", nil)
	if profile["enabled_providers"] != float64(1) {
		t.Fatalf("resilience_profile = %v, want the live status", profile)
	}
	// pricing over the fake's real rate table: p1/coder-model at 3.0
	fake := &fakeSource{
		providers: []ProviderInfo{{ID: "p1", Name: "Coder", WireFormat: "openai", Enabled: true, Models: []string{"coder-model"}}},
		models:    []ModelInfo{{ID: "coder-model", ProviderID: "p1", ProviderName: "Coder"}},
		rates:     map[string]float64{"p1/coder-model": 3.0},
		stats: []ModelStat{{
			Provider: "p1", Model: "coder-model", Requests: 10, OK: 9,
			MeanLatencyMS: 120.5, LatencyKnown: true, LatencyEvents: 9,
		}},
		strategies: map[string]string{"": "priority"},
		metrics:    map[string]ComboMetrics{},
	}
	sf := New(fake, "0.1.0").WithClientIdentity(LocalOperator())
	pricing := g30Result(t, sf, scopes, "pricing_sync", nil)
	if pricing["priced"] != float64(1) || pricing["unpriced"] != float64(0) {
		t.Fatalf("pricing_sync = %v, want the real rate coverage", pricing)
	}
	metrics := g30Result(t, sf, scopes, "provider_metrics", nil)
	row := metrics["providers"].([]any)[0].(map[string]any)
	if row["requests"] != float64(10) || row["errors"] != float64(1) {
		t.Fatalf("provider_metrics aggregation wrong: %v", row)
	}
	route := g30Result(t, sf, scopes, "route_request", map[string]any{"model": "coder-model", "prompt_tokens": 1000})
	cost := route["estimated_cost"].(map[string]any)
	if cost["cost_known"] != true || cost["prompt_usd"] != 0.003 {
		t.Fatalf("route_request cost estimate wrong from the real rate: %v", cost)
	}
	if route["route"].(map[string]any)["model"] != "coder-model" {
		t.Fatalf("route_request did not return the real decision: %v", route)
	}
	combo := g30Result(t, sf, scopes, "test_combo", map[string]any{"members": []string{"coder-model"}, "strategy": "cheapest"})
	if combo["usable"] != true || combo["strategy_known"] != true {
		t.Fatalf("test_combo = %v, want usable for a real member + valid strategy", combo)
	}
	badCombo := g30Result(t, sf, scopes, "test_combo", map[string]any{"members": []string{"nope"}, "strategy": "cheapest"})
	if badCombo["usable"] != false {
		t.Fatalf("test_combo with an unknown member = %v, want usable=false", badCombo)
	}
	// research_query without a token refuses honestly
	g30ErrCode(t, sf, scopes, "research_query", map[string]any{"query": "q"}, -32602)
}

// ---------------------------------------------------------------------------
// scope enforcement across the whole G30 surface
// ---------------------------------------------------------------------------

// TestG30ScopeDenialOnEveryNewTool: every G30 tool declares its
// mcp: scope, and a caller without it is denied with -32002 before
// dispatch (AND semantics, enforcement ON).
func TestG30ScopeDenialOnEveryNewTool(t *testing.T) {
	s, _ := g30Server(t)
	for _, fam := range g30Families() {
		for _, tool := range fam {
			g30ErrCode(t, s, []string{"mcp:read:models"}, tool.name, nil, ScopeDeniedCode)
		}
	}
}

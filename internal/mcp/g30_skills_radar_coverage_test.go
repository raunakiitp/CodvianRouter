// G30 coverage guards for the agent-skills, skills, radar,
// plugin write/count and pool error paths, plus the
// compression-tier read-back branches. These tests drive the
// real MCP tool-call path against real stores (a persisted
// agent-skill index on disk, a real plugin registry whose hooks
// really run, erroring pool Sources) and assert the live
// results — no fabricated snapshots.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/plugins"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// covSkillFake wires the optional agent-skill store capability
// to a real AgentSkillStore and answers SimulateRoute for the
// priced/ghost adapter models the skills_run branches need.
type covSkillFake struct {
	*fakeSource
	store *AgentSkillStore
}

func (f *covSkillFake) MCPAgentSkillStore() *AgentSkillStore { return f.store }

func (f *covSkillFake) SimulateRoute(model string, promptTokens int) (RouteSimulation, error) {
	switch model {
	case "priced-model":
		cost := 0.0125
		return RouteSimulation{
			Model: model, Strategy: "priority", CostKnown: true,
			Attempts:               []SimAttempt{{Provider: "p1", Model: model, PriceKnown: true}},
			EstimatedPromptCostUSD: &cost,
		}, nil
	case "ghost-model":
		return RouteSimulation{}, fmt.Errorf("%w: unknown model %q (no configured provider offers it)", ErrInvalidInput, model)
	}
	return f.fakeSource.SimulateRoute(model, promptTokens)
}

func covSkillServer(t *testing.T) (*Server, *AgentSkillStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mcp", "agent-skills.json")
	store := NewAgentSkillStore(path)
	fake := &covSkillFake{
		fakeSource: &fakeSource{
			providers: []ProviderInfo{{ID: "p1", Name: "Coder", WireFormat: "openai", Enabled: true, Models: []string{"coder-model"}}},
			models:    []ModelInfo{{ID: "coder-model", ProviderID: "p1", ProviderName: "Coder"}},
			rates:     map[string]float64{"p1/coder-model": 3.0},
			status:    StatusInfo{Providers: 1, EnabledProviders: 1, Models: 1, AutoRouter: true},
		},
		store: store,
	}
	return New(fake, "0.1.0").WithClientIdentity(LocalOperator()), store, path
}

func TestG30AgentSkillsFamily(t *testing.T) {
	s, store, path := covSkillServer(t)
	read := []string{ScopeReadCapabilities}
	write := []string{ScopeManageMemory}

	// A real empty index reads empty.
	sc := g30Result(t, s, read, "agent_skills_list", nil)
	if sc["count"] != float64(0) {
		t.Fatalf("agent_skills_list on an empty index = %v, want 0", sc["count"])
	}

	// Register really persists: the JSON index lands on disk.
	sc = g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name": "router-skill", "description": "routes code requests",
		"hooks": []any{"pre_request", 42, "post_response"}, "adapter_for": "coder-model",
	})
	reg, _ := sc["registered"].(map[string]any)
	if reg["name"] != "router-skill" || reg["enabled"] != true || reg["adapter_for"] != "coder-model" {
		t.Fatalf("agent_skills_register = %v", reg)
	}
	if hooks, _ := reg["hooks"].([]any); len(hooks) != 2 {
		t.Fatalf("registered hooks = %v, want the 2 string hooks (non-string element skipped)", reg["hooks"])
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "router-skill") {
		t.Fatalf("register did not persist a real index: %v (%q)", err, raw)
	}

	// A second skill without an adapter; a non-array hooks value
	// is ignored rather than crashing the handler.
	g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name": "plain-skill", "description": "no adapter", "hooks": "pre_request",
	})

	sc = g30Result(t, s, read, "agent_skills_list", nil)
	if sc["count"] != float64(2) {
		t.Fatalf("agent_skills_list = %v, want 2 real skills", sc["count"])
	}
	skills, _ := sc["skills"].([]any)
	if skills[0].(map[string]any)["name"] != "plain-skill" || skills[1].(map[string]any)["name"] != "router-skill" {
		t.Fatalf("agent_skills_list not sorted by name: %v", skills)
	}

	sc = g30Result(t, s, read, "agent_skills_get", map[string]any{"name": "router-skill"})
	sk, _ := sc["skill"].(map[string]any)
	if sk["description"] != "routes code requests" || sk["registered_at"] == "" {
		t.Fatalf("agent_skills_get = %v", sk)
	}
	g30ErrCode(t, s, read, "agent_skills_get", map[string]any{"name": "ghost"}, -32602)
	g30ErrCode(t, s, read, "agent_skills_get", nil, -32602)
	g30ErrCode(t, s, write, "agent_skills_register", nil, -32602)

	// The persisted index really reloads in a fresh store.
	reloaded := NewAgentSkillStore(path)
	if got := reloaded.List(); len(got) != 2 || got[1].Name != "router-skill" {
		t.Fatalf("reloaded store List = %v, want the 2 persisted skills", got)
	}
	if store.Get("plain-skill") == nil || store.Get("ghost") != nil {
		t.Fatal("store Get disagrees with the persisted index")
	}

	// No wired store: honest unavailability, never fabricated skills.
	bare := newTestServer()
	g30ErrCode(t, bare, read, "agent_skills_list", nil, -32602)
	nilStore := New(&covSkillFake{fakeSource: &fakeSource{}}, "0.1.0").WithClientIdentity(LocalOperator())
	g30ErrCode(t, nilStore, read, "agent_skills_list", nil, -32602)
}

func TestG30SkillsFamilyRunExecutes(t *testing.T) {
	s, store, _ := covSkillServer(t)
	read := []string{ScopeReadCapabilities}
	write := []string{ScopeManageMemory}

	g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name": "coder-skill", "description": "adapter skill", "adapter_for": "coder-model",
	})
	g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name": "priced-skill", "description": "priced adapter", "adapter_for": "priced-model",
	})
	g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name": "ghost-skill", "description": "adapter with no route", "adapter_for": "ghost-model",
	})
	g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name": "bare-skill", "description": "no adapter target",
	})

	sc := g30Result(t, s, read, "skills_list", nil)
	if sc["count"] != float64(4) {
		t.Fatalf("skills_list = %v, want the 4 registered skills", sc["count"])
	}
	sc = g30Result(t, s, read, "skills_get", map[string]any{"name": "coder-skill"})
	if sc["skill"].(map[string]any)["adapter_for"] != "coder-model" {
		t.Fatalf("skills_get = %v", sc)
	}
	g30ErrCode(t, s, read, "skills_get", map[string]any{"name": "ghost"}, -32602)
	g30ErrCode(t, s, read, "skills_get", nil, -32602)

	// skills_run really executes: the execution is recorded in
	// the persisted index and the adapter route is simulated.
	sc = g30Result(t, s, read, "skills_run", map[string]any{"name": "coder-skill"})
	if sc["executed"] != true || sc["execution_count"] != float64(1) || sc["executed_at"] == "" || sc["quota_consumed"] != false {
		t.Fatalf("skills_run coder-skill = %v", sc)
	}
	route, _ := sc["route"].(map[string]any)
	if route["model"] != "coder-model" || route["attempts"] != float64(1) {
		t.Fatalf("skills_run route = %v, want the simulated coder-model route", route)
	}
	if got := store.Get("coder-skill"); got == nil || got.ExecutionCount != 1 {
		t.Fatalf("store after run = %+v, want execution_count 1 persisted", got)
	}
	sc = g30Result(t, s, read, "skills_run", map[string]any{"name": "coder-skill"})
	if sc["execution_count"] != float64(2) {
		t.Fatalf("second skills_run = %v, want execution_count 2", sc["execution_count"])
	}

	// A priced route carries its estimated cost.
	sc = g30Result(t, s, read, "skills_run", map[string]any{"name": "priced-skill"})
	route, _ = sc["route"].(map[string]any)
	if route["estimated_prompt_cost_usd"] != 0.0125 || route["cost_known"] != true {
		t.Fatalf("skills_run priced route = %v, want the estimated cost", route)
	}

	// An adapter target with no route reports route_error and
	// still records the execution.
	sc = g30Result(t, s, read, "skills_run", map[string]any{"name": "ghost-skill"})
	if sc["executed"] != true || sc["route_error"] == "" || sc["route_error"] == nil {
		t.Fatalf("skills_run ghost-skill = %v, want executed with route_error", sc)
	}

	// No adapter target: execution recorded, no route block.
	sc = g30Result(t, s, read, "skills_run", map[string]any{"name": "bare-skill"})
	if sc["executed"] != true {
		t.Fatalf("skills_run bare-skill = %v", sc)
	}
	if _, ok := sc["route"]; ok {
		t.Fatalf("skills_run bare-skill invented a route: %v", sc)
	}

	// Disabled and unknown skills refuse; a missing name refuses.
	if err := store.SetEnabled("bare-skill", false); err != nil {
		t.Fatal(err)
	}
	g30ErrCode(t, s, read, "skills_run", map[string]any{"name": "bare-skill"}, -32602)
	g30ErrCode(t, s, read, "skills_run", map[string]any{"name": "ghost"}, -32602)
	g30ErrCode(t, s, read, "skills_run", nil, -32602)

	// No wired store: the family says so.
	bare := newTestServer()
	g30ErrCode(t, bare, read, "skills_list", nil, -32602)
	nilStore := New(&covSkillFake{fakeSource: &fakeSource{}}, "0.1.0").WithClientIdentity(LocalOperator())
	g30ErrCode(t, nilStore, read, "skills_list", nil, -32602)
}

func TestAgentSkillStorePersistenceAndErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "agent-skills.json")
	store := NewAgentSkillStore(path)

	if _, err := store.Register("", "nameless", nil, ""); err == nil {
		t.Fatal("Register with an empty name must fail")
	}
	if _, err := store.Register("alpha", "first", []string{"pre_request"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register("beta", "second", nil, "p1"); err != nil {
		t.Fatal(err)
	}
	// Re-registering replaces in place (loadLocked early-return
	// once the index is in memory).
	if _, err := store.Register("alpha", "first v2", nil, ""); err != nil {
		t.Fatal(err)
	}
	if got := store.Get("alpha"); got == nil || got.Description != "first v2" || !got.Enabled {
		t.Fatalf("Get(alpha) = %+v", got)
	}
	if err := store.SetEnabled("alpha", false); err != nil {
		t.Fatal(err)
	}
	if got := store.Get("alpha"); got.Enabled {
		t.Fatal("SetEnabled(false) did not flip the flag")
	}
	if err := store.SetEnabled("ghost", true); err == nil {
		t.Fatal("SetEnabled on an unknown skill must fail")
	}
	ex, err := store.Execute("beta")
	if err != nil || ex.ExecutionCount != 1 || ex.ExecutedAt == "" {
		t.Fatalf("Execute(beta) = %+v, %v", ex, err)
	}
	if _, err := store.Execute("ghost"); err == nil {
		t.Fatal("Execute on an unknown skill must fail")
	}
	if err := store.Remove("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove("alpha"); err == nil {
		t.Fatal("Remove of an already-removed skill must fail")
	}
	if got := store.List(); len(got) != 1 || got[0].Name != "beta" || got[0].ExecutionCount != 1 {
		t.Fatalf("List after mutations = %+v, want only beta with its execution", got)
	}

	// A store with no path is in-memory only and still works.
	mem := NewAgentSkillStore("")
	if _, err := mem.Register("mem-skill", "in memory", nil, ""); err != nil {
		t.Fatal(err)
	}
	if got := mem.List(); len(got) != 1 {
		t.Fatalf("in-memory store List = %v", got)
	}

	// A corrupt index file is an error, never silently empty.
	corruptPath := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	corrupt := NewAgentSkillStore(corruptPath)
	if got := corrupt.List(); got != nil {
		t.Fatalf("corrupt store List = %v, want nil on load error", got)
	}
	if got := corrupt.Get("alpha"); got != nil {
		t.Fatalf("corrupt store Get = %v, want nil", got)
	}
	if _, err := corrupt.Register("x", "y", nil, ""); err == nil {
		t.Fatal("Register over a corrupt index must fail")
	}
	if err := corrupt.SetEnabled("x", true); err == nil {
		t.Fatal("SetEnabled over a corrupt index must fail")
	}
	if err := corrupt.Remove("x"); err == nil {
		t.Fatal("Remove over a corrupt index must fail")
	}
	if _, err := corrupt.Execute("x"); err == nil {
		t.Fatal("Execute over a corrupt index must fail")
	}

	// A store path under a regular file cannot be read: the
	// load error is surfaced, not masked as an empty store.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocked := NewAgentSkillStore(filepath.Join(blocker, "agent-skills.json"))
	if _, err := blocked.Register("x", "y", nil, ""); err == nil {
		t.Fatal("Register with an unreadable store path must fail")
	}
}

// covRadarFake overrides DBHealth so the radar alert branches
// see an unhealthy file.
type covRadarFake struct {
	*fakeSource
	db DBHealth
}

func (f *covRadarFake) DBHealth() DBHealth { return f.db }

func TestG30RadarFamily(t *testing.T) {
	scopes := []string{ScopeReadQuota}
	fake := &covRadarFake{
		fakeSource: &fakeSource{
			providers: []ProviderInfo{
				{ID: "p1", Name: "Coder", Enabled: true, Models: []string{"coder-model"}},
				{ID: "p2", Name: "Empty", Enabled: true, Models: nil},
				{ID: "p3", Name: "Off", Enabled: false, Models: nil},
			},
			status: StatusInfo{Providers: 3, EnabledProviders: 2, Models: 1, AutoRouter: true, UptimeSeconds: 42},
			cache:  map[string]map[string]string{"t1": {"k": "v"}},
		},
		db: DBHealth{
			Healthy: false,
			Files: []DBFileHealth{
				{Name: "ledger.db", Exists: true, SizeBytes: 10},
				{Name: "broken.db", Exists: true, Error: "disk I/O error"},
			},
		},
	}
	s := New(fake, "0.1.0").WithClientIdentity(LocalOperator())

	sc := g30Result(t, s, scopes, "radar_status", nil)
	if sc["providers"] != float64(3) || sc["enabled_providers"] != float64(2) || sc["db_healthy"] != false || sc["uptime_seconds"] != float64(42) {
		t.Fatalf("radar_status = %v, want the live fake state", sc)
	}
	if sc["radar_at"] == nil || sc["cache"] == nil {
		t.Fatalf("radar_status missing cache/radar_at: %v", sc)
	}

	sc = g30Result(t, s, scopes, "radar_metrics", nil)
	if sc["models"] != float64(1) || sc["auto_router"] != true {
		t.Fatalf("radar_metrics = %v", sc)
	}
	exact, _ := sc["cache_exact"].(map[string]any)
	if exact["entries"] != float64(1) {
		t.Fatalf("radar_metrics cache_exact = %v, want the 1 real cached entry", exact)
	}

	sc = g30Result(t, s, scopes, "radar_alerts", nil)
	if sc["count"] != float64(2) {
		t.Fatalf("radar_alerts = %v, want provider_no_models + db_unhealthy", sc)
	}
	kinds := map[string]bool{}
	for _, a := range sc["alerts"].([]any) {
		kinds[a.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["provider_no_models"] || !kinds["db_unhealthy"] {
		t.Fatalf("radar_alerts kinds = %v", kinds)
	}

	// Healthy state: an honest empty alert list.
	healthy := New(&fakeSource{
		providers: []ProviderInfo{{ID: "p1", Name: "Coder", Enabled: true, Models: []string{"coder-model"}}},
		status:    StatusInfo{Providers: 1, EnabledProviders: 1, Models: 1},
	}, "0.1.0").WithClientIdentity(LocalOperator())
	sc = g30Result(t, healthy, scopes, "radar_alerts", nil)
	if sc["count"] != float64(0) {
		t.Fatalf("radar_alerts on a healthy router = %v, want 0", sc)
	}
	sc = g30Result(t, healthy, scopes, "radar_status", nil)
	if sc["db_healthy"] != true {
		t.Fatalf("radar_status on a healthy router = %v", sc)
	}
}

// --- plugin write/count coverage -------------------------------------------

type covOKPlugin struct{ events []plugins.ResponseEvent }

func (p *covOKPlugin) Name() string        { return "cov-ok" }
func (p *covOKPlugin) Description() string { return "coverage ok plugin" }
func (p *covOKPlugin) Hooks() []plugins.HookKind {
	return []plugins.HookKind{plugins.HookPreRequest, plugins.HookPostResponse}
}
func (p *covOKPlugin) PreRequest(ctx context.Context, req *plugins.Request) (bool, string, error) {
	return false, "", nil
}
func (p *covOKPlugin) PostResponse(ctx context.Context, req *plugins.Request, resp *provider.ChatResponse) error {
	p.events = append(p.events, plugins.ResponseEvent{
		Time: time.Now().UTC(), Model: resp.Model, FinishReason: resp.FinishReason,
		ContentChars: len(resp.Content), PromptTokens: 3, CompletionTokens: 2,
	})
	return nil
}
func (p *covOKPlugin) RecentResponses() []plugins.ResponseEvent { return p.events }

type covErrPlugin struct{}

func (p *covErrPlugin) Name() string        { return "cov-err" }
func (p *covErrPlugin) Description() string { return "coverage error plugin" }
func (p *covErrPlugin) Hooks() []plugins.HookKind {
	return []plugins.HookKind{plugins.HookPreRequest}
}
func (p *covErrPlugin) PreRequest(ctx context.Context, req *plugins.Request) (bool, string, error) {
	return false, "", errors.New("cov-err hook failure")
}

type covPanicPlugin struct{}

func (p *covPanicPlugin) Name() string        { return "cov-panic" }
func (p *covPanicPlugin) Description() string { return "coverage panic plugin" }
func (p *covPanicPlugin) Hooks() []plugins.HookKind {
	return []plugins.HookKind{plugins.HookPreRequest}
}
func (p *covPanicPlugin) PreRequest(ctx context.Context, req *plugins.Request) (bool, string, error) {
	panic("cov-panic hook panic")
}

type covAdapterPlugin struct{}

func (p *covAdapterPlugin) Name() string        { return "cov-adapter" }
func (p *covAdapterPlugin) Description() string { return "coverage adapter plugin" }
func (p *covAdapterPlugin) Hooks() []plugins.HookKind {
	return []plugins.HookKind{plugins.HookProviderAdapter}
}
func (p *covAdapterPlugin) ProviderID() string { return "p1" }
func (p *covAdapterPlugin) AdaptHTTPRequest(ctx context.Context, req *http.Request) (*http.Request, error) {
	return req, nil
}

// covPluginFake exposes the real registry through both the stats
// and write capabilities; enableErr forces the write-error path.
type covPluginFake struct {
	*fakeSource
	reg       *plugins.Registry
	enableErr error
}

func (f *covPluginFake) MCPPluginStats() []plugins.PluginStats { return f.reg.Snapshot() }
func (f *covPluginFake) PluginEnable(name string) error {
	if f.enableErr != nil {
		return f.enableErr
	}
	return f.reg.Enable(name)
}
func (f *covPluginFake) PluginDisable(name string) error { return f.reg.Disable(name) }

// covPluginStatsOnly has the stats capability but no write seam.
type covPluginStatsOnly struct {
	*fakeSource
	reg *plugins.Registry
}

func (f *covPluginStatsOnly) MCPPluginStats() []plugins.PluginStats { return f.reg.Snapshot() }

func TestG30PluginCountsWritesAndErrors(t *testing.T) {
	reg := plugins.New()
	okPlug := &covOKPlugin{}
	for _, regd := range []struct {
		p       plugins.Plugin
		builtin bool
	}{
		{okPlug, true}, {&covErrPlugin{}, false}, {&covPanicPlugin{}, false}, {&covAdapterPlugin{}, false},
	} {
		if err := reg.Register(regd.p, regd.builtin); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	req := &plugins.Request{Chat: &provider.ChatRequest{Model: "coder-model"}, Headers: map[string]string{}}
	// First pass: cov-ok allows, cov-err fails closed.
	if out := reg.PreRequest(ctx, req); out.Err == nil {
		t.Fatalf("PreRequest with cov-err enabled = %+v, want its error", out)
	}
	// With cov-err disabled the chain reaches cov-panic, whose
	// panic is recovered and counted by the registry.
	if err := reg.Disable("cov-err"); err != nil {
		t.Fatal(err)
	}
	if out := reg.PreRequest(ctx, req); out.Panic == nil {
		t.Fatalf("PreRequest with cov-panic = %+v, want the recovered panic", out)
	}
	if err := reg.Enable("cov-err"); err != nil {
		t.Fatal(err)
	}
	if fails := reg.PostResponse(ctx, req, &provider.ChatResponse{Content: "hello", Model: "coder-model", FinishReason: "stop"}); len(fails) != 0 {
		t.Fatalf("PostResponse failures = %v", fails)
	}

	fake := &covPluginFake{fakeSource: &fakeSource{}, reg: reg}
	s := New(fake, "0.1.0").WithClientIdentity(LocalOperator())
	read := []string{ScopeReadCapabilities}
	ops := []string{ScopeManageOps}

	sc := g30Result(t, s, read, "plugin_hook_counts", nil)
	if sc["count"] != float64(4) {
		t.Fatalf("plugin_hook_counts = %v, want 4 plugins", sc)
	}
	byName := map[string]map[string]any{}
	for _, row := range sc["plugins"].([]any) {
		r := row.(map[string]any)
		byName[r["plugin"].(string)] = r
	}
	if byName["cov-ok"]["calls"] != float64(3) || byName["cov-ok"]["errors"] != float64(0) {
		t.Fatalf("cov-ok counts = %v, want 3 calls (2 pre + 1 post) / 0 errors", byName["cov-ok"])
	}
	if byName["cov-err"]["calls"] != float64(1) || byName["cov-err"]["errors"] != float64(1) {
		t.Fatalf("cov-err counts = %v, want 1 call / 1 error", byName["cov-err"])
	}
	if byName["cov-panic"]["calls"] != float64(1) || byName["cov-panic"]["panics"] != float64(1) {
		t.Fatalf("cov-panic counts = %v, want 1 call / 1 panic", byName["cov-panic"])
	}

	sc = g30Result(t, s, read, "plugin_health", nil)
	health := map[string]string{}
	for _, row := range sc["plugins"].([]any) {
		r := row.(map[string]any)
		health[r["plugin"].(string)] = r["health"].(string)
	}
	if health["cov-ok"] != "healthy" || health["cov-err"] != "degraded" || health["cov-panic"] != "degraded" || health["cov-adapter"] != "unknown" {
		t.Fatalf("plugin_health = %v", health)
	}

	sc = g30Result(t, s, read, "plugin_errors", nil)
	if sc["count"] != float64(2) {
		t.Fatalf("plugin_errors = %v, want cov-err + cov-panic", sc)
	}

	sc = g30Result(t, s, read, "plugin_recent", nil)
	if sc["count"] != float64(1) {
		t.Fatalf("plugin_recent = %v, want the 1 real response event", sc)
	}
	ev := sc["events"].([]any)[0].(map[string]any)
	if ev["plugin"] != "cov-ok" || ev["model"] != "coder-model" || ev["content_chars"] != float64(5) {
		t.Fatalf("plugin_recent event = %v", ev)
	}

	sc = g30Result(t, s, read, "plugin_adapters", nil)
	if sc["count"] != float64(1) || sc["adapters"].([]any)[0].(map[string]any)["provider_id"] != "p1" {
		t.Fatalf("plugin_adapters = %v, want cov-adapter for p1", sc)
	}

	sc = g30Result(t, s, read, "plugin_summary", nil)
	if sc["plugins"] != float64(4) || sc["builtins"] != float64(1) || sc["hook_calls"] != float64(5) || sc["hook_errors"] != float64(1) {
		t.Fatalf("plugin_summary = %v, want 4 plugins / 1 builtin / 5 calls / 1 error", sc)
	}

	// Writes really flip the live registry.
	sc = g30Result(t, s, ops, "plugin_disable", map[string]any{"name": "cov-ok"})
	if sc["enabled"] != false {
		t.Fatalf("plugin_disable = %v", sc)
	}
	if en, found := reg.Enabled("cov-ok"); !found || en {
		t.Fatalf("registry Enabled(cov-ok) = %v,%v after MCP disable", en, found)
	}
	sc = g30Result(t, s, ops, "plugin_enable", map[string]any{"name": "cov-ok"})
	if sc["enabled"] != true {
		t.Fatalf("plugin_enable = %v", sc)
	}
	if en, _ := reg.Enabled("cov-ok"); !en {
		t.Fatal("registry still disabled after MCP enable")
	}
	g30ErrCode(t, s, ops, "plugin_enable", map[string]any{"name": "ghost"}, -32602)
	g30ErrCode(t, s, ops, "plugin_disable", map[string]any{"name": "ghost"}, -32602)
	g30ErrCode(t, s, ops, "plugin_enable", nil, -32602)
	g30ErrCode(t, s, read, "plugin_get", nil, -32602)

	// A write seam that errors surfaces its error.
	fake.enableErr = errors.New("registry write refused (test)")
	g30ErrCode(t, s, ops, "plugin_enable", map[string]any{"name": "cov-ok"}, -32602)
	fake.enableErr = nil

	// Stats without a write seam: reads work, writes refuse.
	statsOnly := New(&covPluginStatsOnly{fakeSource: &fakeSource{}, reg: reg}, "0.1.0").WithClientIdentity(LocalOperator())
	g30ErrCode(t, statsOnly, ops, "plugin_enable", map[string]any{"name": "cov-ok"}, -32602)
	g30ErrCode(t, statsOnly, ops, "plugin_disable", map[string]any{"name": "cov-ok"}, -32602)

	// No registry at all: every plugin tool refuses honestly.
	bare := newTestServer()
	for _, tool := range []string{"plugin_list", "plugin_hook_counts", "plugin_recent", "plugin_health", "plugin_errors", "plugin_adapters", "plugin_summary"} {
		g30ErrCode(t, bare, read, tool, nil, -32602)
	}
	g30ErrCode(t, bare, read, "plugin_get", map[string]any{"name": "cov-ok"}, -32602)
	g30ErrCode(t, bare, ops, "plugin_enable", map[string]any{"name": "cov-ok"}, -32602)
	g30ErrCode(t, bare, ops, "plugin_disable", map[string]any{"name": "cov-ok"}, -32602)
}

// --- pool error/empty coverage ----------------------------------------------

// covPoolErrFake fails every pool read the way a down ledger does.
type covPoolErrFake struct{ *fakeSource }

var errCovPool = errors.New("quota-pool ledger unavailable (test)")

func (f *covPoolErrFake) MCPQuotaPools(ctx context.Context) ([]ledger.QuotaPool, error) {
	return nil, errCovPool
}
func (f *covPoolErrFake) MCPQuotaPool(ctx context.Context, id string) (*ledger.QuotaPool, error) {
	return nil, errCovPool
}
func (f *covPoolErrFake) MCPPoolKeyUsage(ctx context.Context, keyID string) ([]PoolUsageRow, error) {
	return nil, errCovPool
}
func (f *covPoolErrFake) MCPPoolSaturation(ctx context.Context, poolID string) (map[string]float64, error) {
	return nil, errCovPool
}
func (f *covPoolErrFake) MCPQuotaSchedules(ctx context.Context, poolID string) ([]ledger.QuotaSchedule, error) {
	return nil, errCovPool
}
func (f *covPoolErrFake) MCPScheduleVerdict(ctx context.Context, poolID string) (*ledger.ScheduleVerdict, error) {
	return nil, errCovPool
}

// covPoolNilFake returns nil slices/maps with no error, the
// empty-ledger shape the handlers must normalise.
type covPoolNilFake struct{ *fakeSource }

func (f *covPoolNilFake) MCPQuotaPools(ctx context.Context) ([]ledger.QuotaPool, error) {
	return nil, nil
}
func (f *covPoolNilFake) MCPQuotaPool(ctx context.Context, id string) (*ledger.QuotaPool, error) {
	return nil, nil
}
func (f *covPoolNilFake) MCPPoolKeyUsage(ctx context.Context, keyID string) ([]PoolUsageRow, error) {
	return nil, nil
}
func (f *covPoolNilFake) MCPPoolSaturation(ctx context.Context, poolID string) (map[string]float64, error) {
	return nil, nil
}
func (f *covPoolNilFake) MCPQuotaSchedules(ctx context.Context, poolID string) ([]ledger.QuotaSchedule, error) {
	return nil, nil
}
func (f *covPoolNilFake) MCPScheduleVerdict(ctx context.Context, poolID string) (*ledger.ScheduleVerdict, error) {
	return &ledger.ScheduleVerdict{}, nil
}

func TestG30PoolToolErrorAndEmptyBranches(t *testing.T) {
	scopes := []string{ScopeReadQuota}

	errSrv := New(&covPoolErrFake{fakeSource: &fakeSource{}}, "0.1.0").WithClientIdentity(LocalOperator())
	g30ErrCode(t, errSrv, scopes, "pool_list", nil, -32602)
	g30ErrCode(t, errSrv, scopes, "pool_get", map[string]any{"id": "p1"}, -32602)
	g30ErrCode(t, errSrv, scopes, "pool_key_usage", map[string]any{"key_id": "k1"}, -32602)
	g30ErrCode(t, errSrv, scopes, "pool_saturation", map[string]any{"pool_id": "p1"}, -32602)
	g30ErrCode(t, errSrv, scopes, "schedule_list", map[string]any{"pool_id": "p1"}, -32602)
	g30ErrCode(t, errSrv, scopes, "schedule_verdict", map[string]any{"pool_id": "p1"}, -32602)
	// Missing required arguments refuse before the Source is hit.
	g30ErrCode(t, errSrv, scopes, "pool_get", nil, -32602)
	g30ErrCode(t, errSrv, scopes, "pool_key_usage", nil, -32602)
	g30ErrCode(t, errSrv, scopes, "pool_saturation", nil, -32602)
	g30ErrCode(t, errSrv, scopes, "schedule_verdict", nil, -32602)

	nilSrv := New(&covPoolNilFake{fakeSource: &fakeSource{}}, "0.1.0").WithClientIdentity(LocalOperator())
	sc := g30Result(t, nilSrv, scopes, "pool_list", nil)
	if sc["count"] != float64(0) {
		t.Fatalf("pool_list on an empty ledger = %v, want 0", sc)
	}
	sc = g30Result(t, nilSrv, scopes, "pool_key_usage", map[string]any{"key_id": "k1"})
	if sc["count"] != float64(0) {
		t.Fatalf("pool_key_usage empty = %v", sc)
	}
	sc = g30Result(t, nilSrv, scopes, "pool_saturation", map[string]any{"pool_id": "p1"})
	if sat, _ := sc["saturation"].(map[string]any); len(sat) != 0 {
		t.Fatalf("pool_saturation empty = %v", sc)
	}
	sc = g30Result(t, nilSrv, scopes, "schedule_list", nil)
	if sc["count"] != float64(0) {
		t.Fatalf("schedule_list empty = %v", sc)
	}
	sc = g30Result(t, nilSrv, scopes, "schedule_verdict", map[string]any{"pool_id": "p1"})
	if sc["pool_id"] != "p1" {
		t.Fatalf("schedule_verdict = %v", sc)
	}

	// No pool capability: the family refuses honestly.
	bare := newTestServer()
	g30ErrCode(t, bare, scopes, "pool_list", nil, -32602)
	g30ErrCode(t, bare, scopes, "pool_get", map[string]any{"id": "p1"}, -32602)
	g30ErrCode(t, bare, scopes, "pool_key_usage", map[string]any{"key_id": "k1"}, -32602)
	g30ErrCode(t, bare, scopes, "pool_saturation", map[string]any{"pool_id": "p1"}, -32602)
	g30ErrCode(t, bare, scopes, "schedule_list", nil, -32602)
	g30ErrCode(t, bare, scopes, "schedule_verdict", map[string]any{"pool_id": "p1"}, -32602)
}

// --- compression-tier read-back coverage ------------------------------------

// covTierGetterOnly implements only the refine-client getter, so
// compressionTierState takes its fallback branch.
type covTierGetterOnly struct {
	*fakeSource
	tier *compress.TierClient
}

func (f *covTierGetterOnly) CompressionTier() *compress.TierClient { return f.tier }

// covTierSetterErr implements the setter with a failing write.
type covTierSetterErr struct{ *fakeSource }

func (f *covTierSetterErr) SetCompressionTier(tier string) error {
	return errors.New("tier write refused (test)")
}

func TestCompressionTierReadBackBranches(t *testing.T) {
	read := []string{ScopeReadCompression}
	manage := []string{ScopeManageCompression}

	if isValidCompressionTier("") || isValidCompressionTier("  ") {
		t.Fatal("empty tier name must be invalid")
	}
	if isValidCompressionTier("banana") {
		t.Fatal("unknown tier name must be invalid")
	}
	if !isValidCompressionTier("lossless") || !isValidCompressionTier("standard") {
		t.Fatal("lossless and engine modes must be valid tiers")
	}

	// Configure without a tier argument refuses.
	ts := &tierSource{fakeSource: &fakeSource{}}
	s := New(ts, "0.1.0").WithClientIdentity(LocalOperator())
	g30ErrCode(t, s, manage, "compression_configure", nil, -32602)

	// Lossless read-back marks the built-in lossless row instead
	// of appending a duplicate.
	g30Result(t, s, manage, "compression_configure", map[string]any{"tier": "lossless"})
	sc := g30Result(t, s, read, "compression_tiers", nil)
	tiers, _ := sc["tiers"].([]any)
	if len(tiers) != 2 {
		t.Fatalf("compression_tiers with lossless configured = %d tiers, want 2", len(tiers))
	}
	first, _ := tiers[0].(map[string]any)
	if first["name"] != "lossless" || first["configured"] != true {
		t.Fatalf("lossless read-back row = %v, want configured lossless", first)
	}
	if desc, _ := first["description"].(string); !strings.Contains(desc, "lossless steps by default") {
		t.Fatalf("lossless description = %q", desc)
	}

	// Off read-back carries the cleared-default description.
	g30Result(t, s, manage, "compression_configure", map[string]any{"tier": "off"})
	sc = g30Result(t, s, read, "compression_tiers", nil)
	tiers, _ = sc["tiers"].([]any)
	if len(tiers) != 3 {
		t.Fatalf("compression_tiers with off configured = %d tiers, want 3", len(tiers))
	}
	if desc, _ := tiers[2].(map[string]any)["description"].(string); !strings.Contains(desc, "Operator default cleared") {
		t.Fatalf("off description = %q", desc)
	}

	// Ultra with a configured endpoint arms the refine tier and
	// the read-back says so; ultra without one is heuristic-only.
	ts2 := &tierSource{fakeSource: &fakeSource{}, slmURL: "http://127.0.0.1:9"}
	s2 := New(ts2, "0.1.0").WithClientIdentity(LocalOperator())
	g30Result(t, s2, manage, "compression_configure", map[string]any{"tier": "ultra"})
	sc = g30Result(t, s2, read, "compression_tiers", nil)
	tiers, _ = sc["tiers"].([]any)
	if desc, _ := tiers[2].(map[string]any)["description"].(string); !strings.Contains(desc, "refine tier is armed") {
		t.Fatalf("ultra armed description = %q", desc)
	}
	ts3 := &tierSource{fakeSource: &fakeSource{}}
	s3 := New(ts3, "0.1.0").WithClientIdentity(LocalOperator())
	g30Result(t, s3, manage, "compression_configure", map[string]any{"tier": "ultra"})
	sc = g30Result(t, s3, read, "compression_tiers", nil)
	tiers, _ = sc["tiers"].([]any)
	if desc, _ := tiers[2].(map[string]any)["description"].(string); !strings.Contains(desc, "heuristic-only") {
		t.Fatalf("ultra unarmed description = %q", desc)
	}

	// Getter-only Source: the fallback state reports refine
	// activity from the client alone, with no tier name.
	active := compress.NewTierClient(compress.TierConfig{SLMURL: "http://127.0.0.1:9"})
	s4 := New(&covTierGetterOnly{fakeSource: &fakeSource{}, tier: active}, "0.1.0").WithClientIdentity(LocalOperator())
	sc = g30Result(t, s4, read, "compression_status", nil)
	ot, _ := sc["operator_tier"].(map[string]any)
	if ot["tier_name"] != "" || ot["refine_active"] != true {
		t.Fatalf("getter-only operator_tier = %v, want unnamed + refine active", ot)
	}
	s5 := New(&covTierGetterOnly{fakeSource: &fakeSource{}}, "0.1.0").WithClientIdentity(LocalOperator())
	sc = g30Result(t, s5, read, "compression_status", nil)
	ot, _ = sc["operator_tier"].(map[string]any)
	if ot["refine_active"] != false {
		t.Fatalf("nil-tier operator_tier = %v, want refine inactive", ot)
	}

	// A failing setter surfaces its error; a Source with no
	// setter refuses as unavailable in this process.
	s6 := New(&covTierSetterErr{fakeSource: &fakeSource{}}, "0.1.0").WithClientIdentity(LocalOperator())
	g30ErrCode(t, s6, manage, "compression_configure", map[string]any{"tier": "standard"}, -32602)
	bare := newTestServer()
	g30ErrCode(t, bare, manage, "compression_configure", map[string]any{"tier": "standard"}, -32602)
}

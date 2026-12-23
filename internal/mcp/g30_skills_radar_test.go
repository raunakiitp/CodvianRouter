// G30 skills/agent-skills/radar family tests: the three families
// added with the g19/b9 intake had no dedicated family test, so
// their handlers ran only through other packages' fixtures. These
// tests drive them against a REAL persisted AgentSkillStore in a
// temp dir (register writes the JSON index to disk; a fresh store
// over the same path reads it back) and the fake Source's live
// status/DB/cache answers for radar. Test names carry a G19
// suffix so they cannot collide with the b9 lane's coverage
// tests of the same families when both lanes merge.
package mcp

import (
	"path/filepath"
	"testing"
)

// g30SkillFake implements the optional agent-skill-store capability
// against a real persisted store.
type g30SkillFake struct {
	*fakeSource
	store *AgentSkillStore
}

func (f *g30SkillFake) MCPAgentSkillStore() *AgentSkillStore { return f.store }

func g30SkillServer(t *testing.T) (*Server, *AgentSkillStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent-skills.json")
	store := NewAgentSkillStore(path)
	fake := &fakeSource{
		providers: []ProviderInfo{
			{ID: "p1", Name: "Coder", WireFormat: "openai", Enabled: true, Models: []string{"coder-model"}},
			{ID: "p2", Name: "Chatter", WireFormat: "anthropic", Enabled: false, Models: []string{"chat-model"}},
		},
		models: []ModelInfo{
			{ID: "coder-model", ProviderID: "p1", ProviderName: "Coder"},
			{ID: "chat-model", ProviderID: "p2", ProviderName: "Chatter"},
		},
		status: StatusInfo{Version: "0.1.0", Providers: 2, EnabledProviders: 1, Models: 2, AutoRouter: true, UptimeSeconds: 42},
	}
	s := New(&g30SkillFake{fakeSource: fake, store: store}, "0.1.0").WithClientIdentity(LocalOperator())
	return s, store, path
}

func TestG30AgentSkillsFamilyG19(t *testing.T) {
	s, _, path := g30SkillServer(t)
	read := []string{ScopeReadCapabilities}
	write := []string{ScopeManageMemory}

	// A real empty index reads as empty.
	list := g30Result(t, s, read, "agent_skills_list", nil)
	if list["count"] != float64(0) {
		t.Fatalf("agent_skills_list on empty store = %v, want count 0", list)
	}
	g30ErrCode(t, s, read, "agent_skills_get", map[string]any{"name": "ghost"}, -32602)

	// Register is a real persisted mutation.
	reg := g30Result(t, s, write, "agent_skills_register", map[string]any{
		"name":        "summarise",
		"description": "Summarise a thread",
		"hooks":       []any{"pre-route"},
		"adapter_for": "coder-model",
	})
	registered, _ := reg["registered"].(map[string]any)
	if registered["name"] != "summarise" || registered["enabled"] != true || registered["adapter_for"] != "coder-model" {
		t.Fatalf("agent_skills_register = %v, want the registered skill", reg)
	}

	list = g30Result(t, s, read, "agent_skills_list", nil)
	if list["count"] != float64(1) {
		t.Fatalf("agent_skills_list after register = %v, want count 1", list)
	}
	got := g30Result(t, s, read, "agent_skills_get", map[string]any{"name": "summarise"})
	skill, _ := got["skill"].(map[string]any)
	if skill["description"] != "Summarise a thread" || skill["registered_at"] == "" {
		t.Fatalf("agent_skills_get = %v, want the full live entry", got)
	}

	// Persistence is real: a fresh store over the same path sees
	// the skill without any in-memory hand-off.
	reopened := NewAgentSkillStore(path)
	if sk := reopened.Get("summarise"); sk == nil || sk.AdapterFor != "coder-model" {
		t.Fatalf("reopened store Get = %v, want the persisted skill", sk)
	}
	if got := reopened.List(); len(got) != 1 {
		t.Fatalf("reopened store List = %v, want 1 skill", got)
	}

	// A register without a name is refused, and a read-scoped
	// caller cannot register at all.
	g30ErrCode(t, s, write, "agent_skills_register", map[string]any{}, -32602)
	g30ErrCode(t, s, read, "agent_skills_register", map[string]any{"name": "sneaky"}, ScopeDeniedCode)

	// Store-level lifecycle: disable, remove, and the honest
	// errors for absent skills.
	if err := reopened.SetEnabled("summarise", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if sk := reopened.Get("summarise"); sk == nil || sk.Enabled {
		t.Fatalf("after SetEnabled(false) Get = %v, want disabled", sk)
	}
	if err := reopened.SetEnabled("ghost", true); err == nil {
		t.Fatal("SetEnabled on absent skill must fail")
	}
	if err := reopened.Remove("summarise"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if sk := reopened.Get("summarise"); sk != nil {
		t.Fatalf("after Remove Get = %v, want nil", sk)
	}
	if err := reopened.Remove("summarise"); err == nil {
		t.Fatal("second Remove must fail")
	}
	if _, err := reopened.Register("", "nameless", nil, ""); err == nil {
		t.Fatal("Register with empty name must fail")
	}
}

func TestG30SkillsFamilyG19(t *testing.T) {
	s, store, _ := g30SkillServer(t)
	read := []string{ScopeReadCapabilities}

	if _, err := store.Register("route-check", "Check a route", []string{"pre-route"}, "coder-model"); err != nil {
		t.Fatalf("seed Register: %v", err)
	}
	if _, err := store.Register("plain", "No adapter", nil, ""); err != nil {
		t.Fatalf("seed Register: %v", err)
	}

	list := g30Result(t, s, read, "skills_list", nil)
	if list["count"] != float64(2) {
		t.Fatalf("skills_list = %v, want the 2 seeded skills", list)
	}
	got := g30Result(t, s, read, "skills_get", map[string]any{"name": "plain"})
	if skill, _ := got["skill"].(map[string]any); skill["name"] != "plain" {
		t.Fatalf("skills_get = %v, want plain", got)
	}
	g30ErrCode(t, s, read, "skills_get", map[string]any{"name": "ghost"}, -32602)

	// skills_run executes for real: the execution is recorded in
	// the persisted index, and an adapter skill carries the live
	// routing simulation from the Source.
	run := g30Result(t, s, read, "skills_run", map[string]any{"name": "route-check"})
	if run["executed"] != true || run["execution_count"] != float64(1) || run["quota_consumed"] != false {
		t.Fatalf("skills_run = %v, want executed once, no quota", run)
	}
	if route, _ := run["route"].(map[string]any); route["model"] != "coder-model" {
		t.Fatalf("skills_run route = %v, want the coder-model simulation", run["route"])
	}
	run = g30Result(t, s, read, "skills_run", map[string]any{"name": "route-check"})
	if run["execution_count"] != float64(2) {
		t.Fatalf("second skills_run = %v, want execution_count 2", run)
	}
	plain := g30Result(t, s, read, "skills_run", map[string]any{"name": "plain"})
	if plain["executed"] != true {
		t.Fatalf("skills_run plain = %v, want executed", plain)
	}
	if _, hasRoute := plain["route"]; hasRoute {
		t.Fatalf("skills_run without adapter must not invent a route: %v", plain)
	}

	// A disabled skill refuses to run; an absent one errors.
	if err := store.SetEnabled("plain", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	g30ErrCode(t, s, read, "skills_run", map[string]any{"name": "plain"}, -32602)
	g30ErrCode(t, s, read, "skills_run", map[string]any{"name": "ghost"}, -32602)
}

func TestG30RadarFamilyG19(t *testing.T) {
	s, _, _ := g30SkillServer(t)
	read := []string{ScopeReadQuota}

	status := g30Result(t, s, read, "radar_status", nil)
	if status["providers"] != float64(2) || status["enabled_providers"] != float64(1) || status["db_healthy"] != true {
		t.Fatalf("radar_status = %v, want the fake Source's live answers", status)
	}
	metrics := g30Result(t, s, read, "radar_metrics", nil)
	if metrics["models"] != float64(2) || metrics["auto_router"] != true {
		t.Fatalf("radar_metrics = %v, want models 2, auto_router true", metrics)
	}
	// The seeded state is clean (enabled provider has a model,
	// DB fixture healthy), so alerts is an honest empty.
	alerts := g30Result(t, s, read, "radar_alerts", nil)
	if alerts["count"] != float64(0) {
		t.Fatalf("radar_alerts on clean state = %v, want count 0", alerts)
	}

	// Degraded live state produces real alerts: an enabled
	// provider with no models and an unhealthy DB file.
	degraded := New(&radarDegradedFake{fakeSource: &fakeSource{
		providers: []ProviderInfo{{ID: "p-empty", Enabled: true}},
		status:    StatusInfo{Providers: 1, EnabledProviders: 1},
	}}, "0.1.0").WithClientIdentity(LocalOperator())
	alerts = g30Result(t, degraded, read, "radar_alerts", nil)
	if alerts["count"] != float64(2) {
		t.Fatalf("radar_alerts on degraded state = %v, want 2 alerts", alerts)
	}
	kinds := map[string]bool{}
	for _, a := range alerts["alerts"].([]any) {
		kinds[a.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["provider_no_models"] || !kinds["db_unhealthy"] {
		t.Fatalf("radar_alerts kinds = %v, want provider_no_models + db_unhealthy", kinds)
	}
}

// radarDegradedFake reports one unhealthy DB file.
type radarDegradedFake struct {
	*fakeSource
}

func (f *radarDegradedFake) DBHealth() DBHealth {
	return DBHealth{
		Healthy: false,
		Files:   []DBFileHealth{{Name: "ledger.db", Exists: true, Error: "database disk image is malformed"}},
	}
}

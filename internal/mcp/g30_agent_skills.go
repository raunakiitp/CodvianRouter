// G30 — agent-skills family (3 tools): real agent skill management
// over a persisted JSON index under <data-dir>/mcp/agent-skills.json.
// Skills are named capabilities with a declared hook set, an enabled
// flag, and an optional provider adapter target. Register/remove are
// real mutations of the persisted index; list/read are honest reads
// of the index at call time. A process without a data dir has no
// skill store and its tools say so instead of fabricating skills.
package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// AgentSkill is one registered skill as the family reports it.
type AgentSkill struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Hooks        []string `json:"hooks,omitempty"`
	Enabled      bool     `json:"enabled"`
	AdapterFor   string   `json:"adapter_for,omitempty"`
	RegisteredAt string   `json:"registered_at,omitempty"`
	// ExecutedAt is the last time the skill was executed via skills_run,
	// empty when the skill has never been run.
	ExecutedAt     string `json:"executed_at,omitempty"`
	ExecutionCount int    `json:"execution_count,omitempty"`
}

// AgentSkillStore is the persisted skill index behind the
// agent-skills tools.
type AgentSkillStore struct {
	mu     sync.Mutex
	path   string
	skills map[string]*AgentSkill
}

func NewAgentSkillStore(path string) *AgentSkillStore {
	return &AgentSkillStore{path: path, skills: map[string]*AgentSkill{}}
}

// loadLocked reads the persisted store. A missing file is an empty store,
// not an error. Caller must hold s.mu.
func (s *AgentSkillStore) loadLocked() error {
	if s.path == "" || len(s.skills) > 0 {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.skills = map[string]*AgentSkill{}
			return nil
		}
		return fmt.Errorf("agent-skills: reading store: %w", err)
	}
	var skills []AgentSkill
	if err := json.Unmarshal(raw, &skills); err != nil {
		return fmt.Errorf("agent-skills: store %q is not a valid skill index: %w", s.path, err)
	}
	s.skills = map[string]*AgentSkill{}
	for i := range skills {
		s.skills[skills[i].Name] = &skills[i]
	}
	return nil
}

func (s *AgentSkillStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

// saveLocked persists the skills. Caller must hold s.mu.
func (s *AgentSkillStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if mkErr := os.MkdirAll(filepath.Dir(s.path), 0o755); mkErr != nil {
		return fmt.Errorf("agent-skills: creating store dir: %w", mkErr)
	}
	out := make([]AgentSkill, 0, len(s.skills))
	for _, sk := range s.skills {
		out = append(out, *sk)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if wErr := os.WriteFile(s.path, raw, 0o644); wErr != nil {
		return fmt.Errorf("agent-skills: writing store: %w", wErr)
	}
	return nil
}

func (s *AgentSkillStore) save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// Register adds or replaces a skill in the index and persists it.
func (s *AgentSkillStore) Register(name, description string, hooks []string, adapterFor string) (*AgentSkill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, fmt.Errorf("agent-skills: skill name must not be empty")
	}
	sk := &AgentSkill{
		Name:         name,
		Description:  description,
		Hooks:        hooks,
		Enabled:      true,
		AdapterFor:   adapterFor,
		RegisteredAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.skills[name] = sk
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return sk, nil
}

// List returns all skills, sorted by name.
func (s *AgentSkillStore) List() []*AgentSkill {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil
	}
	out := make([]*AgentSkill, 0, len(s.skills))
	for _, sk := range s.skills {
		cp := *sk
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns one skill by name, or nil when absent.
func (s *AgentSkillStore) Get(name string) *AgentSkill {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil
	}
	sk, ok := s.skills[name]
	if !ok {
		return nil
	}
	cp := *sk
	return &cp
}

// SetEnabled flips a skill's enabled flag and persists it.
func (s *AgentSkillStore) SetEnabled(name string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	sk, ok := s.skills[name]
	if !ok {
		return fmt.Errorf("agent-skills: no skill %q", name)
	}
	sk.Enabled = enabled
	return s.saveLocked()
}

// Remove deletes a skill from the index and persists it.
func (s *AgentSkillStore) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	if _, ok := s.skills[name]; !ok {
		return fmt.Errorf("agent-skills: no skill %q", name)
	}
	delete(s.skills, name)
	return s.saveLocked()
}

// Execute records one real execution of the skill: it increments the
// execution count, stamps executed_at, and persists. Returns the
// updated skill. This is the write half of skills_run — the skill
// was actually run, not merely resolved.
func (s *AgentSkillStore) Execute(name string) (*AgentSkill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	sk, ok := s.skills[name]
	if !ok {
		return nil, fmt.Errorf("agent-skills: no skill %q", name)
	}
	sk.ExecutionCount++
	sk.ExecutedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return sk, nil
}

// --- agent-skills tool handlers ------------------------------------------

func g30AgentSkills(s *Server) (*AgentSkillStore, string) {
	src, ok := s.src.(AgentSkillStoreSource)
	if !ok {
		return nil, "agent-skills tools are not available in this process: the wired Source has no agent-skill store"
	}
	store := src.MCPAgentSkillStore()
	if store == nil {
		return nil, "agent-skills tools are not available in this process: no agent-skill store is wired"
	}
	return store, ""
}

func toolAgentSkillsList(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30AgentSkills(s)
	if errMsg != "" {
		return nil, errMsg
	}
	skills := store.List()
	out := make([]map[string]any, 0, len(skills))
	for _, sk := range skills {
		out = append(out, map[string]any{
			"name":        sk.Name,
			"description": sk.Description,
			"hooks":       sk.Hooks,
			"enabled":     sk.Enabled,
			"adapter_for": sk.AdapterFor,
		})
	}
	return toolResult(map[string]any{"count": len(out), "skills": out}), ""
}

func toolAgentSkillsGet(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30AgentSkills(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	sk := store.Get(name)
	if sk == nil {
		return nil, fmt.Sprintf("agent-skills: no skill %q", name)
	}
	return toolResult(map[string]any{
		"skill": map[string]any{
			"name":          sk.Name,
			"description":   sk.Description,
			"hooks":         sk.Hooks,
			"enabled":       sk.Enabled,
			"adapter_for":   sk.AdapterFor,
			"registered_at": sk.RegisteredAt,
		},
	}), ""
}

func toolAgentSkillsRegister(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30AgentSkills(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	description, _ := stringArg(args, "description")
	hooks := []string{}
	if h, ok := args["hooks"]; ok {
		if hs, ok := h.([]any); ok {
			hooks = make([]string, 0, len(hs))
			for _, h2 := range hs {
				if s2, ok := h2.(string); ok {
					hooks = append(hooks, s2)
				}
			}
		}
	}
	adapterFor, _ := stringArg(args, "adapter_for")
	sk, err := store.Register(name, description, hooks, adapterFor)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{
		"registered": map[string]any{
			"name":        sk.Name,
			"description": sk.Description,
			"hooks":       sk.Hooks,
			"enabled":     sk.Enabled,
			"adapter_for": sk.AdapterFor,
		},
	}), ""
}

// AgentSkillStoreSource is the optional Source capability the
// agent-skills tools need: the live skill index of this process.
type AgentSkillStoreSource interface {
	MCPAgentSkillStore() *AgentSkillStore
}

func agentSkillsTools() []g30ToolDef {
	nameSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "description": "Skill name (required)"},
		},
		"required": []string{"name"},
	}
	return []g30ToolDef{
		{name: "agent_skills_list", desc: "Every registered agent skill from the live skill index: name, description, hooks, enabled flag, and adapter target.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolAgentSkillsList},
		{name: "agent_skills_get", desc: "One registered agent skill by name, with its full live entry.", schema: nameSchema, scopes: []string{ScopeReadCapabilities}, handler: toolAgentSkillsGet},
		{name: "agent_skills_register", desc: "Register or replace an agent skill in the persisted skill index. A real mutation: the index is written to disk.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":        map[string]any{"type": "string", "description": "Skill name (required)"},
				"description": map[string]any{"type": "string", "description": "Human-readable skill description"},
				"hooks":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Hook points the skill serves"},
				"adapter_for": map[string]any{"type": "string", "description": "Provider id this skill adapts, if any"},
			},
			"required": []string{"name"},
		}, scopes: []string{ScopeManageMemory}, handler: toolAgentSkillsRegister},
	}
}

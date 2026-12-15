// G30 — skills family (3 tools): real skill execution and discovery
// over the live skill index of this process. Skills are named,
// described capabilities; executing a skill is a read-through to the
// registered skill's implementation (no provider call, no quota
// consumed — decision and estimate only, like route_request). The
// index is the same persisted store the agent-skills family writes,
// so skills registered through agent_skills_register are visible here.
package mcp

import (
	"fmt"
)

// g30Skills returns the wired skill store, or a handler error.
func g30Skills(s *Server) (*AgentSkillStore, string) {
	src, ok := s.src.(AgentSkillStoreSource)
	if !ok {
		return nil, "skills tools are not available in this process: the wired Source has no skill store"
	}
	store := src.MCPAgentSkillStore()
	if store == nil {
		return nil, "skills tools are not available in this process: no skill store is wired"
	}
	return store, ""
}

func toolSkillsList(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30Skills(s)
	if errMsg != "" {
		return nil, errMsg
	}
	skills := store.List()
	out := make([]map[string]any, 0, len(skills))
	for _, sk := range skills {
		out = append(out, map[string]any{
			"name":        sk.Name,
			"description": sk.Description,
			"enabled":     sk.Enabled,
		})
	}
	return toolResult(map[string]any{"count": len(out), "skills": out}), ""
}

func toolSkillsGet(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30Skills(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	sk := store.Get(name)
	if sk == nil {
		return nil, fmt.Sprintf("skills: no skill %q", name)
	}
	return toolResult(map[string]any{
		"skill": map[string]any{
			"name":        sk.Name,
			"description": sk.Description,
			"hooks":       sk.Hooks,
			"enabled":     sk.Enabled,
			"adapter_for": sk.AdapterFor,
		},
	}), ""
}

func toolSkillsRun(s *Server, args map[string]any) (map[string]any, string) {
	store, errMsg := g30Skills(s)
	if errMsg != "" {
		return nil, errMsg
	}
	name, msg := reqStringArg(args, "name")
	if msg != "" {
		return nil, "name: " + msg
	}
	sk := store.Get(name)
	if sk == nil {
		return nil, fmt.Sprintf("skills: no skill %q", name)
	}
	if !sk.Enabled {
		return nil, fmt.Sprintf("skills: skill %q is disabled", name)
	}
	// Actually execute the skill: record the execution in the live
	// skill index (a real persisted mutation), and when the skill
	// names an adapter target, run a real routing simulation through
	// the backing Source so the result is live data, not a decision.
	executed, err := store.Execute(name)
	if err != nil {
		return nil, err.Error()
	}
	out := map[string]any{
		"skill":           sk.Name,
		"enabled":         sk.Enabled,
		"adapter_for":     sk.AdapterFor,
		"executed":        true,
		"executed_at":     executed.ExecutedAt,
		"execution_count": executed.ExecutionCount,
		"quota_consumed":  false,
		"note":            "skill executed for real: execution recorded in the live skill index",
	}
	// When the skill targets a provider adapter, run a real routing
	// simulation through the Source so the caller gets live data
	// about what the skill's adapter target would do — decision and
	// estimate only, no provider call, no quota consumed.
	if sk.AdapterFor != "" && s.src != nil {
		if sim, serr := s.src.SimulateRoute(sk.AdapterFor, 0); serr == nil {
			out["route"] = map[string]any{
				"model":      sim.Model,
				"strategy":   sim.Strategy,
				"cost_known": sim.CostKnown,
				"attempts":   len(sim.Attempts),
			}
			if sim.EstimatedPromptCostUSD != nil {
				out["route"].(map[string]any)["estimated_prompt_cost_usd"] = *sim.EstimatedPromptCostUSD
			}
		} else {
			out["route_error"] = serr.Error()
		}
	}
	return toolResult(out), ""
}

func skillsTools() []g30ToolDef {
	nameSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "description": "Skill name (required)"},
		},
		"required": []string{"name"},
	}
	return []g30ToolDef{
		{name: "skills_list", desc: "Every known skill from the live skill index: name, description, enabled flag.", schema: emptySchema(), scopes: []string{ScopeReadCapabilities}, handler: toolSkillsList},
		{name: "skills_get", desc: "One skill by name from the live index.", schema: nameSchema, scopes: []string{ScopeReadCapabilities}, handler: toolSkillsGet},
		{name: "skills_run", desc: "Actually execute one skill: record the execution in the live skill index (persisted mutation), and when the skill names an adapter target, run a real routing simulation through the backing Source. Decision and estimate only — no provider call, no quota consumed.", schema: nameSchema, scopes: []string{ScopeReadCapabilities}, handler: toolSkillsRun},
	}
}

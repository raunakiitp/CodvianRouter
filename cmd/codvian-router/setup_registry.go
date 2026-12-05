package main

// Registry seam for agent config managers that live in their own files
// (setup_extra_*.go). Each new agent registers itself in init() via
// registerAgentManager, so setup breadth can grow one file per tool
// without touching the built-in switch in setup.go. The refusal registry
// records agents setup must refuse with an explicit reason (tools with
// no buildable configuration path); runSetupIO checks it first. None of
// this changes the 13 built-in agents.

import "strings"

var extraAgentManagers = map[string]AgentConfigManager{}

// extraAgentAliases preserves registration order for the supported list.
var extraAgentAliases []string

// setupRefusals maps an agent alias to the reason setup refuses it.
var setupRefusals = map[string]string{}

// registerAgentManager registers one manager under every alias it
// answers to. Aliases are lower-cased; duplicates keep first registration.
func registerAgentManager(mgr AgentConfigManager, aliases ...string) {
	for _, a := range aliases {
		key := strings.ToLower(strings.TrimSpace(a))
		if key == "" || key == "codvian" {
			continue
		}
		if _, dup := extraAgentManagers[key]; !dup {
			extraAgentAliases = append(extraAgentAliases, key)
		}
		extraAgentManagers[key] = mgr
	}
}

// lookupExtraAgentManager resolves an agent alias registered outside
// setup.go's built-in switch.
func lookupExtraAgentManager(agentName string) (AgentConfigManager, bool) {
	m, ok := extraAgentManagers[strings.ToLower(strings.TrimSpace(agentName))]
	return m, ok
}

// supportedAgentList returns every agent alias setup answers to: the 13
// built-ins first, then registered extras in registration order.
func supportedAgentList() []string {
	builtIn := []string{"codvian", "claude", "continue", "codex", "opencode", "cursor", "cline", "aider", "gemini", "qwen", "goose", "roo", "kilo"}
	return append(builtIn, extraAgentAliases...)
}

// registerSetupRefusal records that setup must refuse one agent alias,
// with the exact reason printed to the user.
func registerSetupRefusal(alias, reason string) {
	setupRefusals[strings.ToLower(strings.TrimSpace(alias))] = reason
}

// setupRefusalFor returns the refusal reason for an alias, if any.
func setupRefusalFor(agentName string) (string, bool) {
	reason, ok := setupRefusals[strings.ToLower(strings.TrimSpace(agentName))]
	return reason, ok
}

package main

import (
	"os"
	"strings"
	"testing"
)

// TestAgentGuardProductionWiring proves the A8.4 agent guard is genuinely
// wired into the production binary: cmd/codvian-router/main.go calls
// server.WithAgentGuard with the guard built from the config file. Without
// that call the binary never wires a guard and blocks nothing — the HTTP
// unit tests alone would not prove production wiring.
func TestAgentGuardProductionWiring(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	s := string(src)
	// The production server construction wires the guard from config.
	if !strings.Contains(s, "server.WithAgentGuard(") {
		t.Fatalf("main.go does not wire server.WithAgentGuard — the agent guard is a no-op in production")
	}
	if !strings.Contains(s, "agentGuard(st.cfg)") {
		t.Fatalf("main.go does not build the guard from config via agentGuard(st.cfg)")
	}
	// The helper maps the config modes; it must exist and be referenced.
	if !strings.Contains(s, "func agentGuard(cfg *config.Config) *guardrails.AgentGuard") {
		t.Fatalf("agentGuard helper missing or its signature changed")
	}
}

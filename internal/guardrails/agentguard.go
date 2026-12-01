// Package guardrails agent guard: detects third-party AI coding tools by
// their user-agent and an app header, in monitor or block mode.
//
// Patterns are config driven: the operator supplies the pattern list and
// the mode. This package ships NO default patterns, so no competing product
// name or trademark is ever baked in. Tests use synthetic values.
//
// Detection: a pattern matches when it appears (case-insensitive, substring)
// in the request's User-Agent or its app header. An empty user-agent is never
// blocked. Monitor mode logs/records but allows; block mode refuses with a
// stable policy-refusal code (HTTP 403).
package guardrails

import (
	"strings"
	"sync"
)

// AgentGuardMode is the operating mode of an AgentGuard.
type AgentGuardMode string

const (
	// AgentGuardOff disables the guard entirely (the default).
	AgentGuardOff AgentGuardMode = "off"
	// AgentGuardMonitor logs and records matches but allows the request.
	AgentGuardMonitor AgentGuardMode = "monitor"
	// AgentGuardBlock refuses matching requests with HTTP 403.
	AgentGuardBlock AgentGuardMode = "block"
)

// agentHeader is the request header naming the calling application/tool.
// It is consulted alongside the User-Agent.
const agentHeader = "X-Codvian-App"

// AgentGuard detects third-party AI coding tools by user-agent and app
// header. A nil guard permits everything.
type AgentGuard struct {
	mu       sync.Mutex
	Mode     AgentGuardMode
	Patterns []string
	// monitored counts monitor-mode matches (allowed but recorded).
	monitored int
	// blocked counts block-mode refusals.
	blocked int
}

// NewAgentGuard builds a guard in the given mode with the operator-supplied
// pattern list. An empty pattern list means the guard is off (nothing can
// match).
func NewAgentGuard(mode AgentGuardMode, patterns []string) *AgentGuard {
	return &AgentGuard{Mode: mode, Patterns: patterns}
}

// Check evaluates one request's identity headers. It reports whether the
// request must be blocked and, when a pattern matched, the matched pattern
// label (never the raw header value). Monitor mode never blocks but records
// the match. Block mode blocks on the first match. An empty user-agent is
// never blocked, and an off guard or an empty pattern list never blocks.
func (g *AgentGuard) Check(userAgent, appHeader string) (blocked bool, reason string) {
	if g == nil {
		return false, ""
	}
	if g.Mode == AgentGuardOff || len(g.Patterns) == 0 {
		return false, ""
	}
	// An empty user-agent is never blocked, whatever the app header says.
	if userAgent == "" {
		return false, ""
	}
	matched := g.match(userAgent, appHeader)
	if matched == "" {
		return false, ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.Mode == AgentGuardMonitor {
		g.monitored++
		return false, matched
	}
	g.blocked++
	return true, matched
}

// match returns the first pattern found (case-insensitive, substring) in
// either identity header, or "" when none match.
func (g *AgentGuard) match(userAgent, appHeader string) string {
	ual := strings.ToLower(userAgent)
	apl := strings.ToLower(appHeader)
	for _, p := range g.Patterns {
		if p == "" {
			continue
		}
		pl := strings.ToLower(p)
		if strings.Contains(ual, pl) || strings.Contains(apl, pl) {
			return p
		}
	}
	return ""
}

// Monitored returns the number of monitor-mode matches recorded so far.
func (g *AgentGuard) Monitored() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.monitored
}

// Blocked returns the number of block-mode refusals so far.
func (g *AgentGuard) Blocked() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.blocked
}

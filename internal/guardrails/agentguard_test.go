package guardrails

import (
	"testing"
)

func TestAgentGuardOffAndEmptyPatternsNeverBlock(t *testing.T) {
	// Off mode: even a matching pattern does not block.
	g := NewAgentGuard(AgentGuardOff, []string{"evil-tool"})
	if blocked, _ := g.Check("evil-tool/1.0", ""); blocked {
		t.Fatalf("off guard blocked, want allow")
	}
	// Empty pattern list: nothing can match.
	g = NewAgentGuard(AgentGuardBlock, []string{})
	if blocked, _ := g.Check("evil-tool/1.0", ""); blocked {
		t.Fatalf("empty-pattern guard blocked, want allow")
	}
	// Nil guard: never blocks.
	var nilg *AgentGuard
	if blocked, _ := nilg.Check("evil-tool/1.0", ""); blocked {
		t.Fatalf("nil guard blocked, want allow")
	}
}

func TestAgentGuardEmptyUAIsNeverBlocked(t *testing.T) {
	g := NewAgentGuard(AgentGuardBlock, []string{"evil-tool"})
	// Empty UA: never blocked, even though the app header matches.
	if blocked, _ := g.Check("", "evil-tool"); blocked {
		t.Fatalf("empty UA + matching app header blocked, want allow")
	}
	// Empty UA, monitor: not blocked, not recorded.
	g = NewAgentGuard(AgentGuardMonitor, []string{"evil-tool"})
	if blocked, _ := g.Check("", "evil-tool"); blocked {
		t.Fatalf("empty UA monitor blocked, want allow")
	}
	if g.Monitored() != 0 {
		t.Fatalf("empty UA monitor recorded %d, want 0", g.Monitored())
	}
}

func TestAgentGuardMonitorAllowsAndRecords(t *testing.T) {
	g := NewAgentGuard(AgentGuardMonitor, []string{"evil-tool", "synthetic-coding-agent"})
	// Case-insensitive partial match on the UA.
	if blocked, reason := g.Check("Evil-Tool/2.0", ""); blocked || reason != "evil-tool" {
		t.Fatalf("monitor: blocked=%v reason=%q, want blocked=false reason=evil-tool", blocked, reason)
	}
	if g.Monitored() != 1 {
		t.Fatalf("monitored = %d, want 1", g.Monitored())
	}
	// Match on the app header instead of the UA.
	if blocked, reason := g.Check("good-client", "SYNTHETIC-CODING-AGENT"); blocked || reason != "synthetic-coding-agent" {
		t.Fatalf("monitor app header: blocked=%v reason=%q", blocked, reason)
	}
	if g.Monitored() != 2 {
		t.Fatalf("monitored = %d, want 2", g.Monitored())
	}
	// Clean UA and app header: allowed, not recorded.
	if blocked, reason := g.Check("good-client/1.0", "my-own-tool"); blocked || reason != "" {
		t.Fatalf("monitor clean: blocked=%v reason=%q", blocked, reason)
	}
	if g.Monitored() != 2 {
		t.Fatalf("monitored = %d, want 2 (clean UA must not record)", g.Monitored())
	}
}

func TestAgentGuardBlockReturnsBlockedAndCodeReason(t *testing.T) {
	g := NewAgentGuard(AgentGuardBlock, []string{"evil-tool"})
	blocked, reason := g.Check("evil-tool/1.0", "")
	if !blocked || reason != "evil-tool" {
		t.Fatalf("block: blocked=%v reason=%q, want blocked=true reason=evil-tool", blocked, reason)
	}
	if g.Blocked() != 1 {
		t.Fatalf("blocked = %d, want 1", g.Blocked())
	}
	// Clean UA still allowed under block mode.
	if blocked, _ := g.Check("good-client/1.0", ""); blocked {
		t.Fatalf("block clean UA blocked, want allow")
	}
}

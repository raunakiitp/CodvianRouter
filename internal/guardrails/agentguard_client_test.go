package guardrails

import (
	"strings"
	"testing"
)

// hdrs builds a lowercased-key header map from name/value pairs.
func hdrs(pairs ...string) map[string]string {
	m := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		m[strings.ToLower(pairs[i])] = pairs[i+1]
	}
	return m
}

// TestAgentGuardOfficialClientPassesEveryMode proves an official client
// is allowed in every mode and classifies as official (except in off,
// which classifies nothing).
func TestAgentGuardOfficialClientPassesEveryMode(t *testing.T) {
	for _, mode := range []AgentGuardMode{AgentGuardOff, AgentGuardMonitor, AgentGuardBlock, AgentGuardStrict} {
		g := NewAgentGuard(mode, nil)
		d := g.Evaluate("codvian-cli/1.2.3", hdrs("X-Codvian-App", "codvian-cli"))
		if d.Blocked {
			t.Fatalf("official client blocked in %s (code %s)", mode, d.Code)
		}
		if mode != AgentGuardOff && d.Class != ClientOfficial {
			t.Fatalf("official client class = %q in %s, want official", d.Class, mode)
		}
	}
}

// TestAgentGuardThirdPartyClientMonitorBlockStrict proves a known
// third-party client is logged in monitor and refused 403 in block and
// strict, while official and unidentified clients pass block.
func TestAgentGuardThirdPartyClientMonitorBlockStrict(t *testing.T) {
	// Monitor: classified third-party, recorded, never refused.
	gm := NewAgentGuard(AgentGuardMonitor, nil)
	d := gm.Evaluate("cursor/0.42.0", nil)
	if d.Blocked {
		t.Fatalf("monitor refused a third-party client, want allow")
	}
	if d.Class != ClientThirdParty || d.Matched != "cursor" {
		t.Fatalf("monitor class = %q matched = %q, want third_party/cursor", d.Class, d.Matched)
	}
	if gm.Monitored() != 1 {
		t.Fatalf("monitor Monitored() = %d, want 1", gm.Monitored())
	}

	// Block: third-party refused with the typed code.
	gb := NewAgentGuard(AgentGuardBlock, nil)
	db := gb.Evaluate("Mozilla/5.0 Cursor/1.0", nil)
	if !db.Blocked || db.Code != RefusalThirdPartyClient {
		t.Fatalf("block: blocked=%v code=%q, want true/%s", db.Blocked, db.Code, RefusalThirdPartyClient)
	}
	if gb.Blocked() != 1 {
		t.Fatalf("block Blocked() = %d, want 1", gb.Blocked())
	}
	// Identified via an SDK header instead of the UA.
	dh := gb.Evaluate("some-client/1.0", hdrs("X-Client-Name", "aider"))
	if !dh.Blocked || dh.Code != RefusalThirdPartyClient {
		t.Fatalf("block via SDK header: blocked=%v code=%q", dh.Blocked, dh.Code)
	}
	// Official and unidentified clients pass block.
	if d := gb.Evaluate("codvian-tray/1.0", nil); d.Blocked {
		t.Fatalf("block refused an official client")
	}
	if d := gb.Evaluate("mystery-tool/1.0", nil); d.Blocked {
		t.Fatalf("block refused an unidentified client")
	}

	// Strict: third-party refused with the typed code.
	gs := NewAgentGuard(AgentGuardStrict, nil)
	ds := gs.Evaluate("cline/2.0", nil)
	if !ds.Blocked || ds.Code != RefusalThirdPartyClient {
		t.Fatalf("strict third-party: blocked=%v code=%q", ds.Blocked, ds.Code)
	}
}

// TestAgentGuardUnidentifiedClient proves an unidentified client passes
// monitor and block and is refused in strict.
func TestAgentGuardUnidentifiedClient(t *testing.T) {
	// Monitor: unidentified, not recorded (nothing notable).
	gm := NewAgentGuard(AgentGuardMonitor, nil)
	if d := gm.Evaluate("totally-unknown/1.0", nil); d.Blocked || d.Class != ClientUnidentified {
		t.Fatalf("monitor unidentified: blocked=%v class=%q", d.Blocked, d.Class)
	}
	if gm.Monitored() != 0 {
		t.Fatalf("monitor recorded an unidentified client: %d", gm.Monitored())
	}

	// Block: unidentified passes.
	gb := NewAgentGuard(AgentGuardBlock, nil)
	if d := gb.Evaluate("totally-unknown/1.0", nil); d.Blocked {
		t.Fatalf("block refused an unidentified client")
	}

	// Strict: unidentified refused with the typed code.
	gs := NewAgentGuard(AgentGuardStrict, nil)
	ds := gs.Evaluate("totally-unknown/1.0", nil)
	if !ds.Blocked || ds.Code != RefusalUnidentifiedClient {
		t.Fatalf("strict unidentified: blocked=%v code=%q, want true/%s", ds.Blocked, ds.Code, RefusalUnidentifiedClient)
	}
}

// TestAgentGuardOffDoesNoClassification proves off performs no
// classification at all: a third-party-looking request is left untouched
// and every classification counter stays zero.
func TestAgentGuardOffDoesNoClassification(t *testing.T) {
	g := NewAgentGuard(AgentGuardOff, nil)
	if g.ResolveMode() != AgentGuardOff {
		t.Fatalf("ResolveMode = %q, want off", g.ResolveMode())
	}
	for i := 0; i < 3; i++ {
		d := g.Evaluate("cursor/1.0", hdrs("X-Client-Name", "cursor"))
		if d.Blocked {
			t.Fatalf("off blocked, want allow")
		}
	}
	if o, tp, u := g.Classified(); o != 0 || tp != 0 || u != 0 {
		t.Fatalf("off classified counts = (%d,%d,%d), want all zero", o, tp, u)
	}
	if g.Monitored() != 0 || g.Blocked() != 0 {
		t.Fatalf("off recorded matches: monitored=%d blocked=%d", g.Monitored(), g.Blocked())
	}
}

// TestAgentGuardClassifyExactTokenNoFalsePositive proves matching is exact
// token equality, never a substring, so an ordinary client is never
// misclassified.
func TestAgentGuardClassifyExactTokenNoFalsePositive(t *testing.T) {
	g := NewAgentGuard(AgentGuardStrict, nil)
	cases := []struct {
		ua   string
		want ClientClass
	}{
		{"mysterycursor/1.0", ClientUnidentified},        // cursor is a substring only
		{"continuing/1.0", ClientUnidentified},           // continue is a substring only
		{"codvian-router-extra/1.0", ClientUnidentified}, // official is a substring only
		{"Mozilla/5.0 (X11; Linux x86_64)", ClientUnidentified},
		{"cursor/0.1", ClientThirdParty},       // exact token
		{"Codvian-Router/1.0", ClientOfficial}, // exact token, case-insensitive
	}
	for _, c := range cases {
		got := g.Classify(c.ua, nil)
		if got.Class != c.want {
			t.Fatalf("Classify(%q) = %q, want %q", c.ua, got.Class, c.want)
		}
	}
	// A listed token in an SDK header wins even when the UA is generic.
	if got := g.Classify("some/1.0", hdrs("X-Sdk-Name", "goose")); got.Class != ClientThirdParty {
		t.Fatalf("Classify via SDK header = %q, want third_party", got.Class)
	}
}

// TestAgentGuardLiveModeSource proves the mode is read live (no restart):
// the same guard flips behavior when its ModeSource changes.
func TestAgentGuardLiveModeSource(t *testing.T) {
	mode := AgentGuardOff
	g := NewAgentGuard(AgentGuardOff, nil)
	g.ModeSource = func() AgentGuardMode { return mode }

	if d := g.Evaluate("cursor/1.0", nil); d.Blocked {
		t.Fatalf("off source blocked, want allow")
	}
	mode = AgentGuardBlock
	if d := g.Evaluate("cursor/1.0", nil); !d.Blocked || d.Code != RefusalThirdPartyClient {
		t.Fatalf("block source: blocked=%v code=%q", d.Blocked, d.Code)
	}
	mode = AgentGuardStrict
	if d := g.Evaluate("mystery/1.0", nil); !d.Blocked || d.Code != RefusalUnidentifiedClient {
		t.Fatalf("strict source unidentified: blocked=%v code=%q", d.Blocked, d.Code)
	}
}

// TestAgentGuardEvaluateModeOverride proves an explicit per-request mode
// override is honored for one evaluation.
func TestAgentGuardEvaluateModeOverride(t *testing.T) {
	g := NewAgentGuard(AgentGuardOff, nil)
	// The guard's own mode is off, but the override forces strict.
	d := g.EvaluateMode(AgentGuardStrict, "cursor/1.0", nil)
	if !d.Blocked || d.Mode != AgentGuardStrict {
		t.Fatalf("override strict: blocked=%v mode=%q", d.Blocked, d.Mode)
	}
}

// TestAgentGuardOperatorPatternStillWorks proves the original substring
// pattern detector is preserved alongside the classifier.
func TestAgentGuardOperatorPatternStillWorks(t *testing.T) {
	g := NewAgentGuard(AgentGuardBlock, []string{"evil-tool"})
	if d := g.Evaluate("evil-tool/9.9", nil); !d.Blocked || d.Code != RefusalPatternMatch || d.Pattern != "evil-tool" {
		t.Fatalf("pattern: blocked=%v code=%q pattern=%q", d.Blocked, d.Code, d.Pattern)
	}
	// An empty user-agent is never blocked.
	if d := g.Evaluate("", hdrs("X-Codvian-App", "evil-tool")); d.Blocked {
		t.Fatalf("empty UA blocked, want allow")
	}
}

package oauth

import (
	"testing"
	"time"
)

func TestClaudeSessionReset(t *testing.T) {
	tr := NewSessionLimitTracker()
	reset := time.Now().UTC().Add(time.Hour).Truncate(time.Second)

	// A limit response naming a reset time excludes the credential until then.
	tr.RecordLimit("claude", "key-1", reset)
	got, ok := tr.ResetTime("claude", "key-1", time.Now().UTC())
	if !ok {
		t.Fatalf("RecordLimit: expected credential excluded until %s, got ok=false", reset)
	}
	if !got.Equal(reset) {
		t.Fatalf("RecordLimit: reset time = %s, want %s", got, reset)
	}
	// Dashboard sees the reset time while excluded.
	if _, ok := tr.ResetTime("claude", "key-2", time.Now().UTC()); ok {
		t.Fatalf("ResetTime: unexpected exclusion for another credential")
	}

	// Past the reset time the credential re-enables automatically:
	// no manual step, and the stored reset is cleared.
	if got, ok := tr.ResetTime("claude", "key-1", reset.Add(time.Second)); ok {
		t.Fatalf("ResetTime: expected auto re-enable after reset time, still excluded until %s", got)
	}
}

func TestClaudeSessionResetNoTime(t *testing.T) {
	tr := NewSessionLimitTracker()

	// A limit response without a reset time: transient cooldown only,
	// never an invented reset.
	tr.RecordLimit("claude", "key-1", time.Time{})
	if _, ok := tr.ResetTime("claude", "key-1", time.Now().UTC()); ok {
		t.Fatalf("ResetTime: expected no reset time recorded, got ok=true")
	}
	until, ok := tr.CooldownUntil("claude", "key-1", time.Now().UTC())
	if !ok {
		t.Fatalf("CooldownUntil: expected a transient cooldown, got none")
	}
	want := time.Now().UTC().Add(transientCooldown)
	if until.Before(want.Add(-time.Second)) || until.After(want.Add(time.Second)) {
		t.Fatalf("CooldownUntil: until = %s, want about %s", until, want)
	}
	// The cooldown ends on its own.
	if _, ok := tr.CooldownUntil("claude", "key-1", until.Add(time.Second)); ok {
		t.Fatalf("CooldownUntil: expected cooldown to have ended, still cooling")
	}

	// A later real reset replaces the transient cooldown.
	later := time.Now().UTC().Add(time.Hour)
	tr.RecordLimit("claude", "key-1", later)
	got, ok := tr.ResetTime("claude", "key-1", time.Now().UTC())
	if !ok || !got.Equal(later) {
		t.Fatalf("RecordLimit: reset time = %v (ok=%v), want %v", got, ok, later)
	}
}

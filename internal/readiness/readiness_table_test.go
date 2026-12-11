// Table-driven tests for the honest-unreadiness gate: registration
// edge cases, Retry-After reporting, the 1 s probe cache, overrides,
// and the JSON shape the readiness feed serves. Complements the
// existing gate tests (unknown/not-ready/probe-override).
package readiness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestRegisterEmptyNameIsNoop: an unnamed capability is refused at
// registration — it could never be looked up anyway.
func TestRegisterEmptyNameIsNoop(t *testing.T) {
	var g Gate
	g.Register("", time.Second, func(context.Context) bool { return true })
	statuses := g.Statuses(context.Background())
	if statuses == nil {
		t.Fatal("Statuses returned nil for an empty gate; want an empty non-nil list")
	}
	if len(statuses) != 0 {
		t.Errorf("Statuses = %d entries; want 0 (the empty name was not registered)", len(statuses))
	}
}

// TestUnregisterRemovesAndUnknownIsNoop: unregistering stops the feed
// from listing the capability; unregistering an unknown name is a
// no-op.
func TestUnregisterRemovesAndUnknownIsNoop(t *testing.T) {
	var g Gate
	g.Register("cap-a", time.Second, func(context.Context) bool { return true })
	g.Unregister("cap-a")
	g.Unregister("never-registered") // must not panic
	if statuses := g.Statuses(context.Background()); len(statuses) != 0 {
		t.Errorf("after Unregister, Statuses = %v; want none", statuses)
	}
}

// TestStatusRetryAfterReporting: the registered Retry-After (rounded
// to whole seconds) is reported while not ready; a value of 0 or below
// one second falls back to the server default of 30 s.
func TestStatusRetryAfterReporting(t *testing.T) {
	cases := []struct {
		register time.Duration
		want     int
	}{
		{5 * time.Second, 5},
		{0, 30},
		{700 * time.Millisecond, 30},
		{90 * time.Second, 90},
	}
	for _, tc := range cases {
		var g Gate
		g.Register("cap", tc.register, func(context.Context) bool { return false })
		st := g.Status(context.Background(), "cap")
		if st.Ready {
			t.Errorf("retryAfter %v: reported ready; want false", tc.register)
		}
		if st.RetryAfterSeconds != tc.want {
			t.Errorf("retryAfter %v: RetryAfterSeconds = %d; want %d", tc.register, st.RetryAfterSeconds, tc.want)
		}
	}
}

// TestStatusProbeCachedWithinOneSecond: the probe runs at most once per
// second on the hot request path — two Status calls within the cache
// window run the probe once and report the same value.
func TestStatusProbeCachedWithinOneSecond(t *testing.T) {
	var g Gate
	probes := 0
	g.Register("cap", time.Second, func(context.Context) bool {
		probes++
		return probes == 1 // ready on the first probe, not-ready afterwards
	})
	first := g.Status(context.Background(), "cap")
	second := g.Status(context.Background(), "cap")
	if probes != 1 {
		t.Errorf("probe ran %d times for two Status calls; want 1 (1 s cache)", probes)
	}
	if first.Ready != second.Ready {
		t.Errorf("cached status changed: %v then %v", first.Ready, second.Ready)
	}
}

// TestSetReadyForcesWithoutProbe: a capability with no probe reports
// not-ready until SetReady forces it — and the override always wins
// back off again.
func TestSetReadyForcesWithoutProbe(t *testing.T) {
	var g Gate
	g.Register("cap", time.Second, nil)
	if st := g.Status(context.Background(), "cap"); st.Ready || !st.Known {
		t.Errorf("unprobed capability = %+v; want ready=false, known=true", st)
	}
	g.SetReady("cap", true)
	if st := g.Status(context.Background(), "cap"); !st.Ready {
		t.Error("SetReady(true) did not force readiness")
	}
	g.SetReady("cap", false)
	if st := g.Status(context.Background(), "cap"); st.Ready {
		t.Error("SetReady(false) did not clear readiness")
	}
}

// TestSetReadyUnknownNameIsNoop: forcing readiness for an unknown
// capability is refused silently — an unregistered capability must
// never become "ready".
func TestSetReadyUnknownNameIsNoop(t *testing.T) {
	var g Gate
	g.SetReady("ghost", true) // must not panic or create the capability
	if len(g.Statuses(context.Background())) != 0 {
		t.Error("SetReady for an unknown name created a capability")
	}
}

// TestStatusesListsEveryRegisteredCapability: the feed reports each
// registered capability exactly once with its live state.
func TestStatusesListsEveryRegisteredCapability(t *testing.T) {
	var g Gate
	g.Register("probed", time.Second, func(context.Context) bool { return true })
	g.Register("forced", time.Second, nil)
	g.SetReady("forced", true)
	g.Register("dark", time.Second, nil)
	statuses := g.Statuses(context.Background())
	byName := map[string]Capability{}
	for _, s := range statuses {
		byName[s.Name] = s
	}
	if len(statuses) != 3 || len(byName) != 3 {
		t.Fatalf("Statuses = %v; want exactly three named entries", statuses)
	}
	if !byName["probed"].Ready || !byName["forced"].Ready || byName["dark"].Ready {
		t.Errorf("ready flags = probed:%v forced:%v dark:%v; want true true false",
			byName["probed"].Ready, byName["forced"].Ready, byName["dark"].Ready)
	}
	for name, s := range byName {
		if !s.Known {
			t.Errorf("%s: Known = false on a registered capability", name)
		}
	}
}

// TestCapabilityJSONFieldNames: the feed's JSON keys are the documented
// ones (name / ready / retry_after_seconds / known) — the dashboard
// reads them by name.
func TestCapabilityJSONFieldNames(t *testing.T) {
	raw, err := json.Marshal(Capability{Name: "cap", Ready: false, RetryAfterSeconds: 30, Known: true})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"name", "ready", "retry_after_seconds", "known"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("JSON missing the documented key %q (have %v)", key, doc)
		}
	}
	if doc["name"] != "cap" || doc["retry_after_seconds"] != float64(30) {
		t.Errorf("unexpected JSON content: %v", doc)
	}
}

// TestStatusUnknownNameShape: an unknown name reports Known=false and
// Ready=false — never an invented readiness.
func TestStatusUnknownNameShape(t *testing.T) {
	var g Gate
	st := g.Status(context.Background(), "ghost")
	if st.Known || st.Ready || st.Name != "ghost" {
		t.Errorf("unknown capability = %+v; want {ghost false 0 false}", st)
	}
	if !strings.Contains(st.Name, "ghost") {
		t.Errorf("Name = %q; want the asked-for name echoed back", st.Name)
	}
}

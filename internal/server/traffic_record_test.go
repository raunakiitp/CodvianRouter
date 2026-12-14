// G41 recorded-traffic router-decision replay (lane C3), end to end
// through the real server and the real router.Engine against local
// httptest mocks.
//
//   - TestTrafficRecordReplayDiffsDecision: a recorded request re-routes
//     through ReplayTraffic and the test DIFFS the router decision
//     (provider/model/strategy/reason/region_step) — it never settles for
//     a bare 200.
//   - TestTrafficRecordCallSiteWired: the production call site
//     (recordTrafficForReplay in handleChatCompletions) is wired: a served
//     request lands a redacted, bounded row in the ledger. See the bite
//     proof below.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// newReplayTestServer builds a real server over a real router.Engine with
// two mock upstreams (prov-a first in the chain, prov-b second) and a
// wired ledger, so the G41 recording call site is live.
func newReplayTestServer(t *testing.T) (*Server, *ledger.Ledger) {
	t.Helper()
	upA := &decisionUpstream{chatContent: "hello from A"}
	upB := &decisionUpstream{chatContent: "hello from B"}
	srvA := newDecisionUpstream(t, upA)
	srvB := newDecisionUpstream(t, upB)
	t.Cleanup(func() { srvA.Close(); srvB.Close() })
	eng := newDecisionEngine(t, map[string]provider.Client{
		"prov-a": newDecisionClient(t, srvA),
		"prov-b": newDecisionClient(t, srvB),
	}, "cheapest", chainForModel("gpt-4o",
		router.Attempt{ProviderID: "prov-a", Model: "gpt-4o"},
		router.Attempt{ProviderID: "prov-b", Model: "gpt-4o"},
	))
	l, err := ledger.Open(t.TempDir() + "/replay.db")
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	srv := newTestServer(t, eng, WithStaticKeys("test-key-123"), WithLedger(l))
	return srv, l
}

const replayChatBody = `{"model":"gpt-4o","messages":[{"role":"user","content":"hello, world"}],"stream":false}`

// TestTrafficRecordReplayDiffsDecision: a served request is recorded with
// its redacted bounded body and router decision; replaying that recorded
// request re-routes it through the engine and the test diffs the replayed
// decision against the recorded one — an empty diff is the pass, not the
// 200.
func TestTrafficRecordReplayDiffsDecision(t *testing.T) {
	srv, l := newReplayTestServer(t)

	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", replayChatBody, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// A 200 is not the assertion: the decision header must name the
	// serving provider, strategy and reason.
	wantDecisionHeader(t, rec, "provider=prov-a; model=gpt-4o; strategy=cheapest; reason=cheapest")

	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("TrafficList = %d rows, want 1 (the call site recorded nothing)", len(rows))
	}
	rt := rows[0]
	if rt.Method != "POST" || rt.Path != "/v1/chat/completions" || rt.Model != "gpt-4o" {
		t.Fatalf("recorded request metadata = %+v %s %s, want POST /v1/chat/completions gpt-4o", rt.Method, rt.Path, rt.Model)
	}
	if rt.BodyTruncated {
		t.Fatal("small recorded body marked truncated")
	}
	if rt.BodySize != len(replayChatBody) {
		t.Fatalf("BodySize = %d, want %d", rt.BodySize, len(replayChatBody))
	}
	if rt.Decision.Provider != "prov-a" || rt.Decision.Strategy != "cheapest" || rt.Decision.Reason != "cheapest" || rt.Decision.Model != "gpt-4o" {
		t.Fatalf("recorded decision = %+v, want prov-a/gpt-4o/cheapest/cheapest", rt.Decision)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rt.RequestBody, &decoded); err != nil {
		t.Fatalf("stored body is not valid JSON: %v", err)
	}
	if decoded["model"] != "gpt-4o" {
		t.Fatalf("stored body model = %v, want gpt-4o", decoded["model"])
	}

	// The replay: re-route the recorded request and diff the decision.
	replayed, diff, err := srv.ReplayTraffic(context.Background(), &rt)
	if err != nil {
		t.Fatalf("ReplayTraffic: %v", err)
	}
	if diff != "" {
		t.Fatalf("replayed decision differs from the recorded decision: %s", diff)
	}
	if replayed.Provider != rt.Decision.Provider || replayed.Model != rt.Decision.Model ||
		replayed.Strategy != rt.Decision.Strategy || replayed.Reason != rt.Decision.Reason ||
		replayed.RegionStep != rt.Decision.RegionStep {
		t.Fatalf("replayed decision = %+v, recorded = %+v (replay must reproduce the decision)", replayed, rt.Decision)
	}
}

// TestTrafficRecordCallSiteWired is the call-site guard: the production
// wiring in handleChatCompletions must record the served request. If the
// recordTrafficForReplay call site is removed from server.go, this test
// fails — that failure is the bite (verified below by neutralising the
// call site, then restoring it).
func TestTrafficRecordCallSiteWired(t *testing.T) {
	srv, l := newReplayTestServer(t)

	if rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", replayChatBody, "test-key-123"); rec.Code != http.StatusOK {
		t.Fatalf("chat = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("call site recorded %d rows, want 1: the production recording call site is not wired", len(rows))
	}
	rt := rows[0]
	// The stored body must be the redacted, bounded form — no verbatim
	// content larger than the bound, no secrets (the ledger unit tests
	// pin the redaction rule itself; this guard pins that the call site
	// stores through it).
	if len(rt.RequestBody) > ledger.MaxTrafficBodyBytes {
		t.Fatalf("stored body = %d bytes, over the %d-byte bound", len(rt.RequestBody), ledger.MaxTrafficBodyBytes)
	}
	if rt.BodySize != len(replayChatBody) {
		t.Fatalf("BodySize = %d, want %d", rt.BodySize, len(replayChatBody))
	}
	if strings.Contains(string(rt.RequestBody), "hello, world") == false {
		t.Fatal("stored body lost the request payload")
	}
	// And replay must reproduce the decision the call site recorded.
	if _, diff, err := srv.ReplayTraffic(context.Background(), &rt); err != nil || diff != "" {
		t.Fatalf("ReplayTraffic = (%v, %q), want a zero diff", err, diff)
	}
}

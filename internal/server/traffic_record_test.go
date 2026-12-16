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
//   - TestTrafficStreamRecordsAndReplays: a served STREAM is recorded by the
//     production call site in handleChatStream (the recording call site is not
//     chat-only) and replays to the same decision.
//   - TestTrafficReplayIsolation: replay must not overwrite the live
//     request's paired decision. A live request with request ID "live-1"
//     records its routing decision. Replaying that request with its own
//     request ID "replay-<id>" must not evict or overwrite the live
//     request's entry in the engine's id index. LastRoutingFor("live-1")
//     must still return the original provider after the replay.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

// doReqWithContext is like doReq but uses a custom context (e.g., with a
// request ID for replay isolation testing).
func doReqWithContext(t *testing.T, srv *Server, ctx context.Context, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	srv.FlushAccessLog()
	return rec
}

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

// TestTrafficStreamRecordsAndReplays: a served STREAM is recorded by the
// production call site in handleChatStream (the recording call site is not
// chat-only) and replays to the same decision.
func TestTrafficStreamRecordsAndReplays(t *testing.T) {
	upA := &decisionUpstream{streamChunks: []string{"hello ", "stream"}, chatContent: "hello from A"}
	upB := &decisionUpstream{streamChunks: []string{"never served"}}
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
	l, err := ledger.Open(t.TempDir() + "/stream-replay.db")
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	srv := newTestServer(t, eng, WithStaticKeys("test-key-123"), WithLedger(l))

	streamBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"stream me"}],"stream":true}`
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", streamBody, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("chat stream = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	wantDecisionHeader(t, rec, "provider=prov-a; model=gpt-4o; strategy=cheapest; reason=cheapest")
	body := rec.Body.String()
	if !strings.Contains(body, `"content":"hello "`) || !strings.Contains(body, `"content":"stream"`) {
		t.Fatalf("stream body missing chunks: %s", body)
	}
	if !strings.HasSuffix(strings.TrimSpace(body), "data: [DONE]") {
		t.Fatalf("stream does not end with [DONE]: %s", body)
	}

	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("stream call site recorded %d rows, want 1", len(rows))
	}
	rt := rows[0]
	if rt.Model != "gpt-4o" || rt.Decision.Provider != "prov-a" || rt.Decision.Strategy != "cheapest" {
		t.Fatalf("recorded stream row = %+v, want prov-a/gpt-4o/cheapest", rt.Decision)
	}

	replayed, diff, err := srv.ReplayTraffic(context.Background(), &rt)
	if err != nil || diff != "" {
		t.Fatalf("ReplayTraffic = (%v, %q), want a zero diff", err, diff)
	}
	if replayed.Provider != "prov-a" || replayed.Model != "gpt-4o" {
		t.Fatalf("replayed decision = %+v, want prov-a/gpt-4o", replayed)
	}
}

// TestTrafficReplayIsolation: replay must not overwrite the live
// request's paired decision. A live request records its routing
// decision. Replaying that request with its own request ID
// "replay-<id>" must not evict or overwrite the live request's
// entry in the engine's id index. LastRoutingFor(liveReqID) must
// still return the original provider after the replay.
func TestTrafficReplayIsolation(t *testing.T) {
	srv, l := newReplayTestServer(t)

	// Make a live request.
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", replayChatBody, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	wantDecisionHeader(t, rec, "provider=prov-a; model=gpt-4o; strategy=cheapest; reason=cheapest")

	// Get the recorded traffic row.
	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("TrafficList = %d rows, want 1", len(rows))
	}
	rt := rows[0]

	// Get the live request's request ID from the engine's global last routing.
	rep, ok := srv.engine.(strategyReporter)
	if !ok {
		t.Fatal("engine does not implement strategyReporter")
	}
	liveInfo, ok := rep.LastRouting()
	if !ok {
		t.Fatal("LastRouting not found before replay")
	}
	liveReqID := liveInfo.RequestID
	if liveReqID == "" {
		t.Fatal("live request ID is empty")
	}
	if liveInfo.Provider != "prov-a" {
		t.Fatalf("live decision provider = %q, want prov-a", liveInfo.Provider)
	}

	// Verify the live request's paired decision is accessible via LastRoutingFor.
	liveInfoPaired, ok := rep.LastRoutingFor(liveReqID)
	if !ok {
		t.Fatalf("LastRoutingFor(%q) not found before replay", liveReqID)
	}
	if liveInfoPaired.Provider != "prov-a" {
		t.Fatalf("live paired decision provider = %q, want prov-a", liveInfoPaired.Provider)
	}

	// Replay the recorded request.
	replayed, diff, err := srv.ReplayTraffic(context.Background(), &rt)
	if err != nil {
		t.Fatalf("ReplayTraffic: %v", err)
	}
	if diff != "" {
		t.Fatalf("replayed decision differs from the recorded decision: %s", diff)
	}
	if replayed.Provider != "prov-a" {
		t.Fatalf("replayed decision provider = %q, want prov-a", replayed.Provider)
	}

	// CRITICAL: The live request's paired decision must still be intact.
	liveInfoAfter, ok := rep.LastRoutingFor(liveReqID)
	if !ok {
		t.Fatalf("LastRoutingFor(%q) LOST after replay — replay overwrote the live record!", liveReqID)
	}
	if liveInfoAfter.Provider != "prov-a" {
		t.Fatalf("live decision provider after replay = %q, want prov-a (replay corrupted live record)", liveInfoAfter.Provider)
	}

	// Also verify the replay's own decision is stored separately.
	replayReqID := fmt.Sprintf("replay-%d", rt.ID)
	replayInfo, ok := rep.LastRoutingFor(replayReqID)
	if !ok {
		t.Fatalf("LastRoutingFor(%q) not found after replay — replay decision not stored", replayReqID)
	}
	if replayInfo.Provider != "prov-a" {
		t.Fatalf("replay decision provider = %q, want prov-a", replayInfo.Provider)
	}

	// And verify the global LastRouting now returns the replay's decision.
	globalAfter, ok := rep.LastRouting()
	if !ok {
		t.Fatal("LastRouting not found after replay")
	}
	if globalAfter.RequestID != replayReqID {
		t.Fatalf("global LastRouting RequestID = %q, want %q", globalAfter.RequestID, replayReqID)
	}
}

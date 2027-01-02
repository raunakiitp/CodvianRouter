package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// noScopeVerifier is declared in p13_guard_403_anthropic_test.go (same
// package): verifies one key but carries no scopes, so admin-scoped
// routes refuse it 403.

func newAdminTrafficTestServer(t *testing.T) (*Server, *ledger.Ledger) {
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
	l, err := ledger.Open(t.TempDir() + "/admintraffic.db")
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return newTestServer(t, eng, WithStaticKeys("test-key-123"), WithLedger(l)), l
}

// TestTrafficAdminSurface: the operator surface is live end to end: a
// served request lands a row, the list and get routes return it, and the
// replay route re-routes it with an empty diff.
func TestTrafficAdminSurface(t *testing.T) {
	srv, _ := newAdminTrafficTestServer(t)

	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", replayChatBody, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// List: one row.
	list := doReq(t, srv, http.MethodGet, "/admin/traffic", "", "test-key-123")
	if list.Code != http.StatusOK {
		t.Fatalf("GET /admin/traffic = %d, want 200: %s", list.Code, list.Body.String())
	}
	var listed struct {
		Rows  []ledger.RecordedTraffic `json:"rows"`
		Count int                      `json:"count"`
	}
	if err := json.Unmarshal([]byte(list.Body.String()), &listed); err != nil {
		t.Fatalf("/admin/traffic body is not valid JSON: %v", err)
	}
	if len(listed.Rows) != 1 || listed.Count != 1 {
		t.Fatalf("/admin/traffic = %d rows, count %d, want 1/1", len(listed.Rows), listed.Count)
	}
	rt := listed.Rows[0]
	if rt.Method != "POST" || rt.Path != "/v1/chat/completions" || rt.Model != "gpt-4o" {
		t.Fatalf("recorded row = %+v, want POST /v1/chat/completions gpt-4o", rt)
	}
	if rt.Decision.Provider != "prov-a" || rt.Decision.Strategy != "cheapest" || rt.Decision.Reason != "cheapest" {
		t.Fatalf("recorded decision = %+v, want prov-a/cheapest/cheapest", rt.Decision)
	}

	// Get by id.
	get := doReq(t, srv, http.MethodGet, "/admin/traffic/"+strconv.FormatInt(rt.ID, 10), "", "test-key-123")
	if get.Code != http.StatusOK {
		t.Fatalf("GET /admin/traffic/%d = %d, want 200: %s", rt.ID, get.Code, get.Body.String())
	}
	var got ledger.RecordedTraffic
	if err := json.Unmarshal([]byte(get.Body.String()), &got); err != nil {
		t.Fatalf("/admin/traffic/%d body is not valid JSON: %v", rt.ID, err)
	}
	if got.ID != rt.ID {
		t.Fatalf("got row id %d, want %d", got.ID, rt.ID)
	}

	// Replay: the engine re-routes the recorded row with an empty diff.
	replayBody := `{"id": ` + strconv.FormatInt(rt.ID, 10) + `}`
	rep := doReq(t, srv, http.MethodPost, "/admin/traffic/replay", replayBody, "test-key-123")
	if rep.Code != http.StatusOK {
		t.Fatalf("POST /admin/traffic/replay = %d, want 200: %s", rep.Code, rep.Body.String())
	}
	var replied struct {
		Decision ledger.RouterDecision `json:"decision"`
		Diff     string                `json:"diff"`
	}
	if err := json.Unmarshal([]byte(rep.Body.String()), &replied); err != nil {
		t.Fatalf("/admin/traffic/replay body is not valid JSON: %v", err)
	}
	if replied.Diff != "" {
		t.Fatalf("replay diff = %q, want empty", replied.Diff)
	}
	if replied.Decision.Provider != "prov-a" || replied.Decision.Model != "gpt-4o" {
		t.Fatalf("replayed decision = %+v, want prov-a/gpt-4o", replied.Decision)
	}
}

// TestTrafficAdminNoLedger: without a ledger the surface answers 503
// (nothing to list or replay), honestly, instead of 500 or a nil panic.
func TestTrafficAdminNoLedger(t *testing.T) {
	eng := newDecisionEngine(t, map[string]provider.Client{
		"prov-a": newDecisionClient(t, newDecisionUpstream(t, &decisionUpstream{chatContent: "x"})),
	}, "cheapest", chainForModel("gpt-4o",
		router.Attempt{ProviderID: "prov-a", Model: "gpt-4o"},
	))
	srv := newTestServer(t, eng) // no ledger
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/admin/traffic", ""},
		{http.MethodGet, "/admin/traffic/1", ""},
		{http.MethodPost, "/admin/traffic/replay", `{"id": 1}`},
	} {
		rec := doReq(t, srv, tc.method, tc.path, tc.body, "test-key-123")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s = %d, want 503: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

// TestTrafficAdminNoKey: the surface refuses unauthenticated callers.
func TestTrafficAdminNoKey(t *testing.T) {
	srv, _ := newAdminTrafficTestServer(t)
	rec := doReq(t, srv, http.MethodGet, "/admin/traffic", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /admin/traffic without key = %d, want 401", rec.Code)
	}
}

// TestTrafficAdminNoScope: a key that authenticates but carries no scopes
// is refused 403 by the scope guard.
func TestTrafficAdminNoScope(t *testing.T) {
	eng := newDecisionEngine(t, map[string]provider.Client{
		"prov-a": newDecisionClient(t, newDecisionUpstream(t, &decisionUpstream{chatContent: "x"})),
	}, "cheapest", chainForModel("gpt-4o",
		router.Attempt{ProviderID: "prov-a", Model: "gpt-4o"},
	))
	srv := newTestServer(t, eng, WithStaticKeys("test-key-123"), WithKeyVerifier(&noScopeVerifier{key: "test-key-123"}))
	rec := doReq(t, srv, http.MethodGet, "/admin/traffic", "", "test-key-123")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET /admin/traffic with no-scope key = %d, want 403", rec.Code)
	}
}

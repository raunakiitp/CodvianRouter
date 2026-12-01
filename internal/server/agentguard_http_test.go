package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/guardrails"
)

// agentReq builds a request like doReqPeer but lets the caller set headers
// on the request before it is served, then runs it through srv.ServeHTTP.
func agentReq(t *testing.T, srv *Server, method, path, body, key, remoteAddr string, setHeader func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = remoteAddr
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if setHeader != nil {
		setHeader(req)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestAgentGuardHTTPBlock proves the A8.4 agent guard at the HTTP layer:
// block mode refuses a matching user-agent with HTTP 403 and the stable
// policy-refusal code, while a clean UA passes.
func TestAgentGuardHTTPBlock(t *testing.T) {
	guard := guardrails.NewAgentGuard(guardrails.AgentGuardBlock, []string{"evil-tool"})
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithAgentGuard(guard))

	// Matching UA: 403 policy refusal.
	rec := agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "evil-tool/2.0") })
	if rec.Code != http.StatusForbidden {
		t.Fatalf("blocking UA: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "policy_refusal") {
		t.Errorf("blocking UA body does not name policy_refusal: %s", rec.Body.String())
	}
	if guard.Blocked() != 1 {
		t.Fatalf("guard blocked = %d, want 1", guard.Blocked())
	}

	// Clean UA: 200, guard not blocked.
	rec = agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "good-client/1.0") })
	if rec.Code != http.StatusOK {
		t.Fatalf("clean UA: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestAgentGuardHTTPMonitor proves monitor mode allows and records a match.
func TestAgentGuardHTTPMonitor(t *testing.T) {
	guard := guardrails.NewAgentGuard(guardrails.AgentGuardMonitor, []string{"evil-tool"})
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithAgentGuard(guard))

	rec := agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "Evil-Tool/2.0") })
	if rec.Code != http.StatusOK {
		t.Fatalf("monitor UA: status %d, want 200 (allowed): %s", rec.Code, rec.Body.String())
	}
	if guard.Monitored() != 1 {
		t.Fatalf("monitored = %d, want 1", guard.Monitored())
	}

	// Clean UA: allowed, not recorded.
	rec = agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "good-client/1.0") })
	if rec.Code != http.StatusOK {
		t.Fatalf("monitor clean: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if guard.Monitored() != 1 {
		t.Fatalf("monitored = %d, want 1 (clean UA must not record)", guard.Monitored())
	}
}

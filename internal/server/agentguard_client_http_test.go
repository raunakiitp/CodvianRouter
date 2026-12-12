package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/guardrails"
)

// TestAgentGuardHTTPThirdPartyBlocked proves block mode refuses a known
// third-party agent client at the HTTP layer with the typed 403 code and
// records the refusal (classification + mode) in the audit feed, while
// official and unidentified clients pass.
func TestAgentGuardHTTPThirdPartyBlocked(t *testing.T) {
	guard := guardrails.NewAgentGuard(guardrails.AgentGuardBlock, nil)
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithAgentGuard(guard))

	rec := agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "cursor/0.42.0") })
	if rec.Code != http.StatusForbidden {
		t.Fatalf("third-party block: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "policy_refusal") || !strings.Contains(body, guardrails.RefusalThirdPartyClient) {
		t.Fatalf("body missing typed refusal %s: %s", guardrails.RefusalThirdPartyClient, body)
	}
	if got := srv.guardrails.Stats().SecurityRefusals["agent-guard/third_party/block"]; got != 1 {
		t.Fatalf("audit security refusal = %d, want 1", got)
	}

	// Official client passes.
	rec = agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "codvian-cli/1.0") })
	if rec.Code != http.StatusOK {
		t.Fatalf("official client: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Unidentified client passes block.
	rec = agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "mystery-tool/1.0") })
	if rec.Code != http.StatusOK {
		t.Fatalf("unidentified client in block: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestAgentGuardHTTPStrictRefusesUnidentified proves strict mode refuses
// an unidentified client and an official client still passes.
func TestAgentGuardHTTPStrictRefusesUnidentified(t *testing.T) {
	guard := guardrails.NewAgentGuard(guardrails.AgentGuardStrict, nil)
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithAgentGuard(guard))

	rec := agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "mystery-tool/1.0") })
	if rec.Code != http.StatusForbidden {
		t.Fatalf("strict unidentified: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), guardrails.RefusalUnidentifiedClient) {
		t.Fatalf("body missing typed code %s: %s", guardrails.RefusalUnidentifiedClient, rec.Body.String())
	}
	if got := srv.guardrails.Stats().SecurityRefusals["agent-guard/unidentified/strict"]; got != 1 {
		t.Fatalf("audit security refusal = %d, want 1", got)
	}

	// An official client (via SDK header) passes strict.
	rec = agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("X-Codvian-App", "codvian-vscode") })
	if rec.Code != http.StatusOK {
		t.Fatalf("official client in strict: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestAgentGuardHTTPClientHeadersCannotChangeMode proves a client cannot
// downgrade the guard by sending its own mode-looking header: the mode
// comes from config / the trusted override only.
func TestAgentGuardHTTPClientHeadersCannotChangeMode(t *testing.T) {
	guard := guardrails.NewAgentGuard(guardrails.AgentGuardBlock, nil)
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithAgentGuard(guard))

	rec := agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) {
			req.Header.Set("User-Agent", "cursor/0.42.0")
			req.Header.Set("X-Codvian-Agent-Guard-Mode", "off")
		})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client header downgraded the guard: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

// TestAgentGuardHTTPPerRequestOverride proves a trusted server-side
// per-request override switches the effective mode for one request.
func TestAgentGuardHTTPPerRequestOverride(t *testing.T) {
	guard := guardrails.NewAgentGuard(guardrails.AgentGuardOff, nil)
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithAgentGuard(guard),
		WithAgentGuardModeOverride(func(r *http.Request) (guardrails.AgentGuardMode, bool) {
			if r.Header.Get("X-Trusted-Force-Mode") != "" {
				return guardrails.AgentGuardStrict, true
			}
			return "", false
		}))

	// No override header → guard's own mode (off) → passes.
	rec := agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) { req.Header.Set("User-Agent", "mystery-tool/1.0") })
	if rec.Code != http.StatusOK {
		t.Fatalf("no override: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Trusted override forces strict → unidentified refused.
	rec = agentReq(t, srv, http.MethodGet, "/admin/status", "", "test-key-123", loopbackPeer,
		func(req *http.Request) {
			req.Header.Set("User-Agent", "mystery-tool/1.0")
			req.Header.Set("X-Trusted-Force-Mode", "strict")
		})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("trusted override: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

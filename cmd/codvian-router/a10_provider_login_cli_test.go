package main

// A10.1 item 6 / A10.5 (§L6b2) — provider login, through the REAL CLI
// entry run([...]) against a local httptest gateway standing in for the
// running one. The verb is a thin client of the gateway's own
// provider-login routes (POST /admin/provider/login and the OAuth
// provider start/complete routes), so the code-to-key exchange and the
// encrypted storage are exercised by the SERVER tests
// (internal/server/provider_login_test.go, oauth_provider_routes_test.go);
// the CLI tests below prove the CLI drives those routes over HTTP and
// fails honestly (EOF stdin, no gateway, bad key).

import (
	"strings"
	"testing"
)

// TestRunProviderLoginOpenRouterOverHTTP proves the openrouter login runs
// through the gateway: POST /admin/provider/login starts the flow and the
// pasted code goes back through GET /admin/provider/login/callback.
func TestRunProviderLoginOpenRouterOverHTTP(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))
	b2Stdin(t, "single-use-code\n")

	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfg, "--key", l6bKey, "provider", "login", "openrouter"})
	})
	if code != 0 {
		t.Fatalf("provider login openrouter exit = %d, want 0 (stdout %q stderr %q)", code, out, errOut)
	}
	if !strings.Contains(out, "Open this URL in a browser") || !strings.Contains(out, "https://openrouter.ai/auth?") {
		t.Errorf("login output %q does not show the authorization URL the gateway returned", out)
	}
	g.mu.Lock()
	reqs := append([]l6bRecorded(nil), g.reqs...)
	g.mu.Unlock()
	if len(reqs) != 2 || reqs[0].path != "/admin/provider/login" || reqs[1].path != "/admin/provider/login/callback" {
		t.Fatalf("requests = %+v, want the start request then the callback", reqs)
	}
	if !strings.Contains(reqs[1].query, "code=single-use-code") {
		t.Errorf("callback query %q does not carry the pasted code", reqs[1].query)
	}
}

// TestRunProviderLoginEOFStdin proves an EOF on stdin after a successful
// start is an honest exit 1 with no callback (nothing was exchanged).
func TestRunProviderLoginEOFStdin(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	g := b2NewGateway(t)
	cfg := a10ConfigOnPort(t, a10PortOf(g.srv.URL))
	b2Stdin(t, "") // immediate EOF

	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfg, "--key", l6bKey, "provider", "login", "openrouter"})
	})
	if code != 1 {
		t.Fatalf("provider login openrouter with EOF stdin exit = %d, want 1 (stdout %q stderr %q)", code, out, errOut)
	}
	if !strings.Contains(errOut, "cannot read the authorization code") {
		t.Errorf("EOF stdin stderr %q is not the honest read failure", errOut)
	}
	g.mu.Lock()
	n := len(g.reqs)
	lastPath := ""
	if n > 0 {
		lastPath = g.reqs[n-1].path
	}
	g.mu.Unlock()
	if n != 1 || lastPath != "/admin/provider/login" {
		t.Errorf("requests = %d (last %q), want only the start request (no callback on EOF)", n, lastPath)
	}
}

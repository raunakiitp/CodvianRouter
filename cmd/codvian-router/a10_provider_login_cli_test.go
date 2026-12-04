package main

// A10.1 item 6 - provider login, through the REAL CLI entry (run())
// for the gate and dispatch, and at the exact seams runProviderLogin
// composes for the happy path: the OpenRouterFlow (pointed at a LOCAL
// TEST SERVER standing in for the OAuth endpoints - no network) and
// the registry storage of the exchanged key.
//
// runProviderLogin (main.go, another lane's file) hardcodes the
// production auth base and os.Stdin with no injection seam, so the
// exchange-then-store happy path cannot run through run() itself
// without touching openrouter.ai. The local-server proof below drives
// the same flow + storage calls runProviderLogin drives, in the same
// order.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/providerlogin"
)

// TestRunProviderLoginOpenRouterOnly: the catalog gate through the
// real entry - any catalog id other than openrouter exits 2 with a
// clear message naming openrouter and the add-catalog alternative;
// wrong argument counts are usage errors.
func TestRunProviderLoginOpenRouterOnly(t *testing.T) {
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}
	var code int
	var errOut string
	_, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "login", "groq"})
	})
	if code != 2 {
		t.Fatalf("provider login groq exit = %d, want 2 (stderr %q)", code, errOut)
	}
	if !strings.Contains(errOut, `"openrouter"`) || !strings.Contains(errOut, "add-catalog") {
		t.Errorf("provider login groq stderr %q does not name openrouter and the add-catalog fallback", errOut)
	}
	for _, args := range [][]string{
		{"provider", "login"},
		{"provider", "login", "openrouter", "extra"},
	} {
		_, errOut = a10CaptureOutput(t, func() {
			code = run(args)
		})
		if code != 2 {
			t.Errorf("provider login %v exit = %d, want 2 (stderr %q)", args, code, errOut)
		}
	}
}

// TestRunProviderLoginHeadlessPromptsAndReadsStdin: through the real
// entry, `provider login openrouter` starts the headless flow (the
// authorization URL points at OpenRouter's real auth host with the
// PKCE challenge and a state), prints the paste prompt, and an EOF on
// stdin is an honest exit 1 with nothing stored.
func TestRunProviderLoginHeadlessPromptsAndReadsStdin(t *testing.T) {
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}
	// os.Stdin -> immediate EOF (piped, closed).
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	_ = w.Close()
	oldStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = oldStdin }()

	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "login", "openrouter"})
	})
	if code != 1 {
		t.Fatalf("provider login openrouter with EOF stdin exit = %d, want 1 (stdout %q, stderr %q)", code, out, errOut)
	}
	if !strings.Contains(out, "Open this URL in a browser") || !strings.Contains(out, "https://openrouter.ai/auth?") {
		t.Errorf("login output %q does not show the headless authorization URL", out)
	}
	if !strings.Contains(out, "code_challenge_method=S256") || !strings.Contains(out, "state=") {
		t.Errorf("authorization URL %q is not a PKCE headless URL", out)
	}
	if !strings.Contains(errOut, "cannot read the authorization code") {
		t.Errorf("EOF stdin stderr %q is not the honest read failure", errOut)
	}
	cfgPath, err := resolveConfigPath("")
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	if cfg, err := os.ReadFile(cfgPath); err == nil && strings.Contains(string(cfg), "sk-or-") {
		t.Errorf("a failed login stored an OpenRouter key in the config")
	}
}

// a10OAuthMock stands in for OpenRouter's auth endpoints on loopback:
// the exchange redeems the fixed single-use code for a fixed key.
func a10OAuthMock(t *testing.T) *httptest.Server {
	t.Helper()
	var issued int64
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/keys" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Code                string `json:"code"`
			CodeVerifier        string `json:"code_verifier"`
			CodeChallengeMethod string `json:"code_challenge_method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.Code != "single-use-code" || body.CodeChallengeMethod != "S256" || body.CodeVerifier == "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad exchange request"})
			return
		}
		issued++
		_ = json.NewEncoder(w).Encode(map[string]string{"key": fmt.Sprintf("sk-or-mock-%08d", issued)})
	}))
}

// TestRunProviderLoginHappyPathAgainstLocalServer proves the exchange
// and the storage the happy path performs: the PKCE flow stands up a
// headless authorization URL at the local auth server, the pasted
// code exchanges for the account key, and the key lands in the
// encrypted registry (never as plaintext in the config) as an
// OpenRouter provider; a second login joins the pool as another
// account instead of duplicating the provider.
func TestRunProviderLoginHappyPathAgainstLocalServer(t *testing.T) {
	authMock := a10OAuthMock(t)
	defer authMock.Close()
	upstream := a10ProviderUpstream()
	defer upstream.Close()
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}

	// The exact flow construction runProviderLogin performs, with the
	// test-only AuthBase override pointing at the local OAuth mock.
	flow := &providerlogin.OpenRouterFlow{AuthBase: authMock.URL}
	started, err := flow.Start(providerlogin.OpenRouterStartOptions{KeyLabel: "Codvian Router"})
	if err != nil {
		t.Fatalf("flow.Start: %v", err)
	}
	if !started.Headless || !strings.HasPrefix(started.AuthorizationURL, authMock.URL+"/auth?") {
		t.Fatalf("started flow = %+v, want a headless URL at the local auth server", started)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	key, err := flow.Exchange(ctx, started.State, "single-use-code")
	if err != nil {
		t.Fatalf("flow.Exchange: %v", err)
	}
	if !strings.HasPrefix(key, "sk-or-mock-") {
		t.Fatalf("exchanged key = %q, want a mock account key", key)
	}

	// The storage runProviderLogin performs for a first login: the
	// key is live-tested against the upstream (the local mock) and
	// stored encrypted.
	reg, cfgPath, err := openRegistry(options{})
	if err != nil {
		t.Fatalf("openRegistry: %v", err)
	}
	p, err := reg.AddCatalogWithOptions(ctx, "openrouter", key, provider.CatalogAddOptions{BaseURL: upstream.URL})
	if err != nil {
		t.Fatalf("AddCatalogWithOptions: %v", err)
	}
	if p.CatalogID != "openrouter" || p.BaseURL != upstream.URL {
		t.Errorf("stored provider = %s (%s), want the openrouter catalog provider at the mock", p.CatalogID, p.BaseURL)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile config: %v", err)
	}
	if strings.Contains(string(raw), key) {
		t.Errorf("the exchanged account key is stored as plaintext in the config")
	}
	if cfg := a10LoadConfig(t); len(cfg.Providers) != 1 {
		t.Errorf("providers = %d, want 1 after the first login", len(cfg.Providers))
	}

	// A second login joins the existing provider's key pool as
	// another account, exactly like runProviderLogin's pool branch.
	flow2 := &providerlogin.OpenRouterFlow{AuthBase: authMock.URL}
	started2, err := flow2.Start(providerlogin.OpenRouterStartOptions{})
	if err != nil {
		t.Fatalf("flow2.Start: %v", err)
	}
	key2, err := flow2.Exchange(ctx, started2.State, "single-use-code")
	if err != nil {
		t.Fatalf("flow2.Exchange: %v", err)
	}
	reg2, _, err := openRegistry(options{})
	if err != nil {
		t.Fatalf("openRegistry 2: %v", err)
	}
	if _, err := reg2.AddKey(ctx, p.ID, key2, provider.KeyRolePreferred); err != nil {
		t.Fatalf("AddKey: %v", err)
	}
	pr, ok := reg2.Get(p.ID)
	if !ok {
		t.Fatalf("provider %s vanished from the registry", p.ID)
	}
	if len(pr.Keys) != 2 {
		t.Errorf("key pool = %d accounts, want 2 after the second login", len(pr.Keys))
	}
}

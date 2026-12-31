package main

// Lane B5 production wiring regression — an EXECUTION guard, not a
// source-text scan.
//
// The old guard read main.go and looked for the substring
// "InstallWebExecClientFactoryFromConfig(". That proves nothing: it
// cannot see a call placed AFTER client construction, a wrong
// argument, or a dead branch. This guard instead builds the real
// production stack (openStack — the same constructor runServe and
// eval use, which is where the install call lives), then asks the
// stack for the STARTUP client it built for a WebCookie catalog
// origin:
//
//   - provider "webprov" has base_url <loopback>/webexec/chatgpt-web,
//     i.e. a webexec dispatch origin (see webexec.DispatchURLFor);
//   - openStack installs the WebExecClientFactory on the registry
//     BEFORE its clients loop (main.go: install call, then
//     clients := make(...) → reg.ClientFor/ClientForKey);
//   - so the startup client must be a *webexec.WebExecClient and a
//     real chat through it must execute on the web surface (the mock
//     surface contract, loopback only), not POST the dispatch URL as
//     a plain OpenAI HTTP request.
//
// Bite proof (ordering, not text): move the
// InstallWebExecClientFactoryFromConfig call in main.go to AFTER the
// clients loop and this test fails — the startup client is the plain
// base-factory client, the type assertion reports a *provider client
// and the chat attempt hits the dispatch URL as HTTP (the mock surface
// only speaks /api/chat, so the request fails). Restore the call
// before the loop and it passes.
//
// MCP limitation, stated honestly: the `mcp` stdio command builds a
// registry via openRegistry() and never constructs a provider client
// (no ClientFor / ClientForKey / ClientFactory call anywhere in
// doctor_configure_mcp.go or internal/mcp), so there is no client for
// a factory install to affect on that path. This guard therefore
// covers the openStack (serve/eval) path only — the path that
// actually builds clients.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/crypto"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/webexec"
)

// b5GuardSurface is the mock web surface the dispatch origin points at.
// It speaks the mock-surface contract: POST /api/chat → {"content":...}
// with the replayed session cookie. Anything else is a 404, so a plain
// HTTP client posted at the dispatch URL cannot accidentally "pass".
type b5GuardSurface struct {
	mu     sync.Mutex
	server *httptest.Server
	token  string
	hits   int
	bodies []string
}

func newB5GuardSurface(token string) *b5GuardSurface {
	m := &b5GuardSurface{token: token}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.hits++
		m.bodies = append(m.bodies, string(body))
		if r.Method != http.MethodPost || r.URL.Path != "/api/chat" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		cookie, err := r.Cookie("mocksid")
		if err != nil || cookie.Value != m.token {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"stale session"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":"webexec guard reply","model":"guard-model"}`))
	}))
	return m
}

func (m *b5GuardSurface) URL() string { return m.server.URL }

func (m *b5GuardSurface) hitCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits
}

// sawPrompt reports whether any request body the surface received
// carries the guard's chat prompt — proof the chat payload itself
// reached the web surface, not merely that some request did.
func (m *b5GuardSurface) sawPrompt(prompt string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.bodies {
		if strings.Contains(b, prompt) {
			return true
		}
	}
	return false
}

// TestProductionStackWiresWebExecClientFactoryBeforeClients is the
// execution guard: the startup client openStack built for a WebCookie
// dispatch origin must be webexec-backed, and a chat through it must
// reach the web surface. A factory installed after client construction
// (the ordering defect this lane fixes) fails both assertions.
func TestProductionStackWiresWebExecClientFactoryBeforeClients(t *testing.T) {
	const catalogID = "chatgpt-web" // a WebCookie catalog surface (chatgpt.com)
	const token = "b5-guard-session"

	surface := newB5GuardSurface(token)
	t.Cleanup(surface.server.Close)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	dispatchURL, err := webexec.DispatchURLFor(surface.URL(), catalogID)
	if err != nil {
		t.Fatalf("build dispatch URL: %v", err)
	}

	cfgJSON, err := json.Marshal(map[string]any{
		"version":  1,
		"listen":   "127.0.0.1:20128",
		"data_dir": dataDir,
		"providers": []map[string]any{{
			"id":          "webprov",
			"name":        "webprov",
			"base_url":    dispatchURL,
			"wire_format": "openai",
			"enabled":     true,
			"models":      []map[string]any{{"id": "guard-model"}},
			"quota_hint":  -1,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, cfgJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	// The real production stack: openStack runs the production install
	// call and then builds the startup clients.
	st, err := openStack(options{configPath: cfgPath})
	if err != nil {
		t.Fatalf("openStack: %v", err)
	}
	t.Cleanup(func() {
		st.syncCachesOnShutdown(context.Background())
		if st.asyncLed != nil {
			st.asyncLed.Close()
		}
		if st.led != nil {
			_ = st.led.Close()
		}
		if st.feedback != nil {
			_ = st.feedback.Close()
		}
	})

	// The startup client the stack built for the dispatch origin. This
	// map is populated by openStack's reg.ClientFor call, so it is the
	// production ordering under test.
	startup, ok := st.clients[router.ClientKey("webprov", "")]
	if !ok {
		keys := make([]string, 0, len(st.clients))
		for k := range st.clients {
			keys = append(keys, k)
		}
		t.Fatalf("openStack built no startup client for provider \"webprov\" (clients: %v)", keys)
	}
	if _, webBacked := startup.(*webexec.WebExecClient); !webBacked {
		t.Fatalf("the startup client for a webexec dispatch origin is %T, not a *webexec.WebExecClient: the WebExecClientFactory was NOT installed before the clients were built (install call missing, after the loop, or wired to the wrong registry)", startup)
	}

	// Prove the client actually executes through the web surface: seed
	// the operator session into the SAME vault-backed store the install
	// built (same data dir ⇒ same Vault ⇒ the sealed blob loads), then
	// chat.
	vault, err := crypto.New(dataDir)
	if err != nil {
		t.Fatalf("open the data-dir vault: %v", err)
	}
	store := webexec.NewSessionStore(vault)
	if err := store.Save(catalogID, &webexec.SessionState{
		Cookies: []webexec.Cookie{{Name: "mocksid", Value: token, Domain: "127.0.0.1", Path: "/"}},
	}); err != nil {
		t.Fatalf("seed session state: %v", err)
	}

	resp, err := startup.Chat(context.Background(), provider.ChatRequest{
		Model:    "guard-model",
		Messages: []provider.Message{{Role: "user", Content: "does the factory reach the web surface?"}},
	})
	if err != nil {
		t.Fatalf("chat through the startup client: %v (the webexec factory did not route the web origin to the web surface)", err)
	}
	if resp == nil || resp.Content != "webexec guard reply" {
		t.Fatalf("startup client answered %+v, want the mock web surface's content", resp)
	}
	if surface.hitCount() == 0 {
		t.Fatal("the web surface was never hit: the client did not execute through webexec")
	}
	if !surface.sawPrompt("does the factory reach the web surface?") {
		t.Fatal("the web surface never received the chat prompt: the payload did not execute through webexec")
	}
}

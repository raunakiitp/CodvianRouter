// Package server — web-exec bridge (A3 Item 4).
//
// This file is the ONLY server-side wiring for the web-cookie executor
// harness (internal/webexec). It deliberately does NOT touch the shared
// Server struct, the provider registry, or the OAuth connection store:
// the per-Server web-exec state lives in a side table keyed by the
// *Server pointer, created lazily on first use, exactly like the
// OAuth store's lazy vault handling in oauth_conn.go.
//
// What it wires:
//
//   - WebExecSessionStore: the vault-backed session-state store. When
//     the server has a data dir, the store seals every captured browser
//     session state with the per-data-dir Vault (Argon2id-derived key)
//     following the oauth_conn.go sealing conventions; with no data dir
//     the store is memory-only.
//   - WebExecExecutor: the ready-to-use executor for one of the 37
//     WebCookie catalog IDs over that store. Production wiring never
//     sets the mock-contract flag, so a provider whose web-session
//     endpoint is not officially documented REFUSES to execute live
//     (webexec.ErrEndpointUndocumented) — no invented URLs, ever.
//   - WebExecClientFactory: a provider.ClientFactory wrapper that
//     routes WebCookie catalog origins to a webexec-backed
//     provider.Client (401 on stale session state, 429 passthrough via
//     provider.RateLimitError) while every other provider keeps the
//     base factory untouched.
//
// Security posture (unchanged from the harness): no MITM, no root-CA,
// no stealth tricks. The operator hands over their own session state;
// stale state is a loud 401, quota is a real 429.
package server

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/crypto"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/webexec"
)

// webexecBridge is the per-Server web-exec wiring state.
type webexecBridge struct {
	mu    sync.Mutex
	store *webexec.SessionStore
}

var (
	webexecBridgeMu sync.Mutex
	webexecBridges  = map[*Server]*webexecBridge{}
)

// webexecBridgeFor returns (creating on first use) the web-exec state
// for a Server. A hand-built &Server{} in tests gets a memory-only
// store, same as the OAuth store's nil-vault path.
func (s *Server) webexecBridgeFor() *webexecBridge {
	webexecBridgeMu.Lock()
	defer webexecBridgeMu.Unlock()
	b, ok := webexecBridges[s]
	if !ok {
		var vault *crypto.Vault
		if s.cfg != nil && s.cfg.DataDir != "" {
			if v, err := crypto.New(s.cfg.DataDir); err == nil {
				vault = v
			}
		}
		b = &webexecBridge{store: webexec.NewSessionStore(vault)}
		webexecBridges[s] = b
	}
	return b
}

// WebExecSessionStore returns the server's vault-backed web session
// store (one per Server instance; memory-only without a data dir).
func (s *Server) WebExecSessionStore() *webexec.SessionStore {
	return s.webexecBridgeFor().store
}

// WebExecExecutor returns the executor for one of the 37 WebCookie
// catalog IDs, wired to the server's session store. Production wiring:
// real origins, no mock contract — surfaces without an officially
// documented endpoint refuse to execute (honest TODO in the harness),
// which is exactly the behavior until a verified live capture exists.
func (s *Server) WebExecExecutor(catalogID string) (webexec.Executor, error) {
	return webexec.New(catalogID, s.WebExecSessionStore())
}

// WebExecImportSession stores an operator-provided session state for a
// catalog ID (the operator's own session, by their own choice). The
// state is validated and vault-sealed by the store.
func (s *Server) WebExecImportSession(catalogID string, state *webexec.SessionState) error {
	return s.WebExecSessionStore().Save(catalogID, state)
}

// InstallWebExecClientFactory wraps the registry's client factory so
// WebCookie catalog origins (dispatch URLs and web origins) resolve to
// webexec-backed clients through the server's session store, while
// every other provider keeps the base factory untouched. Called once
// in production after the Server exists (main.go), mirroring
// InstallOAuthProviderResolver's ordering: the registry is built first,
// the server second, then the bridge is installed.
// Honesty: production wiring never sets the mock-contract flag, so a
// provider whose web-session endpoint is not officially documented
// refuses to execute live (webexec.ErrEndpointUndocumented) — no
// invented URLs, ever.
func InstallWebExecClientFactory(reg *provider.Registry, srv *Server) {
	base := reg.ClientFactory()
	reg.SetClientFactory(WebExecClientFactory(base, srv.WebExecSessionStore()))
}

// InstallWebExecClientFactoryFromConfig installs the WebExecClientFactory
// wrapper on the registry before any upstream client is built, using
// dataDir for the vault-backed session store. This is the openStack()
// path where the *Server does not yet exist but the factory must be
// installed before ClientFor/ClientForKey build the startup clients.
func InstallWebExecClientFactoryFromConfig(reg *provider.Registry, dataDir string) {
	base := reg.ClientFactory()
	var vault *crypto.Vault
	if dataDir != "" {
		if v, err := crypto.New(dataDir); err == nil {
			vault = v
		}
	}
	reg.SetClientFactory(WebExecClientFactory(base, webexec.NewSessionStore(vault)))
}

// WebExecClientFactory wraps a base provider.ClientFactory. Web-cookie
// providers reach it two ways, both resolved to a webexec-backed
// provider.Client:
//
//   - Dispatch base URLs (<origin>/webexec/<catalog-id>, see
//     webexec.DispatchURLFor): the per-ID route used by registry adds
//     through the ToS gate (CatalogAddOptions.BaseURL). On a loopback
//     origin the executor runs the mock-surface contract (tests /
//     simulated wiring); any other origin keeps the documented-
//     endpoint-or-refusal rule — no invented URLs.
//   - Plain base URLs matching one of the 37 WebCookie web origins
//     (scheme+host compare): the per-origin route. Where two surfaces
//     share a host (chatgpt-web / chatgpt-web-codex on chatgpt.com)
//     the sorted-first ID wins, so per-ID routing for those goes
//     through the dispatch route instead.
//
// Everything else goes to the base factory untouched. A nil base falls
// back to the provider default (NewClient with plain auth headers).
func WebExecClientFactory(base provider.ClientFactory, store *webexec.SessionStore) provider.ClientFactory {
	return func(baseURL, apiKey string, authHeaders map[string]string, wireFormat string) (provider.Client, error) {
		// Dispatch route: the base URL names its catalog ID exactly.
		if id, ok := webexec.SurfaceIDForDispatchURL(baseURL); ok {
			origin := webexec.DispatchOrigin(baseURL)
			var opts []webexec.Option
			if webexec.IsLoopbackOrigin(origin) {
				// Loopback origin = mock web surface: run the
				// mock-surface contract with a plain client (the
				// SSRF guard would refuse loopback).
				opts = append(opts,
					webexec.WithBaseURL(origin),
					webexec.WithMockContract(),
					webexec.WithHTTPClient(&http.Client{Timeout: 60 * time.Second}),
				)
			}
			// Non-loopback: production wiring — no base override, no
			// mock contract; the executor uses the SSRF-guarded client
			// and refuses surfaces without a documented endpoint.
			return webexec.NewWebExecClient(id, store, opts...)
		}
		// Origin route: the base URL matches a WebCookie web origin.
		if id := webexecSurfaceIDForBaseURL(baseURL); id != "" {
			// The web origin match is by construction a WebCookie
			// catalog entry; the executor validates the ID again.
			return webexec.NewWebExecClient(id, store)
		}
		if base != nil {
			return base(baseURL, apiKey, authHeaders, wireFormat)
		}
		return provider.NewClient(baseURL, apiKey, provider.WithAuthHeaders(authHeaders), provider.WithWireFormat(wireFormat))
	}
}

// webexecSurfaceIDForBaseURL matches a base URL against the 37 WebCookie
// surfaces' web origins (scheme + host compare; origin paths like
// m365.cloud.microsoft/chat are normalized to the host). Returns ""
// when nothing matches.
func webexecSurfaceIDForBaseURL(baseURL string) string {
	host := ""
	if u, err := url.Parse(baseURL); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	if host == "" {
		return ""
	}
	for _, id := range webexec.CatalogIDsWithWebExec() {
		surface, err := webexec.Surface(id)
		if err != nil {
			continue
		}
		if u, err := url.Parse(surface.WebOrigin); err == nil && strings.EqualFold(u.Hostname(), host) {
			return id
		}
	}
	return ""
}

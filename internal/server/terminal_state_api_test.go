// Lane G8 acceptance at the HTTP surface: GET /api/terminal-credentials
// lists the persistent terminal credential states and POST
// /api/terminal-credentials/clear clears one credential / one
// provider's keys / all against the engine — 404 when nothing is
// terminal, 400 on a bad body, 405 on the wrong method. The engine is
// real (router.Engine): a 402 attempt marks the credential terminal,
// so the list and the clear exercise the production path end to end.
package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// termFailClient fails every chat with a fixed error (a dead credential).
type termFailClient struct{ err error }

func (c *termFailClient) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return nil, c.err
}
func (c *termFailClient) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return nil, c.err
}
func (c *termFailClient) ListModels(ctx context.Context) ([]string, error) { return nil, nil }
func (c *termFailClient) TestKey(ctx context.Context) error                { return nil }

// termOKClient always serves one content string.
type termOKClient struct{ content string }

func (c *termOKClient) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: c.content}, nil
}
func (c *termOKClient) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return c.Chat(ctx, req)
}
func (c *termOKClient) ListModels(ctx context.Context) ([]string, error) { return nil, nil }
func (c *termOKClient) TestKey(ctx context.Context) error                { return nil }

// terminalAPITestEngine returns a real engine with one dead credential
// (p1, a 402) already marked terminal and a healthy p2.
func terminalAPITestEngine(t *testing.T) *router.Engine {
	t.Helper()
	eng := router.NewEngine(
		map[string]provider.Client{
			"p1": &termFailClient{err: &provider.QuotaError{StatusCode: 402, Body: "insufficient_quota"}},
			"p2": &termOKClient{content: "ok"},
		},
		nil,
		router.Config{HedgeDelay: -1, TerminalStateStorePath: filepath.Join(t.TempDir(), "terminal.json")},
	)
	t.Cleanup(eng.Stop)
	chain := []router.Attempt{{ProviderID: "p1", Model: "m"}, {ProviderID: "p2", Model: "m"}}
	if _, _, err := eng.ChatWithChain(context.Background(), chain, provider.ChatRequest{Model: "m"}); err != nil {
		t.Fatalf("seeding a terminal credential: %v", err)
	}
	if got := eng.TerminalCredentialStates(); len(got) != 1 {
		t.Fatalf("seed: want one terminal state, got %+v", got)
	}
	return eng
}

func TestTerminalStateAPI(t *testing.T) {
	eng := terminalAPITestEngine(t)
	srv := newTestServer(t, eng)

	// GET lists the dead credential.
	rec := httptest.NewRecorder()
	srv.handleTerminalCredentials(rec, httptest.NewRequest(http.MethodGet, "/api/terminal-credentials", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "p1") || !strings.Contains(body, "credits_exhausted") {
		t.Fatalf("GET body missing the terminal row: %s", body)
	}

	// Clear the provider's terminal keys (key_id omitted -> provider-wide).
	rec = httptest.NewRecorder()
	srv.handleTerminalCredentialClear(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials/clear",
		strings.NewReader(`{"provider_id":"p1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear provider status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if got := eng.TerminalCredentialStates(); len(got) != 0 {
		t.Fatalf("terminal states after clear = %+v, want empty", got)
	}

	// Clearing the same provider again: nothing terminal -> 404.
	rec = httptest.NewRecorder()
	srv.handleTerminalCredentialClear(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials/clear",
		strings.NewReader(`{"provider_id":"p1"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("clear already-clear status = %d, want 404", rec.Code)
	}

	// Bad body 400; missing provider 400; wrong method 405.
	rec = httptest.NewRecorder()
	srv.handleTerminalCredentialClear(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials/clear", strings.NewReader(`{nope`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status = %d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.handleTerminalCredentialClear(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials/clear", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty clear status = %d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.handleTerminalCredentials(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method status = %d, want 405", rec.Code)
	}

	// All: re-seed a terminal credential then clear all -> 200, empty.
	eng2 := terminalAPITestEngine(t)
	srv2 := newTestServer(t, eng2)
	rec = httptest.NewRecorder()
	srv2.handleTerminalCredentialClear(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials/clear",
		strings.NewReader(`{"all":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear all status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if got := eng2.TerminalCredentialStates(); len(got) != 0 {
		t.Fatalf("terminal states after clear-all = %+v, want empty", got)
	}
}

// TestTerminalStateAPIEngineWithoutBacking pins the honest 501: an
// engine with neither the reporter nor the clearer cannot answer.
func TestTerminalStateAPIEngineWithoutBacking(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	rec := httptest.NewRecorder()
	srv.handleTerminalCredentials(rec, httptest.NewRequest(http.MethodGet, "/api/terminal-credentials", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("engine without reporter status = %d, want 501", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.handleTerminalCredentialClear(rec, httptest.NewRequest(http.MethodPost, "/api/terminal-credentials/clear",
		strings.NewReader(`{"all":true}`)))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("engine without clearer status = %d, want 501", rec.Code)
	}
}

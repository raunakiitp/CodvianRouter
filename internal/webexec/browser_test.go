package webexec

import (
	"context"
	"strings"
	"testing"
)

// TestBrowserDriverLaunchLoadClose is the headless-browser driver test:
// the registered real chromedp driver launches headless Chrome, loads a
// page (here a loopback mock origin — never a live provider), captures the
// browser's storage state (cookie + localStorage) after the operator
// login, and closes cleanly. Idempotent close must also succeed.
//
// The driver is reached through the harness seam by its registered name
// "chromedp", proving non-test code registers it via
// RegisterBrowserFactory. The operator login is simulated by navigating
// the real browser to the mock surface's login page, which sets the mock
// session cookie exactly as a real provider login would.
func TestBrowserDriverLaunchLoadClose(t *testing.T) {
	factory, ok := BrowserFactory(chromedpDriverName)
	if !ok {
		t.Fatalf("%q driver not registered by non-test code (register via RegisterBrowserFactory)", chromedpDriverName)
	}
	surface := newMockWebSurface()
	defer surface.close()

	bs, err := factory(context.Background())
	if err != nil {
		t.Fatalf("launch browser: %v", err)
	}
	defer func() {
		if err := bs.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	}()

	// Operator login: navigate the real browser to the mock's login page.
	driver, ok := bs.(*chromedpSession)
	if !ok {
		t.Fatalf("factory returned %T, want *chromedpSession", bs)
	}
	loginURL := surface.URL() + "/login?token=" + mockValidToken
	if err := driver.navigate(context.Background(), loginURL); err != nil {
		t.Fatalf("operator login navigation: %v", err)
	}

	// Load: the browser is on the mock origin; import the storage state
	// (the browser must have the cookie and page loaded to capture).
	state, err := bs.ImportStorageState(context.Background(), surface.URL())
	if err != nil {
		t.Fatalf("import storage state: %v", err)
	}
	if len(state.Cookies) == 0 {
		t.Fatal("captured no cookies after the mock login")
	}
	if got := state.Cookies[0].Value; got != mockValidToken {
		t.Fatalf("captured cookie value = %q, want %q", got, mockValidToken)
	}
	if err := state.Validate(); err != nil {
		t.Fatalf("captured state invalid: %v", err)
	}

	// Clean close: first close succeeds, second close is a no-op that
	// still succeeds (idempotent), and no resource is leaked.
	if err := bs.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := bs.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

// TestBrowserDriverCapturesExecutesLoopback proves the real chromedp
// driver's captured state flows into the store and then drives a real
// executor execution through the mocked contract. Everything stays on
// loopback: the executor's WebOrigin is the mock surface, so no live
// provider origin is ever touched (CaptureSessionState resolves the
// catalog's real WebOrigin — that path is exercised by
// TestCaptureSeamRegistersDriver with the seam driver instead).
func TestBrowserDriverCapturesExecutesLoopback(t *testing.T) {
	factory, ok := BrowserFactory(chromedpDriverName)
	if !ok {
		t.Fatalf("%q driver not registered by non-test code", chromedpDriverName)
	}
	surface := newMockWebSurface()
	defer surface.close()

	bs, err := factory(context.Background())
	if err != nil {
		t.Fatalf("launch browser: %v", err)
	}
	defer bs.Close()
	driver := bs.(*chromedpSession)
	if err := driver.navigate(context.Background(), surface.URL()+"/login?token="+mockValidToken); err != nil {
		t.Fatalf("operator login navigation: %v", err)
	}
	state, err := bs.ImportStorageState(context.Background(), surface.URL())
	if err != nil {
		t.Fatalf("import storage state: %v", err)
	}

	// Captured state is storable (as after a real capture).
	store := NewSessionStore(nil)
	if err := store.Save("chatgpt-web", state); err != nil {
		t.Fatalf("save captured state: %v", err)
	}
	// ...and executable through the real executor (mock contract).
	ex, err := New("chatgpt-web", store, WithBaseURL(surface.URL()), WithMockContract(), WithHTTPClient(surface.server.Client()))
	if err != nil {
		t.Fatalf("new executor: %v", err)
	}
	res, err := ex.Execute(context.Background(), ExecuteRequest{Prompt: "captured through seam"})
	if err != nil {
		t.Fatalf("execute captured session: %v", err)
	}
	if res.Content == "" {
		t.Fatal("empty content from captured session")
	}
	if !strings.Contains(res.Content, "captured through seam") {
		t.Fatalf("content = %q, want the prompt echoed back", res.Content)
	}
}

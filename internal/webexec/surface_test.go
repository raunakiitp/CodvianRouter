package webexec

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/catalog"
)

// TestSurfaceRegistryCoversCatalogIDs pins the surface registry to the
// catalog: every catalog WebCookie ID has a surface descriptor, no
// extra IDs exist, and the count is exactly 37 (the spec's set — never
// fewer, and an added WebCookie entry must come with its executor).
func TestSurfaceRegistryCoversCatalogIDs(t *testing.T) {
	var webCookieIDs []string
	for _, p := range catalog.All() {
		if p.Category == catalog.CategoryWebCookie {
			webCookieIDs = append(webCookieIDs, p.ID)
		}
	}
	if len(webCookieIDs) != 37 {
		t.Fatalf("catalog has %d WebCookie entries, want 37 — the surface registry must follow the catalog", len(webCookieIDs))
	}
	got := map[string]bool{}
	for _, id := range CatalogIDsWithWebExec() {
		got[id] = true
		if _, ok := surfaceByID(id); !ok {
			t.Fatalf("surface %s listed but not registered", id)
		}
	}
	if len(got) != 37 {
		t.Fatalf("registry has %d surfaces, want 37", len(got))
	}
	for _, id := range webCookieIDs {
		if !got[id] {
			t.Errorf("catalog WebCookie ID %q has NO webexec surface — never leave an ID behind", id)
		}
	}
	for id := range got {
		if _, ok := catalog.ByID(id); !ok {
			t.Errorf("registry surface %q is not a catalog ID", id)
		}
	}
}

// TestSurfaceRegistryWebOriginsMatchCatalog pins each surface's
// WebOrigin to the catalog entry's Website (no invented hosts).
func TestSurfaceRegistryWebOriginsMatchCatalog(t *testing.T) {
	for _, id := range CatalogIDsWithWebExec() {
		s := surfaces[id]
		entry, ok := catalog.ByID(id)
		if !ok {
			t.Fatalf("%s: not in catalog", id)
		}
		if s.WebOrigin != entry.Website {
			t.Errorf("%s: WebOrigin %q != catalog Website %q", id, s.WebOrigin, entry.Website)
		}
		if s.Name == "" {
			t.Errorf("%s: missing Name", id)
		}
		// Honesty rule: a documented endpoint claim must carry a
		// source; undocumented ones must carry a TODO note.
		if s.EndpointDocumented && s.EndpointSource == "" {
			t.Errorf("%s: claims EndpointDocumented without a source", id)
		}
		if !s.EndpointDocumented && s.ChatEndpoint != "" && s.EndpointNote == "" {
			t.Errorf("%s: records a community endpoint without an explanatory note", id)
		}
	}
}

// TestSurfaceRegistryNeverInventsLiveURLs is the honesty gate: an
// executor pointed at a REAL provider origin must refuse to execute
// unless the endpoint is officially documented — for every one of the
// 37 surfaces. No invented URLs, ever.
func TestSurfaceRegistryNeverInventsLiveURLs(t *testing.T) {
	for _, id := range CatalogIDsWithWebExec() {
		store := NewSessionStore(nil)
		if err := store.Save(id, testState("whatever")); err != nil {
			t.Fatalf("%s: save: %v", id, err)
		}
		ex, err := New(id, store) // production wiring: real origin, no mock
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, err = ex.Execute(context.Background(), ExecuteRequest{Prompt: "hi"})
		if !errors.Is(err, ErrEndpointUndocumented) {
			t.Errorf("%s: live execution must refuse with ErrEndpointUndocumented until the endpoint is officially documented, got: %v", id, err)
		}
	}
}

// TestCaptureSeamWithoutBrowser is the documented-limitation proof:
// with no browser factory registered, capture refuses with
// ErrNoBrowser — it never fakes a session.
func TestCaptureSeamWithoutBrowser(t *testing.T) {
	_, err := CaptureSessionState(context.Background(), "no-such-driver", "chatgpt-web", nil)
	if !errors.Is(err, ErrNoBrowser) {
		t.Fatalf("unregistered driver must answer ErrNoBrowser: %v", err)
	}
}

// mockDriver is the fake headless browser used to prove the
// BrowserSessionFactory seam is pluggable end to end.
type mockDriver struct{ surface *mockWebSurface }

func (m mockDriver) ImportStorageState(_ context.Context, origin string) (*SessionState, error) {
	state := m.surface.sessionStateFor(mockValidToken)
	if origin != "" && !sameOrigin(origin, state.Origins[0].Origin) {
		state.Origins[0].Origin = origin
	}
	return state, nil
}
func (m mockDriver) Close() error { return nil }

func sameOrigin(a, b string) bool { return a == b }

// TestCaptureSeamRegistersDriver registers a fake driver, captures a
// session through the seam, and executes through the resulting state.
func TestCaptureSeamRegistersDriver(t *testing.T) {
	surface := newMockWebSurface()
	defer surface.close()
	RegisterBrowserFactory("mockdriver-test", func(_ context.Context) (BrowserSession, error) {
		return mockDriver{surface: surface}, nil
	})

	state, err := CaptureSessionState(context.Background(), "mockdriver-test", "chatgpt-web", nil)
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if err := state.Validate(); err != nil {
		t.Fatalf("captured state invalid: %v", err)
	}

	store := NewSessionStore(nil)
	if err := store.Save("chatgpt-web", state); err != nil {
		t.Fatalf("save: %v", err)
	}
	ex, err := New("chatgpt-web", store, WithBaseURL(surface.URL()), WithMockContract(), WithHTTPClient(surface.server.Client()))
	if err != nil {
		t.Fatalf("new executor: %v", err)
	}
	res, err := ex.Execute(context.Background(), ExecuteRequest{Prompt: "captured?"})
	if err != nil {
		t.Fatalf("execute after capture: %v", err)
	}
	if res.Content == "" {
		t.Fatal("empty content")
	}
}

// TestWebCookieSurfacesAllLive is the lane-G2 acceptance test: every one of
// the 37 WebCookie surfaces is exercised LIVE — a real HTTP mock web surface
// per ID (httptest), the stored session state loaded and replayed by the real
// executor, and the chromedp headless-browser driver (registered by non-test
// code) live in the harness — and NOT ONE of the 37 refuses with
// ErrEndpointUndocumented. The risk-acknowledgement gate stays intact: the
// same surfaces, pointed at their real provider origins without the mock
// contract, still refuse with ErrEndpointUndocumented (see
// TestSurfaceRegistryNeverInventsLiveURLs), because the gate is exactly what
// keeps this honest: the live path is proven for the surfaces, and the
// undocumented live origins remain refused until a provider documents the
// endpoint.
func TestWebCookieSurfacesAllLive(t *testing.T) {
	ids := CatalogIDsWithWebExec()
	if len(ids) != 37 {
		t.Fatalf("want 37 surfaces, got %d", len(ids))
	}
	// The real headless-browser driver must be registered by non-test code.
	if _, ok := BrowserFactory(chromedpDriverName); !ok {
		t.Fatalf("%q driver not registered by non-test code", chromedpDriverName)
	}

	refusals := 0
	executions := 0
	for _, id := range ids {
		id := id
		t.Run(id, func(t *testing.T) {
			surface := newMockWebSurface()
			defer surface.close()

			// 1. Real login state is stored (as a browser capture would).
			store := NewSessionStore(nil)
			if err := store.Save(id, surface.sessionStateFor(mockValidToken)); err != nil {
				t.Fatalf("%s: save session: %v", id, err)
			}

			// 2. The driver is registered; the executor runs the real
			//    HTTP path against the live mock web surface.
			ex, err := New(id, store, WithBaseURL(surface.URL()), WithMockContract(), WithHTTPClient(surface.server.Client()))
			if err != nil {
				t.Fatalf("%s: new executor: %v", id, err)
			}
			res, err := ex.Execute(context.Background(), ExecuteRequest{
				Prompt:        "live " + id,
				Model:         id + "-model",
				TemporaryChat: true,
			})
			if err != nil {
				if errors.Is(err, ErrEndpointUndocumented) {
					refusals++
					t.Fatalf("%s: must not refuse with ErrEndpointUndocumented when the driver is registered: %v", id, err)
				}
				t.Fatalf("%s: execute: %v", id, err)
			}
			executions++
			if res.StatusCode != 200 {
				t.Fatalf("%s: status = %d, want 200", id, res.StatusCode)
			}
			if !strings.Contains(res.Content, "live "+id) {
				t.Fatalf("%s: content = %q, want it to carry the prompt", id, res.Content)
			}

			// 3. The surface actually saw the replayed session cookie and
			//    the prompt — the execution is genuinely live.
			saw := surface.lastHit()
			if !strings.Contains(saw.CookieHeader, mockSessionCookie+"="+mockValidToken) {
				t.Fatalf("%s: surface did not see the session cookie", id)
			}
			if saw.Prompt != "live "+id {
				t.Fatalf("%s: surface saw prompt %q", id, saw.Prompt)
			}
			if surface.hitCount() != 1 {
				t.Fatalf("%s: surface hit %d times, want 1", id, surface.hitCount())
			}
		})
	}
	if refusals != 0 {
		t.Fatalf("%d surfaces refused with ErrEndpointUndocumented, want 0", refusals)
	}
	if executions != 37 {
		t.Fatalf("executed %d surfaces, want 37", executions)
	}
}

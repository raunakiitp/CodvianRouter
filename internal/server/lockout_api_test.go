// G7 acceptance at the HTTP surface: GET /api/model-lockouts lists
// the live locks (triples and quota-family rows) and POST
// /api/model-lockouts/re-enable clears one model's locks against the
// engine — 404 when nothing is locked, 400 on a bad body, 405 on the
// wrong method. The stub engine mirrors the b6 test pattern; the
// production engine's backing is proven at compile time by the
// interface assertions in lockout_api.go and at the unit level by
// TestModelLockoutFamilyScope / TestModelLockoutReEnable.
package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/router"
)

type g7EmptyEngine struct {
	fakeEngine
}

type g7LockoutEngine struct {
	fakeEngine
	m *router.ModelLockout
}

func (e *g7LockoutEngine) ModelLockouts() []router.LockoutStatus { return e.m.Locks() }
func (e *g7LockoutEngine) ReEnableModelLockout(providerID, keyID, model string) bool {
	return e.m.ReEnable(providerID, keyID, model)
}

func TestModelLockoutsAPI(t *testing.T) {
	eng := &g7LockoutEngine{m: router.NewModelLockout(router.LockoutConfig{Enabled: true})}
	srv := newTestServer(t, eng)

	eng.m.Record("p1", "k1", "gpt-4o", 429)     // family lock
	eng.m.Record("p2", "k2", "some-model", 404) // triple lock

	rec := httptest.NewRecorder()
	srv.handleModelLockouts(rec, httptest.NewRequest(http.MethodGet, "/api/model-lockouts", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/model-lockouts status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "gpt-4o") || !strings.Contains(body, "some-model") {
		t.Fatalf("lockout list missing rows; body: %s", body)
	}

	// Re-enable the family-locked model: 200, then the row is gone.
	rec = httptest.NewRecorder()
	srv.handleModelLockoutReEnable(rec, httptest.NewRequest(http.MethodPost, "/api/model-lockouts/re-enable",
		strings.NewReader(`{"provider_id":"p1","key_id":"k1","model":"gpt-4o"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if _, locked := eng.m.Locked("p1", "k1", "gpt-4o"); locked {
		t.Fatalf("family lock survived re-enable")
	}

	// Nothing locked at that key: 404.
	rec = httptest.NewRecorder()
	srv.handleModelLockoutReEnable(rec, httptest.NewRequest(http.MethodPost, "/api/model-lockouts/re-enable",
		strings.NewReader(`{"provider_id":"p9","key_id":"k9","model":"m"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("re-enable with nothing locked status = %d, want 404", rec.Code)
	}

	// Bad body 400, wrong method 405.
	rec = httptest.NewRecorder()
	srv.handleModelLockoutReEnable(rec, httptest.NewRequest(http.MethodPost, "/api/model-lockouts/re-enable", strings.NewReader(`{nope`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status = %d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.handleModelLockoutReEnable(rec, httptest.NewRequest(http.MethodGet, "/api/model-lockouts/re-enable", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method status = %d, want 405", rec.Code)
	}
}

// TestModelLockoutsAPIEngineWithoutBacking pins the honest 501: an
// engine with no lockout reporter cannot answer the GET with data it
// does not have.
func TestModelLockoutsAPIEngineWithoutBacking(t *testing.T) {
	srv := newTestServer(t, &g7EmptyEngine{})
	rec := httptest.NewRecorder()
	srv.handleModelLockouts(rec, httptest.NewRequest(http.MethodGet, "/api/model-lockouts", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("engine without reporter status = %d, want 501", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.handleModelLockoutReEnable(rec, httptest.NewRequest(http.MethodPost, "/api/model-lockouts/re-enable",
		strings.NewReader(`{"provider_id":"p","key_id":"k","model":"m"}`)))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("engine without re-enable status = %d, want 501", rec.Code)
	}
}

// TestLockoutReenableAPI pins the operator re-enable endpoint against a
// fresh engine: clearing a family-locked model (the pool) and a
// triple-locked model (one name) both return 200 and unlock the engine,
// and re-enabling something that is not locked returns 404.
func TestLockoutReenableAPI(t *testing.T) {
	eng := &g7LockoutEngine{m: router.NewModelLockout(router.LockoutConfig{Enabled: true})}
	srv := newTestServer(t, eng)

	// Seed one family lock (429 on m-preview locks the whole family)
	// and one triple lock (404 on a bare model).
	eng.m.Record("pf", "kf", "m-preview", 429)
	eng.m.Record("pt", "kt", "bare-model", 404)
	if _, locked := eng.m.Locked("pf", "kf", "m-preview"); !locked {
		t.Fatal("seed: family lock missing")
	}
	if _, locked := eng.m.Locked("pt", "kt", "bare-model"); !locked {
		t.Fatal("seed: triple lock missing")
	}

	reenable := func(providerID, keyID, model string) int {
		rec := httptest.NewRecorder()
		srv.handleModelLockoutReEnable(rec, httptest.NewRequest(http.MethodPost, "/api/model-lockouts/re-enable",
			strings.NewReader(fmt.Sprintf(`{"provider_id":%q,"key_id":%q,"model":%q}`, providerID, keyID, model))))
		return rec.Code
	}

	// Re-enable the family-locked model: 200, and the whole family (the
	// sibling) is unlocked too, because ReEnable clears the family lock.
	if code := reenable("pf", "kf", "m-preview"); code != http.StatusOK {
		t.Fatalf("re-enable family lock status = %d, want 200", code)
	}
	if _, locked := eng.m.Locked("pf", "kf", "m-preview"); locked {
		t.Fatal("family lock survived re-enable")
	}
	if _, locked := eng.m.Locked("pf", "kf", "m"); locked {
		t.Fatal("family sibling m survived re-enable")
	}

	// Re-enable the triple-locked model: 200, triple cleared.
	if code := reenable("pt", "kt", "bare-model"); code != http.StatusOK {
		t.Fatalf("re-enable triple lock status = %d, want 200", code)
	}
	if _, locked := eng.m.Locked("pt", "kt", "bare-model"); locked {
		t.Fatal("triple lock survived re-enable")
	}

	// Nothing locked at a fresh key: 404.
	if code := reenable("px", "kx", "m"); code != http.StatusNotFound {
		t.Fatalf("re-enable nothing-locked status = %d, want 404", code)
	}
}

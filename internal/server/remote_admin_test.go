package server

// Remote-admin opt-in (§A10.4): LOCAL_ONLY admin routes stay loopback-only
// by default; the operator can opt in to reaching them from a non-loopback
// peer via CODVIAN_ROUTER_ALLOW_REMOTE_ADMIN, and even then a valid
// admin-scoped gateway key is still required.

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuardRemoteAdminOptIn(t *testing.T) {
	srv, _, _ := newDashAuthServer(t, t.TempDir())
	called := false
	next := func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }
	req := httptest.NewRequest(http.MethodPost, "/admin/shutdown", nil)
	req.RemoteAddr = "203.0.113.9:51000" // non-loopback

	// Default: refused, next never called.
	rec := httptest.NewRecorder()
	srv.requireLocalOnly(next)(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("default: status = %d, want 403 LOCAL_ONLY", rec.Code)
	}
	if called {
		t.Fatalf("default: next was called for a non-loopback peer")
	}

	// Opted in: the peer falls through to the auth tier.
	t.Setenv("CODVIAN_ROUTER_ALLOW_REMOTE_ADMIN", "1")
	called = false
	rec = httptest.NewRecorder()
	srv.requireLocalOnly(next)(rec, req)
	if !called || rec.Code != http.StatusOK {
		t.Fatalf("opted in: next called = %v, status = %d; want called with 200", called, rec.Code)
	}
}

func TestGuardRemoteAdminStillRequiresAuth(t *testing.T) {
	srv, _, _ := newDashAuthServer(t, t.TempDir())

	// Default env: a non-loopback call to a LOCAL_ONLY route is refused by
	// the tier, exactly as before this change.
	req := httptest.NewRequest(http.MethodPost, "/admin/shutdown", nil)
	req.RemoteAddr = "203.0.113.9:51000"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("default: /admin/shutdown non-loopback = %d, want 403", rec.Code)
	}

	// Opted in, but no key: the tier passes the request to auth, which
	// refuses it (401) and never runs the shutdown handler.
	t.Setenv("CODVIAN_ROUTER_ALLOW_REMOTE_ADMIN", "true")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("opted in without a key: /admin/shutdown = %d, want 401 (auth still required)", rec.Code)
	}
}

func TestGuardLoopbackUnaffectedByOptIn(t *testing.T) {
	srv, _, _ := newDashAuthServer(t, t.TempDir())
	req := httptest.NewRequest(http.MethodPost, "/admin/shutdown", nil)
	req.RemoteAddr = "127.0.0.1:50123" // real loopback peer
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	// Loopback still reaches the auth tier (401 without a key) and is never
	// refused by the LOCAL_ONLY tier, with the opt-in env unset.
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("loopback unchanged: status = %d, want 401 (auth tier), never 403 LOCAL_ONLY", rec.Code)
	}
}

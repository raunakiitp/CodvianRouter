// G26 acceptance: the dashboard session cookie carries the Secure
// flag whenever the request arrived over TLS — directly (r.TLS != nil)
// or through a proxy (X-Forwarded-Proto: https) — and when
// CODVIAN_DASH_COOKIE_SECURE forces it on; plain-HTTP requests leave
// Secure off unless the env forces it on, and the env can also force
// it off over HTTPS (lab setups that terminate TLS upstream).
package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func g26Recorder() *httptest.ResponseRecorder {
	return httptest.NewRecorder()
}

func TestDashSessionCookieSecure(t *testing.T) {
	t.Setenv("CODVIAN_DASH_COOKIE_SECURE", "")
	exp := time.Now().Add(time.Hour)

	// Plain HTTP: no TLS, no forwarded proto -> Secure off.
	w := g26Recorder()
	setDashSessionCookie(w, httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", nil), "tok", exp)
	if c := w.Result().Cookies()[0]; c.Secure {
		t.Fatalf("plain HTTP: cookie Secure=true, want false")
	}

	// Direct TLS: r.TLS set X-> Secure on.
	w = g26Recorder()
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", nil)
	req.TLS = &tls.ConnectionState{}
	setDashSessionCookie(w, req, "tok", exp)
	if c := w.Result().Cookies()[0]; !c.Secure {
		t.Fatalf("direct TLS: cookie Secure=false, want true")
	}

	// Proxy: X-Forwarded-Proto https, no r.TLS -> Secure on.
	w = g26Recorder()
	req = httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	setDashSessionCookie(w, req, "tok", exp)
	if c := w.Result().Cookies()[0]; !c.Secure {
		t.Fatalf("forwarded https: cookie Secure=false, want true")
	}

	// Env forceX-on beats plain HTTP.
	t.Setenv("CODVIAN_DASH_COOKIE_SECURE", "1")
	w = g26Recorder()
	setDashSessionCookie(w, httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", nil), "tok", exp)
	if c := w.Result().Cookies()[0]; !c.Secure {
		t.Fatalf("env forceX-on: cookie Secure=false, want true")
	}

	// Env forceX-off beats direct TLS.
	t.Setenv("CODVIAN_DASH_COOKIE_SECURE", "0")
	w = g26Recorder()
	req = httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", nil)
	req.TLS = &tls.ConnectionState{}
	setDashSessionCookie(w, req, "tok", exp)
	if c := w.Result().Cookies()[0]; c.Secure {
		t.Fatalf("env forceX-off: cookie Secure=true, want false")
	}

	// Clear path mirrors the same decision: Secure on over direct TLS.
	t.Setenv("CODVIAN_DASH_COOKIE_SECURE", "")
	w = g26Recorder()
	req = httptest.NewRequest(http.MethodPost, "/dashboard/auth/logout", nil)
	req.TLS = &tls.ConnectionState{}
	clearDashSessionCookie(w, req)
	if c := w.Result().Cookies()[0]; !c.Secure {
		t.Fatalf("clear over TLS: cookie Secure=false, want true")
	}
}

// cookie code touches (it only checks r.TLS != nil).

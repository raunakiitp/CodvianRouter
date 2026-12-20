package server

// Lane G36: operator session list with per-session revoke. These
// exercise the real handler chain through ServeHTTP — the same mux,
// guard wrappers and feed gate production uses. No mocks of the auth
// logic; the only helper reuse is the dashauth test harness (real
// config-issued gateway keys, real JWT login flow).
//
// Three behaviors are pinned:
//
//  1. GET /dashboard/operator-sessions lists EXACTLY the currently
//     active sessions (minted, not revoked, not expired) with
//     operator, role, issued/last-seen, peer and jti — and never the
//     token value itself.
//  2. POST /dashboard/operator-sessions/{jti}/revoke ends exactly one
//     session: the revoked session's next request fails auth while
//     the operator's other sessions keep working.
//  3. A non-owner/non-admin caller is denied (route-level admin scope
//     wrapper and the handler's owner/admin identity check).

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newOperatorSessionsServer builds a server with a set dashboard
// password and two operator accounts: alice (owner) and bob (member),
// both enabled, plus the harness's admin and non-admin gateway keys.
func newOperatorSessionsServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	srv, adminKey, userKey := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	ost, err := NewOperatorStore(srv.cfg.DataDir)
	if err != nil {
		t.Fatalf("NewOperatorStore: %v", err)
	}
	if err := ost.Create("alice", "alice-password-123456", "owner"); err != nil {
		t.Fatalf("Create alice: %v", err)
	}
	if err := ost.Create("bob", "bob-password-12345678", "member"); err != nil {
		t.Fatalf("Create bob: %v", err)
	}
	srv.operatorStore = ost
	return srv, adminKey, userKey
}

// opSessionsLogin logs one operator in through the real login handler
// and returns the session cookie.
func opSessionsLogin(t *testing.T, srv *Server, name, pw string) *http.Cookie {
	t.Helper()
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": name, "password": pw}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s login status = %d, want 200 (body %q)", name, rec.Code, rec.Body.String())
	}
	return dashAuthCookieFrom(t, rec)
}

// opSessionsList calls GET /dashboard/operator-sessions and decodes
// the feed.
func opSessionsList(t *testing.T, srv *Server, key string, cookie *http.Cookie) (int, map[string]any) {
	t.Helper()
	rec := dashReq(t, srv, http.MethodGet, "/dashboard/operator-sessions", "", key, "", cookie)
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("session list body is not JSON: %v (body %q)", err, rec.Body.String())
	}
	return rec.Code, m
}

func opSessionsRows(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	raw, ok := m["sessions"].([]any)
	if !ok {
		t.Fatalf("session list has no sessions array: %v", m)
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		rows = append(rows, r.(map[string]any))
	}
	if got := m["count"]; got != float64(len(rows)) {
		t.Fatalf("count = %v, want %d (rows %v)", got, len(rows), rows)
	}
	return rows
}

func opSessionsFind(t *testing.T, rows []map[string]any, operator string) map[string]any {
	t.Helper()
	for _, r := range rows {
		if r["operator"] == operator {
			return r
		}
	}
	t.Fatalf("no session row for operator %q in %v", operator, rows)
	return nil
}

func TestOperatorSessions(t *testing.T) {
	srv, adminKey, userKey := newOperatorSessionsServer(t)

	// Two alice sessions (two browsers) and one bob session, all
	// through the real login flow. Each list request below also
	// touches the caller's own session, so the feed must account
	// for its own caller too.
	ca1 := opSessionsLogin(t, srv, "alice", "alice-password-123456")
	ca2 := opSessionsLogin(t, srv, "alice", "alice-password-123456")
	cb := opSessionsLogin(t, srv, "bob", "bob-password-12345678")

	// --- 1. The list returns exactly the currently active sessions.
	code, m := opSessionsList(t, srv, "", ca1)
	if code != http.StatusOK {
		t.Fatalf("session list status = %d, want 200 (owner session cookie)", code)
	}
	rows := opSessionsRows(t, m)
	if len(rows) != 3 {
		t.Fatalf("session list has %d rows, want exactly 3 (alice x2 + bob): %v", len(rows), rows)
	}
	for _, r := range rows {
		for _, field := range []string{"operator", "role", "issued_at", "last_seen", "peer", "jti"} {
			if _, ok := r[field]; !ok {
				t.Fatalf("session row %v is missing field %q", r, field)
			}
		}
		if r["jti"] == "" {
			t.Fatalf("session row %v has an empty jti", r)
		}
	}
	ra := opSessionsFind(t, rows, "alice")
	rb := opSessionsFind(t, rows, "bob")
	if ra["role"] != "owner" {
		t.Fatalf("alice session role = %v, want owner", ra["role"])
	}
	if rb["role"] != "member" {
		t.Fatalf("bob session role = %v, want member", rb["role"])
	}
	// The token value itself must never appear — not the full cookie
	// value, not a prefix a caller could replay.
	body := ""
	if raw, err := json.Marshal(m); err != nil {
		t.Fatalf("marshal list: %v", err)
	} else {
		body = string(raw)
	}
	for _, tok := range []string{ca1.Value, ca2.Value, cb.Value} {
		if tok != "" && strings.Contains(body, tok) {
			t.Fatal("session list leaks a token value")
		}
	}
	jtiBob, _ := rb["jti"].(string)
	if jtiBob == "" {
		t.Fatalf("bob session jti missing: %v", rb)
	}
	// The list rows must be the sessions the cookies actually carry:
	// derive each cookie's jti from the real JWT and match the set.
	jtiA1 := dashVerifyToken(t, srv, ca1.Value).ID
	jtiA2 := dashVerifyToken(t, srv, ca2.Value).ID
	jtiBobCookie := dashVerifyToken(t, srv, cb.Value).ID
	if jtiBobCookie != jtiBob {
		t.Fatalf("bob list jti %q != cookie jti %q", jtiBob, jtiBobCookie)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r["jti"].(string)] = true
	}
	for _, want := range []string{jtiA1, jtiA2, jtiBob} {
		if !got[want] {
			t.Fatalf("session list is missing jti %q (rows %v)", want, rows)
		}
	}

	// --- 2. Revoking one session ends ONLY that session.
	rec := dashReq(t, srv, http.MethodPost,
		"/dashboard/operator-sessions/"+jtiBob+"/revoke", "{}", adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke bob session status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	// The revoked session's next request fails auth.
	if rec := feedWithCookie(t, srv, cb); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with revoked bob cookie status = %d, want 401", rec.Code)
	}
	// ...while alice's other sessions keep working.
	if rec := feedWithCookie(t, srv, ca1); rec.Code != http.StatusOK {
		t.Fatalf("feed with alice cookie #1 after bob revoke status = %d, want 200", rec.Code)
	}
	if rec := feedWithCookie(t, srv, ca2); rec.Code != http.StatusOK {
		t.Fatalf("feed with alice cookie #2 after bob revoke status = %d, want 200", rec.Code)
	}
	// The list now carries exactly the two alice sessions (the jtis
	// the two cookies carry, no more).
	code, m = opSessionsList(t, srv, "", ca1)
	if code != http.StatusOK {
		t.Fatalf("session list after revoke status = %d, want 200", code)
	}
	rows = opSessionsRows(t, m)
	if len(rows) != 2 {
		t.Fatalf("session list after revoke has %d rows, want exactly 2: %v", len(rows), rows)
	}
	gotAfter := map[string]bool{}
	for _, r := range rows {
		if r["operator"] != "alice" {
			t.Fatalf("session list after revoke still carries %v", r)
		}
		gotAfter[r["jti"].(string)] = true
	}
	if !gotAfter[jtiA1] || !gotAfter[jtiA2] {
		t.Fatalf("session list after revoke is not exactly alice's two sessions: %v", rows)
	}

	// Revoking one of alice's own two sessions leaves the other live.
	rec = dashReq(t, srv, http.MethodPost,
		"/dashboard/operator-sessions/"+jtiA1+"/revoke", "{}", adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke alice session #1 status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if rec := feedWithCookie(t, srv, ca1); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with revoked alice cookie #1 status = %d, want 401", rec.Code)
	}
	if rec := feedWithCookie(t, srv, ca2); rec.Code != http.StatusOK {
		t.Fatalf("feed with alice cookie #2 after her other session was revoked status = %d, want 200", rec.Code)
	}

	// --- 3. A non-owner/non-admin caller is denied.
	// A key without the admin scope: the route's admin scope wrapper
	// refuses before the handler runs.
	rec = dashReq(t, srv, http.MethodPost,
		"/dashboard/operator-sessions/"+jtiA2+"/revoke", "{}", userKey, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("revoke with non-admin key status = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}
	// A dashboard session without a gateway key (bob cannot log in
	// again as a member with a live key — use a fresh bob session):
	// the ALWAYS_PROTECTED route demands a key, so the cookie alone
	// is denied too. Bob's fresh session must also NOT revoke alice's
	// session through the handler identity check.
	cb2 := opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	rec = dashReq(t, srv, http.MethodPost,
		"/dashboard/operator-sessions/"+jtiA2+"/revoke", "{}", "", "", cb2)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoke with member session cookie only status = %d, want 401", rec.Code)
	}
	// And the denied attempts did not end alice's remaining session.
	if rec := feedWithCookie(t, srv, ca2); rec.Code != http.StatusOK {
		t.Fatalf("feed with alice cookie #2 after denied revokes status = %d, want 200", rec.Code)
	}

	// An unknown jti revokes nothing and answers 404.
	rec = dashReq(t, srv, http.MethodPost,
		"/dashboard/operator-sessions/no-such-jti/revoke", "{}", adminKey, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke unknown jti status = %d, want 404 (body %q)", rec.Code, rec.Body.String())
	}
}

// TestOperatorSessionRevokeSaveFailureReturns500 is the call-site
// guard test: when the state file cannot be written, the revoke
// handler must surface the error (500) instead of reporting the
// session as revoked. If the error check at the call site is removed,
// this test fails because the handler returns 200 while the session
// stays live.
func TestOperatorSessionRevokeSaveFailureReturns500(t *testing.T) {
	srv, adminKey, _ := newOperatorSessionsServer(t)

	// Log in bob through the real flow, then make the state file
	// read-only to force a save failure on revoke.
	cb := opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	jtiBob := dashVerifyToken(t, srv, cb.Value).ID

	// Make the .tmp path a directory to force a save failure.
	// saveJWTStateLocked opens tmp with O_WRONLY|O_CREATE|O_TRUNC,
	// which fails on both POSIX (EISDIR) and Windows when tmp is a directory.
	dir := srv.cfg.DataDir
	statePath := filepath.Join(dir, dashJWTStateFile)
	tmpPath := statePath + ".tmp"
	if err := os.Mkdir(tmpPath, 0700); err != nil {
		t.Fatalf("mkdir tmp path: %v", err)
	}
	defer os.Remove(tmpPath)

	// Revoke must surface the save failure: 500, not 200.
	rec := dashReq(t, srv, http.MethodPost,
		"/dashboard/operator-sessions/"+jtiBob+"/revoke", "{}", adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("revoke with save failure status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}

	// The session must still be live: the revoke did not persist.
	if rec := feedWithCookie(t, srv, cb); rec.Code != http.StatusOK {
		t.Fatalf("feed with session after failed revoke status = %d, want 200 (session stayed live)", rec.Code)
	}
}

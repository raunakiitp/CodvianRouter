package server

// Lane G38: the password-reset 500 surfacing and its audit entry.
//
// A password reset writes the new password first and then revokes the
// operator's existing dashboard sessions. If that revocation cannot be
// persisted, the handler must answer 500 (it must not report a clean
// password reset while old sessions may still be valid) and must record
// the failed revocation in the append-only audit log, because the
// surviving sessions are a real operational event.
//
// TestPasswordResetRevokeSaveFailureReturns500 is the guard for the 500:
// removing the surfacing (ignoring the revoke error) makes the handler
// return 200 and the test fails on its status assertion.
//
// TestPasswordResetRevokeSaveFailureRecordsAudit covers the audit entry:
// with the surfacing intact but the audit call removed, the 500 is
// returned and the test fails on the missing log entry.
//
// Both drive the real handler chain through ServeHTTP; only the
// persistence failure is injected by turning the dashboard state
// temporary path into a directory, which makes saveJWTStateLocked fail
// on POSIX (EISDIR) and on Windows (a directory cannot be opened for
// writing).

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// newPasswordResetRevokeServer builds a server with:
//   - the dashboard password set (so dashboard login works),
//   - an owner operator named after the admin gateway key id, which is
//     what the strict owner check on password resets requires, and
//   - a member bob with a live dashboard session.
func newPasswordResetRevokeServer(t *testing.T) (*Server, string) {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir()}
	admin, adminRaw, err := config.IssueKey("g38-password-reset-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("IssueKey admin: %v", err)
	}
	if err := cfg.AddGatewayKey(admin); err != nil {
		t.Fatalf("AddGatewayKey admin: %v", err)
	}
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	dashSetupPassword(t, srv, adminRaw, dashJWTTestPassword)

	ost, err := NewOperatorStore(srv.cfg.DataDir)
	if err != nil {
		t.Fatalf("NewOperatorStore: %v", err)
	}
	// The strict owner check on password resets matches the gateway key
	// id against an owner operator, so the admin key must be an owner.
	if err := ost.Create(admin.ID, "owner-password-123456", "owner"); err != nil {
		t.Fatalf("Create owner operator: %v", err)
	}
	if err := ost.Create("bob", "bob-password-12345678", "member"); err != nil {
		t.Fatalf("Create bob: %v", err)
	}
	srv.operatorStore = ost
	return srv, adminRaw
}

// forceDashboardSaveFailure makes the next dashboard state save fail by
// turning the temporary state path into a directory; saveJWTStateLocked
// opens <state>.tmp with O_WRONLY|O_CREATE|O_TRUNC, which fails when
// that path is a directory on both platforms.
func forceDashboardSaveFailure(t *testing.T, srv *Server) {
	t.Helper()
	tmpPath := filepath.Join(srv.cfg.DataDir, dashJWTStateFile) + ".tmp"
	if err := os.Mkdir(tmpPath, 0700); err != nil {
		t.Fatalf("mkdir %s: %v", tmpPath, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmpPath) })
}

// TestPasswordResetRevokeSaveFailureReturns500 is the guard for the
// password-reset 500 surfacing: when the operator's dashboard sessions
// cannot be revoked, POST /api/operators/{name}/password must answer 500
// and say the password is set but old sessions may remain valid. If the
// error check at the call site is removed, the handler returns 200 and
// this test fails on its status assertion.
func TestPasswordResetRevokeSaveFailureReturns500(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	// Bob must have a live session so the revocation actually runs and
	// attempts the save that is about to fail.
	bobCookie := opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	forceDashboardSaveFailure(t, srv)

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/password",
		dashJSONBody(t, map[string]string{"password": "bob-ne...3210"}), adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("password reset with failed session revocation status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "could not revoke sessions") {
		t.Fatalf("500 body does not explain the unrevoked sessions: %q", body)
	}

	// The password itself is durable; only the revocation failed. Bob
	// must sign in with the new password ...
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "bob", "password": "bob-ne...3210"}), "", ""); rec.Code != http.StatusOK {
		t.Fatalf("login with new password after failed reset status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	// ... and the old password must no longer work.
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "bob", "password": "bob-password-12345678"}), "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("login with old password after failed reset status = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}
	// The old session was not revoked in memory (the save rolled the
	// revocation back), so it still works: the 500 must not report a
	// revocation that did not happen.
	if rec := feedWithCookie(t, srv, bobCookie); rec.Code != http.StatusOK {
		t.Fatalf("old bob session after failed reset status = %d, want 200 (revocation must not be reported as done: body %q)", rec.Code, rec.Body.String())
	}
}

// TestPasswordResetRevokeSaveFailureRecordsAudit is the guard for the
// audit entry on the 500 path: a failed password reset must record the
// failed revocation in the append-only audit log even though the HTTP
// request is a 500. If the audit call on that path is removed, the entry
// is absent and this test fails.
func TestPasswordResetRevokeSaveFailureRecordsAudit(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	forceDashboardSaveFailure(t, srv)

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/password",
		dashJSONBody(t, map[string]string{"password": "bob-ne...3210"}), adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("password reset with failed session revocation status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}

	rec = dashReq(t, srv, http.MethodGet, "/api/org/audit?limit=50", "", adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit read status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var entries []struct {
		Actor  string `json:"actor"`
		Action string `json:"action"`
		Target string `json:"target"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatalf("decode audit: %v (body %q)", err, rec.Body.String())
	}
	found := false
	for _, e := range entries {
		if e.Action == "operator.password.reset.revoke_failed" && e.Target == "bob" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("audit log does not record the failed password-reset revocation for bob; entries: %v", entries)
	}
}

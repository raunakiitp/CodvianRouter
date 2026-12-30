package server

// Lane G38 remainder: the operator-disable revocation surfacing.
//
// Disabling an operator writes the disabled flag first and then
// revokes the operator's dashboard sessions. If that revocation
// cannot be persisted, the handler must answer 500 and record the
// failed revocation in the audit log — it must not report a clean
// disable while the unpersisted revocation may not survive a restart
// (the disabled check still refuses the operator's requests, but the
// persistence failure is a real operational event). This mirrors the
// password-reset surfacing in g38_password_reset_revoke_test.go.
//
// TestOperatorDisableRevokeSaveFailureReturns500 is the guard for the
// 500: removing the surfacing (ignoring the revoke error) makes the
// handler return 200 and the test fails on its status assertion.
// TestOperatorDisableRevokeSaveFailureRecordsAudit guards the audit
// entry on that path.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestOperatorDisableRevokeSaveFailureReturns500(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	// Bob must have a live session so the revocation actually runs and
	// attempts the save that is about to fail.
	opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	forceDashboardSaveFailure(t, srv)

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/disable", "", adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("disable with failed session revocation status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "could not revoke sessions") {
		t.Fatalf("500 body does not explain the unpersisted revocation: %q", body)
	}

	// The disabled flag itself is durable: bob can no longer sign in,
	// even though the session revocation could not be persisted.
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "bob", "password": "bob-password-12345678"}), "", ""); rec.Code == http.StatusOK {
		t.Fatalf("disabled bob signed in after the failed disable (body %q)", rec.Body.String())
	}
}

func TestOperatorDisableRevokeSaveFailureRecordsAudit(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	forceDashboardSaveFailure(t, srv)

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/disable", "", adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("disable with failed session revocation status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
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
		if e.Action == "operator.disable.revoke_failed" && e.Target == "bob" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("audit log does not record the failed disable revocation for bob; entries: %v", entries)
	}
}

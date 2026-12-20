package server

// Lane G38: the operator-disable 500 surfacing and its audit entry.
//
// Disabling an operator sets the disabled flag first and then revokes that
// operator's existing dashboard sessions. If that revocation cannot be
// persisted, the handler must answer 500 (it must not report a clean
// disable while live sessions survive) and must record the failed
// revocation in the append-only audit log, exactly like the password-reset
// path proven at internal/server/operators.go handleOperatorsPassword.
//
// TestOperatorDisabledRevokeSaveFailureReturns500 is the guard for the 500:
// removing the surfacing (ignoring the revoke error, i.e. falling through
// to writeJSON(200)) makes the handler return 200 and the test fails on its
// status assertion.
//
// TestOperatorDisabledRevokeSaveFailureRecordsAudit covers the audit entry:
// with the surfacing intact but the audit call removed, the 500 is returned
// and the test fails on the missing log entry.
//
// TestOperatorDisabledSuccessReturns200 is the other half: a disable whose
// revocation persists must still answer 200 and must actually end the
// operator's session (401 afterwards), so the 500 branch cannot be widened
// into an unconditional failure.
//
// Both drive the real handler chain through ServeHTTP; only the
// persistence failure is injected by turning the dashboard state
// temporary path into a directory, which makes saveJWTStateLocked fail on
// POSIX (EISDIR) and on Windows (a directory cannot be opened for writing).

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestOperatorDisabledRevokeSaveFailureReturns500 asserts that disabling an
// operator whose session revocation cannot be persisted answers 500 (not
// 200) with an honest message, and that the surviving session is not
// reported as revoked.
func TestOperatorDisabledRevokeSaveFailureReturns500(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	// Bob must have a live session so the revocation actually runs and
	// attempts the save that is about to fail.
	bobCookie := opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	forceDashboardSaveFailure(t, srv)

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/disable", "{}", adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("disable with failed session revocation status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "could not revoke sessions") {
		t.Fatalf("500 body does not explain the unrevoked sessions: %q", body)
	}

	// The disabled flag itself is durable (SetDisabled ran first), so the
	// surviving session is already unusable for auth even though its
	// revocation record was rolled back. The 500 must therefore describe
	// only the revocation, not a refused disable.
	if rec := feedWithCookie(t, srv, bobCookie); rec.Code == http.StatusOK {
		t.Fatalf("disabled operator session still authenticates after disable (status 200); the disable did not take effect")
	}
}

// TestOperatorDisabledRevokeSaveFailureRecordsAudit asserts the 500 path
// records the failed revocation in the append-only audit log.
func TestOperatorDisabledRevokeSaveFailureRecordsAudit(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	opSessionsLogin(t, srv, "bob", "bob-password-12345678")
	forceDashboardSaveFailure(t, srv)

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/disable", "{}", adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("disable with failed session revocation status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}

	rec = dashReq(t, srv, http.MethodGet, "/api/org/audit?limit=50", "", adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit read status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var entries []struct {
		Action string `json:"action"`
		Target string `json:"target"`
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

// TestOperatorDisabledSuccessReturns200 is the success half of the pair: a
// disable whose revocation persists answers 200 and really ends the
// operator's session.
func TestOperatorDisabledSuccessReturns200(t *testing.T) {
	srv, adminKey := newPasswordResetRevokeServer(t)

	bobCookie := opSessionsLogin(t, srv, "bob", "bob-password-12345678")

	rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/disable", "{}", adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	// The revocation persisted, so bob's old session is dead.
	if rec := feedWithCookie(t, srv, bobCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bob session after successful disable status = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	// Re-enabling is unaffected by the new branch and answers 200.
	if rec := dashReq(t, srv, http.MethodPost, "/api/operators/bob/enable", "{}", adminKey, ""); rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
}

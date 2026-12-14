package server

import (
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
	"time"
)

// totpNextSecret returns a fresh random base32 TOTP secret.
func totpNextSecret(t *testing.T) string {
	t.Helper()
	return randomBase32Secret()
}

// totpSessionCookie logs in with password + TOTP step 2 and returns the
// session cookie, or fatals. Gives a route test a valid dashboard session.
func totpSessionCookie(t *testing.T, srv *Server, adminKey, pw, secret string) *http.Cookie {
	t.Helper()
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": pw}), "", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("login with TOTP enabled = %d, want 202 totp_required (body %q)", rec.Code, rec.Body.String())
	}
	rec = verifyTOTPWithFreshCode(t, srv, adminKey, secret)
	if rec.Code != http.StatusOK {
		t.Fatalf("TOTP verify for session = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	return dashAuthCookieFrom(t, rec)
}

// ----- TOTP rotate: POST /dashboard/auth/totp/rotate -----

// TestTotpRotateE2E: the route works through the running server, is gated
// behind a session or gateway key, and actually flips the enrolled secret
// (old code rejected, new code verifies).
func TestTotpRotateE2E(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	// No credential at all: 401.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{"new_secret": totpNextSecret(t)}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("rotate without credential = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	// Rotate with the session cookie.
	secret2 := totpNextSecret(t)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{"new_secret": secret2}), "", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate with session = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["rotated"]; got != true {
		t.Fatalf("rotate rotated = %v, want true", got)
	}

	// The secret actually flipped: the new secret verifies, the old one is rejected.
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret2); rec.Code != http.StatusOK {
		t.Fatalf("new TOTP secret does not verify after rotate = %d (body %q)", rec.Code, rec.Body.String())
	}
	oldCode := totpCodeForStep(t, secret1, uint64(time.Now().Unix()/30))
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": oldCode}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old TOTP code after rotate = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	// Gateway key without a session gates through too (same as the other
	// TOTP mutation routes).
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{"new_secret": totpNextSecret(t)}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate with gateway key = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
}

// TestTotpRotateNeutralised is the bite proof for the rotate call site:
// with totpStore.ChangeSecret neutralised (always errors), the route must
// fail and the secret must be unchanged. Restoring the seam
// (TestTotpRotateE2E, no override) passes again.
func TestTotpRotateNeutralised(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	secret2 := totpNextSecret(t)
	srv.totpRotateOverride = func(string) error {
		return errors.New("totp: rotation revoked (call site neutralised)")
	}
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{"new_secret": secret2}), "", "", cookie)
	if rec.Code == http.StatusOK {
		t.Fatal("rotate succeeded with ChangeSecret neutralised: the call site is not wired")
	}
	if got := dashBody(t, rec)["rotated"]; got == true {
		t.Fatal("rotate reported rotated=true with ChangeSecret neutralised")
	}

	// The secret must be unchanged: secret1 still verifies, secret2 does not.
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret1); rec.Code != http.StatusOK {
		t.Fatalf("original secret no longer verifies after neutralised rotate = %d (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": totpCodeForStep(t, secret2, uint64(time.Now().Unix()/30))}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("new TOTP code verifies after neutralised rotate = %d (body %q)", rec.Code, rec.Body.String())
	}
}

// ----- passkey revoke: POST /dashboard/auth/passkey/revoke -----

// pkCredentialID returns the credential id as the route expects it
// (base64url of the raw credential id, matching how registration stores it).
func pkCredentialID(credID []byte) string {
	return base64.RawURLEncoding.EncodeToString(credID)
}

// newPasskeyTestModeServer builds a server with passkeys explicitly on, so
// registration (and therefore revoke's targets) is reachable.
func newPasskeyTestModeServer(t *testing.T) (*Server, string) {
	t.Helper()
	srv, adminKey, _ := newPasskeyTestServer(t, passkeyModeOn)
	return srv, adminKey
}

// TestPasskeyRevokeE2E: the route works through the running server, is gated,
// owner-scoped for sessions, and actually deletes the credential.
func TestPasskeyRevokeE2E(t *testing.T) {
	srv, adminKey := newPasskeyTestModeServer(t)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	// No credential: 401.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": "whatever"}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoke without credential = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	myCredID, _ := pkRegisterCredential(t, srv, "", adminKey)
	aliceCredID, _ := pkRegisterCredential(t, srv, "alice", adminKey)
	myID, aliceID := pkCredentialID(myCredID), pkCredentialID(aliceCredID)

	// Unknown credential: 404.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": "does-not-exist"}), adminKey, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke unknown credential = %d, want 404 (body %q)", rec.Code, rec.Body.String())
	}

	st, err := srv.getPasskeyStore()
	if err != nil {
		t.Fatalf("getPasskeyStore: %v", err)
	}

	// Session-based login, then revoke own credential: 200 and really gone.
	cookie := dashLoginOK(t, srv, pw)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": myID}), "", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke own credential with session = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["revoked"]; got != true {
		t.Fatalf("revoke revoked = %v, want true", got)
	}
	if _, ok := st.GetCredential(myID); ok {
		t.Fatal("own credential still present after revoke")
	}

	// A session operator cannot revoke another operator's credential: 403, intact.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": aliceID}), "", "", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("revoke other operator's credential with session = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}
	if _, ok := st.GetCredential(aliceID); !ok {
		t.Fatal("other operator's credential disappeared despite 403")
	}

	// Admin key revokes any credential: 200 and gone.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": aliceID}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke with admin key = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if _, ok := st.GetCredential(aliceID); ok {
		t.Fatal("alice's credential still present after admin revoke")
	}

	// authenticate/begin no longer lists the revoked credentials.
	_, _, allow := pkAuthBegin(t, srv, "", adminKey)
	for _, desc := range allow {
		if desc["id"] == myID || desc["id"] == aliceID {
			t.Fatalf("authenticate/begin still lists revoked credential %q", desc["id"])
		}
	}
}

// TestPasskeyRevokeNeutralised is the bite proof for the revoke call site:
// with passkeyStore.DeleteCredential neutralised (always errors), the route
// must fail and the credential must remain. Restoring the seam
// (TestPasskeyRevokeE2E, no override) passes again.
func TestPasskeyRevokeNeutralised(t *testing.T) {
	srv, adminKey := newPasskeyTestModeServer(t)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	credID, _ := pkRegisterCredential(t, srv, "alice", adminKey)
	id := pkCredentialID(credID)
	st, err := srv.getPasskeyStore()
	if err != nil {
		t.Fatalf("getPasskeyStore: %v", err)
	}

	srv.passkeyRevokeOverride = func(string) error {
		return errors.New("passkey: revocation revoked (call site neutralised)")
	}
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": id}), adminKey, "")
	if rec.Code == http.StatusOK {
		t.Fatal("revoke succeeded with DeleteCredential neutralised: the call site is not wired")
	}
	if _, ok := st.GetCredential(id); !ok {
		t.Fatal("credential disappeared despite neutralised DeleteCredential")
	}

	// authenticate/begin still lists it.
	_, _, allow := pkAuthBegin(t, srv, "alice", adminKey)
	found := false
	for _, desc := range allow {
		if desc["id"] == id {
			found = true
		}
	}
	if !found {
		t.Fatal("credential missing from authenticate/begin despite neutralised revoke")
	}
}

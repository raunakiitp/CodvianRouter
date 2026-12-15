package server

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// breakTotpSave makes the store's persistence fail: the target file is
// repointed into a directory that does not exist, so the os.WriteFile in
// save() fails on both Windows and POSIX. Returns the original target so
// the test can restore it. chmod trickery is deliberately not used: a
// chmod-based failure does not reliably fire on Windows.
func breakTotpSave(t *testing.T, st *totpStore) string {
	t.Helper()
	orig := st.file
	st.file = filepath.Join(t.TempDir(), "no-such-dir", totpAuthFile)
	return orig
}

// breakPasskeySave is the passkey-store equivalent of breakTotpSave.
func breakPasskeySave(t *testing.T, st *passkeyStore) string {
	t.Helper()
	orig := st.file
	st.file = filepath.Join(t.TempDir(), "no-such-dir", passkeyStoreFile)
	return orig
}

// rotateBodyAtStep builds a rotate request body for new_secret/secret2
// with the current code for curSecret and the confirm code for newSecret,
// both minted for the given 30-second step. The step is explicit so a
// test can reproduce a step boundary, and so postRotate can re-mint the
// codes for the step the handler will validate against.
func rotateBodyAtStep(t *testing.T, curSecret, newSecret string, pw string, step uint64) string {
	t.Helper()
	return dashJSONBody(t, map[string]string{
		"new_secret":   newSecret,
		"password":     pw,
		"totp_code":    totpCodeForStep(t, curSecret, step),
		"confirm_code": totpCodeForStep(t, newSecret, step),
	})
}

// postRotate posts a rotate request whose body is rebuilt by body(step) —
// body(step) must mint the request's TOTP codes for that 30-second step —
// and absorbs a 30-second step boundary the same way
// verifyTOTPWithFreshCode does.
//
// The handler validates the codes against its own time.Now(), and it spends
// well over a second in the Argon2id password and backup-code hashes before
// it gets there, so the step can advance between minting the codes and the
// validation: a code minted for step N is stale once the handler validates
// at step N+1. Stale is stale — the store rejects it, exactly as it must —
// so the helper re-mints the codes for the new step and sends the request
// again. It retries ONLY when the step actually advanced while the request
// was in flight; every other failure (wrong password, wrong confirm code,
// save failure) is returned to the caller untouched.
func postRotate(t *testing.T, srv *Server, body func(step uint64) string, cookie *http.Cookie, adminKey string) *httptest.ResponseRecorder {
	t.Helper()
	var cookies []*http.Cookie
	if cookie != nil {
		cookies = append(cookies, cookie)
	}
	var rec *httptest.ResponseRecorder
	for attempt := 0; attempt < 3; attempt++ {
		step := uint64(time.Now().Unix() / totpInterval)
		rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
			body(step), adminKey, "", cookies...)
		if rec.Code == http.StatusOK {
			return rec
		}
		if uint64(time.Now().Unix()/totpInterval) == step {
			// The step did not advance while the request was in flight:
			// the failure is genuine, not a stale-code artefact.
			return rec
		}
		// The step advanced mid-request: the codes were stale by the time
		// the handler validated them. Drop the replay cache (the handler
		// may have consumed the current code before the confirm code
		// failed) and retry with codes minted for the new step.
		clearUsedCodes(t, srv)
	}
	return rec
}

// ----- TOTP rotate: POST /dashboard/auth/totp/rotate -----

// TestTotpRotateE2E: the route works through the running server; a session
// cookie alone is refused (password + current TOTP are mandatory, exactly
// like disable); password + current code rotates for real; the new secret
// verifies, the old code is rejected, and the old backup codes are dead.
func TestTotpRotateE2E(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, backup1 := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	// No credential at all: 401.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{"new_secret": totpNextSecret(t), "confirm_code": "000000"}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("rotate without credential = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	// Session cookie alone is refused: 403.
	secret2 := totpNextSecret(t)
	step := uint64(time.Now().Unix() / 30)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{
			"new_secret":   secret2,
			"confirm_code": totpCodeForStep(t, secret2, step),
		}), "", "", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rotate with session alone = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}

	// Wrong password: 403, nothing changes.
	clearUsedCodes(t, srv)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{
			"new_secret":   secret2,
			"password":     "wrong-password",
			"totp_code":    totpCodeForStep(t, secret1, step),
			"confirm_code": totpCodeForStep(t, secret2, step),
		}), "", "", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rotate with wrong password = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}

	// Password + current code but no confirm code: 403. A valid code from
	// the NEW secret is mandatory before activation (lockout risk).
	clearUsedCodes(t, srv)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{
			"new_secret": secret2,
			"password":   pw,
			"totp_code":  totpCodeForStep(t, secret1, step),
		}), "", "", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rotate without confirm_code = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}
	// Secret unchanged: secret1 still verifies, secret2 does not.
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret1); rec.Code != http.StatusOK {
		t.Fatalf("original secret no longer verifies = %d (body %q)", rec.Code, rec.Body.String())
	}
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret2); rec.Code != http.StatusUnauthorized {
		t.Fatalf("new secret verifies before rotation = %d (body %q)", rec.Code, rec.Body.String())
	}

	// Password + current code + confirm code from the new secret: 200.
	clearUsedCodes(t, srv)
	rec = postRotate(t, srv, func(step uint64) string {
		return rotateBodyAtStep(t, secret1, secret2, pw, step)
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate with password + current code = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["rotated"]; got != true {
		t.Fatalf("rotate rotated = %v, want true", got)
	}
	backup2, ok := dashBody(t, rec)["backup_codes"].([]any)
	if !ok || len(backup2) != totpBackupCodeCount {
		t.Fatalf("rotate backup_codes = %v, want %d codes", dashBody(t, rec)["backup_codes"], totpBackupCodeCount)
	}
	// Backup codes were actually replaced.
	seen := map[string]bool{}
	for _, c := range backup2 {
		seen[c.(string)] = true
	}
	if seen[backup1[0]] {
		t.Fatal("old backup code still present in the rotated backup set")
	}

	// The secret actually flipped: new code verifies, old code rejected.
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret2); rec.Code != http.StatusOK {
		t.Fatalf("new TOTP secret does not verify after rotate = %d (body %q)", rec.Code, rec.Body.String())
	}
	oldCode := totpCodeForStep(t, secret1, step)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": oldCode}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old TOTP code after rotate = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	// Old backup codes are dead; a new backup code works exactly once.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": backup1[0]}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old backup code after rotate = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": backup2[0].(string)}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("new backup code after rotate = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": backup2[0].(string)}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("new backup code reused after rotate = %d, want 401 (body %q)", rec.Code, rec.Body.String())
	}

	// Gateway key stands in for password + current TOTP, but the confirm
	// code from the new secret is still mandatory.
	secret3 := totpNextSecret(t)
	rec = postRotate(t, srv, func(step uint64) string {
		return dashJSONBody(t, map[string]string{
			"new_secret":   secret3,
			"confirm_code": totpCodeForStep(t, secret3, step),
		})
	}, nil, adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate with gateway key = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate",
		dashJSONBody(t, map[string]string{"new_secret": totpNextSecret(t), "confirm_code": "000000"}), adminKey, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rotate with bad confirm code and gateway key = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}
}

// TestTotpRotateBiteProof is the bite proof for rotate: it asserts real
// rotation through the production store path (no Server-seam override).
// The production persistence call is then neutralised (save target made
// unwritable, fails on both OSes): the same request answers 500 and the
// persisted secret is unchanged. The target is restored and the same
// request rotates for real. See the commit run below for the red/green
// execution with the production call broken at source.
func TestTotpRotateBiteProof(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	step := uint64(time.Now().Unix() / 30)
	secret2 := totpNextSecret(t)
	rotate2 := func() *httptest.ResponseRecorder {
		return postRotate(t, srv, func(step uint64) string {
			return rotateBodyAtStep(t, secret1, secret2, pw, step)
		}, cookie, "")
	}

	clearUsedCodes(t, srv)
	rec := rotate2()
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["rotated"]; got != true {
		t.Fatalf("rotate rotated = %v, want true", got)
	}

	// Neutralise the production persistence call.
	st, err := srv.totpStoreFor()
	if err != nil {
		t.Fatalf("totpStoreFor: %v", err)
	}
	orig := breakTotpSave(t, st)

	// Rotating to a third secret must fail 500 (save failure is 500,
	// never 400) and leave the persisted state intact.
	secret3 := totpNextSecret(t)
	rotate3 := func() *httptest.ResponseRecorder {
		return postRotate(t, srv, func(step uint64) string {
			return rotateBodyAtStep(t, secret2, secret3, pw, step)
		}, cookie, "")
	}

	clearUsedCodes(t, srv)
	rec = rotate3()
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("rotate with broken persistence = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	srv2 := newTestServer(t, &fakeEngine{}, WithConfig(srv.cfg))
	clearUsedCodes(t, srv2)
	if rec := verifyTOTPWithFreshCode(t, srv2, adminKey, secret2); rec.Code != http.StatusOK {
		t.Fatalf("persisted secret changed under neutralised save: secret2 = %d (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv2, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": totpCodeForStep(t, secret3, step)}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("secret3 persisted despite neutralised save = %d (body %q)", rec.Code, rec.Body.String())
	}

	// Restore the writable target: rotation from the now-current secret
	// proceeds for real.
	secret4 := totpNextSecret(t)
	st.file = orig
	clearUsedCodes(t, srv)
	rec = postRotate(t, srv, func(step uint64) string {
		return rotateBodyAtStep(t, secret3, secret4, pw, step)
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate after restore = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret4); rec.Code != http.StatusOK {
		t.Fatalf("rotated secret does not verify after restore = %d (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": totpCodeForStep(t, secret3, uint64(time.Now().Unix()/30))}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("previous secret still verifies after rotate = %d (body %q)", rec.Code, rec.Body.String())
	}
}

// TestTotpRotateRestartPersists: a rotated secret and its replacement
// backup codes survive reopening the store (a server restart).
func TestTotpRotateRestartPersists(t *testing.T) {
	dir := t.TempDir()
	srv, adminKey, _ := newDashAuthServer(t, dir)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	secret2 := totpNextSecret(t)
	clearUsedCodes(t, srv)
	rec := postRotate(t, srv, func(step uint64) string {
		return rotateBodyAtStep(t, secret1, secret2, pw, step)
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	backup2 := dashBody(t, rec)["backup_codes"].([]any)

	// Restart: a new server on the same data dir.
	srv2 := newTestServer(t, &fakeEngine{}, WithConfig(srv.cfg))
	clearUsedCodes(t, srv2)
	if rec := verifyTOTPWithFreshCode(t, srv2, adminKey, secret2); rec.Code != http.StatusOK {
		t.Fatalf("rotated secret missing after restart = %d (body %q)", rec.Code, rec.Body.String())
	}
	rec = dashReq(t, srv2, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": totpCodeForStep(t, secret1, uint64(time.Now().Unix()/30))}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old secret verifies after restart = %d (body %q)", rec.Code, rec.Body.String())
	}
	// A replacement backup code works after restart (and is consumed).
	rec = dashReq(t, srv2, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": backup2[0].(string)}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotated backup code after restart = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
}

// TestTotpRotateStepBoundaryIsAbsorbed pins the 30-second step boundary
// that made the rotate tests flaky on Linux CI.
//
// The handler validates the TOTP codes against its own time.Now(), and it
// spends well over a second in the Argon2id password and backup-code
// hashes before it gets there — on a loaded CI runner under -race the
// window is wide enough for the step to advance while the request is in
// flight. A code minted for step N is then stale: the store rejects it,
// correctly, and never a stale code is waved through.
//
// The test setup absorbs the crossing the way verifyTOTPWithFreshCode
// does — the codes are re-minted for the step the handler validates
// against and the request is sent again — so the rotation itself is
// asserted on both operating systems.
func TestTotpRotateStepBoundaryIsAbsorbed(t *testing.T) {
	dir := t.TempDir()
	srv, adminKey, _ := newDashAuthServer(t, dir)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	secret2 := totpNextSecret(t)

	// A body minted for the PREVIOUS step is stale by the time the
	// handler validates it: the handler is at that step or later, so the
	// code is refused (403). This is the production behaviour, unchanged.
	clearUsedCodes(t, srv)
	stale := rotateBodyAtStep(t, secret1, secret2, pw, uint64(time.Now().Unix()/totpInterval)-1)
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/rotate", stale, "", "", cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rotate with a previous-step code = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}
	// Nothing changed: the secret is still the original one.
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret1); rec.Code != http.StatusOK {
		t.Fatalf("original secret no longer verifies after the refused rotate = %d (body %q)", rec.Code, rec.Body.String())
	}

	// The helper absorbs the crossing: it re-mints the codes for the
	// step the handler validates against, and the rotation goes through.
	clearUsedCodes(t, srv)
	rec = postRotate(t, srv, func(step uint64) string {
		return rotateBodyAtStep(t, secret1, secret2, pw, step)
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate with fresh codes = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	clearUsedCodes(t, srv)
	if rec := verifyTOTPWithFreshCode(t, srv, adminKey, secret2); rec.Code != http.StatusOK {
		t.Fatalf("rotated secret does not verify = %d (body %q)", rec.Code, rec.Body.String())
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

// TestPasskeyRevokeBiteProof is the bite proof for revoke: it asserts real
// revocation through the production store path (no Server-seam override).
// The production persistence call is then neutralised (save target made
// unwritable, fails on both OSes): revoke answers 500 and the credential
// remains. Restoring the target makes revocation succeed for real.
func TestPasskeyRevokeBiteProof(t *testing.T) {
	srv, adminKey := newPasskeyTestModeServer(t)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	aliceID := pkCredentialID(mustRegisterCredential(t, srv, "alice", adminKey))
	bobID := pkCredentialID(mustRegisterCredential(t, srv, "bob", adminKey))
	st, err := srv.getPasskeyStore()
	if err != nil {
		t.Fatalf("getPasskeyStore: %v", err)
	}

	// Revoke works through the production store path.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": aliceID}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if _, ok := st.GetCredential(aliceID); ok {
		t.Fatal("alice's credential still present after revoke")
	}

	// Neutralise the production persistence call.
	breakPasskeySave(t, st)

	// Revoking bob must fail 500: the production DeleteCredential call
	// did not persist. Check via a fresh store reopened from disk (the
	// in-memory slice already dropped bob, but the disk must not have).
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": bobID}), adminKey, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("revoke with broken persistence = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	srv2 := newTestServer(t, &fakeEngine{}, WithConfig(srv.cfg))
	st2, err := srv2.getPasskeyStore()
	if err != nil {
		t.Fatalf("getPasskeyStore: %v", err)
	}
	if _, ok := st2.GetCredential(bobID); !ok {
		t.Fatal("bob's credential was persisted despite neutralised save")
	}
	if _, ok := st2.GetCredential(aliceID); ok {
		t.Fatal("alice's credential came back after a failed save")
	}
	_, _, allow := pkAuthBegin(t, srv2, "bob", adminKey)
	found := false
	for _, desc := range allow {
		if desc["id"] == bobID {
			found = true
		}
	}
	if !found {
		t.Fatal("bob's credential missing from authenticate/begin despite neutralised revoke")
	}

	// Persistence writable again (fresh server on the same dir): revocation
	// proceeds for real.
	rec = dashReq(t, srv2, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": bobID}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke with writable persistence = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if _, ok := st2.GetCredential(bobID); ok {
		t.Fatal("bob's credential still present after revoke")
	}
	_, _, allow = pkAuthBegin(t, srv2, "bob", adminKey)
	for _, desc := range allow {
		if desc["id"] == bobID {
			t.Fatal("authenticate/begin still lists revoked credential")
		}
	}
}

// TestPasskeyRevokeRestartPersists: a revoked credential stays deleted
// after the store is reopened (a server restart).
func TestPasskeyRevokeRestartPersists(t *testing.T) {
	srv, adminKey, _ := newPasskeyTestServer(t, passkeyModeOn)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	aliceID := pkCredentialID(mustRegisterCredential(t, srv, "alice", adminKey))
	bobID := pkCredentialID(mustRegisterCredential(t, srv, "bob", adminKey))

	// Revoke alice for real.
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": aliceID}), adminKey, ""); rec.Code != http.StatusOK {
		t.Fatalf("revoke alice = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	// Restart: a new server on the same data dir.
	srv2 := newTestServer(t, &fakeEngine{}, WithConfig(srv.cfg))
	st2, err := srv2.getPasskeyStore()
	if err != nil {
		t.Fatalf("getPasskeyStore: %v", err)
	}
	if _, ok := st2.GetCredential(aliceID); ok {
		t.Fatal("alice's credential back after restart")
	}
	if _, ok := st2.GetCredential(bobID); !ok {
		t.Fatal("bob's credential missing after restart")
	}
	// bob is still authenticatable after the restart.
	_, _, allow := pkAuthBegin(t, srv2, "bob", adminKey)
	found := false
	for _, desc := range allow {
		if desc["id"] == bobID {
			found = true
		}
	}
	if !found {
		t.Fatal("bob's credential missing from authenticate/begin after restart")
	}
}

// mustRegisterCredential registers and returns the raw credential id.
func mustRegisterCredential(t *testing.T, srv *Server, operator, adminRaw string) []byte {
	t.Helper()
	credID, _ := pkRegisterCredential(t, srv, operator, adminRaw)
	return credID
}

// TestTotpRotateAndRevokeAudit: rotate and revoke write audit entries
// (dashboard_login_audit.jsonl), keyed by event and status.
func TestTotpRotateAndRevokeAudit(t *testing.T) {
	srv, adminKey, dataDir := newPasskeyTestServer(t, passkeyModeOn)
	pw := dashJWTTestPassword
	dashSetupPassword(t, srv, adminKey, pw)

	secret1, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)
	cookie := totpSessionCookie(t, srv, adminKey, pw, secret1)

	clearUsedCodes(t, srv)
	secret2 := totpNextSecret(t)
	rec := postRotate(t, srv, func(step uint64) string {
		return rotateBodyAtStep(t, secret1, secret2, pw, step)
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	clearUsedCodes(t, srv)
	myCredID, _ := pkRegisterCredential(t, srv, "", adminKey)
	myID := pkCredentialID(myCredID)
	cookie2 := totpSessionCookie(t, srv, adminKey, pw, secret2)
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/revoke",
		dashJSONBody(t, map[string]string{"credential_id": myID}), "", "", cookie2)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	auditPath := filepath.Join(dataDir, dashLoginAuditFile)
	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("login audit log missing: %v", err)
	}
	log := string(raw)
	var rotateSeen, revokeSeen bool
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, `"event":"totp_rotate"`) && strings.Contains(line, `"status":200`) && strings.Contains(line, `"result":"ok"`) {
			rotateSeen = true
		}
		if strings.Contains(line, `"event":"passkey_revoke"`) && strings.Contains(line, `"status":200`) && strings.Contains(line, `"result":"ok"`) {
			revokeSeen = true
		}
	}
	if !rotateSeen {
		t.Fatalf("audit log has no totp_rotate ok entry; log was %q", log)
	}
	if !revokeSeen {
		t.Fatalf("audit log has no passkey_revoke ok entry; log was %q", log)
	}
}

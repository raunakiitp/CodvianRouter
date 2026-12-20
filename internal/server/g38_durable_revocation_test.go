// G38 acceptance: a per-token revocation is durable before the revoke
// call returns, so a crash in that window cannot resurrect the token.
//
// TestRevocationSurvivesRestart revokes a token, then rebuilds the
// store from the persisted state file ONLY (simulating a restart with
// no in-memory state) and proves the revoked token is rejected while a
// token that was never revoked still works.
//
// TestRevocationCorruptStateFileFailsClosed truncates the state file
// and proves the rebuild refuses to start (fail closed) rather than
// silently dropping the revocation record.
package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRevocationSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}

	tok, _, err := st.MintDashboardJWT("", time.Now())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	keep, _, err := st.MintDashboardJWT("", time.Now())
	if err != nil {
		t.Fatalf("mint keep: %v", err)
	}

	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("parse minted token: %v", err)
	}
	// The revoke call must persist BEFORE it returns.
	st.RevokeToken(claims.ID, tok)

	// Simulate the crash window: a fresh process rebuilds the store
	// from disk only.
	st2, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("rebuild after revoke: %v", err)
	}
	if _, err := st2.parseDashboardJWT(tok, time.Now()); err == nil {
		t.Fatalf("revoked token accepted after rebuild from disk; want rejected")
	}
	if _, err := st2.parseDashboardJWT(keep, time.Now()); err != nil {
		t.Fatalf("never-revoked token rejected after rebuild: %v", err)
	}
}

func TestRevocationCorruptStateFileFailsClosed(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	tok, _, err := st.MintDashboardJWT("", time.Now())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	st.RevokeToken(claims.ID, tok)

	// Truncate the persisted state file the way a torn write would.
	statePath := filepath.Join(dir, dashJWTStateFile)
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if err := os.WriteFile(statePath, raw[:len(raw)/2], 0600); err != nil {
		t.Fatalf("truncate state: %v", err)
	}

	// Fail closed: the rebuild must refuse to start on a corrupt
	// revocation record — never silently continue without it, which
	// would resurrect the revoked token.
	if _, err := newDashAuthStore(dir); err == nil {
		t.Fatalf("corrupt state file: rebuild succeeded; want fail-closed error")
	}
}

// TestRevokeTokenSaveFailureReportsErrorAndTokenStaysValid tests that
// when saveJWTStateLocked fails during RevokeToken, the error is
// returned to the caller and the token remains valid (not revoked)
// after a simulated restart.
func TestRevokeTokenSaveFailureReportsErrorAndTokenStaysValid(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}

	tok, _, err := st.MintDashboardJWT("", time.Now())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	keep, _, err := st.MintDashboardJWT("", time.Now())
	if err != nil {
		t.Fatalf("mint keep: %v", err)
	}

	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("parse minted token: %v", err)
	}

	// Do one successful revoke first so the state file exists on disk,
	// then make it read-only to force a save failure on the next save.
	if err := st.RevokeToken(claims.ID, tok); err != nil {
		t.Fatalf("first revoke: %v", err)
	}

	// Make the .tmp path a directory to force a save failure.
	// saveJWTStateLocked opens tmp with O_WRONLY|O_CREATE|O_TRUNC,
	// which fails on both POSIX (EISDIR) and Windows when tmp is a directory.
	statePath := filepath.Join(dir, dashJWTStateFile)
	tmpPath := statePath + ".tmp"
	if err := os.Mkdir(tmpPath, 0700); err != nil {
		t.Fatalf("mkdir tmp path: %v", err)
	}
	defer os.Remove(tmpPath)

	// Mint another token; its revoke will fail to persist.
	tok2, _, err := st.MintDashboardJWT("", time.Now())
	if err != nil {
		t.Fatalf("mint 2: %v", err)
	}
	claims2, err := st.parseDashboardJWT(tok2, time.Now())
	if err != nil {
		t.Fatalf("parse minted token 2: %v", err)
	}

	// RevokeToken must return an error because the save failed.
	if err := st.RevokeToken(claims2.ID, tok2); err == nil {
		t.Fatalf("RevokeToken succeeded despite read-only state file; want error")
	}

	// The token must still be valid in memory (save failed, so revoke didn't persist).
	if _, err := st.parseDashboardJWT(tok2, time.Now()); err != nil {
		t.Fatalf("token was revoked in memory despite save failure: %v", err)
	}
	// The first revoked token must remain revoked in memory.
	if _, err := st.parseDashboardJWT(tok, time.Now()); err == nil {
		t.Fatalf("first token should still be revoked in memory")
	}
	// The other token must still be valid.
	if _, err := st.parseDashboardJWT(keep, time.Now()); err != nil {
		t.Fatalf("unrelated token rejected: %v", err)
	}

	// Simulate restart: rebuild store from disk. The token whose revoke
	// failed to persist must NOT be revoked; the first revoke (persisted
	// before the file was locked) must still be rejected.
	st2, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("rebuild after failed revoke: %v", err)
	}
	if _, err := st2.parseDashboardJWT(tok2, time.Now()); err != nil {
		t.Fatalf("token whose revoke failed to persist rejected after rebuild; save failed so it should still be valid: %v", err)
	}
	if _, err := st2.parseDashboardJWT(tok, time.Now()); err == nil {
		t.Fatalf("first revoked token accepted after rebuild; revoke persisted before lock")
	}
	if _, err := st2.parseDashboardJWT(keep, time.Now()); err != nil {
		t.Fatalf("never-revoked token rejected after rebuild: %v", err)
	}
}

// TestRevokeOperatorTokensSaveFailureReportsError tests that when
// saveJWTStateLocked fails during RevokeOperatorTokens, the error is
// returned and the operator's tokens remain valid.
func TestRevokeOperatorTokensSaveFailureReportsError(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}

	// Create two tokens for the same operator.
	tok1, _, err := st.MintDashboardJWT("alice", time.Now())
	if err != nil {
		t.Fatalf("mint 1: %v", err)
	}
	tok2, _, err := st.MintDashboardJWT("alice", time.Now())
	if err != nil {
		t.Fatalf("mint 2: %v", err)
	}

	// Do one successful revoke first so the state file exists on disk.
	if err := st.RevokeToken(tok1ID(st, tok1), tok1); err != nil {
		t.Fatalf("first revoke: %v", err)
	}

	// Make the .tmp path a directory to force a save failure.
	// saveJWTStateLocked opens tmp with O_WRONLY|O_CREATE|O_TRUNC,
	// which fails on both POSIX (EISDIR) and Windows when tmp is a directory.
	statePath := filepath.Join(dir, dashJWTStateFile)
	tmpPath := statePath + ".tmp"
	if err := os.Mkdir(tmpPath, 0700); err != nil {
		t.Fatalf("mkdir tmp path: %v", err)
	}
	defer os.Remove(tmpPath)

	// RevokeOperatorTokens must return an error.
	if err := st.RevokeOperatorTokens("alice"); err == nil {
		t.Fatalf("RevokeOperatorTokens succeeded despite read-only state file; want error")
	}

	// tok1 was revoked before the lock (persisted): stays revoked.
	if _, err := st.parseDashboardJWT(tok1, time.Now()); err == nil {
		t.Fatalf("token 1 should still be revoked (revoked before lock)")
	}
	// tok2: save failed, so it stays valid in memory.
	if _, err := st.parseDashboardJWT(tok2, time.Now()); err != nil {
		t.Fatalf("token 2 was revoked in memory despite save failure: %v", err)
	}

	// Restart: tok1 stays revoked (persisted before lock), tok2 stays
	// valid (save failed so nothing persisted).
	st2, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("rebuild after failed revoke: %v", err)
	}
	if _, err := st2.parseDashboardJWT(tok1, time.Now()); err == nil {
		t.Fatalf("token 1 accepted after rebuild; revoke persisted before lock")
	}
	if _, err := st2.parseDashboardJWT(tok2, time.Now()); err != nil {
		t.Fatalf("token 2 rejected after rebuild; save failed so it should still be valid: %v", err)
	}
}

// tok1ID returns the jti of tok1 so we can revoke it first.
func tok1ID(st *dashAuthStore, tok string) string {
	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		return ""
	}
	return claims.ID
}

// TestRevokeTokenSaveFailureIsReportedAndNotDone: when the persisted
// revocation record cannot be written, RevokeToken reports the save
// error and does not report the revocation as done — nothing changes
// in memory, the token stays valid, and a restart from disk never sees
// a revocation that never persisted.
func TestRevokeTokenSaveFailureIsReportedAndNotDone(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	tok, _, err := st.MintDashboardJWT("operator-1", time.Now())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("parse minted token: %v", err)
	}
	// Point the state file at a missing directory: persistence fails.
	st.stateFile = filepath.Join(dir, "no-such-dir", dashJWTStateFile)

	if err := st.RevokeToken(claims.ID, tok); err == nil {
		t.Fatalf("RevokeToken: expected the save error to be reported, got nil")
	}

	st.mu.Lock()
	if _, revoked := st.revoked[claims.ID]; revoked {
		t.Fatalf("RevokeToken: jti recorded as revoked although the save failed")
	}
	bound, live := st.tokens[tok]
	st.mu.Unlock()
	if !live || bound != "operator-1" {
		t.Fatalf("RevokeToken: live token index changed although the save failed")
	}

	// A restart from disk sees no revocation record: the state file was
	// never written, so the rebuilt store knows nothing of the revoke.
	st2, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("rebuild after failed save: %v", err)
	}
	if _, err := st2.parseDashboardJWT(tok, time.Now()); err != nil {
		t.Fatalf("restarted store rejects a token whose revocation never persisted: %v", err)
	}
}

// TestRevokeOperatorTokensSaveFailureIsReportedAndNotDone: the same
// persist-or-report contract for the operator-wide revoke path — on
// save failure the error is returned, no jti is recorded as revoked,
// and the live token index is untouched.
func TestRevokeOperatorTokensSaveFailureIsReportedAndNotDone(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	tok, _, err := st.MintDashboardJWT("bob", time.Now())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("parse minted token: %v", err)
	}
	st.stateFile = filepath.Join(dir, "no-such-dir", dashJWTStateFile)

	if err := st.RevokeOperatorTokens("bob"); err == nil {
		t.Fatalf("RevokeOperatorTokens: expected the save error to be reported, got nil")
	}

	st.mu.Lock()
	if _, revoked := st.revoked[claims.ID]; revoked {
		t.Fatalf("RevokeOperatorTokens: jti recorded as revoked although the save failed")
	}
	bound, live := st.tokens[tok]
	st.mu.Unlock()
	if !live || bound != "bob" {
		t.Fatalf("RevokeOperatorTokens: live token index changed although the save failed")
	}
}

// TestRevokeSessionByJTISaveFailureIsReportedAndNotDone: the same
// persist-or-report contract for the per-session revoke path — on
// save failure the error is returned, no jti is recorded as revoked,
// and the live session/token indices are untouched.
func TestRevokeSessionByJTISaveFailureIsReportedAndNotDone(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	tok, _, err := st.MintDashboardJWT("operator-1", time.Now())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("parse minted token: %v", err)
	}
	// Point the state file at a missing directory: persistence fails.
	st.stateFile = filepath.Join(dir, "no-such-dir", dashJWTStateFile)

	revoked, err := st.RevokeSessionByJTI(claims.ID, time.Now())
	if err == nil {
		t.Fatalf("RevokeSessionByJTI: expected the save error to be reported, got nil")
	}
	if revoked {
		t.Fatalf("RevokeSessionByJTI: reported revoked=true although the save failed")
	}

	st.mu.Lock()
	if _, revoked := st.revoked[claims.ID]; revoked {
		t.Fatalf("RevokeSessionByJTI: jti recorded as revoked although the save failed")
	}
	bound, live := st.tokens[tok]
	st.mu.Unlock()
	if !live || bound != "operator-1" {
		t.Fatalf("RevokeSessionByJTI: live token index changed although the save failed")
	}
	// Session list should also be unchanged
	st.mu.Lock()
	if _, ok := st.sessions[claims.ID]; !ok {
		t.Fatalf("RevokeSessionByJTI: session removed from list although the save failed")
	}
	st.mu.Unlock()

	// A restart from disk sees no revocation record: the state file was
	// never written, so the rebuilt store knows nothing of the revoke.
	st2, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("rebuild after failed save: %v", err)
	}
	if _, err := st2.parseDashboardJWT(tok, time.Now()); err != nil {
		t.Fatalf("restarted store rejects a token whose revocation never persisted: %v", err)
	}
}

// TestRevokeSessionByJTINotFound returns (false, nil) for unknown jti.
func TestRevokeSessionByJTINotFound(t *testing.T) {
	dir := t.TempDir()
	st, err := newDashAuthStore(dir)
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	revoked, err := st.RevokeSessionByJTI("unknown-jti", time.Now())
	if err != nil {
		t.Fatalf("RevokeSessionByJTI: unexpected error for unknown jti: %v", err)
	}
	if revoked {
		t.Fatalf("RevokeSessionByJTI: expected revoked=false for unknown jti")
	}
}

// adminScopeVerifier is a test ScopeVerifier that accepts one key and
// grants it the admin scope, so operatorSessionRevokeAllowed passes.
type adminScopeVerifier struct {
	key string
}

func (v *adminScopeVerifier) VerifyKey(_ context.Context, key string) bool { return key == v.key }
func (v *adminScopeVerifier) KeyID(_ context.Context, key string) (string, bool) {
	return v.key, key == v.key
}
func (v *adminScopeVerifier) KeyScopes(_ context.Context, key string) ([]string, bool) {
	return []string{"admin"}, key == v.key
}

// TestHandleOperatorSessionRevokeMapsStoreOutcomes probes the HTTP handler
// translation of the persist-or-report revoke contract:
//   - save failure  -> 500 "session revocation failed to persist"
//   - unknown jti   -> 404 "no active operator session with that token id"
//   - success       -> 200 {jti, revoked: true}
func TestHandleOperatorSessionRevokeMapsStoreOutcomes(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))
	srv.verifier = &adminScopeVerifier{key: "test-key-123"}

	dst, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}

	now := time.Now()
	tok, _, err := dst.MintDashboardJWT("operator-1", now)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	claims, err := dst.parseDashboardJWT(tok, now)
	if err != nil {
		t.Fatalf("parse minted token: %v", err)
	}
	jti := claims.ID

	makeReq := func(jtiVal string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/dashboard/operator-sessions/x/revoke", nil)
		req.Header.Set("Authorization", "Bearer test-key-123")
		req.SetPathValue("jti", jtiVal)
		return req
	}

	// 1. Save failure -> 500 (revocation not applied, error reported).
	dst.stateFile = filepath.Join(t.TempDir(), "no-such-dir", dashJWTStateFile)
	rec := httptest.NewRecorder()
	srv.handleOperatorSessionRevoke(rec, makeReq(jti))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("save failure: status = %d, want 500; body=%s", rec.Code, rec.Body.String())
	}

	// 2. Unknown jti -> 404 (save path works, nothing to revoke).
	dst.stateFile = filepath.Join(t.TempDir(), dashJWTStateFile)
	rec = httptest.NewRecorder()
	srv.handleOperatorSessionRevoke(rec, makeReq("unknown-jti"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown jti: status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}

	// 3. Success -> 200 {jti, revoked: true}.
	rec = httptest.NewRecorder()
	srv.handleOperatorSessionRevoke(rec, makeReq(jti))
	if rec.Code != http.StatusOK {
		t.Fatalf("success: status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
}

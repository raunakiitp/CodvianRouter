package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

const pkTestOrigin = "http://127.0.0.1:443"

// newPasskeyTestServer builds a test server with an admin-scoped
// gateway key and a fresh data dir. mode, when non-empty, sets the
// CODVIAN_DASH_PASSKEY_MODE override for the test.
func newPasskeyTestServer(t *testing.T, mode string) (*Server, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	if mode != "" {
		t.Setenv(passkeyModeEnv, mode)
	}
	cfg := &config.Config{DataDir: dataDir}
	admin, adminRaw, err := config.IssueKey("pk-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("config.IssueKey admin: %v", err)
	}
	if err := cfg.AddGatewayKey(admin); err != nil {
		t.Fatalf("cfg.AddGatewayKey admin: %v", err)
	}
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	return srv, adminRaw, dataDir
}

// pkReq issues one request to a passkey route with a fixed Host so
// the RP ID and origin resolve deterministically (httptest leaves
// both empty). peer overrides RemoteAddr. An optional key is sent as
// the Authorization header (the admin gateway key), so a test can
// distinguish "no credentials at all" (401) from "authenticated but
// passkeys are off" (404).
func pkReq(t *testing.T, srv *Server, method, path, body, peer string, key ...string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Host = "127.0.0.1:443"
	if len(key) > 0 && key[0] != "" {
		req.Header.Set("Authorization", pkAdminHeader(key[0]))
	}
	if peer != "" {
		req.RemoteAddr = peer
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func pkBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("response body is not JSON: %v (body %q)", err, rec.Body.String())
	}
	return m
}

func pkAdminHeader(adminRaw string) string { return "Bearer " + adminRaw }

func padBytes(b []byte) []byte {
	if len(b) > 32 && b[0] == 0 {
		b = b[1:]
	}
	if len(b) > 32 {
		return nil
	}
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}

func leftPad32(b []byte) []byte {
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}

// pkRegisterBegin calls register/begin with an admin key and
// returns the challenge id, raw challenge bytes and the publicKey
// options the server returned.
func pkRegisterBegin(t *testing.T, srv *Server, operator, adminRaw string) (challengeID string, challenge []byte, pubKey map[string]any) {
	t.Helper()
	body := `{"operator":"` + operator + `"}`
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/passkey/register/begin", strings.NewReader(body))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminRaw))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("register begin = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	d := pkBody(t, rec)
	challengeID = d["challenge_id"].(string)
	pubKey = d["publicKey"].(map[string]any)
	var err error
	challenge, err = base64.RawURLEncoding.DecodeString(pubKey["challenge"].(string))
	if err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	return challengeID, challenge, pubKey
}

// pkMakeAttestation builds a fake "none"-attestation registration
// response bound to the dashboard origin and the given challenge.
func pkMakeAttestation(t *testing.T, challengeB64 string, credID []byte, priv *ecdsa.PrivateKey) (clientDataRaw, attestationObject []byte) {
	t.Helper()
	x := leftPad32(priv.PublicKey.X.Bytes())
	y := leftPad32(priv.PublicKey.Y.Bytes())
	cose, err := cborEncode(map[int64]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		t.Fatalf("cborEncode COSE: %v", err)
	}
	rpID := "127.0.0.1"
	rpHash := sha256.Sum256([]byte(rpID))
	// flags byte: 0x40 = attested credential data present (server
	// convention), 0x01 = user present.
	authData := append(rpHash[:], 0x41)
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], 0)
	authData = append(authData, buf[:]...)
	idLen := make([]byte, 2)
	binary.BigEndian.PutUint16(idLen, uint16(len(credID)))
	authData = append(authData, idLen...)
	authData = append(authData, credID...)
	authData = append(authData, cose...)
	cd := map[string]any{"type": "webauthn.create", "challenge": challengeB64, "origin": pkTestOrigin, "crossOrigin": false}
	clientDataRaw, err = json.Marshal(cd)
	if err != nil {
		t.Fatalf("json.Marshal clientData: %v", err)
	}
	att := map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": authData}
	attestationObject, err = cborEncode(att)
	if err != nil {
		t.Fatalf("cborEncode attestation: %v", err)
	}
	return clientDataRaw, attestationObject
}

// pkRegisterFinish submits a registration finish (credID is the raw
// credential id) and returns the decoded response body.
func pkRegisterFinish(t *testing.T, srv *Server, challengeID, operator, adminRaw string, credID []byte, clientDataRaw, attestationObject []byte) map[string]any {
	t.Helper()
	body := map[string]any{
		"challenge_id": challengeID,
		"operator":     operator,
		"id":           base64.RawURLEncoding.EncodeToString(credID),
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientDataRaw),
			"attestationObject": base64.RawURLEncoding.EncodeToString(attestationObject),
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/passkey/register/finish", strings.NewReader(string(raw)))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminRaw))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return pkBody(t, rec)
}

// pkAuthBegin calls authenticate/begin and returns the challenge id,
// raw challenge and allowCredentials. An admin gateway key is required
// (the authenticate surface is scope-protected like every other
// guard-table route).
func pkAuthBegin(t *testing.T, srv *Server, operator, adminKey string) (challengeID string, challenge []byte, allow []map[string]any) {
	t.Helper()
	body := `{}`
	if operator != "" {
		body = `{"operator":"` + operator + `"}`
	}
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/passkey/authenticate/begin", strings.NewReader(body))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminKey))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticate begin = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	d := pkBody(t, rec)
	pk, ok := d["publicKey"].(map[string]any)
	if !ok || pk == nil {
		t.Fatalf("authenticate begin response has no publicKey: %v", d)
	}
	challengeID = d["challenge_id"].(string)
	var err error
	challenge, err = base64.RawURLEncoding.DecodeString(pk["challenge"].(string))
	if err != nil {
		t.Fatalf("decode challenge: %v", err)
	}

	allow = []map[string]any{}
	if ac, ok := pk["allowCredentials"].([]interface{}); ok {
		for _, item := range ac {
			if m, ok := item.(map[string]any); ok {
				allow = append(allow, m)
			}
		}
	}
	return challengeID, challenge, allow
}

// pkAuthFinish submits an authentication finish and returns the
// recorder and the decoded response body. An admin gateway key is
// required (scope-protected route).
func pkAuthFinish(t *testing.T, srv *Server, challengeID string, credID []byte, clientDataRaw, authenticatorData, signatureRaw []byte, adminKey string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	body := map[string]any{
		"challenge_id": challengeID,
		"id":           base64.RawURLEncoding.EncodeToString(credID),
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientDataRaw),
			"authenticatorData": base64.RawURLEncoding.EncodeToString(authenticatorData),
			"signature":         base64.RawURLEncoding.EncodeToString(signatureRaw),
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/passkey/authenticate/finish", strings.NewReader(string(raw)))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminKey))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec, pkBody(t, rec)
}

// pkMakeAssertion builds a fake assertion bound to the dashboard
// origin, the given challenge and authenticator data carrying the
// given sign count, signed by priv.
func pkMakeAssertion(t *testing.T, challengeB64 string, signCount uint32, priv *ecdsa.PrivateKey) (clientDataRaw, authenticatorData, signatureRaw []byte) {
	t.Helper()
	rpID := "127.0.0.1"
	rpHash := sha256.Sum256([]byte(rpID))
	authData := append(rpHash[:], 0x01)
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], signCount)
	authData = append(authData, buf[:]...)
	cd := map[string]any{"type": "webauthn.get", "challenge": challengeB64, "origin": pkTestOrigin, "crossOrigin": false}
	clientDataRaw, err := json.Marshal(cd)
	if err != nil {
		t.Fatalf("json.Marshal clientData: %v", err)
	}
	h := sha256.Sum256(clientDataRaw)
	signingInput := append(authData, h[:]...)
	digest := sha256.Sum256(signingInput)
	r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("ecdsa.Sign: %v", err)
	}
	signatureRaw = append(padBytes(r.Bytes()), padBytes(s.Bytes())...)
	return clientDataRaw, authData, signatureRaw
}

// pkRegisterCredential end-to-end registers one credential for the
// operator and returns its raw id and the private key.
func pkRegisterCredential(t *testing.T, srv *Server, operator, adminRaw string) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	cid, challenge, _ := pkRegisterBegin(t, srv, operator, adminRaw)
	credID := make([]byte, 16)
	if _, err := rand.Read(credID); err != nil {
		t.Fatalf("rand: %v", err)
	}
	clientDataRaw, att := pkMakeAttestation(t, base64.RawURLEncoding.EncodeToString(challenge), credID, priv)
	d := pkRegisterFinish(t, srv, cid, operator, adminRaw, credID, clientDataRaw, att)
	if d["registered"] != true {
		t.Fatalf("register finish = %v, want registered true", d)
	}
	if got := d["credential_id"]; got != base64.RawURLEncoding.EncodeToString(credID) {
		t.Fatalf("credential_id = %v, want %q", got, base64.RawURLEncoding.EncodeToString(credID))
	}
	return credID, priv
}

// TestPasskeyStoreDefaultOff: with no data dir the store starts
// empty, mode off.
func TestPasskeyStoreDefaultOff(t *testing.T) {
	st, err := newPasskeyStore("")
	if err != nil {
		t.Fatalf("newPasskeyStore: %v", err)
	}
	if got := st.Mode(); got != passkeyModeOff {
		t.Fatalf("Mode = %q, want %q", got, passkeyModeOff)
	}
	if got := st.Credentials(); len(got) != 0 {
		t.Fatalf("Credentials = %d, want 0", len(got))
	}
}

// TestPasskeyStorePersistRoundTrip: mode and credentials survive
// reopening the store; the file is written 0600.
func TestPasskeyStorePersistRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := newPasskeyStore(dir)
	if err != nil {
		t.Fatalf("newPasskeyStore: %v", err)
	}
	if err := st.SetMode(passkeyModeOn); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	cred := passkeyCredential{ID: "cred-1", PublicKey: "pubkey-1", SignCount: 7, Operator: "alice"}
	if err := st.AddCredential(cred); err != nil {
		t.Fatalf("AddCredential: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, passkeyStoreFile))
	if err != nil {
		t.Fatalf("passkey_store.json missing: %v", err)
	}
	if got := info.Mode().Perm(); runtime.GOOS == "windows" {
		if got != 0600 && got != 0666 {
			t.Fatalf("file mode = %o, want 0600 (Windows reports 0666)", got)
		}
	} else if got != 0600 {
		t.Fatalf("file mode = %o, want 0600", got)
	}
	st2, err := newPasskeyStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := st2.Mode(); got != passkeyModeOn {
		t.Fatalf("reopened Mode = %q, want %q", got, passkeyModeOn)
	}
	cred, ok := st2.GetCredential("cred-1")
	if !ok || cred.ID != "cred-1" || cred.PublicKey != "pubkey-1" || cred.SignCount != 7 || cred.Operator != "alice" {
		t.Fatalf("reopened credential = %+v, want id cred-1 operator alice count 7", cred)
	}
	if err := st2.AddCredential(cred); err == nil {
		t.Fatal("duplicate credential id was accepted")
	}
}

// TestPasskeyStoreVersionGuard: unknown store versions fail closed.
func TestPasskeyStoreVersionGuard(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, passkeyStoreFile), []byte(`{"version":2}`), 0600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := newPasskeyStore(dir); err == nil {
		t.Fatal("unknown store version was accepted")
	}
	// v0 (pre-version) loads as an empty v1 store.
	if err := os.WriteFile(filepath.Join(dir, passkeyStoreFile), []byte(`{"version":0,"credentials":[]}`), 0600); err != nil {
		t.Fatalf("write: %v", err)
	}
	st, err := newPasskeyStore(dir)
	if err != nil {
		t.Fatalf("v0 store: %v", err)
	}
	if got := st.Mode(); got != passkeyModeOff {
		t.Fatalf("v0 Mode = %q, want %q", got, passkeyModeOff)
	}
}

// TestPasskeyModeEnvOverride: CODVIAN_DASH_PASSKEY_MODE wins over
// the persisted value; a bogus value falls back to off.
func TestPasskeyModeEnvOverride(t *testing.T) {
	srv, _, _ := newPasskeyTestServer(t, passkeyModeOn)
	if got := srv.dashboardPasskeyMode(); got != passkeyModeOn {
		t.Fatalf("mode = %q, want %q", got, passkeyModeOn)
	}
	t.Setenv(passkeyModeEnv, "bogus")
	if got := srv.dashboardPasskeyMode(); got != passkeyModeOff {
		t.Fatalf("bogus mode = %q, want %q", got, passkeyModeOff)
	}
}

// TestPasskeyRoutesReachableOnlyWhenEnabled: every passkey route
// answers 404 in mode off, and is reachable (auth may still
// refuse) in modes on/only.
func TestPasskeyRoutesReachableOnlyWhenEnabled(t *testing.T) {
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/dashboard/auth/passkey/status", ""},
		{http.MethodPost, "/dashboard/auth/passkey/register/begin", "{}"},
		{http.MethodPost, "/dashboard/auth/passkey/register/finish", "{}"},
		{http.MethodPost, "/dashboard/auth/passkey/authenticate/begin", "{}"},
		{http.MethodPost, "/dashboard/auth/passkey/authenticate/finish", "{}"},
	}
	for _, mode := range []string{passkeyModeOff, passkeyModeOn, passkeyModeOnly} {
		srv, adminRaw, _ := newPasskeyTestServer(t, mode)
		for _, rt := range routes {
			rec := pkReq(t, srv, rt.method, rt.path, rt.body, "203.0.113.7:443", adminRaw)
			if mode == passkeyModeOff {
				if rec.Code != http.StatusNotFound {
					t.Errorf("mode off: %s %s = %d, want 404 (body %q)", rt.method, rt.path, rec.Code, rec.Body.String())
				}
				continue
			}
			if rec.Code == http.StatusNotFound {
				t.Errorf("mode %s: %s %s = 404, want reachable", mode, rt.method, rt.path)
			}
		}
	}
}

// TestPasskeyRegistrationRequiresSessionOrKey: registering a
// passkey needs an operator session or an admin gateway key.
func TestPasskeyRegistrationRequiresSessionOrKey(t *testing.T) {
	srv, adminRaw, _ := newPasskeyTestServer(t, passkeyModeOn)
	rec := pkReq(t, srv, http.MethodPost, "/dashboard/auth/passkey/register/begin", "", "203.0.113.7:443")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("register begin anonymously = %d, want 401", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/passkey/register/begin", strings.NewReader(`{"operator":"alice"}`))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminRaw))
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("register begin with admin key = %d, want 200 (body %q)", rec2.Code, rec2.Body.String())
	}
}

// TestPasskeyRegisterAndAuthenticateRoundTrip: register a
// credential, then complete passkey sign-in and receive a
// dashboard session.
func TestPasskeyRegisterAndAuthenticateRoundTrip(t *testing.T) {
	srv, adminRaw, _ := newPasskeyTestServer(t, passkeyModeOn)

	credID, priv := pkRegisterCredential(t, srv, "alice", adminRaw)

	// A malformed finish (empty challenge body) is rejected.
	cid2, _, _ := pkAuthBegin(t, srv, "alice", adminRaw)
	_, d := pkAuthFinish(t, srv, cid2, credID, nil, nil, nil, adminRaw)
	if d["error"] == nil {
		t.Fatal("authenticate finish with empty challenge body was accepted")
	}

	// Real sign-in: fresh challenge, valid assertion, counter 1.
	cid, challenge, allow := pkAuthBegin(t, srv, "alice", adminRaw)
	if len(allow) != 1 || allow[0]["id"] != base64.RawURLEncoding.EncodeToString(credID) {
		t.Fatalf("allowCredentials = %v, want the registered credential", allow)
	}
	clientData, authData, sig := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge), 1, priv)
	rec1, d := pkAuthFinish(t, srv, cid, credID, clientData, authData, sig, adminRaw)
	if d["logged_in"] != true {
		t.Fatalf("authenticate finish = %v, want logged_in true", d)
	}
	if got := d["operator"]; got != "alice" {
		t.Fatalf("operator = %v, want alice", got)
	}

	// A dashboard session cookie was minted.
	cookieFound := false
	for _, c := range rec1.Result().Cookies() {
		if c.Name == dashSessionCookie {
			cookieFound = true
		}
	}
	if !cookieFound {
		t.Fatal("no dashboard session cookie after passkey sign-in")
	}
}

// TestPasskeyReplayAndSignCount: challenges are single-use and
// sign-count regression is rejected.
func TestPasskeyReplayAndSignCount(t *testing.T) {
	srv, adminRaw, _ := newPasskeyTestServer(t, passkeyModeOn)
	credID, priv := pkRegisterCredential(t, srv, "bob", adminRaw)

	// First sign-in with counter 1 succeeds; store now holds count 1.
	cid, challenge, _ := pkAuthBegin(t, srv, "bob", adminRaw)
	clientData, authData, sig := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge), 1, priv)
	_, d := pkAuthFinish(t, srv, cid, credID, clientData, authData, sig, adminRaw)
	if d["logged_in"] != true {
		t.Fatalf("first sign-in = %v, want logged_in true", d)
	}

	// Same challenge again: consumed, rejected.
	_, d = pkAuthFinish(t, srv, cid, credID, clientData, authData, sig, adminRaw)
	if d["error"] == nil {
		t.Fatal("challenge replay was accepted")
	}

	// Fresh challenge with the same counter: sign-count regression, rejected.
	cid2, challenge2, _ := pkAuthBegin(t, srv, "bob", adminRaw)
	clientData2, authData2, sig2 := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge2), 1, priv)
	_, d = pkAuthFinish(t, srv, cid2, credID, clientData2, authData2, sig2, adminRaw)
	if d["error"] == nil {
		t.Fatal("sign-count replay was accepted")
	}

	// Fresh challenge with counter 2: accepted, count advances.
	cid3, challenge3, _ := pkAuthBegin(t, srv, "bob", adminRaw)
	clientData3, authData3, sig3 := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge3), 2, priv)
	_, d = pkAuthFinish(t, srv, cid3, credID, clientData3, authData3, sig3, adminRaw)
	if d["logged_in"] != true {
		t.Fatalf("second sign-in = %v, want logged_in true", d)
	}
}

// TestPasskeyAuthenticateRejectionPaths: unknown credential,
// tampered origin and wrong signature are all refused.
func TestPasskeyAuthenticateRejectionPaths(t *testing.T) {
	srv, adminRaw, _ := newPasskeyTestServer(t, passkeyModeOn)
	credID, priv := pkRegisterCredential(t, srv, "carol", adminRaw)

	// Unknown credential id.
	cid, challenge, _ := pkAuthBegin(t, srv, "carol", adminRaw)
	clientData, authData, sig := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge), 1, priv)
	unknown := make([]byte, 16)
	_, d := pkAuthFinish(t, srv, cid, unknown, clientData, authData, sig, adminRaw)
	if d["error"] == nil {
		t.Fatal("unknown credential was accepted")
	}

	// Tampered origin in clientDataJSON is rejected.
	tamperedCD := map[string]any{"type": "webauthn.get", "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": "http://evil.example", "crossOrigin": false}
	tamperedRaw, err := json.Marshal(tamperedCD)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	_, d = pkAuthFinish(t, srv, cid, credID, tamperedRaw, authData, sig, adminRaw)
	if d["error"] == nil {
		t.Fatal("tampered origin was accepted")
	}

	// Wrong signature is rejected: sign a different message.
	h := sha256.Sum256([]byte("not the signing input"))
	signingInput := append(authData, h[:]...)
	r, s, err := ecdsa.Sign(rand.Reader, priv, signingInput[:])
	if err != nil {
		t.Fatalf("ecdsa.Sign: %v", err)
	}
	badSig := append(padBytes(r.Bytes()), padBytes(s.Bytes())...)
	cid3, challenge3, _ := pkAuthBegin(t, srv, "carol", adminRaw)
	clientData3, authData3, _ := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge3), 2, priv)
	_, d = pkAuthFinish(t, srv, cid3, credID, clientData3, authData3, badSig, adminRaw)
	if d["error"] == nil {
		t.Fatal("wrong signature was accepted")
	}
}

// TestPasskeyOnlyModeRefusesRemotePassword: in mode only, a remote
// password login is refused 403 before any password check and the
// refusal is recorded in the login audit log.
func TestPasskeyOnlyModeRefusesRemotePassword(t *testing.T) {
	srv, adminRaw, dataDir := newPasskeyTestServer(t, passkeyModeOnly)

	// Set the dashboard password first (admin key).
	setupBody, _ := json.Marshal(map[string]any{"password": "correct-horse-battery-staple-1"})
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/setup", strings.NewReader(string(setupBody)))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminRaw))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}

	// Remote password login: refused 403, password never checked.
	loginBody, _ := json.Marshal(map[string]any{"password": "correct-horse-battery-staple-1"})
	req = httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", strings.NewReader(string(loginBody)))
	req.Host = "127.0.0.1:443"
	req.RemoteAddr = "203.0.113.7:443"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote password login in only mode = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}

	// The refusal is recorded in the login audit log.
	auditPath := filepath.Join(dataDir, dashLoginAuditFile)
	auditRaw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("login audit log missing: %v", err)
	}
	found := false
	for _, line := range strings.Split(string(auditRaw), "\n") {
		wantEvent := "password_login"
		wantStatus := `"status":403`
		if strings.Contains(line, wantEvent) && strings.Contains(line, wantStatus) {
			found = true
		}
	}
	if !found {
		t.Fatalf("login audit log has no password_login 403 entry; log was %q", string(auditRaw))
	}
}

// TestPasskeyOnlyModeLoopbackPasswordRecovery: in mode only,
// loopback password login keeps working as recovery.
func TestPasskeyOnlyModeLoopbackPasswordRecovery(t *testing.T) {
	srv, adminRaw, _ := newPasskeyTestServer(t, passkeyModeOnly)

	setupBody, _ := json.Marshal(map[string]any{"password": "correct-horse-battery-staple-1"})
	req := httptest.NewRequest(http.MethodPost, "/dashboard/auth/setup", strings.NewReader(string(setupBody)))
	req.Host = "127.0.0.1:443"
	req.Header.Set("Authorization", pkAdminHeader(adminRaw))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup = %d, want 201", rec.Code)
	}

	loginBody, _ := json.Marshal(map[string]any{"password": "correct-horse-battery-staple-1"})
	req = httptest.NewRequest(http.MethodPost, "/dashboard/auth/login", strings.NewReader(string(loginBody)))
	req.Host = "127.0.0.1:443"
	req.RemoteAddr = "127.0.0.1:443"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback password login in only mode = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	d := pkBody(t, rec)
	if d["logged_in"] != true {
		t.Fatalf("login = %v, want logged_in true", d)
	}
}

// TestPasskeyOnlyModePasskeyLoginFromAnywhere: in mode only,
// passkey sign-in works from a remote peer even though remote
// password login is refused.
func TestPasskeyOnlyModePasskeyLoginFromAnywhere(t *testing.T) {
	srv, adminRaw, _ := newPasskeyTestServer(t, passkeyModeOnly)

	credID, priv := pkRegisterCredential(t, srv, "dan", adminRaw)

	cid, challenge, allow := pkAuthBegin(t, srv, "dan", adminRaw)
	if len(allow) != 1 || allow[0]["id"] != base64.RawURLEncoding.EncodeToString(credID) {
		t.Fatalf("allowCredentials = %v, want the registered credential", allow)
	}
	clientData, authData, sig := pkMakeAssertion(t, base64.RawURLEncoding.EncodeToString(challenge), 1, priv)
	_, d := pkAuthFinish(t, srv, cid, credID, clientData, authData, sig, adminRaw)
	if d["logged_in"] != true {
		t.Fatalf("remote passkey sign-in in only mode = %v, want logged_in true", d)
	}
	if got := d["operator"]; got != "dan" {
		t.Fatalf("operator = %v, want dan", got)
	}
}

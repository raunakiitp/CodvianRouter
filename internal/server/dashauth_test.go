package server

// Dashboard operator login tests with JWT sessions (Area A15 Phase 0,
// §P0). These exercise the real handlers through ServeHTTP — no mocks
// of the auth logic itself. Each test builds its own server (fresh
// in-memory or on-disk store, fresh throttle state).
//
// Login mints an HS256 dashboard JWT (internal/oauth, stdlib only)
// and sets it as the HttpOnly codvian_dash_session cookie (30 days).
// The feed gate verifies shape, alg HS256 only, signature, issuer,
// subject prefix "dashboard-operator:", expiry, issued-at and the
// token epoch on every request; an expired token names its expiry in
// the 401, anything malformed answers 401 without leaking why.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/oauth"
)

const dashJWTTestPassword = "correct-horse-battery-staple-1"
const dashJWTTestPassword2 = "another-horse-battery-staple-2"

// newDashAuthServer builds a test server whose gateway keys are real
// config keys: one admin key and one non-admin key. WithConfig
// installs the config verifier, so adminScopeOK can name scopes.
func newDashAuthServer(t *testing.T, dataDir string) (*Server, string, string) {
	t.Helper()
	cfg := &config.Config{DataDir: dataDir}
	admin, adminRaw, err := config.IssueKey("dashauth-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("config.IssueKey admin: %v", err)
	}
	if err := cfg.AddGatewayKey(admin); err != nil {
		t.Fatalf("cfg.AddGatewayKey admin: %v", err)
	}
	user, userRaw, err := config.IssueKey("dashauth-user", []string{"models"}, 0)
	if err != nil {
		t.Fatalf("config.IssueKey user: %v", err)
	}
	if err := cfg.AddGatewayKey(user); err != nil {
		t.Fatalf("cfg.AddGatewayKey user: %v", err)
	}
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	return srv, adminRaw, userRaw
}

// dashReq issues one request against the real handler chain. peer
// overrides RemoteAddr ("" keeps httptest's 192.0.2.1:1234); the login
// throttle keys off the peer.
func dashReq(t *testing.T, srv *Server, method, path, body, key, peer string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	if peer != "" {
		req.RemoteAddr = peer
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func dashJSONBody(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(raw)
}

func dashBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("response body is not JSON: %v (body %q)", err, rec.Body.String())
	}
	return m
}

func dashAuthCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == dashSessionCookie {
			return c
		}
	}
	t.Fatalf("no %q cookie in response (Set-Cookie: %q)", dashSessionCookie, rec.Header().Get("Set-Cookie"))
	return nil
}

// dashSessionCookieFrom is the legacy helper name, kept for
// a11_gaps_test.go and a9_dash4_test.go.
func dashSessionCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	return dashAuthCookieFrom(t, rec)
}
func dashCookieValue(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return dashAuthCookieFrom(t, rec).Value
}

// dashVerifyCookie parses the response's session cookie as a live
// dashboard JWT and returns its claims, failing the test otherwise.
func dashVerifyCookie(t *testing.T, srv *Server, rec *httptest.ResponseRecorder) *oauth.DashboardClaims {
	t.Helper()
	return dashVerifyToken(t, srv, dashCookieValue(t, rec))
}

func dashVerifyToken(t *testing.T, srv *Server, tok string) *oauth.DashboardClaims {
	t.Helper()
	st, err := srv.dashboardAuth()
	if err != nil || st == nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	claims, err := st.parseDashboardJWT(tok, time.Now())
	if err != nil {
		t.Fatalf("cookie is not a valid dashboard JWT: %v", err)
	}
	return claims
}

func feedWithCookie(t *testing.T, srv *Server, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return dashReq(t, srv, http.MethodGet, "/dashboard/overview", "", "", "", cookie)
}

func feedWithToken(t *testing.T, srv *Server, tok string) *httptest.ResponseRecorder {
	t.Helper()
	return dashReq(t, srv, http.MethodGet, "/dashboard/overview", "", "", "",
		&http.Cookie{Name: dashSessionCookie, Value: tok})
}

func feedWithKey(t *testing.T, srv *Server, key string) *httptest.ResponseRecorder {
	t.Helper()
	return dashReq(t, srv, http.MethodGet, "/dashboard/overview", "", key, "")
}

// dashSetupPassword sets the first dashboard password; it must
// answer 201 with password_set true.
func dashSetupPassword(t *testing.T, srv *Server, adminKey, pw string) {
	t.Helper()
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": pw}), adminKey, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["password_set"]; got != true {
		t.Fatalf("setup password_set = %v, want true", got)
	}
}

// dashLoginOK logs in with pw; it must answer 200 and set the JWT
// cookie, which is returned.
func dashLoginOK(t *testing.T, srv *Server, pw string) *http.Cookie {
	t.Helper()
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": pw}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["logged_in"]; got != true {
		t.Fatalf("login logged_in = %v, want true", got)
	}
	return dashAuthCookieFrom(t, rec)
}

// signRawJWT signs an HS256 JWT with header/payload maps for
// cross-surface and wrong-alg test fixtures.
func signRawJWT(key []byte, header map[string]string, payload map[string]any) string {
	h, _ := json.Marshal(header)
	p, _ := json.Marshal(payload)
	unsigned := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// totpCodeForStep returns the 6-digit TOTP code for secret at the given
// 30-second step. Tests use it to avoid real-time sleeps: instead of
// sleeping until the next step boundary, generate the code for the next
// step directly.
func totpCodeForStep(t *testing.T, secret string, step uint64) string {
	t.Helper()
	sb, err := base32.StdEncoding.DecodeString(secret)
	if err != nil {
		t.Fatalf("base32 decode secret: %v", err)
	}
	var cb [8]byte
	binary.BigEndian.PutUint64(cb[:], step)
	mac := hmac.New(sha1.New, sb)
	mac.Write(cb[:])
	hash := mac.Sum(nil)
	offset := hash[len(hash)-1] & 0x0F
	bin := (uint32(hash[offset])&0x7F)<<24 |
		(uint32(hash[offset+1])&0xFF)<<16 |
		(uint32(hash[offset+2])&0xFF)<<8 |
		uint32(hash[offset+3])&0xFF
	return fmt.Sprintf("%06d", bin%1000000)
}

// verifyTOTPWithFreshCode POSTs the TOTP verify endpoint with a freshly
// generated current-step code, retrying a bounded number of times: the
// 30-second TOTP step can advance between code generation and the
// handler's time.Now() validation (observed in CI under -race, where
// instrumentation widens the in-process gap), and a code for the
// previous step is correctly rejected as stale. Every attempt uses a
// genuine current-step code; the retry only absorbs step-boundary
// crossings, never wrong-code outcomes.
func verifyTOTPWithFreshCode(t *testing.T, srv *Server, adminKey, secret string) *httptest.ResponseRecorder {
	t.Helper()
	var rec *httptest.ResponseRecorder
	for attempt := 0; attempt < 3; attempt++ {
		code := totpCodeForStep(t, secret, uint64(time.Now().Unix()/30))
		rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
			dashJSONBody(t, map[string]string{"code": code}), adminKey, "")
		if rec.Code == http.StatusOK {
			return rec
		}
	}
	return rec
}

// clearUsedCodes clears the TOTP replay cache so a freshly generated code
// for the current step is not rejected as a replay of the enrollment code.
func clearUsedCodes(t *testing.T, srv *Server) {
	t.Helper()
	tst, err := srv.totpStoreFor()
	if err != nil || tst == nil {
		t.Fatalf("totpStoreFor: %v", err)
	}
	tst.mu.Lock()
	tst.usedCodes = map[string]time.Time{}
	tst.mu.Unlock()
}

func TestDashSetupFlow(t *testing.T) {
	srv, adminKey, userKey := newDashAuthServer(t, "")
	pw := dashJWTTestPassword

	// No key at all: 401.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": pw}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("setup without key status = %d, want 401", rec.Code)
	}
	// A non-admin key authenticates but may not set the password: 403.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": pw}), userKey, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("setup with non-admin key status = %d, want 403", rec.Code)
	}
	// Too-short password: 400, nothing set.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": "short"}), adminKey, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("setup with short password status = %d, want 400", rec.Code)
	}
	// First valid setup: 201.
	dashSetupPassword(t, srv, adminKey, pw)
	// A second setup is a conflict.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/setup",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword2}), adminKey, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("second setup status = %d, want 409", rec.Code)
	}
}

func TestDashSetupPersistsHash0600AndReload(t *testing.T) {
	dir := t.TempDir()
	srv, adminKey, _ := newDashAuthServer(t, dir)
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	raw, err := os.ReadFile(filepath.Join(dir, dashAuthFile))
	if err != nil {
		t.Fatalf("dashboard password file unreadable: %v", err)
	}
	if strings.Contains(string(raw), dashJWTTestPassword) {
		t.Fatal("dashboard password file contains the plaintext password")
	}
	var state dashAuthState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("dashboard password file is not JSON: %v", err)
	}
	if state.Version != 1 || !strings.HasPrefix(state.Hash, "$argon2id$v=19$") {
		t.Fatalf("dashboard password hash = %q, want an Argon2id v19 hash", state.Hash)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(dir, dashAuthFile)); err != nil {
			t.Fatalf("stat dashboard password file: %v", err)
		} else if fi.Mode().Perm() != 0600 {
			t.Fatalf("dashboard password file mode = %o, want 0600", fi.Mode().Perm())
		}
	}
	// The JWT signing key file is generated alongside (0600).
	keyRaw, err := os.ReadFile(filepath.Join(dir, dashJWTKeyFile))
	if err != nil {
		t.Fatalf("dashboard jwt key file missing: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(dir, dashJWTKeyFile)); err != nil {
			t.Fatalf("stat dashboard jwt key file: %v", err)
		} else if fi.Mode().Perm() != 0600 {
			t.Fatalf("dashboard jwt key file mode = %o, want 0600", fi.Mode().Perm())
		}
	}
	var jwk struct {
		Version int    `json:"version"`
		Key     string `json:"key"`
	}
	if err := json.Unmarshal(keyRaw, &jwk); err != nil || jwk.Version != 1 || jwk.Key == "" {
		t.Fatalf("dashboard jwt key file malformed: %q", string(keyRaw))
	}
	if _, err := base64.StdEncoding.DecodeString(jwk.Key); err != nil {
		t.Fatal("dashboard jwt key is not base64")
	}

	// A fresh server on the same data dir reloads the hash: the
	// password still logs in.
	srv2, _, _ := newDashAuthServer(t, dir)
	dashLoginOK(t, srv2, dashJWTTestPassword)
}

func TestJWTLoginMints30DayCookie(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	now := time.Now()
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	body := dashBody(t, rec)
	if body["logged_in"] != true {
		t.Fatalf("login logged_in = %v, want true", body["logged_in"])
	}
	expStr, _ := body["expires_at"].(string)
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil {
		t.Fatalf("expires_at %q not RFC3339: %v", expStr, err)
	}
	if d := time.Until(exp); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("expires_at is %v from now, want ~30d", d)
	}

	c := dashAuthCookieFrom(t, rec)
	if !c.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}
	if c.Path != "/" {
		t.Fatalf("cookie Path = %q, want /", c.Path)
	}
	if c.MaxAge != int(oauth.DashboardTokenTTL.Seconds()) {
		t.Fatalf("cookie MaxAge = %d, want %d (30d)", c.MaxAge, int(oauth.DashboardTokenTTL.Seconds()))
	}
	if d := time.Until(c.Expires); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("cookie Expires is %v from now, want ~30d", d)
	}

	claims := dashVerifyCookie(t, srv, rec)
	if claims.Subject != "dashboard-operator:" {
		t.Fatalf("cookie subject = %q, want dashboard-operator: (shared password)", claims.Subject)
	}
	st, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	if claims.Epoch != st.CurrentEpoch() {
		t.Fatalf("cookie epoch = %d, want current epoch %d", claims.Epoch, st.CurrentEpoch())
	}
	if claims.Issuer != "codvian-router" {
		t.Fatalf("cookie issuer = %q", claims.Issuer)
	}
	if claims.IssuedAt > now.Unix()+60 {
		t.Fatalf("cookie iat = %d, want not in the future (now %d)", claims.IssuedAt, now.Unix())
	}
	if strings.Count(c.Value, ".") != 2 {
		t.Fatalf("cookie value is not a 3-part JWT: %q", c.Value)
	}

	// The cookie opens the gated feed; without it the feed is 401.
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusOK {
		t.Fatalf("feed with cookie status = %d, want 200", rec.Code)
	}
	if rec := dashReq(t, srv, http.MethodGet, "/dashboard/overview", "", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed without cookie status = %d, want 401", rec.Code)
	}
}

func TestJWTLoginPerOperatorSubject(t *testing.T) {
	dir := t.TempDir()
	srv, adminKey, _ := newDashAuthServer(t, dir)
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	ost, err := NewOperatorStore(dir)
	if err != nil {
		t.Fatalf("NewOperatorStore: %v", err)
	}
	if err := ost.Create("alice", "alice-password-123456", "owner"); err != nil {
		t.Fatalf("Create alice: %v", err)
	}
	srv.operatorStore = ost

	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "alice", "password": "alice-password-123456"}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator login status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	claims := dashVerifyCookie(t, srv, rec)
	if claims.Subject != "dashboard-operator:alice" {
		t.Fatalf("cookie subject = %q, want dashboard-operator:alice", claims.Subject)
	}
	st, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	if claims.Epoch != st.CurrentEpoch() {
		t.Fatalf("cookie epoch = %d, want current epoch %d", claims.Epoch, st.CurrentEpoch())
	}
	if body := dashBody(t, rec); body["operator"] != "alice" {
		t.Fatalf("login body operator = %v, want alice", body["operator"])
	}
	if rec := feedWithCookie(t, srv, dashAuthCookieFrom(t, rec)); rec.Code != http.StatusOK {
		t.Fatalf("feed with operator cookie status = %d, want 200", rec.Code)
	}

	// Wrong operator password: 401, no cookie.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "alice", "password": "wrong-password"}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad operator password status = %d, want 401", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == dashSessionCookie {
			t.Fatal("failed operator login set a cookie")
		}
	}
}

func TestJWTTamperedCookie401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	c := dashLoginOK(t, srv, dashJWTTestPassword)

	parts := strings.Split(c.Value, ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	sig[5] ^= 0xFF // corrupt the signature
	parts[2] = base64.RawURLEncoding.EncodeToString(sig)
	tampered := strings.Join(parts, ".")

	if rec := feedWithToken(t, srv, tampered); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered token status = %d, want 401", rec.Code)
	}
}

func TestJWTWrongAlgRejected401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	future := time.Now().Add(24 * time.Hour).Unix()
	validClaims := map[string]any{
		"iss": "codvian-router", "sub": "dashboard-operator:", "exp": future,
		"iat": time.Now().Unix(), "jti": "alg-test", "epoch": 0,
	}
	for _, alg := range []string{"none", "RS256", "HS384"} {
		tok := signRawJWT(nil, map[string]string{"alg": alg, "typ": "JWT"}, validClaims)
		if rec := feedWithToken(t, srv, tok); rec.Code != http.StatusUnauthorized {
			t.Fatalf("alg=%s token status = %d, want 401", alg, rec.Code)
		}
	}
}

func TestJWTWrongKey401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	_, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	other := make([]byte, 32)
	if _, err := rand.Read(other); err != nil {
		t.Fatal(err)
	}
	tok, _, err := oauth.SignDashboardJWT(other, "", 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rec := feedWithToken(t, srv, tok); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-key token status = %d, want 401", rec.Code)
	}
}

func TestGatewayTokenAsDashboardCookie401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	st, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	// A gateway-shaped token (oauth-client subject, aud claim) signed
	// with the dashboard key must still be rejected: subject prefix.
	tok := signRawJWT(st.jwtKey, map[string]string{"alg": "HS256", "typ": "JWT"},
		map[string]any{"iss": "codvian-router", "sub": "oauth-client:alice", "aud": "codvian-router",
			"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "jti": "gw-x", "epoch": 0})
	if rec := feedWithToken(t, srv, tok); rec.Code != http.StatusUnauthorized {
		t.Fatalf("gateway-shaped token as cookie status = %d, want 401", rec.Code)
	}
}

func TestDashboardJWTAsGatewayBearer401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	c := dashLoginOK(t, srv, dashJWTTestPassword)

	// A dashboard JWT presented as a gateway bearer token is not a
	// gateway credential: no aud claim -> the OAuth verifier refuses it.
	if rec := feedWithKey(t, srv, c.Value); rec.Code != http.StatusUnauthorized {
		t.Fatalf("dashboard JWT as gateway bearer status = %d, want 401", rec.Code)
	}
}

func TestJWTExpiredNamesExpiry(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	st, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	// Minted 31 days ago: exp is one day in the past.
	tok, _, err := oauth.SignDashboardJWT(st.jwtKey, "", st.epoch,
		time.Now().Add(-31*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	rec := feedWithToken(t, srv, tok)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired token status = %d, want 401", rec.Code)
	}
	msg := rec.Body.String()
	if !strings.Contains(msg, "expired") {
		t.Fatalf("expired-token 401 does not name the expiry: %q", msg)
	}
}

func TestJWTFutureIat401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	st, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	tok, _, err := oauth.SignDashboardJWT(st.jwtKey, "", st.epoch, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	rec := feedWithToken(t, srv, tok)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("future-iat token status = %d, want 401", rec.Code)
	}
	if strings.Contains(string(rec.Body.Bytes()), "expired") {
		t.Fatal("future-iat 401 must not name an expiry (token is not expired)")
	}
}

func TestJWTWrongEpoch401(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	st, err := srv.dashboardAuth()
	if err != nil {
		t.Fatalf("dashboardAuth: %v", err)
	}
	tok, _, err := oauth.SignDashboardJWT(st.jwtKey, "", 99, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rec := feedWithToken(t, srv, tok)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-epoch token status = %d, want 401", rec.Code)
	}
	if strings.Contains(string(rec.Body.Bytes()), "expired") {
		t.Fatal("wrong-epoch 401 must not name an expiry")
	}
}

func TestLoginLogout(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	// Logout with neither session nor key: 401, nothing to end.
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/logout", "", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("logout without session status = %d, want 401", rec.Code)
	}

	c := dashLoginOK(t, srv, dashJWTTestPassword)
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusOK {
		t.Fatalf("feed with cookie status = %d, want 200", rec.Code)
	}

	// Logout with the cookie: 200, logged out, cookie cleared.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/logout", "", "", "", c)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["logged_in"]; got != false {
		t.Fatalf("logout logged_in = %v, want false", got)
	}
	cleared := dashAuthCookieFrom(t, rec)
	if cleared.MaxAge >= 0 {
		t.Fatalf("logout cookie MaxAge = %d, want negative (cleared)", cleared.MaxAge)
	}

	// The old token is dead: feed 401 with it.
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with logged-out cookie status = %d, want 401", rec.Code)
	}
	// Logging in again mints a fresh working token.
	c2 := dashLoginOK(t, srv, dashJWTTestPassword)
	if c2.Value == c.Value {
		t.Fatal("re-login minted the same token")
	}
	if rec := feedWithCookie(t, srv, c2); rec.Code != http.StatusOK {
		t.Fatalf("feed with fresh cookie status = %d, want 200", rec.Code)
	}
}

func TestLogoutRevokesSingleTokenOnly(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	c1 := dashLoginOK(t, srv, dashJWTTestPassword)
	c2 := dashLoginOK(t, srv, dashJWTTestPassword)
	if c1.Value == c2.Value {
		t.Fatal("two logins minted the same token")
	}
	// Logging out token 1 must not kill token 2.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/logout", "", "", "", c1)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status = %d, want 200", rec.Code)
	}
	if rec := feedWithCookie(t, srv, c1); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with revoked cookie status = %d, want 401", rec.Code)
	}
	if rec := feedWithCookie(t, srv, c2); rec.Code != http.StatusOK {
		t.Fatalf("feed with untouched cookie status = %d, want 200", rec.Code)
	}
}

func TestChangePasswordEndsEveryToken(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	c1 := dashLoginOK(t, srv, dashJWTTestPassword)
	if rec := feedWithCookie(t, srv, c1); rec.Code != http.StatusOK {
		t.Fatalf("feed with cookie status = %d, want 200", rec.Code)
	}

	// Session + current password changes the password and ends every
	// token: the old cookie is dead even though its expiry is far
	// in the future (epoch bump).
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/change",
		dashJSONBody(t, map[string]string{
			"current_password": dashJWTTestPassword,
			"new_password":     dashJWTTestPassword2,
		}), "", "", c1)
	if rec.Code != http.StatusOK {
		t.Fatalf("change status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["logged_in"]; got != false {
		t.Fatalf("change logged_in = %v, want false", got)
	}
	rec = feedWithCookie(t, srv, c1)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with pre-change cookie status = %d, want 401", rec.Code)
	}
	// Old password is dead; the new one logs in.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login with old password status = %d, want 401", rec.Code)
	}
	c2 := dashLoginOK(t, srv, dashJWTTestPassword2)
	if rec := feedWithCookie(t, srv, c2); rec.Code != http.StatusOK {
		t.Fatalf("feed with new-password cookie status = %d, want 200", rec.Code)
	}

	// Admin gateway key changes the password with no session and no
	// current password; ends every token again.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/change",
		dashJSONBody(t, map[string]string{"new_password": dashJWTTestPassword}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("key-based change status = %d, want 200", rec.Code)
	}
	if rec := feedWithCookie(t, srv, c2); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with key-changed cookie status = %d, want 401", rec.Code)
	}
	dashLoginOK(t, srv, dashJWTTestPassword)
}

func TestLockoutLoginAndRecovery(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	peer := "198.51.100.55"

	for i := 0; i < 5; i++ {
		rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
			dashJSONBody(t, map[string]string{"password": "wrong-password-here"}), "", peer)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong login %d status = %d, want 401", i+1, rec.Code)
		}
	}
	// The sixth attempt — even with the CORRECT password — is 429.
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", peer); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th login (correct password) status = %d, want 429", rec.Code)
	}
	// A seventh wrong attempt is still throttled.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": "wrong-password-here"}), "", peer)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("7th login status = %d, want 429", rec.Code)
	}
	// The lockout is per peer: a different peer logs in fine.
	if rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", "198.51.100.56"); rec.Code != http.StatusOK {
		t.Fatalf("login from another peer status = %d, want 200", rec.Code)
	}
	// Lockout released: expire the peer's lockout entry directly (no real-time sleep).
	st, _ := srv.dashboardAuth()
	st.mu.Lock()
	st.lockedUntil[peer] = time.Now().Add(-time.Second)
	st.mu.Unlock()
	c := dashLoginOK(t, srv, dashJWTTestPassword) // same peer, now allowed
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusOK {
		t.Fatalf("feed after lockout recovery status = %d, want 200", rec.Code)
	}
}

// TestLogoutRevokeSaveFailureReturns500 is the call-site guard test:
// when the state file cannot be written, the logout handler must
// surface the error (500) instead of reporting the token as revoked.
// If the error check at the call site is removed (_ = st.RevokeToken),
// this test fails because the handler returns 200 while the token
// stays valid.
func TestLogoutRevokeSaveFailureReturns500(t *testing.T) {
	dir := t.TempDir()
	srv, adminKey, _ := newDashAuthServer(t, dir)
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	c := dashLoginOK(t, srv, dashJWTTestPassword)

	// Force save failure: make the .tmp path a directory so
	// saveJWTStateLocked's OpenFile(tmp, O_WRONLY|O_CREATE|O_TRUNC)
	// fails on both POSIX (EISDIR) and Windows.
	statePath := filepath.Join(dir, dashJWTStateFile)
	tmpPath := statePath + ".tmp"
	if err := os.Mkdir(tmpPath, 0700); err != nil {
		t.Fatalf("mkdir tmp path: %v", err)
	}
	defer os.Remove(tmpPath)

	// Logout must surface the save failure: 500, not 200.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/logout", "", "", "", c)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("logout with save failure status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}

	// The token must still be valid: the revoke did not persist.
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusOK {
		t.Fatalf("feed with token after failed logout-revoke status = %d, want 200 (token stayed valid)", rec.Code)
	}
}

func enableTOTP(t *testing.T, srv *Server) (string, []string) {
	t.Helper()
	dashLoginOK(t, srv, dashJWTTestPassword)
	tst, err := srv.totpStoreFor()
	if err != nil {
		t.Fatalf("totpStoreFor: %v", err)
	}
	secret, uri, err := tst.StartEnrollment("codvian-router")
	if err != nil || !strings.HasPrefix(uri, "otpauth://totp/") {
		t.Fatalf("StartEnrollment: secret=%q uri=%q err=%v", secret, uri, err)
	}
	code := totpCodeForStep(t, secret, uint64(time.Now().Unix()/30))
	backup, err := tst.ConfirmEnrollment(code)
	if err != nil {
		t.Fatalf("ConfirmEnrollment: %v", err)
	}
	if !tst.Enabled() {
		t.Fatal("TOTP not enabled after confirmation")
	}
	return secret, backup
}

func TestTOTPFlow(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	secret, _ := enableTOTP(t, srv)
	clearUsedCodes(t, srv)

	// Step 1: correct password -> 202 totp_required, NO cookie.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("login with TOTP status = %d, want 202 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["totp_required"]; got != true {
		t.Fatalf("login totp_required = %v, want true", got)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == dashSessionCookie {
			t.Fatal("login step 1 set a session cookie")
		}
	}

	// Wrong code: 401.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": "000000"}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong TOTP code status = %d, want 401", rec.Code)
	}

	// Right code: JWT cookie + feed 200.
	rec = verifyTOTPWithFreshCode(t, srv, adminKey, secret)
	if rec.Code != http.StatusOK {
		t.Fatalf("right TOTP code status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["verified"]; got != true {
		t.Fatalf("verify verified = %v, want true", got)
	}
	c := dashAuthCookieFrom(t, rec)
	st, _ := srv.dashboardAuth()
	claims, err := st.parseDashboardJWT(c.Value, time.Now())
	if err != nil || claims.Subject != "dashboard-operator:" {
		t.Fatalf("TOTP cookie is not a shared-password dashboard JWT: %v %v", claims, err)
	}
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusOK {
		t.Fatalf("feed with TOTP cookie status = %d, want 200", rec.Code)
	}
}

func TestTOTPBackupCodeSpent(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	_, backup := enableTOTP(t, srv)

	// A backup code works exactly once.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": backup[0]}), adminKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("backup code status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	c := dashAuthCookieFrom(t, rec)
	rec = feedWithCookie(t, srv, c)
	if rec.Code != http.StatusOK {
		t.Fatalf("feed with backup-code cookie status = %d, want 200", rec.Code)
	}
	// Spent: 401.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": backup[0]}), adminKey, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("spent backup code status = %d, want 401", rec.Code)
	}
}

func TestTOTPVerifyLockoutAndRecovery(t *testing.T) {
	srv, adminKey, _ := newDashAuthServer(t, t.TempDir())
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)
	secret, _ := enableTOTP(t, srv)
	peer := "198.51.100.77"
	clearUsedCodes(t, srv)

	goodCode := totpCodeForStep(t, secret, uint64(time.Now().Unix()/30))

	for i := 0; i < 5; i++ {
		rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
			dashJSONBody(t, map[string]string{"code": "000000"}), adminKey, peer)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong verify %d status = %d, want 401", i+1, rec.Code)
		}
	}
	// The sixth attempt — even with the CORRECT code — is 429.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/totp/verify",
		dashJSONBody(t, map[string]string{"code": goodCode}), adminKey, peer)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th verify (correct code) status = %d, want 429", rec.Code)
	}
	// Lockout released: expire the peer's lockout entry directly (no real-time sleep).
	st, _ := srv.dashboardAuth()
	st.mu.Lock()
	st.lockedUntil[peer] = time.Now().Add(-time.Second)
	st.mu.Unlock()
	clearUsedCodes(t, srv)
	rec = verifyTOTPWithFreshCode(t, srv, adminKey, secret)
	if rec.Code != http.StatusOK {
		t.Fatalf("verify after lockout status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := dashBody(t, rec)["verified"]; got != true {
		t.Fatalf("verify verified = %v, want true", got)
	}
	c := dashAuthCookieFrom(t, rec)
	if rec := feedWithCookie(t, srv, c); rec.Code != http.StatusOK {
		t.Fatalf("feed with TOTP cookie status = %d, want 200", rec.Code)
	}
}

func TestOperatorDisableKillAndNoResurrect(t *testing.T) {
	dir := t.TempDir()
	srv, adminKey, _ := newDashAuthServer(t, dir)
	dashSetupPassword(t, srv, adminKey, dashJWTTestPassword)

	ost, err := NewOperatorStore(dir)
	if err != nil {
		t.Fatalf("NewOperatorStore: %v", err)
	}
	if err := ost.Create("alice", "alice-password-123456", "owner"); err != nil {
		t.Fatalf("Create alice: %v", err)
	}
	srv.operatorStore = ost

	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "alice", "password": "alice-password-123456"}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice login status = %d, want 200", rec.Code)
	}
	ca := dashAuthCookieFrom(t, rec)
	if claims := dashVerifyToken(t, srv, ca.Value); claims.Subject != "dashboard-operator:alice" {
		t.Fatalf("subject = %q, want dashboard-operator:alice", claims.Subject)
	}
	if rec := feedWithCookie(t, srv, ca); rec.Code != http.StatusOK {
		t.Fatalf("alice feed status = %d, want 200", rec.Code)
	}

	// Disabling the account kills its tokens at once.
	if err := ost.SetDisabled("alice", true); err != nil {
		t.Fatalf("SetDisabled: %v", err)
	}
	if rec := feedWithCookie(t, srv, ca); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with disabled-operator cookie status = %d, want 401", rec.Code)
	}
	// A disabled operator cannot log in at all.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "alice", "password": "alice-password-123456"}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login as disabled operator status = %d, want 401", rec.Code)
	}

	// Re-enabling does NOT resurrect the old token.
	if err := ost.SetDisabled("alice", false); err != nil {
		t.Fatalf("SetDisabled enable: %v", err)
	}
	if rec := feedWithCookie(t, srv, ca); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed after re-enable status = %d, want 401 (old token stays dead)", rec.Code)
	}
	// A fresh login works again.
	rec = dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"operator": "alice", "password": "alice-password-123456"}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice re-login status = %d, want 200", rec.Code)
	}
	if rec := feedWithCookie(t, srv, dashAuthCookieFrom(t, rec)); rec.Code != http.StatusOK {
		t.Fatalf("feed with fresh alice cookie status = %d, want 200", rec.Code)
	}
}

func TestNoPasswordFeedsOpen(t *testing.T) {
	srv, _, _ := newDashAuthServer(t, "")
	// No password set: the feeds stay open, exactly as before.
	if rec := dashReq(t, srv, http.MethodGet, "/dashboard/overview", "", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("feed without password set status = %d, want 200", rec.Code)
	}
	if rec := dashReq(t, srv, http.MethodGet, "/dashboard", "", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("dashboard shell without password set status = %d, want 200", rec.Code)
	}
	// No password exists: nothing can verify, login is 401.
	rec := dashReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login without password set status = %d, want 401", rec.Code)
	}
}

func TestJWTKeyFileGeneratedOnce0600SurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	srv1, adminKey, _ := newDashAuthServer(t, dir)
	dashSetupPassword(t, srv1, adminKey, dashJWTTestPassword)
	c := dashLoginOK(t, srv1, dashJWTTestPassword)

	raw, err := os.ReadFile(filepath.Join(dir, dashJWTKeyFile))
	if err != nil {
		t.Fatalf("dashboard jwt key file missing: %v", err)
	}
	var jwk struct {
		Version int    `json:"version"`
		Key     string `json:"key"`
	}
	if err := json.Unmarshal(raw, &jwk); err != nil || jwk.Version != 1 || jwk.Key == "" {
		t.Fatalf("dashboard jwt key file malformed: %q", string(raw))
	}
	keyBytes, err := base64.StdEncoding.DecodeString(jwk.Key)
	if err != nil || len(keyBytes) != 32 {
		t.Fatal("dashboard jwt key is not 32 random bytes")
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(dir, dashJWTKeyFile)); err != nil {
			t.Fatalf("stat dashboard jwt key file: %v", err)
		} else if fi.Mode().Perm() != 0600 {
			t.Fatalf("dashboard jwt key file mode = %o, want 0600", fi.Mode().Perm())
		}
	}
	// The key never appears in responses.
	rec := dashReq(t, srv1, http.MethodPost, "/dashboard/auth/login",
		dashJSONBody(t, map[string]string{"password": dashJWTTestPassword}), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200", rec.Code)
	}
	body := dashBody(t, rec)
	for _, v := range body {
		if s, ok := v.(string); ok && strings.Contains(s, jwk.Key) {
			t.Fatal("dashboard response contains the JWT signing key")
		}
	}

	// Restart (a fresh server on the same data dir): the cookie from
	// before the restart still opens feeds.
	srv2, _, _ := newDashAuthServer(t, dir)
	if rec := feedWithCookie(t, srv2, c); rec.Code != http.StatusOK {
		t.Fatalf("feed with pre-restart cookie after restart status = %d, want 200", rec.Code)
	}
	// A password change bumps the epoch (persisted): the old token
	// dies across the restart too.
	dashReq(t, srv1, http.MethodPost, "/dashboard/auth/change",
		dashJSONBody(t, map[string]string{
			"current_password": dashJWTTestPassword,
			"new_password":     dashJWTTestPassword2,
		}), "", "", c)
	srv3, _, _ := newDashAuthServer(t, dir)
	if rec := feedWithCookie(t, srv3, c); rec.Code != http.StatusUnauthorized {
		t.Fatalf("feed with post-change cookie after restart status = %d, want 401", rec.Code)
	}
	dashLoginOK(t, srv3, dashJWTTestPassword2)
}

func TestRevocationPruned(t *testing.T) {
	st, err := newDashAuthStore("")
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	st.mu.Lock()
	st.revoked["old-jti"] = time.Now().Add(-31 * 24 * time.Hour)
	st.revoked["fresh-jti"] = time.Now()
	st.mu.Unlock()
	st.pruneRevokedLocked(time.Now())
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.revoked["old-jti"]; ok {
		t.Fatal("old revocation record was not pruned")
	}
	if _, ok := st.revoked["fresh-jti"]; !ok {
		t.Fatal("fresh revocation record was pruned")
	}
}

// Package oauth also mints and verifies the dashboard's login JWT
// (HS256, standard library only — no new dependency, reusing the
// base64url/JWS primitives of jwt.go). The gateway's OAuth access
// tokens (sub "oauth-client:<id>", aud "codvian-router") and the
// dashboard's operator tokens (sub "dashboard-operator:<name>", no
// aud) are disjoint surfaces: a gateway token never verifies as a
// dashboard token and vice versa, so each surface rejects the
// other's tokens at 401.
package oauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DashboardSubjectPrefix prefixes every dashboard token subject:
// "dashboard-operator:<name>" with <name> empty for the shared
// dashboard password and set to the operator account for per-operator
// login. The verifier requires the prefix and rejects anything else,
// which is what keeps gateway tokens off dashboard feeds.
const DashboardSubjectPrefix = "dashboard-operator:"

// DashboardTokenTTL is the lifetime of a minted dashboard JWT: 30
// days, exactly, from mint.
const DashboardTokenTTL = 30 * 24 * time.Hour

// dashboardClaims is the payload of a dashboard login JWT: iss +
// sub + exp + iat + jti + epoch. No aud — gateway tokens carry aud,
// dashboard tokens deliberately do not, so a dashboard JWT presented
// to the gateway auth funnel fails its aud check.
type DashboardClaims struct {
	Issuer   string `json:"iss"`
	Subject  string `json:"sub"`
	Expires  int64  `json:"exp"`
	IssuedAt int64  `json:"iat"`
	ID       string `json:"jti"`
	Epoch    int64  `json:"epoch"`
}

// ErrDashboardTokenExpired is returned for a signature-valid token
// whose exp has passed; the caller names the expiry in the 401.
var ErrDashboardTokenExpired = errors.New("dashboard: token expired")

// ErrDashboardTokenInvalid is returned for a malformed token, a bad
// signature, a wrong alg, a wrong issuer, a bad subject prefix, a
// future issued-at, a wrong epoch, or any other problem. The reason
// is deliberately not named: malformed tokens must not leak why.
var ErrDashboardTokenInvalid = errors.New("dashboard: token invalid")

// SignDashboardJWT mints an HS256 dashboard JWT bound to operator
// (empty = shared dashboard password) at the current token epoch,
// expiring DashboardTokenTTL after now. It returns the token and the
// claims so callers can record the jti.
func SignDashboardJWT(key []byte, operator string, epoch int64, now time.Time) (string, *DashboardClaims, error) {
	jti, err := randomToken(16)
	if err != nil {
		return "", nil, err
	}
	claims := &DashboardClaims{
		Issuer:   IssuerName,
		Subject:  DashboardSubjectPrefix + operator,
		Expires:  now.Add(DashboardTokenTTL).Unix(),
		IssuedAt: now.Unix(),
		ID:       jti,
		Epoch:    epoch,
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", nil, fmt.Errorf("dashboard: marshal claims: %w", err)
	}
	unsigned := base64URLEncode(jwtHeader) + "." + base64URLEncode(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(unsigned))
	sig := base64URLEncode(mac.Sum(nil))
	return unsigned + "." + sig, claims, nil
}

// VerifyDashboardJWT checks a dashboard JWT's shape, alg (HS256
// only — none/RS256/anything else is rejected), signature, issuer,
// subject prefix, expiry, issued-at (not in the future) and epoch
// (must equal the current epoch). A signature-valid but expired
// token returns ErrDashboardTokenExpired; anything else returns
// ErrDashboardTokenInvalid without naming the reason.
func VerifyDashboardJWT(key []byte, token string, epoch int64, now time.Time) (*DashboardClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrDashboardTokenInvalid
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	rawHeader, err := base64URLDecode(parts[0])
	if err != nil {
		return nil, ErrDashboardTokenInvalid
	}
	if err := json.Unmarshal(rawHeader, &header); err != nil {
		return nil, ErrDashboardTokenInvalid
	}
	if header.Alg != "HS256" {
		return nil, ErrDashboardTokenInvalid
	}
	unsigned := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(unsigned))
	want := mac.Sum(nil)
	got, err := base64URLDecode(parts[2])
	if err != nil {
		return nil, ErrDashboardTokenInvalid
	}
	if !hmac.Equal(got, want) {
		return nil, ErrDashboardTokenInvalid
	}
	rawPayload, err := base64URLDecode(parts[1])
	if err != nil {
		return nil, ErrDashboardTokenInvalid
	}
	var claims DashboardClaims
	if err := json.Unmarshal(rawPayload, &claims); err != nil {
		return nil, ErrDashboardTokenInvalid
	}
	if claims.Issuer != IssuerName {
		return nil, ErrDashboardTokenInvalid
	}
	if !strings.HasPrefix(claims.Subject, DashboardSubjectPrefix) {
		return nil, ErrDashboardTokenInvalid
	}
	if claims.Expires == 0 || now.Unix() >= claims.Expires {
		return nil, fmt.Errorf("%w on %s", ErrDashboardTokenExpired,
			time.Unix(claims.Expires, 0).UTC().Format(time.RFC3339))
	}
	if claims.IssuedAt > now.Unix() {
		// issued-at in the future: not yet valid
		return nil, ErrDashboardTokenInvalid
	}
	if claims.Epoch != epoch {
		return nil, ErrDashboardTokenInvalid
	}
	return &claims, nil
}

// DashboardTokenExpiry parses a token's exp claim WITHOUT verifying
// the signature. It exists only so the 401 path can name an expiry
// for a token whose signature check already failed elsewhere —
// callers must never treat its result as authenticated.
func DashboardTokenExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	raw, err := base64URLDecode(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims DashboardClaims
	if err := json.Unmarshal(raw, &claims); err != nil || claims.Expires == 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Expires, 0), true
}

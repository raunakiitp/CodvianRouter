// Package server

// Passkey (WebAuthn/FIDO2) dashboard sign-in.
//
// This file implements the four documented routes:
//
//	POST /dashboard/auth/passkey/register/begin
//	POST /dashboard/auth/passkey/register/finish
//	POST /dashboard/auth/passkey/authenticate/begin
//	POST /dashboard/auth/passkey/authenticate/finish
//
// Registration requires an existing dashboard session (or an admin
// gateway key); authentication is the login itself. The server issues
// a 32-byte crypto/rand challenge, keeps it server-side and
// single-use with a 5-minute TTL, and verifies the full WebAuthn
// client data: type (webauthn.create / webauthn.get), challenge, RP
// ID hash and origin. The credential public key is captured at
// registration from the attestation object and used for every later
// assertion; the private key never leaves the authenticator.
//
// The dashboard host supplies both the RP ID (host without port) and
// the expected origin (scheme + host + port), so a credential
// registered for one origin cannot be replayed on another.
//
// Every route is gated by passkeyAvailable: in mode "off" the route
// exists in the guard table but answers 404, so a dashboard with
// passkeys off exposes no passkey endpoint at all.

package server

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	passkeyRPName       = "Codvian Router"
	passkeyMaxBodyBytes = 1 << 20

	// dashLoginAuditFile is the per-attempt login audit log (one JSONL
	// line per passkey/password login attempt, 0600). Passwords and
	// signatures are never logged.
	dashLoginAuditFile = "dashboard_login_audit.jsonl"
)

// passkeyB64 encodes with the URL-safe, unpadded alphabet WebAuthn
// uses for credential ids and challenges.
func passkeyB64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// passkeyB64Decode decodes WebAuthn base64url, accepting optional
// padding (some clients add it).
func passkeyB64Decode(s string) ([]byte, error) {
	if s == "" {
		return nil, errors.New("passkey: empty base64url value")
	}
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

// randomBytes fills b from crypto/rand.
func randomBytes(b []byte) ([]byte, error) {
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// passkeyRPID extracts the WebAuthn RP ID from the dashboard host:
// the host without its port (and without IPv6 brackets). The origin
// keeps the port; the RP ID does not.
func passkeyRPID(host string) string {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return strings.ToLower(host)
}

// passkeyRequestOrigin is the exact origin the dashboard was served
// from (scheme + host + port). It is what clientDataJSON.origin must
// equal; the scheme is https for TLS connections (or when a trusted
// reverse proxy says so) and http otherwise.
func passkeyRequestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	return scheme + "://" + host
}

// passkeyUserHandle is a stable, non-reversible per-operator user
// handle (WebAuthn requires 1..64 bytes; SHA-256 truncated to 32 is
// well within that). The shared dashboard account uses its own
// constant handle.
func passkeyUserHandle(operator string) []byte {
	sum := sha256.Sum256([]byte("codvian-dashboard-passkey-user-v1:" + operator))
	return sum[:32]
}

// passkeyDisplayName keeps the WebAuthn user name short (64-byte
// limit) and free of control characters.
func passkeyDisplayName(operator string) string {
	if operator == "" {
		return "Dashboard"
	}
	op := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, operator)
	if len(op) > 64 {
		op = op[:64]
	}
	return op
}

// passkeyDescriptors builds allowCredentials / excludeCredentials
// entries (credential ids are public identifiers, not secrets).
func passkeyDescriptors(creds []passkeyCredential) []map[string]any {
	out := make([]map[string]any, 0, len(creds))
	for _, c := range creds {
		out = append(out, map[string]any{
			"type": "public-key",
			"id":   c.ID,
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// CBOR / COSE / authenticator-data parsing
// ---------------------------------------------------------------------------

// passkeyPublicKey is a parsed COSE_Key.
type passkeyPublicKey struct {
	Algorithm int64
	Key       any // *ecdsa.PublicKey or *rsa.PublicKey
}

func passkeyIntValue(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case uint64:
		if n <= math.MaxInt64 {
			return int64(n), true
		}
	}
	return 0, false
}

func passkeyBytesValue(v any) ([]byte, bool) {
	b, ok := v.([]byte)
	return b, ok
}

// passkeyParseCOSE parses the CBOR COSE_Key from an attestation
// object. It supports ES256/ES384 (P-256/P-384) and RS256/PS256
// (RSA) — the algorithms WebAuthn authenticators actually use.
func passkeyParseCOSE(pub []byte) (passkeyPublicKey, error) {
	v, err := cborDecode(pub)
	if err != nil {
		return passkeyPublicKey{}, fmt.Errorf("passkey: public key is not valid CBOR: %w", err)
	}
	m, ok := v.(map[int64]any)
	if !ok {
		return passkeyPublicKey{}, errors.New("passkey: public key is not a COSE key map")
	}
	kty, ok := passkeyIntValue(m[1])
	if !ok {
		return passkeyPublicKey{}, errors.New("passkey: public key missing kty")
	}
	alg, ok := passkeyIntValue(m[3])
	if !ok {
		return passkeyPublicKey{}, errors.New("passkey: public key missing alg")
	}
	out := passkeyPublicKey{Algorithm: alg}
	switch kty {
	case 2: // EC2
		crv, ok := passkeyIntValue(m[-1])
		if !ok {
			return passkeyPublicKey{}, errors.New("passkey: EC2 public key missing crv")
		}
		x, ok := passkeyBytesValue(m[-2])
		if !ok {
			return passkeyPublicKey{}, errors.New("passkey: EC2 public key missing x")
		}
		y, ok := passkeyBytesValue(m[-3])
		if !ok {
			return passkeyPublicKey{}, errors.New("passkey: EC2 public key missing y")
		}
		switch crv {
		case 1: // P-256
			if alg != -7 {
				return passkeyPublicKey{}, errors.New("passkey: P-256 requires alg -7 (ES256)")
			}
			out.Key = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		case 2: // P-384
			if alg != -35 {
				return passkeyPublicKey{}, errors.New("passkey: P-384 requires alg -35 (ES384)")
			}
			out.Key = &ecdsa.PublicKey{Curve: elliptic.P384(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		default:
			return passkeyPublicKey{}, fmt.Errorf("passkey: unsupported elliptic curve %d", crv)
		}
	case 3: // RSA
		n, ok := passkeyBytesValue(m[-1])
		if !ok {
			return passkeyPublicKey{}, errors.New("passkey: RSA public key missing n")
		}
		e, ok := passkeyIntValue(m[-2])
		if !ok || e <= 0 || e > 1<<31 {
			return passkeyPublicKey{}, errors.New("passkey: RSA public key has an invalid exponent")
		}
		if alg != -257 && alg != -37 {
			return passkeyPublicKey{}, errors.New("passkey: RSA key requires alg -257 (RS256) or -37 (PS256)")
		}
		out.Key = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(e)}
	default:
		return passkeyPublicKey{}, fmt.Errorf("passkey: unsupported key type %d", kty)
	}
	if key, ok := out.Key.(*ecdsa.PublicKey); ok {
		if !key.Curve.IsOnCurve(key.X, key.Y) {
			return passkeyPublicKey{}, errors.New("passkey: public key point is not on the curve")
		}
	}
	return out, nil
}

// passkeyVerifySignature verifies authenticatorData || SHA-256(clientDataJSON).
func passkeyVerifySignature(pub passkeyPublicKey, signature, data []byte) error {
	switch key := pub.Key.(type) {
	case *ecdsa.PublicKey:
		hashFn := crypto.SHA256
		if key.Curve == elliptic.P384() {
			hashFn = crypto.SHA384
		}
		hashed := hashFn.New()
		hashed.Write(data)
		sig := signature
		if len(sig) == 64 {
			der, err := passkeyRawSignatureToDER(sig)
			if err != nil {
				return err
			}
			sig = der
		}
		if !ecdsa.VerifyASN1(key, hashed.Sum(nil), sig) {
			return errors.New("passkey: ECDSA signature verification failed")
		}
		return nil
	case *rsa.PublicKey:
		digest := sha256.Sum256(data)
		switch pub.Algorithm {
		case -257: // RS256
			if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
				return errors.New("passkey: RSA signature verification failed")
			}
			return nil
		case -37: // PS256
			if err := rsa.VerifyPSS(key, crypto.SHA256, digest[:], signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthAuto}); err != nil {
				return errors.New("passkey: RSA-PSS signature verification failed")
			}
			return nil
		}
	}
	return errors.New("passkey: unsupported public key algorithm")
}

// passkeyRawSignatureToDER converts the raw R||S (64-byte) ECDSA
// signature WebAuthn assertions carry into ASN.1 DER, which
// crypto/ecdsa expects.
func passkeyRawSignatureToDER(sig []byte) ([]byte, error) {
	if len(sig) != 64 {
		return nil, errors.New("passkey: invalid ECDSA signature length")
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	der := make([]byte, 0, 72)
	der = append(der, 0x30)
	body := make([]byte, 0, 64)
	body = append(body, passkeyDERInt(r)...)
	body = append(body, passkeyDERInt(s)...)
	der = append(der, byte(len(body)))
	der = append(der, body...)
	return der, nil
}

func passkeyDERInt(n *big.Int) []byte {
	if n.Sign() == 0 {
		return []byte{0x02, 0x01, 0x00}
	}
	b := n.Bytes()
	if b[0]&0x80 != 0 {
		b = append([]byte{0x00}, b...)
	}
	out := make([]byte, 0, len(b)+2)
	out = append(out, 0x02, byte(len(b)))
	out = append(out, b...)
	return out
}

// passkeyClientData is the WebAuthn clientDataJSON subset this
// server verifies.
type passkeyClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// passkeyParseClientData verifies type, challenge and origin for one
// ceremony. raw is the exact clientDataJSON bytes (hashed for the
// signature) and is returned so the caller does not re-parse it.
func passkeyParseClientData(raw []byte, ch *passkeyChallenge, wantType string) (passkeyClientData, error) {
	var cd passkeyClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return cd, errors.New("passkey: clientDataJSON is not valid JSON")
	}
	if cd.Type != wantType {
		return cd, fmt.Errorf("passkey: clientData type %q, want %q", cd.Type, wantType)
	}
	if cd.Challenge != passkeyB64(ch.Challenge) {
		return cd, errors.New("passkey: clientData challenge does not match the server challenge")
	}
	if cd.Origin != ch.Origin {
		return cd, errors.New("passkey: clientData origin does not match the dashboard origin")
	}
	if cd.CrossOrigin {
		return cd, errors.New("passkey: cross-origin credentials are not accepted")
	}
	return cd, nil
}

// passkeyParseAttestedAuthData extracts the credential id, COSE
// public key and sign count from a registration authenticatorData,
// checking the RP ID hash and the attested-credential flag.
func passkeyParseAttestedAuthData(authData []byte, rpID string) (credID []byte, cosePub []byte, signCount uint32, err error) {
	if len(authData) < 37 {
		return nil, nil, 0, errors.New("passkey: authenticator data too short")
	}
	rpHash := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], rpHash[:]) != 1 {
		return nil, nil, 0, errors.New("passkey: authenticator data rpIdHash mismatch")
	}
	flags := authData[32]
	signCount = binary.BigEndian.Uint32(authData[33:37])
	if flags&0x01 == 0 {
		return nil, nil, 0, errors.New("passkey: authenticator data missing user-present flag")
	}
	if flags&0x40 == 0 {
		return nil, nil, 0, errors.New("passkey: authenticator data missing attested credential data")
	}
	offset := 37
	if len(authData) < offset+2 {
		return nil, nil, 0, errors.New("passkey: truncated credential id length")
	}
	idLen := int(binary.BigEndian.Uint16(authData[offset : offset+2]))
	offset += 2
	if idLen == 0 || len(authData) < offset+idLen {
		return nil, nil, 0, errors.New("passkey: invalid credential id length")
	}
	credID = authData[offset : offset+idLen]
	offset += idLen
	cosePub = authData[offset:]
	if len(cosePub) == 0 {
		return nil, nil, 0, errors.New("passkey: missing credential public key")
	}
	return credID, cosePub, signCount, nil
}

// passkeyParseAuthData validates an assertion authenticatorData
// (no credential id) and returns its sign count.
func passkeyParseAuthData(authData []byte, rpID string) (uint32, error) {
	if len(authData) < 37 {
		return 0, errors.New("passkey: authenticator data too short")
	}
	rpHash := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], rpHash[:]) != 1 {
		return 0, errors.New("passkey: authenticator data rpIdHash mismatch")
	}
	if authData[32]&0x01 == 0 {
		return 0, errors.New("passkey: authenticator data missing user-present flag")
	}
	return binary.BigEndian.Uint32(authData[33:37]), nil
}

// ---------------------------------------------------------------------------
// HTTP handlers
// ---------------------------------------------------------------------------

type passkeyBeginRequest struct {
	Operator string `json:"operator"`
}

type passkeyAuthenticatorFields struct {
	ClientDataJSON    string `json:"clientDataJSON"`
	AttestationObject string `json:"attestationObject"`
	AuthenticatorData string `json:"authenticatorData"`
	Signature         string `json:"signature"`
	UserHandle        string `json:"userHandle"`
}

type passkeyRegisterFinishRequest struct {
	ChallengeID string                     `json:"challenge_id"`
	Operator    string                     `json:"operator,omitempty"`
	ID          string                     `json:"id"`
	RawID       string                     `json:"rawId"`
	Response    passkeyAuthenticatorFields `json:"response"`
	// Top-level aliases accept a flattened client that does not use
	// the standard response wrapper (same values).
	AttestationObject string `json:"attestationObject"`
	AuthenticatorData string `json:"authenticatorData"`
	PublicKey         string `json:"public_key"`
}

type passkeyAuthenticateFinishRequest struct {
	ChallengeID string                     `json:"challenge_id"`
	ID          string                     `json:"id"`
	RawID       string                     `json:"rawId"`
	Response    passkeyAuthenticatorFields `json:"response"`
}

// handlePasskeyStatus serves GET /dashboard/auth/passkey/status: the
// effective passkey mode (off/on/only). Mode "off" answers 404 like
// every other passkey route; the dashboard login page uses this to
// decide whether to show the passkey sign-in UI.
func (s *Server) handlePasskeyStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.passkeyAvailable(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": s.dashboardPasskeyMode()})
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.passkeyAvailable(w, r) {
		return
	}
	body := passkeyBeginRequest{}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, passkeyMaxBodyBytes)).Decode(&body)

	st, err := s.getPasskeyStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "passkey store unavailable")
		return
	}
	operator, ok, err := s.passkeyRegistrationActor(r, body.Operator)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "passkey registration requires a dashboard session or an admin gateway key")
		return
	}
	rpID := passkeyRPID(r.Host)
	origin := passkeyRequestOrigin(r)
	ch, err := st.createChallenge(passkeyChallengeRegister, rpID, origin, operator)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create registration challenge")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": ch.ID,
		"publicKey": map[string]any{
			"rp": map[string]any{
				"id":   rpID,
				"name": passkeyRPName,
			},
			"user": map[string]any{
				"id":          passkeyB64(passkeyUserHandle(operator)),
				"name":        passkeyDisplayName(operator),
				"displayName": passkeyDisplayName(operator),
			},
			"challenge":        passkeyB64(ch.Challenge),
			"pubKeyCredParams": []map[string]any{{"type": "public-key", "alg": -7}, {"type": "public-key", "alg": -257}},
			"timeout":          60000,
			"attestation":      "none",
			"authenticatorSelection": map[string]any{
				"residentKey":        "required",
				"requireResidentKey": true,
				"userVerification":   "preferred",
			},
			"excludeCredentials": passkeyDescriptors(st.CredentialsForAuth(operator)),
		},
	})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.passkeyAvailable(w, r) {
		return
	}
	body, err := passkeyDecodeRegisterFinish(r, w)
	if err != nil {
		return
	}
	st, err := s.getPasskeyStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "passkey store unavailable")
		return
	}
	operator, ok, err := s.passkeyRegistrationActor(r, body.Operator)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "passkey registration requires a dashboard session or an admin gateway key")
		return
	}
	ch, err := st.takeChallenge(body.ChallengeID, passkeyChallengeRegister)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey registration challenge is missing, expired, or already used")
		return
	}
	if ch.Operator != operator {
		writeError(w, http.StatusBadRequest, "passkey registration challenge does not belong to this session")
		return
	}
	cred, err := s.passkeyVerifyRegistration(ch, body)
	if err != nil {
		s.recordDashLoginAudit(r, "passkey_register", "failure", http.StatusBadRequest, operator, body.ID, err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := st.AddCredential(cred); err != nil {
		writeError(w, http.StatusConflict, "could not store passkey credential")
		return
	}
	s.recordDashLoginAudit(r, "passkey_register", "ok", http.StatusCreated, operator, cred.ID, "")
	writeJSON(w, http.StatusCreated, map[string]any{
		"registered":    true,
		"credential_id": cred.ID,
	})
}

func passkeyDecodeRegisterFinish(r *http.Request, w http.ResponseWriter) (passkeyRegisterFinishRequest, error) {
	var body passkeyRegisterFinishRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, passkeyMaxBodyBytes)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid passkey registration request: expected challenge_id and response.clientDataJSON/attestationObject")
		return body, err
	}
	if body.ID == "" {
		body.ID = body.RawID
	}
	return body, nil
}

func (s *Server) handlePasskeyAuthenticateBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.passkeyAvailable(w, r) {
		return
	}
	body := passkeyBeginRequest{}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, passkeyMaxBodyBytes)).Decode(&body)

	st, err := s.getPasskeyStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "passkey store unavailable")
		return
	}
	operator := strings.TrimSpace(body.Operator)
	ch, err := st.createChallenge(passkeyChallengeAuthenticate, passkeyRPID(r.Host), passkeyRequestOrigin(r), operator)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create authentication challenge")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": ch.ID,
		"publicKey": map[string]any{
			"challenge":        passkeyB64(ch.Challenge),
			"rpId":             passkeyRPID(r.Host),
			"allowCredentials": passkeyDescriptors(st.CredentialsForAuth(operator)),
			"userVerification": "preferred",
			"timeout":          60000,
		},
	})
}

func (s *Server) handlePasskeyAuthenticateFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.passkeyAvailable(w, r) {
		return
	}
	body, err := passkeyDecodeAuthenticateFinish(r, w)
	if err != nil {
		return
	}
	st, err := s.getPasskeyStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "passkey store unavailable")
		return
	}
	ch, err := st.takeChallenge(body.ChallengeID, passkeyChallengeAuthenticate)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey authentication challenge is missing, expired, or already used")
		return
	}
	clientRaw, err := passkeyB64Decode(body.Response.ClientDataJSON)
	if err != nil {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusBadRequest, ch.Operator, body.ID, "clientDataJSON is not base64url")
		writeError(w, http.StatusBadRequest, "passkey: clientDataJSON is not valid base64url")
		return
	}
	if _, err := passkeyParseClientData(clientRaw, ch, "webauthn.get"); err != nil {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusBadRequest, ch.Operator, body.ID, err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	authData, err := passkeyB64Decode(body.Response.AuthenticatorData)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey: authenticatorData is not valid base64url")
		return
	}
	signature, err := passkeyB64Decode(body.Response.Signature)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey: signature is not valid base64url")
		return
	}
	credID := body.ID
	if credID == "" {
		credID = body.RawID
	}
	cred, ok := st.GetCredential(credID)
	if !ok {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusUnauthorized, ch.Operator, credID, "unknown credential")
		writeError(w, http.StatusUnauthorized, "passkey: unknown credential")
		return
	}
	pub, err := passkeyParseCOSE(mustPasskeyB64Decode(cred.PublicKey))
	if err != nil {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusInternalServerError, cred.Operator, credID, err.Error())
		writeError(w, http.StatusInternalServerError, "passkey: stored credential is invalid")
		return
	}
	signingInput := make([]byte, 0, len(authData)+sha256.Size)
	signingInput = append(signingInput, authData...)
	clientHash := sha256.Sum256(clientRaw)
	signingInput = append(signingInput, clientHash[:]...)
	signCount, err := passkeyParseAuthData(authData, ch.RPID)
	if err != nil {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusBadRequest, cred.Operator, credID, err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := passkeyVerifySignature(pub, signature, signingInput); err != nil {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusUnauthorized, cred.Operator, credID, err.Error())
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if cred.SignCount != 0 && signCount != 0 && signCount <= cred.SignCount {
		s.recordDashLoginAudit(r, "passkey_authenticate", "failure", http.StatusUnauthorized, cred.Operator, credID, "signature counter regressed (possible cloned authenticator)")
		writeError(w, http.StatusUnauthorized, "passkey: signature counter regressed (possible cloned authenticator)")
		return
	}
	if err := st.UpdateSignCount(credID, signCount); err != nil {
		writeError(w, http.StatusInternalServerError, "could not update passkey credential")
		return
	}
	dash, err := s.dashboardAuth()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable")
		return
	}
	tok, exp, err := dash.MintDashboardJWT(cred.Operator, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start dashboard session")
		return
	}
	setDashSessionCookie(w, r, tok, exp)
	s.recordDashLoginAudit(r, "passkey_authenticate", "ok", http.StatusOK, cred.Operator, credID, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"logged_in": true,
		"operator":  cred.Operator,
	})
}

func passkeyDecodeAuthenticateFinish(r *http.Request, w http.ResponseWriter) (passkeyAuthenticateFinishRequest, error) {
	var body passkeyAuthenticateFinishRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, passkeyMaxBodyBytes)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid passkey authentication request: expected challenge_id and response.clientDataJSON/authenticatorData/signature")
		return body, err
	}
	if body.ID == "" {
		body.ID = body.RawID
	}
	return body, nil
}

// passkeyVerifyRegistration checks the attestation object and client
// data, then returns the credential to store. It does not verify an
// attestation statement beyond its presence: with
// attestation "none" (the mode this flow requests) the attestation
// is empty by definition and the credential public key is the
// authenticator's self-asserted key, bound to the server-verified
// challenge, RP ID and origin.
func (s *Server) passkeyVerifyRegistration(ch *passkeyChallenge, body passkeyRegisterFinishRequest) (passkeyCredential, error) {
	attB64 := body.Response.AttestationObject
	if attB64 == "" {
		attB64 = body.AttestationObject
	}
	if attB64 == "" {
		return passkeyCredential{}, errors.New("passkey: attestationObject is required")
	}
	attRaw, err := passkeyB64Decode(attB64)
	if err != nil {
		return passkeyCredential{}, errors.New("passkey: attestationObject is not valid base64url")
	}
	av, err := cborDecode(attRaw)
	if err != nil {
		return passkeyCredential{}, errors.New("passkey: attestationObject is not valid CBOR")
	}
	att, ok := av.(map[string]any)
	if !ok {
		return passkeyCredential{}, errors.New("passkey: attestationObject is not a CBOR map")
	}
	authDataRaw, ok := att["authData"].([]byte)
	if !ok {
		return passkeyCredential{}, errors.New("passkey: attestationObject has no authData")
	}
	if fmtStr, ok := att["fmt"].(string); !ok || fmtStr == "" {
		return passkeyCredential{}, errors.New("passkey: attestationObject has no fmt")
	}
	if _, ok := att["attStmt"]; !ok {
		return passkeyCredential{}, errors.New("passkey: attestationObject has no attStmt")
	}
	clientRaw, err := passkeyB64Decode(body.Response.ClientDataJSON)
	if err != nil {
		return passkeyCredential{}, errors.New("passkey: clientDataJSON is not valid base64url")
	}
	if _, err := passkeyParseClientData(clientRaw, ch, "webauthn.create"); err != nil {
		return passkeyCredential{}, err
	}
	credID, cosePub, signCount, err := passkeyParseAttestedAuthData(authDataRaw, ch.RPID)
	if err != nil {
		return passkeyCredential{}, err
	}
	if body.ID != "" && body.ID != passkeyB64(credID) {
		return passkeyCredential{}, errors.New("passkey: credential id does not match the attestation")
	}
	if _, err := passkeyParseCOSE(cosePub); err != nil {
		return passkeyCredential{}, err
	}
	return passkeyCredential{
		ID:        passkeyB64(credID),
		PublicKey: passkeyB64(cosePub),
		SignCount: signCount,
		Operator:  ch.Operator,
		CreatedAt: time.Now().UTC(),
	}, nil
}

// passkeyRegistrationActor resolves who may register: the operator
// bound to the caller's dashboard session, or (admin key only) the
// optional operator named in the body. A session always wins, and
// the challenge is bound to that operator so a registration begun
// by one account cannot be finished by another.
func (s *Server) passkeyRegistrationActor(r *http.Request, requestedOperator string) (string, bool, error) {
	if op, ok := s.dashSessionOperator(r); ok {
		return op, true, nil
	}
	if s.adminScopeOK(r) {
		return strings.TrimSpace(requestedOperator), true, nil
	}
	return "", false, nil
}

// passkeyAvailable enforces the mode gate on every passkey route:
// off means the route exists in the table but answers 404, so a
// disabled dashboard exposes no passkey endpoint at all.
func (s *Server) passkeyAvailable(w http.ResponseWriter, r *http.Request) bool {
	p := s.principalFor(r)
	if !p.Presented {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return false
	}
	if s.dashboardPasskeyMode() == passkeyModeOff {
		writeError(w, http.StatusNotFound, "passkey sign-in is disabled in this deployment")
		return false
	}
	return true
}

// getPasskeyStore returns this server's dashboard passkey store,
// creating it on first use from cfg.DataDir (in-memory only when
// there is no config or no data dir). A corrupt persisted state is
// remembered so the passkey endpoints answer 503 instead of silently
// dropping credentials.
func (s *Server) getPasskeyStore() (*passkeyStore, error) {
	s.dashAuthMu.Lock()
	defer s.dashAuthMu.Unlock()
	if s.passkeyAuth != nil {
		return s.passkeyAuth, nil
	}
	if s.passkeyAuthErr != nil {
		return nil, s.passkeyAuthErr
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	st, err := newPasskeyStore(dataDir)
	if err != nil {
		s.passkeyAuthErr = err
		return nil, err
	}
	s.passkeyAuth = st
	return st, nil
}

// dashboardPasskeyMode resolves the effective mode: env override
// first, then the persisted store value, then "off". An invalid env
// value fails closed to off. A corrupt store fails closed to "only"
// so a damaged passkey file cannot silently weaken a "only"
// deployment; loopback password recovery remains available.
func (s *Server) dashboardPasskeyMode() string {
	if v := strings.TrimSpace(os.Getenv(passkeyModeEnv)); v != "" {
		m := strings.ToLower(v)
		switch m {
		case passkeyModeOff, passkeyModeOn, passkeyModeOnly:
			if st, err := s.getPasskeyStore(); err == nil {
				if cur := st.Mode(); cur != m {
					_ = st.SetMode(m)
				}
			}
			return m
		default:
			s.logger.Printf("server: ignoring invalid %s=%q (want off, on, or only)", passkeyModeEnv, v)
			return passkeyModeOff
		}
	}
	st, err := s.getPasskeyStore()
	if err != nil {
		return passkeyModeOnly
	}
	return st.Mode()
}

// recordDashLoginAudit appends one JSON line to the dashboard login
// audit log (<data-dir>/dashboard_login_audit.jsonl, 0600). It is
// best-effort: a log failure must not break authentication.
func (s *Server) recordDashLoginAudit(r *http.Request, event, result string, status int, operator, credentialID, detail string) {
	if s == nil || s.cfg == nil || s.cfg.DataDir == "" {
		return
	}
	entry := dashLoginAuditEntry{
		Time:         time.Now().UTC(),
		Event:        event,
		Result:       result,
		Status:       status,
		Peer:         r.RemoteAddr,
		Operator:     operator,
		CredentialID: credentialID,
		Detail:       detail,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	path := filepath.Join(s.cfg.DataDir, dashLoginAuditFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		s.logger.Printf("server: passkey/login audit write failed: %v", err)
		return
	}
	defer f.Close()
	_ = f.Chmod(0600)
	if _, err := f.Write(append(raw, '\n')); err != nil {
		s.logger.Printf("server: passkey/login audit write failed: %v", err)
	}
}

type dashLoginAuditEntry struct {
	Time         time.Time `json:"time"`
	Event        string    `json:"event"`
	Result       string    `json:"result"`
	Status       int       `json:"status"`
	Peer         string    `json:"peer"`
	Operator     string    `json:"operator,omitempty"`
	CredentialID string    `json:"credential_id,omitempty"`
	Detail       string    `json:"detail,omitempty"`
}

// mustPasskeyB64Decode decodes a stored base64url value; a stored
// value that fails to decode is a store corruption, and the caller
// turns that into a 500 rather than a silent zero key.
func mustPasskeyB64Decode(s string) []byte {
	b, err := passkeyB64Decode(s)
	if err != nil {
		return nil
	}
	return b
}

// handlePasskeyRevoke serves POST /dashboard/auth/passkey/revoke: deletes
// one registered passkey credential (passkeyStore.DeleteCredential), i.e.
// revocation. Requires a valid dashboard session or an admin gateway key. A
// session operator may revoke only their own credentials; an admin gateway
// key may revoke any credential.
func (s *Server) handlePasskeyRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.dashSessionValid(r) && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	st, err := s.getPasskeyStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "passkey store unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		CredentialID string `json:"credential_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid revoke request: expected {\"credential_id\": string}")
		return
	}
	credID := strings.TrimSpace(req.CredentialID)
	if credID == "" {
		writeError(w, http.StatusBadRequest, "credential_id is required")
		return
	}
	cred, ok := st.GetCredential(credID)
	if !ok {
		writeError(w, http.StatusNotFound, "passkey credential not found")
		return
	}
	hasAdmin := s.authorized(r) && s.adminScopeOK(r)
	if !hasAdmin {
		op, _ := s.dashSessionOperator(r)
		if op != cred.Operator {
			writeError(w, http.StatusForbidden, "cannot revoke another operator's credential")
			return
		}
	}
	revokeErr := st.DeleteCredential(credID)
	operator, _ := s.dashSessionOperator(r)
	if revokeErr != nil {
		s.recordDashLoginAudit(r, "passkey_revoke", "failure", http.StatusInternalServerError, operator, credID, revokeErr.Error())
		writeError(w, http.StatusInternalServerError, "could not revoke passkey credential: "+revokeErr.Error())
		return
	}
	s.recordDashLoginAudit(r, "passkey_revoke", "ok", http.StatusOK, operator, credID, "revoked")
	writeJSON(w, http.StatusOK, map[string]any{
		"revoked":       true,
		"credential_id": credID,
	})
}

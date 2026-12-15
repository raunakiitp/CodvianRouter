// Package server
//
// Dashboard operator login and JWT sessions (parity tracker:669, B3-04 +
// Area A15 Phase 0): the dashboard's feed gate is now a genuine JWT
// session. Login mints an HS256 dashboard JWT (internal/oauth,
// stdlib only) and sets it as the HttpOnly session cookie (30 days).
//
//   - One operator password, stored ONLY as an Argon2id hash in
//     <data-dir>/dashboard_password.json (0600, atomic rename). The
//     password itself is never stored, never logged, never returned.
//     There is NO default password: a fresh install has no password
//     at all until the operator sets one.
//   - The JWT signing key lives in <data-dir>/dashboard_jwt.json
//     (0600, generated once, crypto-random): tokens survive restarts
//     while the key file exists; with no data dir the key is in-
//     memory only and every token dies with the process.
//   - The token epoch is stored alongside the password state in
//     <data-dir>/dashboard_jwt_state.json (0600, atomic rename).
//     Every JWT carries the epoch; the gate rejects any token whose
//     epoch is not current. A password change bumps the epoch, so
//     every dashboard token dies at once.
//   - Set the first password with POST /dashboard/auth/setup, which
//     needs an admin gateway key. Log in with POST /dashboard/auth/
//     login; success sets the JWT cookie. Failed logins are throttled
//     per peer: 5 failures inside a sliding 15-minute window lock the
//     peer out for 15 minutes, and at most 5 login attempts per peer
//     may be in flight at once. Change with
//     POST /dashboard/auth/change (valid session + current password,
//     or an admin gateway key); every token is invalidated (epoch
//     bump). Log out with POST /dashboard/auth/logout, which revokes
//     the single named token and clears the cookie; no token = 401.
//   - TOTP flow is unchanged: login step 1 returns 202 with
//     totp_required=true and NO cookie; step 2 POST /dashboard/auth/
//     totp/verify rate-limits then mints the JWT cookie.
//
// Enforcement lives in register() (guard.go): once a password is
// set, every AuthExempt GET /dashboard/* feed requires a valid
// dashboard JWT cookie OR a valid gateway key — requireDashboardSession.
// With no password set the feeds stay open exactly as today. GET
// /dashboard itself stays open: it serves the static shell, whose
// login overlay appears when a feed 401s.
//
// The auth endpoints are the login surface, so register() does not
// apply the Tier 3 wrapper to them (that would 401 every login
// attempt before the password could be checked); each handler
// enforces its own credential.

package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/oauth"
)

// dashAuthFile is the file inside the data directory holding the
// Argon2id hash of the operator password (0600). The password
// itself is never stored, never logged, never returned. Its format
// (version + hash) is unchanged by the JWT login work; the token
// epoch and the revocation records live in the sibling file below.
const dashAuthFile = "dashboard_password.json"

// dashJWTKeyFile holds the dashboard JWT signing key (0600): 32
// crypto-random bytes, generated once, never logged or returned.
const dashJWTKeyFile = "dashboard_jwt.json"

// dashJWTStateFile holds the token epoch plus the bounded revocation
// record (single-token revocations: logout, operator disable),
// persisted atomically alongside the password file (0600).
const dashJWTStateFile = "dashboard_jwt_state.json"

// dashSessionCookie is the session cookie set by a successful login.
// HttpOnly, Path=/, SameSite=Lax; the value IS the dashboard JWT
// (30 days).
const dashSessionCookie = "codvian_dash_session"

// dashLoginMaxFailures / dashLoginWindow / dashLoginLockout are the
// brute-force throttle: this many failed logins from one peer inside
// a sliding window of this length lock that peer out for the lockout
// duration. dashLoginMaxInFlight caps concurrent in-flight login
// attempts per peer; an attempt with no free slot is rejected 429
// without verifying a password.
const (
	dashLoginMaxFailures = 5
	dashLoginWindow      = 15 * time.Minute
	dashLoginLockout     = 15 * time.Minute
	dashLoginMaxInFlight = 5
)

// dashPasswordMinLen / dashPasswordMaxLen bound the operator
// password. Length is the control — no complexity rules, no
// blocklists; 12 characters is the floor.
const (
	dashPasswordMinLen = 12
	dashPasswordMaxLen = 256
)

// Argon2id parameters for the operator password. Stronger than the
// provider-key KDF (internal/crypto): the secret here is a human
// password, not a random 32-byte value.
const (
	dashArgonTime    uint32 = 3
	dashArgonMemory  uint32 = 65536 // KiB (64 MiB)
	dashArgonThreads uint8  = 1
	dashArgonSaltLen        = 16
	dashArgonKeyLen  uint32 = 32
)

// dashAuthState is the persisted shape of dashboard_password.json
// (version 1: an Argon2id hash; nothing else). Unchanged by JWT login.
type dashAuthState struct {
	Version int    `json:"version"`
	Hash    string `json:"hash"`
}

// dashJWTState is the persisted shape of dashboard_jwt_state.json:
// the current token epoch plus the bounded set of revoked token ids
// (jti -> revoked at). Entries older than one token lifetime are
// pruned on every write; the whole set is cleared on every epoch
// bump (a password change invalidates every token).
type dashJWTState struct {
	Version int                `json:"version"`
	Epoch   int64              `json:"epoch"`
	Revoked []dashRevokedEntry `json:"revoked"`
}

type dashRevokedEntry struct {
	JTI       string    `json:"jti"`
	RevokedAt time.Time `json:"revoked_at"`
}

// dashSessionState classifies a cookie value at the feed gate.
type dashSessionState int

const (
	dashSessionOK dashSessionState = iota
	dashSessionExpired
	dashSessionInvalid
)

// dashAuthStore is the dashboard password + JWT session store: one
// Argon2id hash persisted to the data dir, the JWT signing key, the
// token epoch and the revocation record, plus in-memory token->operator
// binding and org-selection sidecars. All methods are safe for
// concurrent use.
type dashAuthStore struct {
	mu        sync.Mutex
	file      string // dashboard_password.json ("" = in-memory only)
	jwtFile   string // dashboard_jwt.json
	stateFile string // dashboard_jwt_state.json
	hash      string // "" = no password set
	jwtKey    []byte // signing key; generated once, persisted when a file exists
	epoch     int64  // current token epoch; password change bumps it
	// tokens binds each issued dashboard JWT (keyed by jti) to the
	// operator account it was minted for ("" = shared password).
	tokens map[string]string
	// sessions tracks one record per live dashboard session (Lane
	// G36): operator, issued time, last-seen time and peer for the
	// /dashboard/operator-sessions feed. In-memory only, like the
	// token binding above; a record exists for every token this
	// process minted and is dropped on logout, operator disable,
	// password change, per-session revoke and expiry pruning.
	sessions      map[string]*dashSessionRecord
	orgSelections map[string]string      // jti -> operator's selected org (in-memory sidecar)
	revoked       map[string]time.Time   // jti -> revoked at (single-token revocation)
	failures      map[string][]time.Time // sliding window of failure timestamps per peer
	inFlight      map[string]int         // concurrent in-flight login attempts per peer
	lockedUntil   map[string]time.Time
}

// newDashAuthStore loads the persisted password hash, the JWT signing
// key (generated once when absent) and the epoch/revocation state, or
// starts empty when the files do not exist. A corrupt file is an error
// — a broken auth store must never silently open the dashboard.
func newDashAuthStore(dataDir string) (*dashAuthStore, error) {
	st := &dashAuthStore{
		tokens:        map[string]string{},
		sessions:      map[string]*dashSessionRecord{},
		orgSelections: map[string]string{},
		revoked:       map[string]time.Time{},
		failures:      map[string][]time.Time{},
		inFlight:      map[string]int{},
		lockedUntil:   map[string]time.Time{},
	}
	if dataDir == "" {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("dashboard jwt key: %w", err)
		}
		st.jwtKey = key
		return st, nil
	}
	st.file = filepath.Join(dataDir, dashAuthFile)
	st.jwtFile = filepath.Join(dataDir, dashJWTKeyFile)
	st.stateFile = filepath.Join(dataDir, dashJWTStateFile)

	raw, err := os.ReadFile(st.file)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("dashboard password store unreadable: %w", err)
		}
	} else {
		var state dashAuthState
		if err := json.Unmarshal(raw, &state); err != nil {
			return nil, fmt.Errorf("dashboard password store corrupt: %w", err)
		}
		if state.Version != 1 || state.Hash == "" {
			return nil, errors.New("dashboard password store corrupt: unknown version or empty hash")
		}
		if _, _, err := parseDashPasswordHash(state.Hash); err != nil {
			return nil, fmt.Errorf("dashboard password store corrupt: %w", err)
		}
		st.hash = state.Hash
	}

	// JWT signing key: generated once and persisted, so 30-day tokens
	// survive restarts. With no writable data dir this is a no-op
	// path (the in-memory key above already took effect).
	if err := st.loadOrGenerateJWTKey(); err != nil {
		return nil, err
	}
	if err := st.loadJWTState(); err != nil {
		return nil, err
	}
	return st, nil
}

// loadOrGenerateJWTKey loads the signing key from dashboard_jwt.json,
// or generates a fresh 32-byte key and persists it (0600, atomic
// rename) when the file is absent. The caller holds no lock; this runs
// at store construction.
func (st *dashAuthStore) loadOrGenerateJWTKey() error {
	raw, err := os.ReadFile(st.jwtFile)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("dashboard jwt key unreadable: %w", err)
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return fmt.Errorf("dashboard jwt key: %w", err)
		}
		st.jwtKey = key
		return st.saveJWTKeyLocked()
	}
	var jwk struct {
		Version int    `json:"version"`
		Key     string `json:"key"`
	}
	if err := json.Unmarshal(raw, &jwk); err != nil {
		return fmt.Errorf("dashboard jwt key corrupt: %w", err)
	}
	if jwk.Version != 1 || jwk.Key == "" {
		return errors.New("dashboard jwt key corrupt: unknown version or empty key")
	}
	key, err := base64.StdEncoding.DecodeString(jwk.Key)
	if err != nil || len(key) != 32 {
		return errors.New("dashboard jwt key corrupt: bad key material")
	}
	st.jwtKey = key
	return nil
}

// saveJWTKeyLocked writes the signing key to dashboard_jwt.json
// (0600, atomic rename). The caller holds st.mu.
func (st *dashAuthStore) saveJWTKeyLocked() error {
	raw, err := json.Marshal(struct {
		Version int    `json:"version"`
		Key     string `json:"key"`
	}{Version: 1, Key: base64.StdEncoding.EncodeToString(st.jwtKey)})
	if err != nil {
		return err
	}
	tmp := st.jwtFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, st.jwtFile); err != nil {
		return err
	}
	return os.Chmod(st.jwtFile, 0600)
}

// loadJWTState loads the epoch and revocation record, dropping
// revoked entries that are older than one token lifetime (they cannot
// matter any more: the token is expired regardless). A corrupt state
// file is an error: fail closed.
func (st *dashAuthStore) loadJWTState() error {
	raw, err := os.ReadFile(st.stateFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // no state yet: epoch 0, no revocations
		}
		return fmt.Errorf("dashboard jwt state unreadable: %w", err)
	}
	var state dashJWTState
	if err := json.Unmarshal(raw, &state); err != nil {
		return fmt.Errorf("dashboard jwt state corrupt: %w", err)
	}
	if state.Version != 1 {
		return errors.New("dashboard jwt state corrupt: unknown version")
	}
	st.epoch = state.Epoch
	now := time.Now()
	for _, e := range state.Revoked {
		if now.Before(e.RevokedAt.Add(oauth.DashboardTokenTTL)) {
			st.revoked[e.JTI] = e.RevokedAt
		}
	}
	return nil
}

// saveJWTStateLocked persists the epoch and the (pruned) revocation
// record atomically (0600). The caller holds st.mu.
func (st *dashAuthStore) saveJWTStateLocked() error {
	st.pruneRevokedLocked(time.Now())
	state := dashJWTState{Version: 1, Epoch: st.epoch}
	for jti, at := range st.revoked {
		state.Revoked = append(state.Revoked, dashRevokedEntry{JTI: jti, RevokedAt: at})
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp := st.stateFile + ".tmp"
	// Write through a handle we then Sync: on Windows, Sync on a
	// read-only handle fails, so the sync must ride the writing
	// handle. saveJWTStateLocked returns the durability error to its
	// caller; RevokeToken and RevokeOperatorTokens persist first and
	// report any failure, rolling back the in-memory revocation, so a
	// revocation is never reported as done unless it is durable.
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, st.stateFile); err != nil {
		return err
	}
	if err := os.Chmod(st.stateFile, 0600); err != nil {
		return err
	}
	// The rename is atomic, but the directory entry may still be
	// cached: fsync the directory so a crash right after the revoke
	// call returns cannot lose the revocation record.
	return g38SyncDir(filepath.Dir(st.stateFile))
}

// g38SyncDir flushes a directory entry so the rename that published
// the new state file is itself durable. POSIX only: Windows has no
// directory-handle Sync (the handle open fails or Sync reports
// invalid handle), and on NTFS the rename metadata is journaled, so
// there the atomic rename alone carries the durability guarantee.
func g38SyncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// PasswordSet reports whether an operator password exists.
func (st *dashAuthStore) PasswordSet() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.hash != ""
}

// CurrentEpoch returns the current token epoch. Every JWT carries it;
// the gate rejects any token whose epoch is not current.
func (st *dashAuthStore) CurrentEpoch() int64 {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.epoch
}

// SetPassword stores the Argon2id hash of pw, persisting it (when a
// file is configured) before it takes effect in memory, and bumps the
// token epoch so every existing dashboard token dies at once.
func (st *dashAuthStore) SetPassword(pw string) error {
	hash, err := hashDashPassword(pw)
	if err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.file != "" {
		raw, err := json.Marshal(dashAuthState{Version: 1, Hash: hash})
		if err != nil {
			return err
		}
		tmp := st.file + ".tmp"
		if err := os.WriteFile(tmp, raw, 0600); err != nil {
			return err
		}
		if err := os.Rename(tmp, st.file); err != nil {
			return err
		}
		if err := os.Chmod(st.file, 0600); err != nil {
			return err
		}
	}
	st.hash = hash
	st.epoch++
	st.tokens = map[string]string{}
	st.orgSelections = map[string]string{}
	st.revoked = map[string]time.Time{}
	if st.stateFile != "" {
		if err := st.saveJWTStateLocked(); err != nil {
			// The password hash is durable but the epoch write
			// failed: roll the in-memory epoch back so a caller
			// retry sees a consistent state.
			st.epoch--
			return err
		}
	}
	return nil
}

// VerifyPassword checks pw against the stored hash. No password set
// never verifies — an empty password is not a password.
func (st *dashAuthStore) VerifyPassword(pw string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.hash == "" {
		return false
	}
	ok, err := verifyDashPasswordHash(pw, st.hash)
	return err == nil && ok
}

// MintDashboardJWT mints one dashboard JWT bound to operator (empty
// = shared dashboard password) at the current epoch, valid for
// oauth.DashboardTokenTTL, and records its jti. The caller sets the
// cookie.
func (st *dashAuthStore) MintDashboardJWT(operator string, now time.Time) (string, time.Time, error) {
	tok, claims, err := oauth.SignDashboardJWT(st.jwtKey, operator, st.epoch, now)
	if err != nil {
		return "", time.Time{}, err
	}
	st.mu.Lock()
	st.tokens[tok] = operator
	// Lane G36: open the session record at mint, so a token that has
	// not yet been presented still appears on the session list with
	// its issued time. LastSeen starts at issuance; the first
	// authenticated request through TouchSession updates it and
	// records the peer.
	st.sessions[claims.ID] = &dashSessionRecord{
		JTI:      claims.ID,
		FullTok:  tok,
		Operator: operator,
		IssuedAt: time.Unix(claims.IssuedAt, 0),
		LastSeen: time.Unix(claims.IssuedAt, 0),
	}
	st.mu.Unlock()
	return tok, time.Unix(claims.Expires, 0), nil
}

// NewSession mints one anonymous dashboard JWT valid for
// oauth.DashboardTokenTTL (TOTP verify step 2).
func (st *dashAuthStore) NewSession() (string, time.Time, error) {
	return st.MintDashboardJWT("", time.Now())
}

// InvalidateOperatorSessions ends every token bound to one operator
// (disable or password reset via the A11 operator API): each jti is
// recorded as revoked and persisted before the revocations are reported
// as done; the save error is returned, so on failure nothing is
// reported as revoked and re-enabling finds the tokens that failed to
// persist still live.
func (st *dashAuthStore) InvalidateOperatorSessions(operator string) error {
	return st.RevokeOperatorTokens(operator)
}

// RevokeToken ends one named dashboard token (logout): jti is its
// token id (revoked record), fullTok is the full cookie value (the
// live-token index). The token answers 401 even though its signature
// and expiry are still valid. Revocations are bounded (pruned at one
// token lifetime). The revocation record is persisted before the
// revoke is reported as done: saveJWTStateLocked's error is returned,
// and on failure nothing changes in memory — the token stays valid.
func (st *dashAuthStore) RevokeToken(jti, fullTok string) error {
	if jti == "" {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	// Persist first: only update in-memory state once the revocation
	// record is durable. If the save fails, nothing changes and the
	// caller sees the error, so the token stays valid.
	st.revoked[jti] = time.Now()
	if err := st.saveJWTStateLocked(); err != nil {
		delete(st.revoked, jti)
		return err
	}
	delete(st.tokens, fullTok)
	delete(st.orgSelections, fullTok)
	// Lane G36: the logged-out session leaves the session list too.
	delete(st.sessions, jti)
	return nil
}

// RevokeOperatorTokens ends every token bound to one operator
// (disable or password reset via the API): each jti is recorded as
// revoked and persisted before the revocations are reported as done.
// Returns the save error; on failure nothing changes in memory, no
// revocation is reported as done, and the operator's tokens stay live.
// Revocations are bounded (pruned at one token lifetime).
func (st *dashAuthStore) RevokeOperatorTokens(operator string) error {
	if operator == "" {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	var revokedJTIs []string    // jtis recorded as revoked (rolled back on save failure)
	var deleteFullToks []string // fullToks to drop from the live index after save
	revoked := false
	for fullTok, op := range st.tokens {
		if op != operator {
			continue
		}
		claims, err := oauth.VerifyDashboardJWT(st.jwtKey, fullTok, st.epoch, now)
		if err == nil {
			st.revoked[claims.ID] = now
			revokedJTIs = append(revokedJTIs, claims.ID)
		}
		deleteFullToks = append(deleteFullToks, fullTok)
		revoked = true
	}
	if revoked {
		if err := st.saveJWTStateLocked(); err != nil {
			// Roll back the in-memory revocation records: the
			// revocation did not persist, so nothing changed.
			for _, jti := range revokedJTIs {
				delete(st.revoked, jti)
			}
			return err
		}
	}
	for _, fullTok := range deleteFullToks {
		delete(st.tokens, fullTok)
		delete(st.orgSelections, fullTok)
	}
	// Lane G36: the disabled/reset operator's sessions leave the
	// session list as well; their jtis were recorded as revoked above.
	for jti, rec := range st.sessions {
		if rec.Operator == operator {
			delete(st.sessions, jti)
		}
	}
	return nil
}

// InvalidateAllSessions ends every dashboard token (password change).
// The epoch bump in SetPassword already kills them cryptographically;
// this clears the in-memory sidecars.
func (st *dashAuthStore) InvalidateAllSessions() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.tokens = map[string]string{}
	st.sessions = map[string]*dashSessionRecord{}
	st.orgSelections = map[string]string{}
	st.revoked = map[string]time.Time{}
}

// pruneRevokedLocked drops revocation records older than one token
// lifetime: a revoked token is expired anyway, so the record can never
// grow without bound. The caller holds st.mu.
func (st *dashAuthStore) pruneRevokedLocked(now time.Time) {
	for jti, at := range st.revoked {
		if now.After(at.Add(oauth.DashboardTokenTTL)) {
			delete(st.revoked, jti)
		}
	}
}

// isRevoked reports whether jti is revoked and still within its token
// lifetime; stale records are dropped on sight.
func (st *dashAuthStore) isRevoked(jti string, now time.Time) bool {
	at, ok := st.revoked[jti]
	if !ok {
		return false
	}
	if now.After(at.Add(oauth.DashboardTokenTTL)) {
		delete(st.revoked, jti)
		return false
	}
	return true
}

// parseDashboardJWT verifies a cookie value as a dashboard JWT: shape,
// alg HS256 only, signature, issuer, subject prefix, expiry, issued-at
// and current epoch. A revoked jti is rejected as invalid. It does not
// consult the operator store (that is the server layer's job).
func (st *dashAuthStore) parseDashboardJWT(tok string, now time.Time) (*oauth.DashboardClaims, error) {
	if tok == "" {
		return nil, oauth.ErrDashboardTokenInvalid
	}
	claims, err := oauth.VerifyDashboardJWT(st.jwtKey, tok, st.epoch, now)
	if err != nil {
		return nil, err
	}
	if st.isRevoked(claims.ID, now) {
		return nil, oauth.ErrDashboardTokenInvalid
	}
	return claims, nil
}

// hashDashPassword returns the encoded Argon2id hash of pw.
func hashDashPassword(pw string) (string, error) {
	salt := make([]byte, dashArgonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(pw), salt, dashArgonTime, dashArgonMemory, dashArgonThreads, dashArgonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		dashArgonMemory, dashArgonTime, dashArgonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

// parseDashPasswordHash splits an encoded hash into its salt and key.
// Anything malformed is an error — a hash that cannot be parsed can
// never verify.
func parseDashPasswordHash(encoded string) (salt, hash []byte, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return nil, nil, errors.New("unsupported password hash format")
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return nil, nil, errors.New("unsupported password hash parameters")
	}
	salt, err = base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return nil, nil, errors.New("bad password hash salt")
	}
	hash, err = base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return nil, nil, errors.New("bad password hash value")
	}
	return salt, hash, nil
}

// verifyDashPasswordHash recomputes the hash for pw and compares it
// in constant time.
func verifyDashPasswordHash(pw, encoded string) (bool, error) {
	salt, want, err := parseDashPasswordHash(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(pw), salt, dashArgonTime, dashArgonMemory, dashArgonThreads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// validateDashPassword enforces the length bounds. It returns the
// user-facing message for a bad password, or "" when it is fine.
func validateDashPassword(pw string) string {
	if len(pw) < dashPasswordMinLen {
		return fmt.Sprintf("password must be at least %d characters", dashPasswordMinLen)
	}
	if len(pw) > dashPasswordMaxLen {
		return fmt.Sprintf("password must be at most %d characters", dashPasswordMaxLen)
	}
	return ""
}

// dashLoginPeer returns the peer IP for login throttling (the
// RemoteAddr host without its port; the whole value when it does not
// parse as host:port).
func dashLoginPeer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------------------------------------------------------------------------
// Server wiring (lazy store, session check, feed gate, admin check).
// ---------------------------------------------------------------------------

// dashboardAuth returns this server's dashboard password/JWT store,
// creating it on first use from cfg.DataDir (in-memory only when
// there is no config or no data dir). A corrupt persisted state fails
// here and the auth endpoints answer 503 — a broken store must never
// silently open the dashboard.
func (s *Server) dashboardAuth() (*dashAuthStore, error) {
	s.dashAuthMu.Lock()
	defer s.dashAuthMu.Unlock()
	if s.dashAuth != nil {
		return s.dashAuth, nil
	}
	if s.dashAuthErr != nil {
		return nil, s.dashAuthErr
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	st, err := newDashAuthStore(dataDir)
	if err != nil {
		s.dashAuthErr = err
		return nil, err
	}
	s.dashAuth = st
	return st, nil
}

// operatorIsEnabled reports whether the named operator account exists
// and is not disabled. A disabled operator's tokens are dead at once.
func (s *Server) operatorIsEnabled(operator string) bool {
	ost, oerr := s.ensureOperatorStore()
	if oerr != nil || ost == nil {
		return false
	}
	op, found := ost.Get(operator)
	return found && !op.Disabled
}

// dashSessionOperator returns the operator account bound to the request's
// live dashboard JWT cookie ("" for the shared password), and whether
// that session is usable. The cookie is verified cryptographically
// (shape, HS256, signature, issuer, subject prefix, expiry, issued-at,
// epoch) and the operator store is consulted for named operators: a
// missing or disabled operator kills its tokens at once and revokes
// the named token.
func (s *Server) dashSessionOperator(r *http.Request) (string, bool) {
	st, err := s.dashboardAuth()
	if err != nil || st == nil {
		return "", false
	}
	c, cerr := r.Cookie(dashSessionCookie)
	if cerr != nil {
		return "", false
	}
	claims, err := st.parseDashboardJWT(c.Value, time.Now())
	if err != nil {
		return "", false
	}
	operator := strings.TrimPrefix(claims.Subject, oauth.DashboardSubjectPrefix)
	if operator != "" && !s.operatorIsEnabled(operator) {
		if err := st.RevokeToken(claims.ID, c.Value); err != nil {
			s.logger.Printf("dashboard: revoke token for disabled operator %q failed: %v", operator, err)
		}
		return "", false
	}
	// Lane G36: every authenticated dashboard request is the session's
	// last-seen evidence — record it (operator, peer, now) on the
	// session list.
	st.TouchSession(claims, operator, dashLoginPeer(r), time.Now())
	return operator, true
}

// dashSessionValid reports whether the request carries a live
// dashboard JWT cookie. A store error is not a session — the feed
// gate 503s on store errors before calling this.
func (s *Server) dashSessionValid(r *http.Request) bool {
	_, ok := s.dashSessionOperator(r)
	return ok
}

// requireDashboardSession is the feed gate (wired in register() for
// AuthExempt GET /dashboard/* routes): once an operator password is
// set, a feed needs a valid dashboard JWT cookie or a valid gateway
// key; with no password set it passes through exactly as today. An
// expired token answers 401 naming its expiry; anything malformed
// answers 401 without leaking why.
func (s *Server) requireDashboardSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := s.dashboardAuth()
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+err.Error())
			return
		}
		if st == nil || !st.PasswordSet() {
			next(w, r)
			return
		}
		now := time.Now()
		if s.dashSessionValid(r) || s.authorized(r) {
			next(w, r)
			return
		}
		// Not a live session: name the expiry when the cookie is a
		// signature-valid token past its exp; otherwise give nothing
		// away (wrong key, wrong alg, wrong epoch, revoked, ...).
		if c, cerr := r.Cookie(dashSessionCookie); cerr == nil {
			if _, err := st.parseDashboardJWT(c.Value, now); errors.Is(err, oauth.ErrDashboardTokenExpired) {
				if exp, ok := oauth.DashboardTokenExpiry(c.Value); ok {
					writeError(w, http.StatusUnauthorized,
						"dashboard token expired on "+exp.UTC().Format(time.RFC3339))
					return
				}
			}
		}
		writeError(w, http.StatusUnauthorized, "dashboard login required: POST /dashboard/auth/login with the operator password (or send an admin gateway key)")
	}
}

// adminScopeOK reports whether the request carries a gateway key
// (or gateway JWT) with the admin scope. No bearer, an unknown key,
// or a verifier that cannot name scopes all fail closed — setup and
// key-based change must prove admin, not merely present something
// key-shaped.
func (s *Server) adminScopeOK(r *http.Request) bool {
	if !s.authorized(r) {
		return false
	}
	raw := bearerKey(r)
	if raw == "" {
		return false
	}
	var got []string
	hasScopes := false
	if sv, ok := s.verifier.(ScopeVerifier); ok {
		got, hasScopes = sv.KeyScopes(r.Context(), raw)
	}
	if !hasScopes {
		if scopes, ok := s.oauthTokenScopes(raw); ok {
			got, hasScopes = scopes, true
		}
	}
	if !hasScopes {
		return false
	}
	return config.GatewayKey{Scopes: got}.HasScope("admin")
}

// dashCookieSecure decides the Secure attribute for the dashboard
// session cookie. Env CODVIAN_DASH_COOKIE_SECURE overrides: 1/true
// forces Secure on, 0/false forces it off (plain-HTTP lab setups);
// unset means auto — Secure whenever the request arrived over TLS,
// directly or through a proxy that set X-Forwarded-Proto: https.
func dashCookieSecure(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CODVIAN_DASH_COOKIE_SECURE"))) {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	if r != nil && r.TLS != nil {
		return true
	}
	return r != nil && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// setDashSessionCookie writes the dashboard JWT cookie for a fresh
// login: 30 days, HttpOnly, Path=/, SameSite=Lax, and Secure when the
// request arrived over TLS or CODVIAN_DASH_COOKIE_SECURE forces it;
// clearDashSessionCookie expires it (logout / password change).
func setDashSessionCookie(w http.ResponseWriter, r *http.Request, tok string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     dashSessionCookie,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   dashCookieSecure(r),
		MaxAge:   int(oauth.DashboardTokenTTL.Seconds()),
		Expires:  exp,
	})
}

func clearDashSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     dashSessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   dashCookieSecure(r),
		MaxAge:   -1,
	})
}

// ---------------------------------------------------------------------------
// Handlers.
// ---------------------------------------------------------------------------

type dashAuthPasswordRequest struct {
	Password string `json:"password"`
}

type dashAuthChangeRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// handleDashAuthSetup serves POST /dashboard/auth/setup: sets the
// dashboard operator password for the first time. Only while none
// is set (409 after that — use change), and only with an admin
// gateway key: the operator proves identity with the key they
// already hold. The password is stored only as an Argon2id hash.
// Unchanged by JWT login.
func (s *Server) handleDashAuthSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.dashboardAuth()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+err.Error())
		return
	}
	if st.PasswordSet() {
		writeError(w, http.StatusConflict, "dashboard password is already set: use POST /dashboard/auth/change to change it")
		return
	}
	if !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	if !s.adminScopeOK(r) {
		writeError(w, http.StatusForbidden, "requires scope admin: this action needs an admin gateway key")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req dashAuthPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid dashboard password setup: expected {\"password\": string}")
		return
	}
	if msg := validateDashPassword(req.Password); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := st.SetPassword(req.Password); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not store dashboard password")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"password_set": true,
		"note":         "Dashboard password set. Every dashboard feed now requires a login (or an admin gateway key).",
	})
}

// handleDashAuthLogin serves POST /dashboard/auth/login: checks the
// operator password and, on success, mints a dashboard JWT and sets
// it as the HttpOnly cookie (30 days, expires_at in the response).
// When TOTP is enabled, a valid TOTP code must also be provided;
// without it the response is 202 with totp_required=true (no cookie).
// A missing or wrong password is 401; a throttled peer is 429.
func (s *Server) handleDashAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.dashboardAuth()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+err.Error())
		return
	}
	peer := dashLoginPeer(r)
	// Lane G24: passkey-only mode keeps the password as loopback-only
	// recovery — any remote (non-loopback) password login is refused
	// 403 before any password is checked, and the refusal is recorded
	// in the login audit log. Passkey authentication works from
	// anywhere; loopback password login keeps working.
	if s.dashboardPasskeyMode() == passkeyModeOnly && !isLoopbackPeer(r) {
		s.recordDashLoginAudit(r, "password_login", "failure", http.StatusForbidden, "", "", "remote password login refused in passkey-only mode")
		writeError(w, http.StatusForbidden, "passkey-only mode: remote password login is refused; sign in with a passkey, or use the password from loopback")
		return
	}
	if !st.LoginAllowed(peer) {
		writeError(w, http.StatusTooManyRequests, "too many failed logins — try again in 15 minutes")
		return
	}
	if !st.ReserveLoginSlot(peer) {
		writeError(w, http.StatusTooManyRequests, "too many concurrent login attempts — try again shortly")
		return
	}
	defer st.ReleaseLoginSlot(peer)
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Operator string `json:"operator,omitempty"`
		Password string `json:"password"`
		TotpCode string `json:"totp_code,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid dashboard login: expected {\"password\": string, \"totp_code\": string}")
		return
	}
	// An operator name selects the per-account login (VerifyOperator);
	// with no operator name the shared password is used, so both flows
	// keep working.
	operatorName := strings.TrimSpace(req.Operator)
	if operatorName != "" {
		ost, oerr := s.ensureOperatorStore()
		if oerr != nil || ost == nil || !ost.VerifyOperator(operatorName, req.Password) {
			st.RecordLoginFailure(peer)
			writeError(w, http.StatusUnauthorized, "wrong operator name or password")
			return
		}
	} else if req.Password == "" || !st.VerifyPassword(req.Password) {
		st.RecordLoginFailure(peer)
		writeError(w, http.StatusUnauthorized, "wrong dashboard password")
		return
	}
	// If TOTP is enabled, require a valid TOTP/backup code before
	// issuing a session. Without one, return 202 totp_required.
	tst, terr := s.totpStoreFor()
	totpEnabled := terr == nil && tst != nil && tst.Enabled()
	if totpEnabled {
		if req.TotpCode == "" || !tst.VerifyLoginCode(req.TotpCode) {
			st.RecordLoginSuccess(peer) // password was correct; don't count as failure
			writeJSON(w, http.StatusAccepted, map[string]any{
				"totp_required": true,
				"note":          "TOTP enabled — POST /dashboard/auth/totp/verify with a TOTP or backup code to complete login",
			})
			return
		}
	}
	st.RecordLoginSuccess(peer)
	tok, exp, err := st.MintDashboardJWT(operatorName, time.Now())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not start dashboard session")
		return
	}
	setDashSessionCookie(w, r, tok, exp)
	resp := map[string]any{
		"logged_in":  true,
		"expires_at": exp.UTC().Format(time.RFC3339),
	}
	if operatorName != "" {
		resp["operator"] = operatorName
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleDashAuthLogout serves POST /dashboard/auth/logout: revokes
// the named dashboard token (no token = 401) and clears the cookie.
func (s *Server) handleDashAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.dashboardAuth()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+err.Error())
		return
	}
	hadSession := s.dashSessionValid(r)
	if !hadSession && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	if c, cerr := r.Cookie(dashSessionCookie); cerr == nil {
		if claims, perr := st.parseDashboardJWT(c.Value, time.Now()); perr == nil {
			if err := st.RevokeToken(claims.ID, c.Value); err != nil {
				s.logger.Printf("dashboard: logout revoke failed for jti %q: %v", claims.ID, err)
				writeServerError(w, http.StatusInternalServerError, "could not revoke session")
				return
			}
		}
	}
	clearDashSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"logged_in": false})
}

// handleDashAuthChange serves POST /dashboard/auth/change: replaces
// the operator password. The caller proves they are the operator with
// either a valid session (then the current password is required and
// must match) or an admin gateway key (then the current password is
// optional, but must match when given). The password change bumps the
// token epoch, so it ends EVERY dashboard token; old tokens answer 401
// even if their expiry is still in the future.
func (s *Server) handleDashAuthChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.dashboardAuth()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+err.Error())
		return
	}
	hasSession := s.dashSessionValid(r)
	hasAdmin := s.authorized(r) && s.adminScopeOK(r)
	if !hasSession && !hasAdmin {
		s.unauthorized(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req dashAuthChangeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid dashboard password change: expected {\"current_password\": string, \"new_password\": string}")
		return
	}
	if hasSession {
		if req.CurrentPassword == "" || !st.VerifyPassword(req.CurrentPassword) {
			writeError(w, http.StatusForbidden, "current password is incorrect")
			return
		}
	} else if req.CurrentPassword != "" && !st.VerifyPassword(req.CurrentPassword) {
		writeError(w, http.StatusForbidden, "current password is incorrect")
		return
	}
	if msg := validateDashPassword(req.NewPassword); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := st.SetPassword(req.NewPassword); err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not store dashboard password")
		return
	}
	st.InvalidateAllSessions()
	clearDashSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"password_set": true,
		"logged_in":    false,
		"note":         "Dashboard password changed. All sessions ended — log in again with the new password.",
	})
}

// SetSelectedOrg records the operator's selected org on a session
// (keyed by the JWT cookie value). In-memory sidecar; lost on
// restart like every other session preference.
func (st *dashAuthStore) SetSelectedOrg(tok, orgID string) error {
	if tok == "" {
		return errors.New("org: empty session token")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, live := st.tokens[tok]; !live {
		return errors.New("org: session not found")
	}
	st.orgSelections[tok] = orgID
	return nil
}

// SelectedOrg returns the operator's selected org on a session.
func (st *dashAuthStore) SelectedOrg(tok string) (string, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	orgID, ok := st.orgSelections[tok]
	return orgID, ok
}

// LoginAllowed reports whether peer may attempt a login now.
func (st *dashAuthStore) LoginAllowed(peer string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	until, locked := st.lockedUntil[peer]
	return !locked || time.Now().After(until)
}

// RecordLoginFailure counts one failed login into the peer's sliding
// window: only failures inside the last dashLoginWindow count; at
// dashLoginMaxFailures within the window the peer is locked out for
// dashLoginLockout. A success clears the peer entirely (see
// RecordLoginSuccess).
func (st *dashAuthStore) RecordLoginFailure(peer string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	fresh := st.failures[peer][:0:0]
	for _, ts := range st.failures[peer] {
		if now.Sub(ts) < dashLoginWindow {
			fresh = append(fresh, ts)
		}
	}
	fresh = append(fresh, now)
	st.failures[peer] = fresh
	if len(fresh) >= dashLoginMaxFailures {
		st.lockedUntil[peer] = now.Add(dashLoginLockout)
		st.failures[peer] = nil
	}
}

// RecordLoginSuccess clears a peer's failure history and lockout.
func (st *dashAuthStore) RecordLoginSuccess(peer string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.failures, peer)
	delete(st.lockedUntil, peer)
}

// ReserveLoginSlot takes one of dashLoginMaxInFlight concurrent
// in-flight login slots for the peer; false means every slot is busy
// and the attempt must be rejected 429 without verifying a password.
func (st *dashAuthStore) ReserveLoginSlot(peer string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.inFlight[peer] >= dashLoginMaxInFlight {
		return false
	}
	st.inFlight[peer]++
	return true
}

// ReleaseLoginSlot returns a reserved in-flight slot.
func (st *dashAuthStore) ReleaseLoginSlot(peer string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.inFlight[peer] > 0 {
		st.inFlight[peer]--
	}
	if st.inFlight[peer] == 0 {
		delete(st.inFlight, peer)
	}
}

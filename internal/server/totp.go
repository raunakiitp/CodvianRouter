// Package server — TOTP two-factor authentication for dashboard login.
//
// TOTP is an opt-in second factor for the dashboard operator. When enabled,
// login requires both the operator password and a valid TOTP code (or a
// single-use backup code). The TOTP secret is encrypted at rest with the
// same AES-256-GCM Vault used for provider keys; backup codes are hashed
// with Argon2id before storage.
//
// Enrollment is two-step:
//  1. POST /dashboard/auth/totp/enroll — generates a secret, returns an
//     otpauth:// URI (rendered as a QR code by the dashboard shell), and
//     stores the secret in a pending state.
//  2. POST /dashboard/auth/totp/confirm — presents a valid TOTP code to
//     prove possession; the secret is then activated and backup codes
//     are minted.
//
// Login with TOTP enabled:
//  1. POST /dashboard/auth/login with password — returns 202 with
//     totp_required=true (no session cookie yet).
//  2. POST /dashboard/auth/totp/verify with the TOTP code — sets the
//     session cookie on success.
//
// Disabling TOTP requires the operator password plus a current TOTP code
// (or an admin gateway key in place of both).
package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/raunakiitp/codvian-router/internal/crypto"
)

// totpAuthFile holds the encrypted TOTP state for the dashboard operator
// inside the data directory (mode 0600, atomic rename).
const totpAuthFile = "dashboard_totp.json"

// totpIssueWindow is how long a freshly-enrolled but unconfirmed secret
// may be used for confirmation before it expires.
const totpIssueWindow = 10 * time.Minute

// totpCodeDigits is the standard 6-digit TOTP code.
const totpCodeDigits = 6

// totpInterval is the TOTP time step in seconds (standard 30s).
const totpInterval = 30

// totpIssuer is the issuer name embedded in the otpauth:// URI.
const totpIssuer = "Codvian Router"

// totpBackupCodeCount is the number of single-use backup codes minted
// at enrollment or regeneration.
const totpBackupCodeCount = 8

// totpBackupCodeLen is the length of each backup code in characters.
const totpBackupCodeLen = 12

// totpReplayWindow tracks used TOTP codes within one time step to prevent
// replay. A code is valid once per step; the store forgets entries older
// than two steps.
const totpReplayWindow = 2 * totpInterval * time.Second

// totpState is the persisted TOTP state for the operator.
type totpState struct {
	Version      int    `json:"version"`       // 1
	Enabled      bool   `json:"enabled"`       // TOTP required at login
	SecretCipher string `json:"secret_cipher"` // Vault-encrypted TOTP secret (base64), "" when disabled
	// Backup codes are stored as Argon2id hashes; the plaintext is shown
	// to the operator exactly once at enrollment/regeneration.
	BackupCodeHashes []string `json:"backup_code_hashes"`
}

// totpPending is an in-memory, short-lived enrollment pending confirmation.
type totpPending struct {
	secret   string // base32-encoded TOTP secret
	issuedAt time.Time
}

// totpStore is the dashboard operator's TOTP state: encrypted secret,
// enabled flag, backup-code hashes, and in-memory replay protection.
type totpStore struct {
	mu      sync.Mutex
	vault   *crypto.Vault // nil = in-memory only (no data dir / vault unavailable)
	file    string        // "" = in-memory only
	state   totpState
	pending *totpPending // nil = no pending enrollment
	// usedCodes tracks TOTP codes used within the current step to
	// prevent replay. Key = code + step, value = time first seen.
	usedCodes map[string]time.Time
}

// newTotpStore creates a TOTP store. When vault is nil the store works
// in-memory only (no persistence), suitable for tests and headless runs.
func newTotpStore(vault *crypto.Vault, dataDir string) *totpStore {
	st := &totpStore{
		vault:     vault,
		usedCodes: map[string]time.Time{},
	}
	if dataDir != "" && vault != nil {
		st.file = dataDir + "/" + totpAuthFile
		st.load()
	}
	return st
}

// load reads the persisted TOTP state. A missing file is not an error;
// a corrupt file is (fail closed). When sealed with the vault, the file
// holds ciphertext: unseal it before parsing so state survives reopening
// the store (a server restart).
func (st *totpStore) load() {
	raw, err := os.ReadFile(st.file)
	if err != nil {
		return // no state yet
	}
	if st.vault != nil {
		if unsealed, err := st.vault.Unseal(string(raw)); err == nil {
			raw = unsealed
		}
	}
	var s totpState
	if err := json.Unmarshal(raw, &s); err != nil {
		// Corrupt TOTP state: fail closed by leaving zero state.
		// The operator must re-enroll.
		return
	}
	switch s.Version {
	case 0:
		// Legacy state written before the version field existed: the
		// fields are identical, so adopt it as v1 and persist the
		// migration rather than discarding the enrolled secret.
		s.Version = 1
		st.state = s
		// A failed migration write must not throw away a valid enrolled
		// secret: keep it in memory and let the next successful save
		// rewrite the file at v1.
		_ = st.save()
	case 1:
		st.state = s
	default:
		// Unknown version: fail closed, leaving zero state so the
		// operator must re-enroll rather than guess.
	}
}

// save persists the TOTP state atomically. A nil vault means no
// persistence (in-memory only).
func (st *totpStore) save() error {
	if st.vault == nil || st.file == "" {
		return nil
	}
	st.state.Version = 1
	raw, err := json.Marshal(st.state)
	if err != nil {
		return err
	}
	sealed, err := st.vault.Seal(raw)
	if err != nil {
		return fmt.Errorf("totp: seal state: %w", err)
	}
	tmp := st.file + ".tmp"
	if err := os.WriteFile(tmp, []byte(sealed), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.file)
}

// Enabled reports whether TOTP is currently required for dashboard login.
func (st *totpStore) Enabled() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.state.Enabled
}

// Secret returns the base32-encoded TOTP secret, or "" when none is set.
func (st *totpStore) Secret() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.state.SecretCipher == "" || st.vault == nil {
		return st.state.SecretCipher
	}
	plain, err := st.vault.Unseal(st.state.SecretCipher)
	if err != nil {
		return ""
	}
	return string(plain)
}

// SetSecret stores the base32-encoded TOTP secret, encrypted at rest.
func (st *totpStore) SetSecret(secret string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.vault == nil {
		st.state.SecretCipher = secret
		return nil
	}
	sealed, err := st.vault.Seal([]byte(secret))
	if err != nil {
		return err
	}
	st.state.SecretCipher = sealed
	return st.save()
}

// Disable clears the TOTP state (disables TOTP, drops backup codes).
func (st *totpStore) Disable() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.state.Enabled = false
	st.state.SecretCipher = ""
	st.state.BackupCodeHashes = nil
	st.pending = nil
	return st.save()
}

// SetEnabled toggles TOTP enforcement. Requires a secret to be set.
func (st *totpStore) SetEnabled(enabled bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if enabled && st.state.SecretCipher == "" {
		return errors.New("totp: cannot enable without a secret")
	}
	st.state.Enabled = enabled
	return st.save()
}

// StartEnrollment generates a new TOTP secret and returns the otpauth://
// provisioning URI. The secret is held pending until confirmed.
func (st *totpStore) StartEnrollment(accountName string) (string, string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	secret := randomBase32Secret()
	uri := totpProvisioningURI(totpIssuer, accountName, secret)
	st.pending = &totpPending{
		secret:   secret,
		issuedAt: time.Now(),
	}
	return secret, uri, nil
}

// ConfirmEnrollment verifies a TOTP code against the pending secret and,
// on success, activates TOTP and mints backup codes. The pending secret
// is cleared whether or not confirmation succeeds. A pending enrollment
// activates TOTP only when no secret is active: it must never overwrite
// a secret that was rotated while the enrollment was pending (use
// POST /dashboard/auth/totp/rotate for that).
func (st *totpStore) ConfirmEnrollment(code string) ([]string, error) {
	st.mu.Lock()
	pending := st.pending
	st.pending = nil // always clear pending on confirm attempt
	if pending == nil {
		st.mu.Unlock()
		return nil, errors.New("totp: no pending enrollment")
	}
	if time.Since(pending.issuedAt) > totpIssueWindow {
		st.mu.Unlock()
		return nil, errors.New("totp: enrollment expired — start again")
	}
	valid := totpValidateCode(pending.secret, code, time.Now(), st.usedCodes)
	st.mu.Unlock()

	if !valid {
		return nil, errors.New("totp: invalid confirmation code")
	}

	backupCodes := randomBackupCodes(totpBackupCodeCount, totpBackupCodeLen)
	hashes := make([]string, len(backupCodes))
	for i, c := range backupCodes {
		h, err := hashBackupCode(c)
		if err != nil {
			return nil, fmt.Errorf("totp: hash backup code: %w", err)
		}
		hashes[i] = h
	}

	st.mu.Lock()
	// Fail closed when a secret is already active: confirming this
	// (possibly stale) pending enrollment must not clobber it.
	if st.state.SecretCipher != "" {
		st.mu.Unlock()
		return nil, errors.New("totp: a TOTP secret is already enrolled — rotate instead of re-confirming")
	}
	sealed, err := st.sealSecret(pending.secret)
	if err != nil {
		st.mu.Unlock()
		return nil, err
	}
	st.state.SecretCipher = sealed
	st.state.BackupCodeHashes = hashes
	st.state.Enabled = true
	if err := st.save(); err != nil {
		st.mu.Unlock()
		return nil, fmt.Errorf("totp: save state: %w", err)
	}
	st.mu.Unlock()
	return backupCodes, nil
}

// VerifyLoginCode checks a TOTP code or backup code for login. Returns
// true when the code is valid and (for TOTP codes) not a replay.
//
// Dispatch is by code shape, and the shapes cannot overlap: a TOTP code
// is exactly 6 digits, a backup code is exactly 12 hex characters. A
// 6-digit code can never match a backup hash and a 12-character code can
// never be a TOTP code, so each shape is checked only against its own
// verifier. This matters for timing, not just tidiness: checking a TOTP
// code against every backup hash first costs one Argon2id verification
// (64 MiB, t=3) per stored backup code before the time-based check even
// runs, and callers that probe both fields (rotate/disable pass an empty
// backup_code alongside the TOTP code) paid that loop twice. Under load
// the accumulated Argon2id work exceeded the 30-second TOTP step, so a
// code minted at request time was already stale when finally validated
// and legitimate rotations were refused with 403. Shape dispatch keeps
// the expensive backup verification for backup-shaped input only; empty
// or malformed input matches neither shape and fails immediately.
func (st *totpStore) VerifyLoginCode(code string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()

	if isBackupCodeShape(code) {
		return st.verifyBackupLoginCodeLocked(code)
	}
	if !isTOTPCodeShape(code) {
		return false
	}

	// TOTP code (time-based, replay-protected).
	if st.state.SecretCipher != "" {
		secret := st.state.SecretCipher
		if st.vault != nil {
			plain, err := st.vault.Unseal(secret)
			if err != nil {
				return false
			}
			secret = string(plain)
		}
		if totpValidateCode(secret, code, time.Now(), st.usedCodes) {
			st.pruneUsedCodes()
			return true
		}
	}
	return false
}

// verifyBackupLoginCodeLocked checks a backup-shaped code against the
// stored Argon2id hashes, consuming it on success (single-use). The
// caller holds st.mu.
func (st *totpStore) verifyBackupLoginCodeLocked(code string) bool {
	for i, hash := range st.state.BackupCodeHashes {
		if verifyBackupCode(code, hash) {
			// Consume the backup code: remove its hash.
			st.state.BackupCodeHashes = append(
				st.state.BackupCodeHashes[:i],
				st.state.BackupCodeHashes[i+1:]...,
			)
			st.save() // ignore error — best effort to persist consumption
			return true
		}
	}
	return false
}

// isTOTPCodeShape reports whether code has the shape of a TOTP code:
// exactly totpCodeDigits decimal digits.
func isTOTPCodeShape(code string) bool {
	if len(code) != totpCodeDigits {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

// isBackupCodeShape reports whether code has the shape of a backup code:
// exactly totpBackupCodeLen hex characters (randomBackupCodes mints
// lowercase hex; uppercase is still backup-shaped input and is checked
// against the hashes, where it simply will not match).
func isBackupCodeShape(code string) bool {
	if len(code) != totpBackupCodeLen {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// sealSecret encrypts secret with the vault when one is configured; a nil
// vault stores plaintext (in-memory only). The caller holds no lock.
func (st *totpStore) sealSecret(secret string) (string, error) {
	if st.vault == nil {
		return secret, nil
	}
	sealed, err := st.vault.Seal([]byte(secret))
	if err != nil {
		return "", err
	}
	return string(sealed), nil
}

// Sentinel errors from Rotate so the handler can map them to status codes:
// validation problems are 4xx, a persistence failure is 500 (never 400).
var (
	errTotpNotEnabled     = errors.New("totp: TOTP not enabled")
	errTotpInvalidConfirm = errors.New("totp: invalid confirmation code for new secret")
	errTotpSaveFailed     = errors.New("totp: failed to save rotated state")
)

// Rotate replaces the enrolled TOTP secret with newSecret, but only after
// a valid TOTP code from the new secret (confirmCode) proves the operator
// already possesses it: a caller-supplied secret is never activated
// unvalidated, since a mistyped secret would lock the operator out. All
// backup codes are invalidated and a fresh set is minted. The new secret,
// the new backup-code hashes and the enabled flag are persisted in one
// atomic save; a save failure rolls the in-memory state back so the OLD
// secret keeps verifying on this server and after restart, and returns
// errTotpSaveFailed. The plaintext backup codes are returned exactly once
// to the caller.
func (st *totpStore) Rotate(newSecret, confirmCode string, now time.Time) ([]string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.state.Enabled {
		return nil, errTotpNotEnabled
	}
	if !totpValidateCode(newSecret, confirmCode, now, st.usedCodes) {
		return nil, errTotpInvalidConfirm
	}
	sealed, err := st.sealSecret(newSecret)
	if err != nil {
		return nil, fmt.Errorf("totp: seal new secret: %w", err)
	}
	backupCodes := randomBackupCodes(totpBackupCodeCount, totpBackupCodeLen)
	hashes := make([]string, len(backupCodes))
	for i, c := range backupCodes {
		h, err := hashBackupCode(c)
		if err != nil {
			return nil, fmt.Errorf("totp: hash backup code: %w", err)
		}
		hashes[i] = h
	}

	// Snapshot the committed state before mutating it, so a failed
	// persist can be undone without losing the old secret.
	oldState := st.state
	newState := oldState
	newState.SecretCipher = sealed
	newState.BackupCodeHashes = hashes

	// Persist first (atomic tmp+rename); only a successful write makes
	// the new secret live. If it fails, restore the snapshot: the disk
	// still holds the old state, and without the rollback the new secret
	// would be live in memory until restart despite the 500.
	st.state = newState
	if err := st.save(); err != nil {
		st.state = oldState
		return nil, errTotpSaveFailed
	}
	return backupCodes, nil
}

// pruneUsedCodes removes replay-tracking entries older than the window.
func (st *totpStore) pruneUsedCodes() {
	now := time.Now()
	for k, t := range st.usedCodes {
		if now.After(t.Add(totpReplayWindow)) {
			delete(st.usedCodes, k)
		}
	}
}

// ---------------------------------------------------------------------------
// TOTP helpers
// ---------------------------------------------------------------------------

// randomBase32Secret generates a 160-bit (20-byte) random secret and
// returns it base32-encoded (standard RFC 4648 base32, no padding).
func randomBase32Secret() string {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		panic("totp: crypto/rand failed: " + err.Error())
	}
	return base32.StdEncoding.EncodeToString(buf)
}

// totpProvisioningURI builds an otpauth://totp/ URI for QR code provisioning.
func totpProvisioningURI(issuer, account, secret string) string {
	params := url.Values{}
	params.Set("secret", secret)
	params.Set("issuer", issuer)
	return "otpauth://totp/" + url.PathEscape(account) + "?" + params.Encode()
}

// hotpCompute computes the HMAC-SHA1 hash of the counter using the secret,
// returning the raw hash bytes (RFC 4226).
func hotpCompute(secret []byte, counter uint64) []byte {
	// Counter as 8-byte big-endian.
	var cb [8]byte
	binary.BigEndian.PutUint64(cb[:], counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(cb[:])
	return mac.Sum(nil)
}

// totpValidateCode checks a 6-digit TOTP code against the secret for the
// current time step. usedCodes prevents replay within a step.
func totpValidateCode(secret, code string, now time.Time, usedCodes map[string]time.Time) bool {
	if len(code) != totpCodeDigits {
		return false
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	secretBytes, err := base32.StdEncoding.DecodeString(secret)
	if err != nil {
		return false
	}
	step := uint64(now.Unix() / totpInterval)
	hash := hotpCompute(secretBytes, step)

	// Dynamic truncation (RFC 4226).
	offset := hash[len(hash)-1] & 0x0F
	bin := (uint32(hash[offset])&0x7F)<<24 |
		(uint32(hash[offset+1])&0xFF)<<16 |
		(uint32(hash[offset+2])&0xFF)<<8 |
		(uint32(hash[offset+3]) & 0xFF)
	otp := bin % 1000000

	expected := fmt.Sprintf("%06d", otp)

	key := code + "-" + fmt.Sprintf("%d", step)
	if _, seen := usedCodes[key]; seen {
		return false // replay within the same step
	}
	if subtleCompare(code, expected) {
		usedCodes[key] = now
		return true
	}
	return false
}

// subtleCompare compares two strings in constant time.
func subtleCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// randomBackupCodes generates count random hex backup codes of length
// chars each.
func randomBackupCodes(count, chars int) []string {
	codes := make([]string, count)
	buf := make([]byte, (chars+1)/2)
	for i := range codes {
		if _, err := rand.Read(buf); err != nil {
			panic("totp: crypto/rand failed: " + err.Error())
		}
		codes[i] = hex.EncodeToString(buf)[:chars]
	}
	return codes
}

// hashBackupCode hashes a backup code with Argon2id.
func hashBackupCode(code string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(code), salt, 3, 65536, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		65536, 3, 1,
		base32.StdEncoding.EncodeToString(salt),
		base32.StdEncoding.EncodeToString(hash)), nil
}

// verifyBackupCode checks a plaintext backup code against an Argon2id hash.
func verifyBackupCode(code, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	salt, err := base32.StdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base32.StdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(code), salt, 3, 65536, 1, uint32(len(want)))
	return subtleCompare(string(got), string(want))
}

// ---------------------------------------------------------------------------
// File helpers
//
// readFileLocal, writeFileLocal, renameFileLocal are defined in server.go
// (same package) — totp.go uses them directly.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Server wiring
// ---------------------------------------------------------------------------

// totpAuth and totpAuthErr are declared on the Server struct in server.go.
// totpStoreFor returns this server's lazy TOTP store.
func (s *Server) totpStoreFor() (*totpStore, error) {
	s.dashAuthMu.Lock()
	defer s.dashAuthMu.Unlock()
	if s.totpAuth != nil {
		return s.totpAuth, nil
	}
	if s.totpAuthErr != nil {
		return nil, s.totpAuthErr
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	var vault *crypto.Vault
	if dataDir != "" {
		v, err := crypto.New(dataDir)
		if err != nil {
			vault = nil
		} else {
			vault = v
		}
	}
	st := newTotpStore(vault, dataDir)
	s.totpAuth = st
	return st, nil
}

// ---------------------------------------------------------------------------
// TOTP HTTP handlers
// ---------------------------------------------------------------------------

// handleTotpStatus serves GET /dashboard/auth/totp/status: reports whether
// TOTP is enrolled/enabled and whether backup codes remain.
func (s *Server) handleTotpStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.dashSessionValid(r) && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	st.mu.Lock()
	enabled := st.state.Enabled
	backupCount := len(st.state.BackupCodeHashes)
	hasSecret := st.state.SecretCipher != ""
	st.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"totp_enabled":  enabled,
		"totp_enrolled": hasSecret,
		"backup_codes":  backupCount,
	})
}

// handleTotpEnroll serves POST /dashboard/auth/totp/enroll: begins TOTP
// enrollment, returning a provisioning URI (QR code) and a pending secret.
// Requires a valid dashboard session or admin gateway key.
func (s *Server) handleTotpEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.dashSessionValid(r) && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	secret, uri, err := st.StartEnrollment("codvian-router")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start TOTP enrollment")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":           secret,
		"provisioning_uri": uri,
		"note":             "Scan the URI with an authenticator app, then confirm with POST /dashboard/auth/totp/confirm",
	})
}

// handleTotpConfirm serves POST /dashboard/auth/totp/confirm: verifies a
// TOTP code against the pending enrollment secret and, on success, activates
// TOTP and mints backup codes. Returns the backup codes exactly once.
func (s *Server) handleTotpConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.dashSessionValid(r) && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid confirm request: expected {\"code\": string}")
		return
	}
	codes, err := st.ConfirmEnrollment(req.Code)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totp_enabled": true,
		"backup_codes": codes,
		"note":         "Store these codes securely — each can be used once in place of a TOTP code",
	})
}

// handleTotpVerify serves POST /dashboard/auth/totp/verify: verifies a TOTP
// or backup code for login step 2. On success, sets the session cookie.
// Used when TOTP is enabled and login step 1 returned totp_required.
// Rate-limited per peer like password login (P2-SEC-06 / AUD-SEC-007).
func (s *Server) handleTotpVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.dashSessionValid(r) && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	// P2-SEC-06: rate-limit TOTP verify per peer, same as password login.
	dst, derr := s.dashboardAuth()
	if derr != nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+derr.Error())
		return
	}
	peer := dashLoginPeer(r)
	if !dst.LoginAllowed(peer) {
		writeError(w, http.StatusTooManyRequests, "too many failed TOTP verifications — try again in a minute")
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	if !st.Enabled() {
		writeError(w, http.StatusBadRequest, "TOTP is not enabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid verify request: expected {\"code\": string}")
		return
	}
	if !st.VerifyLoginCode(req.Code) {
		dst.RecordLoginFailure(peer)
		writeError(w, http.StatusUnauthorized, "invalid TOTP or backup code")
		return
	}
	// Record a successful verification so the peer's failure count clears.
	dst.RecordLoginSuccess(peer)
	// Create a dashboard session (same store as password login).
	if dst == nil {
		writeError(w, http.StatusServiceUnavailable, "dashboard auth unavailable")
		return
	}
	tok, exp, err := dst.NewSession()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start dashboard session")
		return
	}
	setDashSessionCookie(w, r, tok, exp)
	writeJSON(w, http.StatusOK, map[string]any{
		"verified":   true,
		"expires_at": exp.UTC().Format(time.RFC3339),
	})
}

// handleTotpDisable serves POST /dashboard/auth/totp/disable: disables TOTP.
// Requires password + current TOTP code, or an admin gateway key.
func (s *Server) handleTotpDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	hasSession := s.dashSessionValid(r)
	hasAdmin := s.authorized(r) && s.adminScopeOK(r)
	if !hasSession && !hasAdmin {
		s.unauthorized(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Password   string `json:"password,omitempty"`
		TotpCode   string `json:"totp_code,omitempty"`
		BackupCode string `json:"backup_code,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid disable request")
		return
	}
	// Verify identity: password + TOTP/backup code, or admin key alone.
	if hasAdmin {
		// Admin key can disable without password/TOTP.
	} else if hasSession {
		if req.Password == "" || !s.dashAuthStore().VerifyPassword(req.Password) {
			writeError(w, http.StatusForbidden, "current password is required")
			return
		}
		if req.TotpCode == "" && req.BackupCode == "" {
			writeError(w, http.StatusForbidden, "TOTP code or backup code is required")
			return
		}
		if !st.VerifyLoginCode(req.TotpCode) && !st.VerifyLoginCode(req.BackupCode) {
			writeError(w, http.StatusForbidden, "invalid TOTP or backup code")
			return
		}
	} else {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if err := st.Disable(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not disable TOTP")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totp_enabled": false,
		"note":         "TOTP disabled — dashboard login no longer requires a second factor",
	})
}

// handleTotpBackupCodes serves POST /dashboard/auth/totp/backup-codes:
// regenerates backup codes. Requires a valid session and current password.
func (s *Server) handleTotpBackupCodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.dashSessionValid(r) && !s.authorized(r) {
		s.unauthorized(w, r)
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	if !st.Enabled() {
		writeError(w, http.StatusBadRequest, "TOTP is not enabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request: expected {\"password\": string}")
		return
	}
	if !s.dashAuthStore().VerifyPassword(req.Password) {
		writeError(w, http.StatusForbidden, "current password is required")
		return
	}
	codes := randomBackupCodes(totpBackupCodeCount, totpBackupCodeLen)
	hashes := make([]string, len(codes))
	for i, c := range codes {
		h, err := hashBackupCode(c)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not hash backup codes")
			return
		}
		hashes[i] = h
	}
	st.mu.Lock()
	st.state.BackupCodeHashes = hashes
	if err := st.save(); err != nil {
		st.mu.Unlock()
		writeError(w, http.StatusInternalServerError, "could not save backup codes")
		return
	}
	st.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"backup_codes": codes,
		"note":         "Store these codes securely — each can be used once",
	})
}

// dashAuthStore returns this server's dashboard auth store (from dashauth.go).
func (s *Server) dashAuthStore() *dashAuthStore {
	st, err := s.dashboardAuth()
	if err != nil {
		return nil
	}
	return st
}

// handleTotpRotate serves POST /dashboard/auth/totp/rotate: replaces the
// enrolled TOTP secret with a caller-supplied one. Rotation proves the
// operator's identity exactly like disable: a session cookie requires the
// current password plus a current TOTP/backup code; an admin gateway key
// stands in for both. The new secret is not activated blindly: a valid
// TOTP code from the NEW secret (confirm_code) must be presented, so a
// mistyped or attacker-supplied secret cannot lock the operator out. On
// success every backup code is invalidated and a fresh set is minted and
// returned. A persistence failure answers 500, never 400.
func (s *Server) handleTotpRotate(w http.ResponseWriter, r *http.Request) {
	operator, _ := s.dashSessionOperator(r)
	// refuse writes the response AND an audit entry, so every rejected
	// rotation (bad credential, missing/incorrect code, save failure) is
	// recorded instead of being silent.
	refuse := func(status int, detail string) {
		s.recordDashLoginAudit(r, "totp_rotate", "failure", status, operator, "", detail)
		writeError(w, status, detail)
	}
	if r.Method != http.MethodPost {
		refuse(http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	hasSession := s.dashSessionValid(r)
	hasAdmin := s.authorized(r) && s.adminScopeOK(r)
	if !hasSession && !hasAdmin {
		s.recordDashLoginAudit(r, "totp_rotate", "failure", http.StatusUnauthorized, operator, "", "authentication required")
		s.unauthorized(w, r)
		return
	}
	st, err := s.totpStoreFor()
	if err != nil {
		refuse(http.StatusServiceUnavailable, "totp unavailable: "+err.Error())
		return
	}
	if !st.Enabled() {
		refuse(http.StatusBadRequest, "TOTP is not enabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		NewSecret  string `json:"new_secret"`
		Password   string `json:"password,omitempty"`
		TotpCode   string `json:"totp_code,omitempty"`
		BackupCode string `json:"backup_code,omitempty"`
		// ConfirmCode is a valid TOTP code from the new secret; it proves
		// the operator already provisioned the new secret before it goes live.
		ConfirmCode string `json:"confirm_code,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		refuse(http.StatusBadRequest, "invalid rotate request: expected {\"new_secret\": string, \"confirm_code\": string, ...}")
		return
	}
	if strings.TrimSpace(req.NewSecret) == "" {
		refuse(http.StatusBadRequest, "new_secret is required")
		return
	}
	// Identity proof: password + current TOTP/backup code, same as disable.
	// An admin gateway key stands in for both.
	if !hasAdmin {
		if req.Password == "" || !s.dashAuthStore().VerifyPassword(req.Password) {
			refuse(http.StatusForbidden, "current password is required")
			return
		}
		if req.TotpCode == "" && req.BackupCode == "" {
			refuse(http.StatusForbidden, "TOTP code or backup code is required")
			return
		}
		if !st.VerifyLoginCode(req.TotpCode) && !st.VerifyLoginCode(req.BackupCode) {
			refuse(http.StatusForbidden, "invalid TOTP or backup code")
			return
		}
	}
	// Activation is gated on a valid code from the new secret: a
	// caller-supplied secret never goes live unvalidated (lockout risk).
	codes, err := st.Rotate(req.NewSecret, req.ConfirmCode, time.Now())
	if err != nil {
		switch {
		case errors.Is(err, errTotpNotEnabled):
			refuse(http.StatusBadRequest, "TOTP is not enabled")
		case errors.Is(err, errTotpInvalidConfirm):
			refuse(http.StatusForbidden, "invalid confirmation code for new secret")
		default:
			// errTotpSaveFailed and any seal/hash failure: persistence
			// or crypto failure -> 500, never 400.
			refuse(http.StatusInternalServerError, "could not rotate TOTP secret: "+err.Error())
		}
		return
	}
	s.recordDashLoginAudit(r, "totp_rotate", "ok", http.StatusOK, operator, "", "rotated")
	writeJSON(w, http.StatusOK, map[string]any{
		"rotated":      true,
		"backup_codes": codes,
		"note":         "TOTP secret rotated — the previous code and all previous backup codes are dead; provision the new secret and store the new backup codes",
	})
}

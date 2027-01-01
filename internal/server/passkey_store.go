package server

// Passkey (WebAuthn) credential store and the dashboard passkey mode
// setting.
//
// Everything passkey-related lives in ONE atomic JSON file inside the
// data directory, <data-dir>/passkey_store.json (0600):
//
//   - mode: "off" (no passkey UI, no passkey routes) | "on" (password
//     login and passkey login both work everywhere) | "only" (remote
//     password login refused 403; loopback password login stays
//     available as recovery; passkey login from anywhere).
//   - credentials: registered WebAuthn credentials, each bound to one
//     dashboard operator ("" = the shared dashboard password account).
//
// The file is a SEPARATE store from dashboard_password.json: adding
// it migrates nothing. An existing password hash is never read,
// rewritten or reformatted, and sessions are in-memory anyway, so a
// dashboard that has run for years with passkeys off upgrades with
// zero touch to its existing credentials. A missing file means
// "no passkeys, mode off" (the default). A file with an older
// version is migrated in memory to the current version on first
// write; an unknown version is an error (fail closed, never guess).
//
// The store is mutex-protected and every write is atomic: the JSON
// is written to <file>.tmp with 0600 and renamed over the target, so
// a crash mid-write cannot leave a half-written credential list.
//
// The effective mode honors the CODVIAN_DASH_PASSKEY_MODE environment
// override: when set (off/on/only) it wins over the persisted value
// and is persisted back so the choice survives a restart.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	passkeyStoreFile    = "passkey_store.json"
	passkeyStoreVersion = 1

	passkeyModeOff  = "off"
	passkeyModeOn   = "on"
	passkeyModeOnly = "only"

	// passkeyModeEnv overrides the persisted mode. Empty means "use the
	// persisted value"; the accepted values are off/on/only.
	passkeyModeEnv = "CODVIAN_DASH_PASSKEY_MODE"
)

// passkeyCredential is one registered WebAuthn credential. PublicKey
// is the COSE_Key CBOR map captured at registration (base64url); the
// private key never leaves the authenticator.
type passkeyCredential struct {
	ID         string    `json:"id"`                   // base64url credential id
	PublicKey  string    `json:"public_key"`           // base64url COSE_Key CBOR
	SignCount  uint32    `json:"sign_count"`           // last signature counter value
	Operator   string    `json:"operator"`             // per-operator binding; "" = shared password account
	Transports []string  `json:"transports,omitempty"` // optional authenticator hints
	CreatedAt  time.Time `json:"created_at"`
	Name       string    `json:"name,omitempty"`
}

type passkeyStoreState struct {
	Version     int                 `json:"version"`
	Mode        string              `json:"mode,omitempty"`
	Credentials []passkeyCredential `json:"credentials"`
}

// passkeyChallenge is one in-flight registration/authentication
// ceremony. Challenges are server-side, single-use and short-lived.
type passkeyChallenge struct {
	ID        string
	Challenge []byte
	Kind      string // passkeyChallengeRegister / passkeyChallengeAuthenticate
	RPID      string
	Origin    string
	Operator  string
	Expires   time.Time
}

const (
	passkeyChallengeRegister     = "register"
	passkeyChallengeAuthenticate = "authenticate"
	passkeyChallengeTTL          = 5 * time.Minute
	passkeyChallengeIDBytes      = 16
	passkeyChallengeSecretBytes  = 32
)

// passkeyStore is the passkey settings + credential store. All
// methods are safe for concurrent use.
type passkeyStore struct {
	mu         sync.Mutex
	file       string // "" = in-memory only (no data dir)
	state      passkeyStoreState
	challenges map[string]*passkeyChallenge
}

// newPasskeyStore loads the passkey store, or starts an empty v1
// store when the file does not exist. This constructor never touches
// dashboard_password.json. A corrupt or unknown-version file is an
// error — the caller fails closed rather than silently dropping
// credentials.
func newPasskeyStore(dataDir string) (*passkeyStore, error) {
	st := &passkeyStore{
		state: passkeyStoreState{
			Version:     passkeyStoreVersion,
			Mode:        passkeyModeOff,
			Credentials: []passkeyCredential{},
		},
		challenges: map[string]*passkeyChallenge{},
	}
	if dataDir == "" {
		return st, nil
	}
	st.file = filepath.Join(dataDir, passkeyStoreFile)
	raw, err := os.ReadFile(st.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return nil, fmt.Errorf("passkey store unreadable: %w", err)
	}
	var state passkeyStoreState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("passkey store corrupt: %w", err)
	}
	if err := migratePasskeyStoreState(&state); err != nil {
		return nil, err
	}
	if state.Credentials == nil {
		state.Credentials = []passkeyCredential{}
	}
	st.state = state
	return st, nil
}

// migratePasskeyStoreState upgrades the stored state to the current
// version in memory. v0 (a store written before versions were
// tracked) is treated as an empty v1 store; credentials, if present,
// are carried over. Unknown versions are refused so a newer binary's
// data is never silently discarded.
func migratePasskeyStoreState(state *passkeyStoreState) error {
	if state == nil {
		return errors.New("passkey store: nil state")
	}
	switch state.Version {
	case 0:
		state.Version = passkeyStoreVersion
	case passkeyStoreVersion:
		// current
	default:
		return fmt.Errorf("passkey store corrupt: unsupported version %d (want %d)", state.Version, passkeyStoreVersion)
	}
	mode := state.Mode
	if mode == "" {
		mode = passkeyModeOff
	}
	if mode != passkeyModeOff && mode != passkeyModeOn && mode != passkeyModeOnly {
		return fmt.Errorf("passkey store corrupt: invalid mode %q", mode)
	}
	state.Mode = mode
	if state.Credentials == nil {
		state.Credentials = []passkeyCredential{}
	}
	return nil
}

// normalizePasskeyMode returns mode when it is one of off/on/only,
// "" otherwise.
func normalizePasskeyMode(mode string) string {
	switch mode {
	case passkeyModeOff, passkeyModeOn, passkeyModeOnly:
		return mode
	}
	return ""
}

// Mode returns the effective mode. With no data dir the in-memory
// value is returned; with a data dir the file is re-read on every
// call so an operator can flip the setting without a restart; a
// corrupt file falls back to the in-memory value.
func (st *passkeyStore) Mode() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.file != "" {
		raw, err := os.ReadFile(st.file)
		if err == nil {
			var state passkeyStoreState
			if json.Unmarshal(raw, &state) == nil {
				if mode := normalizePasskeyMode(state.Mode); mode != "" {
					return mode
				}
			}
		}
	}
	return normalizePasskeyMode(st.state.Mode)
}

// SetMode validates and persists the mode. It never touches
// credentials.
func (st *passkeyStore) SetMode(mode string) error {
	mode = normalizePasskeyMode(mode)
	if mode == "" {
		return fmt.Errorf("passkey: invalid mode %q", mode)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.state.Mode = mode
	return st.saveLocked()
}

// Credentials returns a copy of every credential.
func (st *passkeyStore) Credentials() []passkeyCredential {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]passkeyCredential, len(st.state.Credentials))
	copy(out, st.state.Credentials)
	return out
}

// CredentialsForAuth returns the credentials an authentication may
// offer. An empty operator means the shared account (all of them);
// otherwise only that operator's credentials.
func (st *passkeyStore) CredentialsForAuth(operator string) []passkeyCredential {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]passkeyCredential, 0, len(st.state.Credentials))
	for _, c := range st.state.Credentials {
		if operator == "" || c.Operator == operator {
			out = append(out, c)
		}
	}
	return out
}

// GetCredential returns one credential by base64url id.
func (st *passkeyStore) GetCredential(id string) (passkeyCredential, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, c := range st.state.Credentials {
		if c.ID == id {
			return c, true
		}
	}
	return passkeyCredential{}, false
}

// AddCredential appends a credential and persists. A duplicate id is
// refused.
func (st *passkeyStore) AddCredential(cred passkeyCredential) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, existing := range st.state.Credentials {
		if existing.ID == cred.ID {
			return errors.New("passkey: credential id already registered")
		}
	}
	st.state.Credentials = append(st.state.Credentials, cred)
	return st.saveLocked()
}

// UpdateSignCount stores the new counter after a successful
// assertion.
func (st *passkeyStore) UpdateSignCount(id string, count uint32) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.state.Credentials {
		if st.state.Credentials[i].ID == id {
			st.state.Credentials[i].SignCount = count
			return st.saveLocked()
		}
	}
	return errors.New("passkey: credential not found")
}

// DeleteCredential removes one credential (future use: revocation). The
// removal is persisted atomically and the in-memory list is rolled back
// if the write fails, so a failed revocation leaves the credential live
// on this server and after restart rather than silently dropping it.
func (st *passkeyStore) DeleteCredential(id string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, c := range st.state.Credentials {
		if c.ID == id {
			// Snapshot before mutating so a failed save can be undone.
			oldCredentials := append([]passkeyCredential(nil), st.state.Credentials...)
			st.state.Credentials = append(st.state.Credentials[:i], st.state.Credentials[i+1:]...)
			if err := st.saveLocked(); err != nil {
				st.state.Credentials = oldCredentials
				return err
			}
			return nil
		}
	}
	return errors.New("passkey: credential not found")
}

// createChallenge stores a single-use challenge and returns it.
func (st *passkeyStore) createChallenge(kind, rpID, origin, operator string) (*passkeyChallenge, error) {
	secret := make([]byte, passkeyChallengeSecretBytes)
	if _, err := randomBytes(secret); err != nil {
		return nil, err
	}
	idRaw := make([]byte, passkeyChallengeIDBytes)
	if _, err := randomBytes(idRaw); err != nil {
		return nil, err
	}
	ch := &passkeyChallenge{
		ID:        passkeyB64(idRaw),
		Challenge: secret,
		Kind:      kind,
		RPID:      rpID,
		Origin:    origin,
		Operator:  operator,
		Expires:   time.Now().Add(passkeyChallengeTTL),
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneChallengesLocked()
	st.challenges[ch.ID] = ch
	return ch, nil
}

// takeChallenge consumes and returns a challenge, enforcing kind and
// expiry. The challenge is removed before the caller verifies, so a
// ceremony can only ever complete once even under concurrent retries.
func (st *passkeyStore) takeChallenge(id, kind string) (*passkeyChallenge, error) {
	if id == "" {
		return nil, errors.New("passkey: missing challenge id")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	ch, ok := st.challenges[id]
	if !ok {
		return nil, errors.New("passkey: unknown challenge")
	}
	delete(st.challenges, id)
	if time.Now().After(ch.Expires) {
		return nil, errors.New("passkey: challenge expired")
	}
	if ch.Kind != kind {
		return nil, errors.New("passkey: challenge kind mismatch")
	}
	return ch, nil
}

func (st *passkeyStore) pruneChallengesLocked() {
	for id, ch := range st.challenges {
		if time.Now().After(ch.Expires) {
			delete(st.challenges, id)
		}
	}
}

// saveLocked writes the whole store atomically (0600, tmp+rename).
// The caller holds st.mu.
func (st *passkeyStore) saveLocked() error {
	if st.file == "" {
		return nil
	}
	raw, err := json.MarshalIndent(st.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, st.file); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

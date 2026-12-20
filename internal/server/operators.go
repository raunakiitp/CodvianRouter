// A11.2: dashboard operator accounts (identity RBAC needs).
//
// RBAC is fiction without per-operator identity: today the dashboard is
// one shared password. This file adds genuine per-operator accounts:
//
//   - Local operator accounts, stored in the data dir
//     (<data-dir>/operators.json), passwords hashed with Argon2id — never
//     plaintext, never reversible, never returned.
//   - No external identity provider, no third-party login of any kind:
//     dashboard login stays the local password login the dashboard already
//     uses, extended to per-operator accounts (name + password).
//   - Sessions carry the operator name; requireOrgRole (§A11.1) reads it.
//   - A disabled operator's sessions stop working immediately.
//   - First operator bootstraps as owner when no operator exists; after
//     that only an owner can create operators. Every change audited.
//
// Endpoints (all ALWAYS_PROTECTED, admin scope at the guard table; the
// handler enforces the owner rule):
//
//	POST /api/operators             {name, password, role} — create
//	GET  /api/operators             — list (names + roles + disabled, no hashes)
//	POST /api/operators/{name}/disable
//	POST /api/operators/{name}/enable
//	POST /api/operators/{name}/password — owner resets an operator's password
//
// Registration (guard rows first — register panics on a missing table
// entry, like s.register) and wiring are in server.go / guard.go.
package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// operatorsFile holds operator accounts inside the data dir (0600).
const operatorsFile = "operators.json"

// argon2 parameters for operator passwords: stronger than the provider-key
// KDF because the secret here is a human password.
const (
	operatorsArgonTime    uint32 = 3
	operatorsArgonMemory  uint32 = 65536 // KiB (64 MiB)
	operatorsArgonThreads uint8  = 1
	operatorsArgonSaltLen        = 16
	operatorsArgonKeyLen  uint32 = 32
)

// Operator is one dashboard operator account. hash is never serialized.
type Operator struct {
	Name     string    `json:"name"`
	Role     string    `json:"role"` // owner | admin | member | viewer
	Disabled bool      `json:"disabled"`
	Created  time.Time `json:"created"`
	hash     string    `json:"-"`
}

// OperatorStore holds operator accounts: one Argon2id hash per operator,
// persisted to the data dir. All methods are safe for concurrent use.
type OperatorStore struct {
	mu   sync.Mutex
	file string // "" = in-memory only (no data dir)
	ops  map[string]*Operator
}

// NewOperatorStore loads persisted accounts, or starts empty when the
// file does not exist. A corrupt file is an error.
func NewOperatorStore(dataDir string) (*OperatorStore, error) {
	st := &OperatorStore{ops: map[string]*Operator{}}
	if dataDir == "" {
		return st, nil
	}
	st.file = filepath.Join(dataDir, operatorsFile)
	raw, err := os.ReadFile(st.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return nil, err
	}
	var state []Operator
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	for i := range state {
		st.ops[state[i].Name] = &state[i]
	}
	return st, nil
}

// persist writes the operator snapshot atomically. Caller holds st.mu.
func (st *OperatorStore) persist() error {
	if st.file == "" {
		return nil
	}
	out := make([]Operator, 0, len(st.ops))
	for _, o := range st.ops {
		out = append(out, *o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.file), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(st.file), filepath.Base(st.file)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, st.file); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// hashOperatorPassword returns the Argon2id hash of pw.
func hashOperatorPassword(pw string) (string, error) {
	salt := make([]byte, operatorsArgonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(pw), salt, operatorsArgonTime, operatorsArgonMemory, operatorsArgonThreads, operatorsArgonKeyLen)
	enc := make([]byte, 0, len(salt)+len(hash))
	enc = append(enc, salt...)
	enc = append(enc, hash...)
	return base64.StdEncoding.EncodeToString(enc), nil
}

// verifyOperatorPassword checks pw against the stored base64(salt+hash).
func verifyOperatorPassword(pw, stored string) bool {
	raw, err := base64.StdEncoding.DecodeString(stored)
	if err != nil || len(raw) < operatorsArgonSaltLen {
		return false
	}
	salt := raw[:operatorsArgonSaltLen]
	hash := raw[operatorsArgonSaltLen:]
	expected := argon2.IDKey([]byte(pw), salt, operatorsArgonTime, operatorsArgonMemory, operatorsArgonThreads, operatorsArgonKeyLen)
	return subtle.ConstantTimeCompare(hash, expected) == 1
}

// Create adds an operator. Returns an error when the name is taken.
func (st *OperatorStore) Create(name, password, role string) error {
	if name == "" || password == "" || !validRole(role) {
		return errors.New("operators: name, password and valid role required")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.ops[name]; ok {
		return errors.New("operators: operator already exists")
	}
	hash, err := hashOperatorPassword(password)
	if err != nil {
		return err
	}
	st.ops[name] = &Operator{Name: name, Role: role, Created: time.Now(), hash: hash}
	return st.persist()
}

// List returns operator accounts without password hashes.
func (st *OperatorStore) List() []Operator {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]Operator, 0, len(st.ops))
	for _, o := range st.ops {
		out = append(out, Operator{Name: o.Name, Role: o.Role, Disabled: o.Disabled, Created: o.Created})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SetDisabled flips the disabled flag. Disabled operators' sessions stop
// working immediately (checked in operatorForSession).
func (st *OperatorStore) SetDisabled(name string, disabled bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	o, ok := st.ops[name]
	if !ok {
		return errors.New("operators: unknown operator")
	}
	o.Disabled = disabled
	return st.persist()
}

// SetPassword replaces an operator's password (owner reset).
func (st *OperatorStore) SetPassword(name, password string) error {
	if password == "" {
		return errors.New("operators: password required")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	o, ok := st.ops[name]
	if !ok {
		return errors.New("operators: unknown operator")
	}
	hash, err := hashOperatorPassword(password)
	if err != nil {
		return err
	}
	o.hash = hash
	return st.persist()
}

// Get returns one operator (without its password hash) and whether it
// exists. Used to resolve a dashboard session's identity and to reject a
// session whose operator was disabled after login.
func (st *OperatorStore) Get(name string) (Operator, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	o, ok := st.ops[name]
	if !ok {
		return Operator{}, false
	}
	return Operator{Name: o.Name, Role: o.Role, Disabled: o.Disabled, Created: o.Created}, true
}

// Verify checks name+password against the stored hash.
func (st *OperatorStore) Verify(name, password string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	o, ok := st.ops[name]
	if !ok || o.Disabled {
		return false
	}
	return verifyOperatorPassword(password, o.hash)
}

// VerifyOperator checks name+password against the stored hash (disabled
// operators never verify). Used by dashboard login (§A11.2).
func (st *OperatorStore) VerifyOperator(name, password string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	o, ok := st.ops[name]
	if !ok || o.Disabled {
		return false
	}
	return verifyOperatorPassword(password, o.hash)
}

func validRole(role string) bool {
	switch role {
	case "owner", "admin", "member", "viewer":
		return true
	}
	return false
}

// ensureOperatorStore lazily opens the operator accounts store from
// cfg.DataDir/operators.json (§A11.2).
func (s *Server) ensureOperatorStore() (*OperatorStore, error) {
	s.operatorStoreMu.Lock()
	defer s.operatorStoreMu.Unlock()
	if s.operatorStore != nil {
		return s.operatorStore, nil
	}
	var path string
	if s.cfg != nil && s.cfg.DataDir != "" {
		path = filepath.Join(s.cfg.DataDir, operatorsFile)
	}
	st, err := NewOperatorStore(path)
	if err != nil {
		return nil, err
	}
	s.operatorStore = st
	return st, nil
}

// dashOperatorName returns the operator name bound to the request's
// dashboard session, or "" when there is no operator-bound session.
// requireOrgRole (§A11.1) falls back to the gateway key id via
// s.callerKeyID, so identity is: dashboard session operator name,
// else gateway key id.
func (s *Server) dashOperatorName(r *http.Request) string {
	// The operator name bound to the dashboard session is the primary
	// identity for RBAC; requireOrgRole falls back to the gateway key id
	// when there is no operator-bound session.
	name, ok := s.dashSessionOperator(r)
	if !ok {
		return ""
	}
	return name
}

// auditOperator appends an operator-account mutation to the shared
// append-only audit log (the org store's), so operator changes are read
// back by GET /api/org/audit alongside org/team/invite entries. A store
// error is logged, never returned: the account change already succeeded.
func (s *Server) auditOperator(r *http.Request, action, target, detail string) {
	ost, err := s.ensureOrgStore()
	if err != nil || ost == nil {
		return
	}
	actor := s.dashOperatorName(r)
	if actor == "" {
		actor = s.callerKeyID(r)
	}
	if actor == "" {
		actor = "system"
	}
	if err := ost.RecordAudit(actor, action, target, detail); err != nil {
		s.logger.Printf("audit: could not record %s for %s: %v", action, target, err)
	}
}

// handleOperatorsCreate serves POST /api/operators: create an operator
// account. When no operator exists this bootstraps the first one as owner;
// after that only an existing owner operator (identified by the caller's
// gateway key id matching an operator name with role owner) may create more.
func (s *Server) handleOperatorsCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.ensureOperatorStore()
	if err != nil {
		writeServerError(w, http.StatusServiceUnavailable, "operator store unavailable: "+errSafe(err))
		return
	}
	var in struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if in.Name == "" || in.Password == "" || !validRole(in.Role) {
		writeError(w, http.StatusBadRequest, "name, password and valid role required")
		return
	}
	st.mu.Lock()
	bootstrap := len(st.ops) == 0
	st.mu.Unlock()
	if !bootstrap {
		// Only an existing owner operator may create another.
		keyID := s.callerKeyID(r)
		st.mu.Lock()
		o, ok := st.ops[keyID]
		st.mu.Unlock()
		if !ok || o.Role != "owner" {
			writeError(w, http.StatusForbidden, "operators: only an owner may create operators")
			return
		}
	}
	role := in.Role
	if bootstrap {
		role = "owner"
	}
	if err := st.Create(in.Name, in.Password, role); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditOperator(r, "operator.create", in.Name, "role="+role)
	writeJSON(w, http.StatusCreated, map[string]any{"name": in.Name, "role": role, "bootstrap": bootstrap})
}

// handleOperatorsList serves GET /api/operators.
func (s *Server) handleOperatorsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.ensureOperatorStore()
	if err != nil {
		writeServerError(w, http.StatusServiceUnavailable, "operator store unavailable: "+errSafe(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operators": st.List()})
}

// handleOperatorsDisable serves POST /api/operators/{name}/disable.
func (s *Server) handleOperatorsDisable(w http.ResponseWriter, r *http.Request) {
	s.handleOperatorDisabled(w, r, r.PathValue("name"), true)
}

// handleOperatorsEnable serves POST /api/operators/{name}/enable.
func (s *Server) handleOperatorsEnable(w http.ResponseWriter, r *http.Request) {
	s.handleOperatorDisabled(w, r, r.PathValue("name"), false)
}

// handleOperatorDisabled flips an operator's disabled flag (owner only).
func (s *Server) handleOperatorDisabled(w http.ResponseWriter, r *http.Request, name string, disabled bool) {
	if name == "" {
		writeError(w, http.StatusBadRequest, "operator name required")
		return
	}
	st, err := s.ensureOperatorStore()
	if err != nil {
		writeServerError(w, http.StatusServiceUnavailable, "operator store unavailable: "+errSafe(err))
		return
	}
	if err := s.requireOperatorOwner(w, r, st, disabled); err != nil {
		return
	}
	if err := st.SetDisabled(name, disabled); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if disabled {
		// Disabling an account ends every session bound to it at once.
		if dst, derr := s.dashboardAuth(); derr == nil && dst != nil {
			if err := dst.InvalidateOperatorSessions(name); err != nil {
				s.logger.Printf("operators: revoke sessions for disabled operator %q failed: %v", name, err)
				// The disabled flag is already durable and the
				// disabled check refuses the operator's requests,
				// but the revocation could not be persisted:
				// record the failed revocation in the audit log
				// (so it stays visible instead of disappearing
				// with the 500 response) and answer 500 instead
				// of reporting a clean disable while the
				// unpersisted revocation may not survive a
				// restart (mirrors the password-reset surfacing).
				s.auditOperator(r, "operator.disable.revoke_failed", name, "session revocation could not be persisted")
				writeServerError(w, http.StatusInternalServerError, "could not revoke sessions: operator disabled but session revocation could not be persisted")
				return
			}
		}
		s.auditOperator(r, "operator.disable", name, "")
	} else {
		s.auditOperator(r, "operator.enable", name, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "disabled": disabled})
}

// handleOperatorsPassword serves POST /api/operators/{name}/password.
func (s *Server) handleOperatorsPassword(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "operator name required")
		return
	}
	st, err := s.ensureOperatorStore()
	if err != nil {
		writeServerError(w, http.StatusServiceUnavailable, "operator store unavailable: "+errSafe(err))
		return
	}
	if err := s.requireOperatorOwner(w, r, st, true); err != nil {
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := st.SetPassword(name, in.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// A password reset ends that operator's existing sessions.
	if dst, derr := s.dashboardAuth(); derr == nil && dst != nil {
		if err := dst.InvalidateOperatorSessions(name); err != nil {
			s.logger.Printf("operators: revoke sessions for password reset of %q failed: %v", name, err)
			// The password is already durable; record the failed
			// revocation so the surviving sessions stay visible in the
			// audit log instead of disappearing with the 500 response.
			s.auditOperator(r, "operator.password.reset.revoke_failed", name, "session revocation could not be persisted")
			writeServerError(w, http.StatusInternalServerError, "could not revoke sessions: password set but old sessions may remain valid until expiry")
			return
		}
	}
	s.auditOperator(r, "operator.password.reset", name, "")
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "password_set": true})
}

// requireOperatorOwner refuses 403 unless the caller is an owner operator
// (gateway key id matches an operator name with role owner).
func (s *Server) requireOperatorOwner(w http.ResponseWriter, r *http.Request, st *OperatorStore, strict bool) error {
	keyID := s.callerKeyID(r)
	if keyID == "" {
		writeError(w, http.StatusForbidden, "operators: no gateway key presented")
		return errors.New("operators: no gateway key presented")
	}
	st.mu.Lock()
	o, ok := st.ops[keyID]
	st.mu.Unlock()
	if ok && o.Role == "owner" {
		return nil // explicit owner operator
	}
	// When strict (disable / password reset) an admin-scoped API key alone
	// is not enough: only an owner operator may perform the action.
	if !strict && s.adminScopeOK(r) {
		return nil
	}
	writeError(w, http.StatusForbidden, "operators: only an owner may perform this action")
	return errors.New("operators: caller is not an owner")
}

// P3-A: organization / team / RBAC / team-key isolation.
//
// A self-contained multi-tenant model on top of the gateway's existing
// ledger and key scopes:
//
//   - Organization owns Teams.
//   - A Team carries a name, a monthly budget (USD), an allowed-model
//     set ("" = inherit org / unrestricted), allowed strategies, and
//     role assignments (member identity -> Role).
//   - A gateway key may be bound to a team via its Team claim; the
//     engine then restricts that key to the team's allowed models and
//     strategies and charges against the team budget.
//   - RBAC: Role gates org/team operations (owner > admin > member >
//     viewer). read-only roles cannot mutate.
//   - AuditLog is an append-only record of admin actions, persisted.
//
// The store is JSON-file persisted and restart-recovered, mirroring the
// eval.Store pattern. It uses no external database and no paid APIs.
package org

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"
)

// Role is an RBAC level on an org or team.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleViewer Role = "viewer"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	switch r {
	case RoleOwner, RoleAdmin, RoleMember, RoleViewer:
		return true
	}
	return false
}

// CanManage reports whether a role may mutate an org/team.
func (r Role) CanManage() bool { return r == RoleOwner || r == RoleAdmin }

// Team is one tenant under an org.
type Team struct {
	ID                string   `json:"id"`
	OrgID             string   `json:"org_id"`
	Name              string   `json:"name"`
	BudgetUSD         float64  `json:"budget_usd,omitempty"`     // 0 = unlimited
	AllowedModels     []string `json:"allowed_models,omitempty"` // empty = inherit org/unrestricted
	AllowedStrategies []string `json:"allowed_strategies,omitempty"`
	// MinEvalQuality, when > 0, is a per-team quality floor: the team-policy
	// gate refuses a model whose eval quality signal is below it. A model
	// with NO eval signal is allowed (absence of evidence is not failure).
	MinEvalQuality float64         `json:"min_eval_quality,omitempty"` // 0 = off
	Roles          map[string]Role `json:"roles,omitempty"`            // member identity -> role
	CreatedAt      time.Time       `json:"created_at"`
}

// Organization is the top-level tenant.
type Organization struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	DefaultBudgetUSD float64         `json:"default_budget_usd,omitempty"`
	Roles            map[string]Role `json:"roles,omitempty"` // member identity -> role (org-level)
	CreatedAt        time.Time       `json:"created_at"`
}

// AuditEntry is one append-only administrative record.
type AuditEntry struct {
	Seq    int       `json:"seq"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"` // member identity or key id
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// KeyBinding ties a gateway key to a team for isolation.
type KeyBinding struct {
	KeyID  string `json:"key_id"`
	TeamID string `json:"team_id"`
}

// Invite is a single-use team invitation: the inviter shares the raw token
// out of band (there is no mail sender), and the bearer accepts it to bind
// their gateway key to the team with the invited role. Tokens are stored
// hashed and never returned raw after creation.
type Invite struct {
	ID        string    `json:"id"`
	TeamID    string    `json:"team_id"`
	Role      Role      `json:"role"`
	TokenHash string    `json:"token_hash"` // sha256 of the raw token
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
	CreatedAt time.Time `json:"created_at"`
	Inviter   string    `json:"inviter"` // key id or operator name who created the invite
}

// Store persists orgs, teams, key bindings and the audit log.
type Store struct {
	mu       sync.Mutex
	orgs     map[string]*Organization
	teams    map[string]*Team
	bindings map[string]KeyBinding // by key id
	invites  map[string]*Invite    // by invite id
	audit    []AuditEntry
	nextSeq  int
	path     string
}

// Open loads the store from path ("" = memory only).
func Open(path string) (*Store, error) {
	s := &Store{orgs: map[string]*Organization{}, teams: map[string]*Team{}, bindings: map[string]KeyBinding{}, invites: map[string]*Invite{}, path: path}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var snap struct {
		Orgs     map[string]*Organization `json:"orgs"`
		Teams    map[string]*Team         `json:"teams"`
		Bindings map[string]KeyBinding    `json:"bindings"`
		Invites  map[string]*Invite       `json:"invites"`
		Audit    []AuditEntry             `json:"audit"`
	}
	if err := json.Unmarshal(b, &snap); err != nil {
		return nil, err
	}
	if snap.Orgs != nil {
		s.orgs = snap.Orgs
	}
	if snap.Teams != nil {
		s.teams = snap.Teams
	}
	if snap.Bindings != nil {
		s.bindings = snap.Bindings
	}
	if snap.Invites != nil {
		s.invites = snap.Invites
	}
	if snap.Audit != nil {
		s.audit = snap.Audit
		for _, e := range s.audit {
			if e.Seq > s.nextSeq {
				s.nextSeq = e.Seq
			}
		}
	}
	return s, nil
}

// persist writes the store snapshot to its JSON path. Callers MUST hold
// s.mu (every mutator does) — persist must not re-lock or it deadlocks.
func (s *Store) persist() error {
	if s.path == "" {
		return nil
	}
	snap := map[string]any{"orgs": s.orgs, "teams": s.teams, "bindings": s.bindings, "invites": s.invites, "audit": s.audit}
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return atomicWriteFile(s.path, b)
}

// atomicWriteFile writes data to path atomically: a temp file in the
// same directory, fsync'd, then renamed over path, so a crash
// mid-write leaves either the previous snapshot or the complete new
// one — never a torn file. A truncated org/team snapshot fails to
// decode on the next Open, which would drop every org, team and
// binding, so this is the durability the store needs. It mirrors
// internal/files/store.go's index write. Callers hold s.mu.
func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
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
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return fsyncDir(dir)
}

// fsyncDir flushes the directory entry to disk after the rename: the
// rename is the atomicity guarantee, the fsync is the durability one.
// Best effort — skipped on Windows, where Go cannot open a directory
// for syncing (see internal/files/store.go).
func fsyncDir(dir string) error {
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

// auditLocked appends an audit entry (caller holds s.mu).
func (s *Store) auditLocked(actor, action, target, detail string) {
	s.nextSeq++
	s.audit = append(s.audit, AuditEntry{Seq: s.nextSeq, At: time.Now(), Actor: actor, Action: action, Target: target, Detail: detail})
}

// RecordAudit appends one entry to the append-only audit log and persists
// it. It is the single exported append path for mutations that live
// outside this store's own helpers (operator accounts, schedule team
// binding), so every A11 mutation lands in the same ordered log that
// GET /api/org/audit reads.
func (s *Store) RecordAudit(actor, action, target, detail string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditLocked(actor, action, target, detail)
	return s.persist()
}

// OrgOf returns the organization a team belongs to (nil when the team
// is unknown or its org id resolves to nothing). A copy is returned so
// callers cannot mutate store state.
func (s *Store) OrgOf(teamID string) *Organization {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return nil
	}
	o, ok := s.orgs[t.OrgID]
	if !ok {
		return nil
	}
	c := *o
	return &c
}

// OrgByID returns one organization by id (nil when unknown).
func (s *Store) OrgByID(id string) *Organization {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orgs[id]
	if !ok {
		return nil
	}
	c := *o
	return &c
}

// TeamsForOrg returns every team under an org, sorted by id.
func (s *Store) TeamsForOrg(orgID string) []*Team {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Team, 0, len(s.teams))
	for _, t := range s.teams {
		if t.OrgID != orgID {
			continue
		}
		c := *t
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// orgLogf reports an audit record that could not be persisted (the
// error has no caller-visible return channel on the request path).
// A package variable so tests can capture it; production defaults
// to the standard logger.
var orgLogf = log.Printf

// RecordDenial appends an audit entry for a REFUSED request-path
// decision (team model/strategy policy or org budget). Denials are
// auditable facts, not management operations: the entry is written
// through the same append-only log, with the caller's key as actor, and
// persisted — so a restart does not lose the record of what was
// refused. Nothing is recorded when the store has no path (memory
// store) beyond the in-memory log.
func (s *Store) RecordDenial(keyID, teamID, detail string) {
	if keyID == "" && teamID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditLocked(keyID, "request.denied", teamID, detail)
	if err := s.persist(); err != nil {
		// A denial whose audit record cannot be persisted is a real
		// loss (the record of a refused request vanishes on restart);
		// surface it loudly rather than dropping it silently.
		orgLogf("org: persist denial audit record failed: %v", err)
	}
}

// AddOrg creates an org (actor must be a known member; first org bootstraps).
func (s *Store) AddOrg(o *Organization, actor Role) error {
	if o.ID == "" || o.Name == "" {
		return errors.New("org: id and name required")
	}
	if !actor.CanManage() {
		return errors.New("org: actor role cannot manage orgs")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.orgs[o.ID]; ok {
		return errors.New("org: already exists")
	}
	if o.Roles == nil {
		o.Roles = map[string]Role{}
	}
	o.CreatedAt = time.Now()
	s.orgs[o.ID] = o
	s.auditLocked(string(actor), "org.create", o.ID, o.Name)
	return s.persist()
}

// AddTeam creates a team under an org.
func (s *Store) AddTeam(t *Team, actor Role) error {
	if t.ID == "" || t.OrgID == "" || t.Name == "" {
		return errors.New("org: team id, org id and name required")
	}
	if !actor.CanManage() {
		return errors.New("org: actor role cannot manage teams")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.orgs[t.OrgID]; !ok {
		return errors.New("org: unknown org")
	}
	if _, ok := s.teams[t.ID]; ok {
		return errors.New("org: team already exists")
	}
	if t.Roles == nil {
		t.Roles = map[string]Role{}
	}
	t.CreatedAt = time.Now()
	s.teams[t.ID] = t
	s.auditLocked(string(actor), "team.create", t.ID, t.OrgID+"/"+t.Name)
	return s.persist()
}

// UpdateOrg renames an org and/or sets its default budget.
func (s *Store) UpdateOrg(id, name string, defaultBudgetUSD float64, actor Role) error {
	if !actor.CanManage() {
		return errors.New("org: actor role cannot manage orgs")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orgs[id]
	if !ok {
		return errors.New("org: unknown org")
	}
	if name != "" {
		o.Name = name
	}
	o.DefaultBudgetUSD = defaultBudgetUSD
	s.auditLocked(string(actor), "org.update", id, fmt.Sprintf("name=%s default_budget_usd=%v", o.Name, o.DefaultBudgetUSD))
	return s.persist()
}

// DeleteOrg removes an org. Refuses while teams exist.
func (s *Store) DeleteOrg(id string, actor Role) error {
	if !actor.CanManage() {
		return errors.New("org: actor role cannot manage orgs")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orgs[id]
	if !ok {
		return errors.New("org: unknown org")
	}
	for _, t := range s.teams {
		if t.OrgID == id {
			return fmt.Errorf("org: %q has teams; delete them first", id)
		}
	}
	delete(s.orgs, id)
	s.auditLocked(string(actor), "org.delete", id, o.Name)
	return s.persist()
}

// UpdateTeam updates a team's name, budget, allowed models and strategies.
func (s *Store) UpdateTeam(id, name string, budgetUSD float64, allowedModels, allowedStrategies []string, minEvalQuality float64, actor Role) error {
	if !actor.CanManage() {
		return errors.New("org: actor role cannot manage teams")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[id]
	if !ok {
		return errors.New("org: unknown team")
	}
	if name != "" {
		t.Name = name
	}
	t.BudgetUSD = budgetUSD
	t.AllowedModels = allowedModels
	t.AllowedStrategies = allowedStrategies
	t.MinEvalQuality = minEvalQuality
	s.auditLocked(string(actor), "team.update", id, fmt.Sprintf("name=%s budget_usd=%v min_eval_quality=%v", t.Name, t.BudgetUSD, t.MinEvalQuality))
	return s.persist()
}

// DeleteTeam removes a team and all its associated data.
func (s *Store) DeleteTeam(teamID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return errors.New("org: unknown team")
	}
	// Remove any key bindings to this team
	for keyID, binding := range s.bindings {
		if binding.TeamID == teamID {
			delete(s.bindings, keyID)
		}
	}
	delete(s.teams, teamID)
	s.auditLocked("system", "team.delete", teamID, "")
	return s.persist()
}

// CreateInvite creates a single-use invite token for a team, valid 7 days.
// The raw token is returned to the caller (to share out of band); only the
// hash is stored. Returns (inviteID, rawToken, error).
func (s *Store) CreateInvite(teamID string, role Role, inviter string, actor Role) (string, string, error) {
	if !role.Valid() {
		return "", "", errors.New("org: invalid role")
	}
	if !actor.CanManage() {
		return "", "", errors.New("org: actor role cannot create invites")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return "", "", errors.New("org: unknown team")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	id := "inv-" + hex.EncodeToString(hash[:8])
	inv := &Invite{
		ID:        id,
		TeamID:    teamID,
		Role:      Role(role),
		TokenHash: hex.EncodeToString(hash[:]),
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour),
		CreatedAt: time.Now(),
		Inviter:   inviter,
	}
	s.invites[id] = inv
	s.auditLocked(string(actor), "team.invite.create", id, teamID+"="+string(role))
	if err := s.persist(); err != nil {
		return "", "", err
	}
	return id, token, nil
}

// ListInvites returns pending (not used, not expired) invites for a team.
func (s *Store) ListInvites(teamID string) ([]*Invite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return nil, errors.New("org: unknown team")
	}
	now := time.Now()
	out := []*Invite{}
	for _, inv := range s.invites {
		if inv.TeamID != teamID || inv.Used || inv.ExpiresAt.Before(now) {
			continue
		}
		out = append(out, inv)
	}
	return out, nil
}

// AcceptInvite consumes a single-use invite and binds the key to the team
// with the invited role. Returns the invite's team id.
func (s *Store) AcceptInvite(token, keyID, actor string) (string, error) {
	if keyID == "" || actor == "" {
		return "", errors.New("org: key id and actor required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hash := sha256.Sum256([]byte(token))
	h := hex.EncodeToString(hash[:])
	var inv *Invite
	for _, c := range s.invites {
		if c.TokenHash == h {
			inv = c
			break
		}
	}
	if inv == nil {
		return "", errors.New("org: invite not found")
	}
	if inv.Used {
		return "", errors.New("org: invite already used")
	}
	if inv.ExpiresAt.Before(time.Now()) {
		return "", errors.New("org: invite expired")
	}
	if _, ok := s.teams[inv.TeamID]; !ok {
		return "", errors.New("org: invite's team no longer exists")
	}
	inv.Used = true
	if err := s.BindKeyLocked(keyID, inv.TeamID, inv.Role); err != nil {
		inv.Used = false // rollback the used mark on bind failure
		return "", err
	}
	s.auditLocked(actor, "team.invite.accept", inv.ID, inv.TeamID+"="+keyID)
	if err := s.persist(); err != nil {
		return inv.TeamID, err
	}
	return inv.TeamID, nil
}

// RevokeInvite revokes a pending invite.
func (s *Store) RevokeInvite(id string, actor Role) error {
	if !actor.CanManage() {
		return errors.New("org: actor role cannot revoke invites")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, ok := s.invites[id]
	if !ok {
		return errors.New("org: unknown invite")
	}
	if inv.Used {
		return errors.New("org: invite already used")
	}
	delete(s.invites, id)
	s.auditLocked(string(actor), "team.invite.revoke", id, inv.TeamID)
	return s.persist()
}

// BindKeyLocked binds a key to a team with a role (caller holds s.mu).
func (s *Store) BindKeyLocked(keyID, teamID string, role Role) error {
	if _, ok := s.teams[teamID]; !ok {
		return errors.New("org: unknown team")
	}
	s.bindings[keyID] = KeyBinding{KeyID: keyID, TeamID: teamID}
	// Also record the role so RoleOf returns it for this key.
	t := s.teams[teamID]
	if t.Roles == nil {
		t.Roles = make(map[string]Role)
	}
	t.Roles[keyID] = role
	return nil
}

// SetRole assigns a role on a team (or org when teamID is "").
func (s *Store) SetRole(teamID, member string, role Role, actor Role) error {
	if member == "" || !role.Valid() {
		return errors.New("org: member and valid role required")
	}
	if !actor.CanManage() {
		return errors.New("org: actor role cannot assign roles")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if teamID == "" {
		if len(s.orgs) == 0 {
			return errors.New("org: no org to hold the role")
		}
		// org-level role -> assign to the first org (single-org model).
		for _, o := range s.orgs {
			o.Roles[member] = role
			s.auditLocked(string(actor), "org.role.set", o.ID, member+"="+string(role))
			return s.persist()
		}
	}
	t, ok := s.teams[teamID]
	if !ok {
		return errors.New("org: unknown team")
	}
	t.Roles[member] = role
	s.auditLocked(string(actor), "team.role.set", teamID, member+"="+string(role))
	return s.persist()
}

// RemoveRole deletes a member's role on a team (teamID != "") or org
// (teamID == ""). It is a no-op when the member has no explicit role.
func (s *Store) RemoveRole(teamID, member string, actor Role) error {
	if member == "" || !actor.CanManage() {
		return errors.New("org: member and managing actor required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := false
	if teamID == "" {
		for _, o := range s.orgs {
			if _, ok := o.Roles[member]; ok {
				delete(o.Roles, member)
				s.auditLocked(string(actor), "org.role.remove", o.ID, member)
				removed = true
			}
		}
	} else {
		t, ok := s.teams[teamID]
		if !ok {
			return errors.New("org: unknown team")
		}
		if _, ok := t.Roles[member]; ok {
			delete(t.Roles, member)
			s.auditLocked(string(actor), "team.role.remove", teamID, member)
			removed = true
		}
	}
	if !removed {
		return errors.New("org: member has no explicit role")
	}
	return s.persist()
}

// BindKey associates a gateway key with a team, giving it team isolation.
func (s *Store) BindKey(keyID, teamID string, actor Role) error {
	if keyID == "" || teamID == "" {
		return errors.New("org: key and team required")
	}
	if !actor.CanManage() {
		return errors.New("org: actor role cannot bind keys")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return errors.New("org: unknown team")
	}
	s.bindings[keyID] = KeyBinding{KeyID: keyID, TeamID: teamID}
	s.auditLocked(string(actor), "key.bind", keyID, "team="+teamID)
	return s.persist()
}

// UnbindKey removes a key's team binding (isolation off).
// It also removes any role the key was granted on the team
// (recorded by AcceptInvite via BindKeyLocked) so a revoked
// key cannot retain elevated permissions.
func (s *Store) UnbindKey(keyID string, actor Role) error {
	if !actor.CanManage() {
		return errors.New("org: actor role cannot unbind keys")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[keyID]
	if !ok {
		return errors.New("org: key not bound")
	}
	teamID := b.TeamID
	delete(s.bindings, keyID)
	// Remove any role the key was granted on the team.
	if t, ok := s.teams[teamID]; ok && t.Roles != nil {
		if _, ok := t.Roles[keyID]; ok {
			delete(t.Roles, keyID)
			s.auditLocked(string(actor), "team.role.remove", teamID, keyID)
		}
	}
	s.auditLocked(string(actor), "key.unbind", keyID, "")
	return s.persist()
}

// TeamForKey returns the team a key is bound to, or nil.
func (s *Store) TeamForKey(keyID string) *Team {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[keyID]
	if !ok {
		return nil
	}
	t, ok := s.teams[b.TeamID]
	if !ok {
		return nil
	}
	c := *t
	return &c
}

// Team returns one team by id (nil when unknown).
func (s *Store) Team(id string) (*Team, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[id]
	if !ok {
		return nil, false
	}
	c := *t
	return &c, true
}

// TeamKeyBindings returns the key ids bound to a team.
func (s *Store) TeamKeyBindings(teamID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for keyID, binding := range s.bindings {
		if binding.TeamID == teamID {
			out = append(out, keyID)
		}
	}
	return out
}

// RoleOf returns a member's role on a team (team-level wins; else org-level).
func (s *Store) RoleOf(teamID, member string) Role {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.teams[teamID]; ok {
		if r, ok := t.Roles[member]; ok {
			return r
		}
	}
	for _, o := range s.orgs {
		if r, ok := o.Roles[member]; ok {
			return r
		}
	}
	return RoleViewer
}

// ExplicitRoleOf returns a member's explicitly-assigned role on a team
// (team-level wins; else org-level), and whether any role was assigned.
// A member with no explicit role is NOT assignable a role by this method;
// callers use the ok=false result to distinguish "no role" from "viewer".
func (s *Store) ExplicitRoleOf(teamID, member string) (Role, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.teams[teamID]; ok {
		if r, ok := t.Roles[member]; ok {
			return r, true
		}
	}
	for _, o := range s.orgs {
		if r, ok := o.Roles[member]; ok {
			return r, true
		}
	}
	return RoleViewer, false
}

// AllowModel reports whether a team allows a model (empty allowlist = unrestricted).
func (s *Store) AllowModel(teamID, model string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return false
	}
	if len(t.AllowedModels) == 0 {
		return true
	}
	for _, m := range t.AllowedModels {
		if m == model {
			return true
		}
	}
	return false
}

// AllowStrategy reports whether a team allows a routing strategy.
func (s *Store) AllowStrategy(teamID, strategy string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return false
	}
	if len(t.AllowedStrategies) == 0 {
		return true
	}
	for _, m := range t.AllowedStrategies {
		if m == strategy {
			return true
		}
	}
	return false
}

// BudgetOf returns a team's monthly budget (0 = unlimited).
func (s *Store) BudgetOf(teamID string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return 0
	}
	return t.BudgetUSD
}

// Teams returns all teams sorted by id.
func (s *Store) Teams() []*Team {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Team, 0, len(s.teams))
	for _, t := range s.teams {
		c := *t
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Orgs returns all orgs sorted by id.
func (s *Store) Orgs() []*Organization {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Organization, 0, len(s.orgs))
	for _, o := range s.orgs {
		c := *o
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Audit returns the audit log, newest first, bounded by limit.
func (s *Store) Audit(limit int) []AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AuditEntry, 0, len(s.audit))
	for i := len(s.audit) - 1; i >= 0; i-- {
		out = append(out, s.audit[i])
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// SpendRecord reports a team's spend so far this month. The caller
// supplies the spent amount (from the ledger); the store keeps the
// budget comparison pure so it stays free of ledger coupling.
func (s *Store) SpendWithinBudget(teamID string, spentUSD float64) (within bool, budget, spent float64) {
	budget = s.BudgetOf(teamID)
	if budget <= 0 {
		return true, 0, spentUSD
	}
	return spentUSD < budget, budget, spentUSD
}

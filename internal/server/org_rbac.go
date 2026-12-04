// A11.1: RBAC that is actually enforced.
//
// requireOrgRole resolves the caller identity (dashboard session operator
// name, else gateway key id), looks up their explicit role on the team
// (team-level wins; else org-level), and refuses 403 when they cannot
// manage. Backward-compat rules, documented in A11-STATE.md:
//   - Bootstrap: zero orgs → the first org create is allowed and its
//     creator becomes owner (handled by handleOrgCreate).
//   - Admin-key fallback: an admin-scoped gateway key with NO explicit
//     role is treated as owner for org management (today's behaviour);
//     a non-admin key with no role gets 403.
//
// Role endpoints (all ALWAYS_PROTECTED, admin scope):
//
//	POST /api/org/teams/{id}/roles   {member, role}   — set
//	GET  /api/org/teams/{id}/roles   — list
//	DELETE /api/org/teams/{id}/roles?member=... — remove
//	POST /api/org/{id}/roles         {member, role}   — set (org-level)
//	GET  /api/org/{id}/roles         — list (org-level)
//	DELETE /api/org/roles/{org_id}/{member} — remove (org-level)
//
// Every change is audited through the org store's append-only log.
package server

import (
	"encoding/json"
	"net/http"

	"github.com/raunakiitp/codvian-router/internal/org"
	"strings"
)

// requireOrgRole resolves the caller identity and their role on teamID
// (team-level wins; else org-level). It refuses 403 when the caller cannot
// manage, applying the admin-key fallback: an admin-scoped gateway key with
// no explicit role is treated as owner for org management. Returns the
// caller identity, resolved role, and true when the caller may proceed.
// teamID "" means org-level.
func (s *Server) requireOrgRole(w http.ResponseWriter, r *http.Request, teamID string) (string, org.Role, bool) {
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable: "+errSafe(err))
		return "", "", false
	}
	identity := s.dashOperatorName(r)
	if identity == "" {
		identity = s.callerKeyID(r)
	}
	role, set := st.ExplicitRoleOf(teamID, identity)
	if !set {
		// For org-level mutations (teamID == ""), an admin-scoped key whose
		// ONLY explicit role is team-level must NOT fall back to owner: a
		// team-level role is an explicit role, so the "no explicit role"
		// backward-compat fallback does not apply. Deny with 403.
		if teamID == "" && identity != "" && s.hasAnyTeamRole(identity) {
			writeError(w, http.StatusForbidden, "org: team-level role cannot manage at org level")
			return "", "", false
		}
		// Admin-key fallback: an admin-scoped gateway key with no explicit
		// role is treated as owner for org management (backward compat).
		if identity != "" && s.adminScopeOK(r) {
			role = org.RoleOwner
		} else {
			writeError(w, http.StatusForbidden, "org: no role assigned; management refused")
			return "", "", false
		}
	}
	if !role.CanManage() {
		writeError(w, http.StatusForbidden, "org: role "+string(role)+" cannot manage")
		return "", "", false
	}
	return identity, role, true
}

// hasAnyTeamRole reports whether identity has an explicit role on any team.
func (s *Server) hasAnyTeamRole(identity string) bool {
	if identity == "" {
		return false
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		return false
	}
	for _, t := range st.Teams() {
		if _, ok := st.ExplicitRoleOf(t.ID, identity); ok {
			return true
		}
	}
	return false
}

func errSafe(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// roleInput is the set role body.
type roleInput struct {
	Member string `json:"member"`
	Role   string `json:"role"`
}

// handleOrgTeamRolesSet serves POST /api/org/teams/{id}/roles.
func (s *Server) handleOrgTeamRolesSet(w http.ResponseWriter, r *http.Request) {
	s.handleRoleSet(w, r, r.PathValue("id"), true)
}

// handleOrgTeamRolesList serves GET /api/org/teams/{id}/roles.
func (s *Server) handleOrgTeamRolesList(w http.ResponseWriter, r *http.Request) {
	s.handleRoleList(w, r, r.PathValue("id"), true)
}

// handleOrgTeamRolesRemove serves DELETE /api/org/teams/{id}/roles?member=...
func (s *Server) handleOrgTeamRolesRemove(w http.ResponseWriter, r *http.Request) {
	s.handleRoleRemove(w, r, r.PathValue("id"), true, r.URL.Query().Get("member"))
}

// handleOrgRolesSet serves POST /api/org/{id}/roles.
func (s *Server) handleOrgRolesSet(w http.ResponseWriter, r *http.Request) {
	s.handleRoleSet(w, r, r.PathValue("id"), false)
}

// handleOrgRolesList serves GET /api/org/{id}/roles.
func (s *Server) handleOrgRolesList(w http.ResponseWriter, r *http.Request) {
	s.handleRoleList(w, r, r.PathValue("id"), false)
}

// handleOrgRolesRemoveMember serves DELETE /api/org/{id}/roles/{member}.
func (s *Server) handleOrgRolesRemoveMember(w http.ResponseWriter, r *http.Request) {
	s.handleRoleRemove(w, r, r.PathValue("org_id"), false, r.PathValue("member"))
}

// handleRoleSet assigns a member's role on a team (teamLevel) or org.
func (s *Server) handleRoleSet(w http.ResponseWriter, r *http.Request, id string, teamLevel bool) {
	_, role, ok := s.requireOrgRole(w, r, id)
	if !ok {
		return
	}
	var in roleInput
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if in.Member == "" || !org.Role(in.Role).Valid() {
		writeError(w, http.StatusBadRequest, "member and valid role required")
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	teamID := id
	if !teamLevel {
		teamID = "" // org-level
	}
	if err := st.SetRole(teamID, in.Member, org.Role(in.Role), role); err != nil {
		if strings.Contains(err.Error(), "unknown team") {
			writeError(w, http.StatusNotFound, err.Error())
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": in.Member, "role": in.Role})
}

// handleRoleList lists roles on a team (teamLevel) or org.
func (s *Server) handleRoleList(w http.ResponseWriter, r *http.Request, id string, teamLevel bool) {
	if _, _, ok := s.requireOrgRole(w, r, id); !ok {
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	out := map[string]string{}
	if teamLevel {
		found := false
		for _, t := range st.Teams() {
			if t.ID == id {
				found = true
				for m, role := range t.Roles {
					out[m] = string(role)
				}
				break
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "team not found")
			return
		}
	} else {
		found := false
		for _, o := range st.Orgs() {
			if o.ID == id {
				found = true
				for m, role := range o.Roles {
					out[m] = string(role)
				}
				break
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "org not found")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"roles": out})
}

// handleRoleRemove removes a member's role.
func (s *Server) handleRoleRemove(w http.ResponseWriter, r *http.Request, id string, teamLevel bool, member string) {
	_, role, ok := s.requireOrgRole(w, r, id)
	if !ok {
		return
	}
	if member == "" {
		writeError(w, http.StatusBadRequest, "member required")
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	teamID := id
	if !teamLevel {
		teamID = ""
	}
	if err := st.RemoveRole(teamID, member, role); err != nil {
		if strings.Contains(err.Error(), "unknown team") {
			writeError(w, http.StatusNotFound, err.Error())
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": member, "removed": true})
}

// handleOrgTeamInvitesCreate serves POST /api/org/teams/{id}/invites {role}.
// Creates a single-use invite token (valid 7 days) for the team. Owner/admin
// only; the raw token is returned once and must be shared out of band.
func (s *Server) handleOrgTeamInvitesCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "team id required")
		return
	}
	actor, role, ok := s.requireOrgRole(w, r, id)
	if !ok {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if !org.Role(in.Role).Valid() {
		writeError(w, http.StatusBadRequest, "valid role required")
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	inviteID, token, err := st.CreateInvite(id, org.Role(in.Role), actor, role)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Return the raw token once; it is never stored reversibly.
	writeJSON(w, http.StatusCreated, map[string]any{"id": inviteID, "token": token, "team_id": id, "role": in.Role, "expires_in_hours": 168})
}

// handleOrgTeamInvitesList serves GET /api/org/teams/{id}/invites.
// Lists pending (not used, not expired) invites; token hashes are hidden.
func (s *Server) handleOrgTeamInvitesList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "team id required")
		return
	}
	if _, _, ok := s.requireOrgRole(w, r, id); !ok {
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	invites, err := st.ListInvites(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out := []map[string]any{}
	for _, inv := range invites {
		out = append(out, map[string]any{
			"id":         inv.ID,
			"role":       string(inv.Role),
			"expires_at": inv.ExpiresAt,
			"inviter":    inv.Inviter,
			"created_at": inv.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": out})
}

// handleOrgInviteAccept serves POST /api/org/invites/accept {token, key_id}.
// Consumes the single-use invite and binds key_id to the team with the invited
// role. Token hashes are stored; the raw token is single-use.
func (s *Server) handleOrgInviteAccept(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var in struct {
		Token string `json:"token"`
		KeyID string `json:"key_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if in.Token == "" || in.KeyID == "" {
		writeError(w, http.StatusBadRequest, "token and key_id required")
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	identity := s.dashOperatorName(r)
	if identity == "" {
		identity = s.callerKeyID(r)
	}
	teamID, err := st.AcceptInvite(in.Token, in.KeyID, identity)
	if err != nil {
		switch err.Error() {
		case "org: invite already used", "org: invite expired":
			writeError(w, http.StatusGone, err.Error())
		case "org: invite not found":
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"team_id": teamID, "key_id": in.KeyID, "consumed": true})
}

// handleOrgInviteRevoke serves POST /api/org/invites/{id}/revoke.
// Revokes a pending (not used, not expired) invite. Owner/admin only.
func (s *Server) handleOrgInviteRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "invite id required")
		return
	}
	_, role, ok := s.requireOrgRole(w, r, "")
	if !ok {
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	if err := st.RevokeInvite(id, role); err != nil {
		switch err.Error() {
		case "org: invite already used":
			writeError(w, http.StatusGone, err.Error())
		default:
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "revoked": true})
}

// callerBelongsToOrg reports whether keyID has a role on orgID (org-level)
// or on any team under orgID (team-level).
func callerBelongsToOrg(st *org.Store, orgID, keyID string) bool {
	if _, ok := st.ExplicitRoleOf("", keyID); ok {
		// org-level role: check it is on this org (single-org model:
		// SetRole with teamID "" assigns to the first org; if there is
		// more than one org, require an explicit team-level role to be
		// unambiguous).
		orgs := st.Orgs()
		if len(orgs) == 1 && orgs[0].ID == orgID {
			return true
		}
	}
	team := st.TeamForKey(keyID)
	if team != nil && team.OrgID == orgID {
		return true
	}
	for _, t := range st.Teams() {
		if t.OrgID == orgID {
			if _, ok := st.ExplicitRoleOf(t.ID, keyID); ok {
				return true
			}
		}
	}
	return false
}

// handleOrgSelect serves POST /api/org/select {org_id}: records the
// selected org in the caller's dashboard session. The caller must belong
// to the org (org-level role or team-level role on one of its teams),
// else 403.
func (s *Server) handleOrgSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var in struct {
		OrgID string `json:"org_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	keyID := s.callerKeyID(r)
	if keyID == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	c, cerr := r.Cookie(dashSessionCookie)
	if cerr != nil || c.Value == "" {
		writeError(w, http.StatusBadRequest, "no dashboard session; select an org after logging in")
		return
	}
	dst, derr := s.dashboardAuth()
	if derr != nil || dst == nil {
		writeServerError(w, http.StatusServiceUnavailable, "dashboard auth unavailable")
		return
	}
	// An empty org_id clears the selection; otherwise select the named org.
	if in.OrgID == "" {
		if err := dst.SetSelectedOrg(c.Value, ""); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"org_id": "", "selected": false})
		return
	}
	st, err := s.ensureOrgStore()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "org store unavailable")
		return
	}
	if st.OrgByID(in.OrgID) == nil {
		writeError(w, http.StatusNotFound, "org not found")
		return
	}
	if !callerBelongsToOrg(st, in.OrgID, keyID) {
		writeError(w, http.StatusForbidden, "org: caller is not a member of this org")
		return
	}
	if err := dst.SetSelectedOrg(c.Value, in.OrgID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"org_id": in.OrgID, "selected": true})
}

// handleOrgSelected serves GET /api/org/selected: returns the caller's
// selected org (empty string when none).
func (s *Server) handleOrgSelected(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c, cerr := r.Cookie(dashSessionCookie)
	selected := ""
	if cerr == nil && c.Value != "" {
		dst, derr := s.dashboardAuth()
		if derr == nil && dst != nil {
			if orgID, ok := dst.SelectedOrg(c.Value); ok {
				selected = orgID
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"org_id": selected})
}

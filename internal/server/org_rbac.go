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
		writeError(w, http.StatusBadRequest, err.Error())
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
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": member, "removed": true})
}

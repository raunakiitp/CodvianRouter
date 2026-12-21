// Lane G36: operator session list with per-session revoke.
//
// The dashboard is one shared browser session per signed-in operator —
// but an operator can sign in from several browsers, and until now the
// only way to end one of those sessions was to disable the whole
// account or change the password (both end every session at once).
// This file adds the missing per-session surface:
//
//	GET  /dashboard/operator-sessions            — every active session
//	POST /dashboard/operator-sessions/{jti}/revoke — end exactly one
//
// The list carries the operator name, role, issued time, last-seen
// time, peer and the session's token id (jti) — never the token value
// itself: a jti revokes, a cookie value impersonates. Revocation marks
// the token's jti as revoked (persisted with the rest of the
// revocation record, so a restart does not resurrect the session);
// the revoked session's next request fails auth because
// parseDashboardJWT rejects revoked jtis, while the operator's other
// sessions keep working.
//
// Authorization mirrors the A11 operator rules: the revoke is
// owner/admin only — an admin-scoped gateway key, or a caller whose
// resolved operator identity (dashboard session name, else gateway key
// id) holds the owner or admin role. Every revoke is audited like the
// other operator-account mutations.
package server

import (
	"net/http"
	"sort"
	"time"

	"github.com/raunakiitp/codvian-router/internal/oauth"
)

// dashSessionRecord is one live dashboard session on the operator
// session list. FullTok (the cookie value) exists only so a revoke can
// clear the in-memory token binding; it is never serialized or
// returned.
type dashSessionRecord struct {
	JTI      string
	FullTok  string
	Operator string // "" = shared-password session (TOTP step 2)
	IssuedAt time.Time
	LastSeen time.Time
	Peer     string
}

// TouchSession records liveness for one dashboard session: it opens
// the record on first sight (a token minted before a restart carries
// its issued time in the claims, so the record recovers exactly) and
// refreshes last-seen/peer on every authenticated request. Expired and
// revoked neighbours are pruned on sight so the list never grows
// without bound.
func (st *dashAuthStore) TouchSession(claims *oauth.DashboardClaims, operator, peer string, now time.Time) {
	if claims == nil || claims.ID == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	rec, ok := st.sessions[claims.ID]
	if !ok {
		rec = &dashSessionRecord{
			JTI:      claims.ID,
			Operator: operator,
			IssuedAt: time.Unix(claims.IssuedAt, 0),
			LastSeen: time.Unix(claims.IssuedAt, 0),
		}
		st.sessions[claims.ID] = rec
	}
	rec.Operator = operator
	rec.LastSeen = now
	rec.Peer = peer
	st.pruneSessionsLocked(now)
}

// pruneSessionsLocked drops session records whose token can no longer
// authenticate: revoked jtis and tokens past oauth.DashboardTokenTTL.
// The caller holds st.mu.
func (st *dashAuthStore) pruneSessionsLocked(now time.Time) {
	for jti, rec := range st.sessions {
		if _, dead := st.revoked[jti]; dead {
			delete(st.sessions, jti)
			continue
		}
		if now.After(rec.IssuedAt.Add(oauth.DashboardTokenTTL)) {
			delete(st.sessions, jti)
		}
	}
}

// ListActiveSessions returns every currently active dashboard session:
// minted by this store, not revoked, not expired. The returned records
// are copies, sorted by operator name then issued time; the caller may
// mutate them freely.
func (st *dashAuthStore) ListActiveSessions(now time.Time) []dashSessionRecord {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneSessionsLocked(now)
	out := make([]dashSessionRecord, 0, len(st.sessions))
	for _, rec := range st.sessions {
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Operator != out[j].Operator {
			return out[i].Operator < out[j].Operator
		}
		return out[i].IssuedAt.Before(out[j].IssuedAt)
	})
	return out
}

// RevokeSessionByJTI revokes exactly one dashboard session by token
// id. It returns (false, nil) when no live session carries jti (the handler
// answers 404), (true, nil) on success, and (false, error) when the
// revocation cannot be persisted — in that case the session stays live
// and a restart cannot resurrect a revocation that never persisted.
// The revocation is persisted BEFORE it is reported as done: the jti is
// recorded in the revoked set, saveJWTStateLocked is called, and only
// on success are the in-memory session and token indices updated. On
// save failure the in-memory revocation is rolled back and the error
// is returned to the caller.
func (st *dashAuthStore) RevokeSessionByJTI(jti string, now time.Time) (bool, error) {
	if jti == "" {
		return false, nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	rec, ok := st.sessions[jti]
	if !ok {
		return false, nil // 404: no live session with this jti
	}
	// Persist first: record the revocation and attempt to save.
	// If the save fails, roll back the in-memory revocation and
	// return the error so the caller knows nothing changed.
	st.revoked[jti] = now
	if err := st.saveJWTStateLocked(); err != nil {
		delete(st.revoked, jti)
		return false, err
	}
	// Save succeeded — now commit the in-memory cleanup.
	delete(st.sessions, jti)
	delete(st.tokens, rec.FullTok)
	delete(st.orgSelections, rec.FullTok)
	return true, nil
}

// handleOperatorSessionsList serves GET /dashboard/operator-sessions:
// every active operator session — operator name, role, issued time,
// last-seen time, peer and the session's token id (jti). The token
// value itself is never in the response. Roles resolve live from the
// operator store; a session bound to no operator account (the shared
// password path) answers an empty operator and role rather than an
// invented one. A role for an operator the store no longer knows is
// honestly empty too.
func (s *Server) handleOperatorSessionsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.dashboardAuth()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+errSafe(err))
		return
	}
	now := time.Now()
	recs := st.ListActiveSessions(now)
	roles := map[string]string{}
	if ost, oerr := s.ensureOperatorStore(); oerr != nil {
		s.logger.Printf("operator sessions: operator store unavailable, roles unresolved: %v", oerr)
	} else if ost != nil {
		for _, o := range ost.List() {
			roles[o.Name] = o.Role
		}
	}
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		out = append(out, map[string]any{
			"operator":  rec.Operator,
			"role":      roles[rec.Operator],
			"issued_at": rec.IssuedAt.UTC().Format(time.RFC3339),
			"last_seen": rec.LastSeen.UTC().Format(time.RFC3339),
			"peer":      rec.Peer,
			"jti":       rec.JTI,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out, "count": len(out)})
}

// handleOperatorSessionRevoke serves POST
// /dashboard/operator-sessions/{jti}/revoke: ends exactly one session,
// immediately. Owner/admin only (operatorSessionRevokeAllowed); an
// unknown or already-ended jti answers 404 — it revokes nothing.
func (s *Server) handleOperatorSessionRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	jti := r.PathValue("jti")
	if jti == "" {
		writeError(w, http.StatusBadRequest, "session token id required")
		return
	}
	st, err := s.dashboardAuth()
	if err != nil || st == nil {
		writeServerError(w, http.StatusServiceUnavailable, "dashboard auth unavailable: "+errSafe(err))
		return
	}
	ost, oerr := s.ensureOperatorStore()
	if oerr != nil || ost == nil {
		writeServerError(w, http.StatusServiceUnavailable, "operator store unavailable: "+errSafe(oerr))
		return
	}
	if !s.operatorSessionRevokeAllowed(r, ost) {
		writeError(w, http.StatusForbidden, "operator sessions: only an owner or admin may revoke sessions")
		return
	}
	revoked, err := st.RevokeSessionByJTI(jti, time.Now())
	if err != nil {
		s.logger.Printf("operator sessions: revoke of jti %q failed: %v", jti, err)
		writeServerError(w, http.StatusInternalServerError, "session revocation failed to persist: "+errSafe(err))
		return
	}
	if !revoked {
		writeError(w, http.StatusNotFound, "no active operator session with that token id")
		return
	}
	s.auditOperator(r, "operator.session.revoke", jti, "")
	writeJSON(w, http.StatusOK, map[string]any{"jti": jti, "revoked": true})
}

// operatorSessionRevokeAllowed resolves the caller's identity the same
// way the A11 operator rules do and allows the revoke only for an
// admin-scoped gateway key or a caller whose operator identity (the
// dashboard session's operator name, else the gateway key id matched
// against an operator account) holds the owner or admin role.
func (s *Server) operatorSessionRevokeAllowed(r *http.Request, ost *OperatorStore) bool {
	if s.adminScopeOK(r) {
		return true
	}
	name := s.dashOperatorName(r)
	if name == "" {
		name = s.callerKeyID(r)
	}
	if name == "" {
		return false
	}
	o, ok := ost.Get(name)
	return ok && (o.Role == "owner" || o.Role == "admin")
}

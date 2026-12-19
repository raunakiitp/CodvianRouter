// Session-limit reset-credit operator surface (G11 claim half).
//
// The tracker (internal/oauth) records subscription session limits
// and, off the limit-record path, attempts a reset-credit claim:
// profile organization UUID + credit listing, memoised, with a
// 15-minute backoff after an attempt that cannot complete. This file
// is the operator surface over that state:
//
//   - GET  /api/session-limits/reset-credits?provider=&key=
//     the credential's listing: exclusion, backoff, organization
//     UUID and credits, read live from the tracker.
//   - POST /api/session-limits/reset-credits/refresh
//     run one claim attempt now and answer with the fresh listing.
//   - POST /api/session-limits/reset-credits/claim
//     run one claim attempt and answer whether a credit is claimable
//     for the limited credential, with the organization the spend
//     would address. The router does not spend the credit itself:
//     the upstream redeem call's request body shape is not
//     reproducibly public and spending is irreversible, so the
//     answer names the first-party spend surface (claude.ai
//     Settings > Usage) instead of guessing a body.
//
// All three routes are management-auth (admin scope): the payload
// carries the account's organization UUID and credit state. With no
// tracker wired every route answers 503 — an unwired surface is
// absent, never a zero-filled fake listing.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/oauth"
	"github.com/raunakiitp/codvian-router/internal/oauth/providers"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// WithSessionLimitTracker wires the production session-limit tracker
// into the operator reset-credit surface. The same instance the
// engine records into and filters with must be passed, so the
// listing shows the live exclusion state. Nil leaves the surface
// answering 503.
func WithSessionLimitTracker(t *oauth.SessionLimitTracker) Option {
	return func(s *Server) { s.sessionLimits = t }
}

// InstallSessionLimitClaimFetcher installs the production
// reset-credit claim fetcher on the tracker: the credential lookup
// resolves (provider, key) through the provider registry to its
// catalog OAuth handler, serves the access token through
// OAuthProviderAccessToken (real store, expiry-aware refresh), and
// reads the account endpoints through the SSRF-guarded egress
// client. Only the Claude handler applies; every other credential
// reports not-applicable and earns no backoff.
func InstallSessionLimitClaimFetcher(tracker *oauth.SessionLimitTracker, reg *provider.Registry, srv *Server) {
	if tracker == nil || srv == nil {
		return
	}
	lookup := func(providerID, key string) (string, string, bool, error) {
		if reg == nil {
			return "", "", false, nil
		}
		p, ok := reg.Get(providerID)
		if !ok || p.CatalogID == "" {
			return "", "", false, nil
		}
		h, err := providers.Get(p.CatalogID)
		if err != nil {
			return "", "", false, nil
		}
		info := h.Info()
		if info.ID != "claude" {
			return "", "", false, nil
		}
		token, err := srv.OAuthProviderAccessToken(p.CatalogID)
		if err != nil {
			return "", "", true, fmt.Errorf("oauth: resolve Claude access token for claim attempt: %w", err)
		}
		return info.BaseURL, token, true, nil
	}
	tracker.SetClaimFetcher(oauth.NewClaudeResetCreditFetcher(lookup, srv.oauthStoreFor().oauthTokenClient()))
}

// sessionLimitCreditView is one reset credit in the listing payload,
// with its spendability at read time computed by the tracker.
type sessionLimitCreditView struct {
	Program     string     `json:"program"`
	Eligible    bool       `json:"eligible"`
	ResetsLeft  int        `json:"resets_left"`
	ResetsTotal int        `json:"resets_total"`
	StartsAt    *time.Time `json:"starts_at,omitempty"`
	EndsAt      *time.Time `json:"ends_at,omitempty"`
	Paused      bool       `json:"paused"`
	Available   bool       `json:"available"`
}

// sessionLimitListing is the GET/refresh/claim payload: the
// credential's live session-limit state. Times are RFC3339 UTC and
// omitted when the state does not exist (never zero-filled).
type sessionLimitListing struct {
	Provider        string                   `json:"provider"`
	Key             string                   `json:"key"`
	ExcludedUntil   *time.Time               `json:"excluded_until,omitempty"`
	CooldownUntil   *time.Time               `json:"cooldown_until,omitempty"`
	BackoffUntil    *time.Time               `json:"backoff_until,omitempty"`
	OrgUUID         string                   `json:"org_uuid,omitempty"`
	Credits         []sessionLimitCreditView `json:"credits"`
	AvailableResets int                      `json:"available_resets"`
	Claimable       bool                     `json:"claimable"`
	// Claim fields, present on the claim answer when a credit is
	// claimable: the programme to spend and where the spend happens.
	Program string `json:"program,omitempty"`
	Redeem  string `json:"redeem,omitempty"`
	Note    string `json:"note,omitempty"`
}

func listingFromStatus(st oauth.SessionLimitStatus, now time.Time) sessionLimitListing {
	out := sessionLimitListing{
		Provider:        st.Provider,
		Key:             st.Key,
		OrgUUID:         st.OrgUUID,
		Credits:         make([]sessionLimitCreditView, 0, len(st.Credits)),
		AvailableResets: st.AvailableResets,
		Claimable:       st.Claimable,
	}
	if st.Excluded {
		reset := st.ResetAt.UTC()
		out.ExcludedUntil = &reset
	}
	if !st.CooldownUntil.IsZero() {
		until := st.CooldownUntil.UTC()
		out.CooldownUntil = &until
	}
	if !st.BackoffUntil.IsZero() {
		until := st.BackoffUntil.UTC()
		out.BackoffUntil = &until
	}
	for _, c := range st.Credits {
		view := sessionLimitCreditView{
			Program:     c.Program,
			Eligible:    c.Eligible,
			ResetsLeft:  c.ResetsLeft,
			ResetsTotal: c.ResetsTotal,
			Paused:      c.Paused,
			Available:   c.Available(now),
		}
		if !c.StartsAt.IsZero() {
			starts := c.StartsAt.UTC()
			view.StartsAt = &starts
		}
		if !c.EndsAt.IsZero() {
			ends := c.EndsAt.UTC()
			view.EndsAt = &ends
		}
		out.Credits = append(out.Credits, view)
	}
	return out
}

// sessionLimitTrackerOr503 returns the wired tracker, answering 503
// when the surface is not wired.
func (s *Server) sessionLimitTrackerOr503(w http.ResponseWriter) *oauth.SessionLimitTracker {
	if s.sessionLimits == nil {
		writeServerError(w, http.StatusServiceUnavailable, "session-limit tracker is not wired")
		return nil
	}
	return s.sessionLimits
}

// handleSessionLimitResetCredits serves
// GET /api/session-limits/reset-credits?provider=&key=.
func (s *Server) handleSessionLimitResetCredits(w http.ResponseWriter, r *http.Request) {
	tracker := s.sessionLimitTrackerOr503(w)
	if tracker == nil {
		return
	}
	providerID := strings.TrimSpace(r.URL.Query().Get("provider"))
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if providerID == "" || key == "" {
		writeError(w, http.StatusBadRequest, "provider and key query parameters are required")
		return
	}
	now := time.Now()
	writeJSON(w, http.StatusOK, listingFromStatus(tracker.Status(providerID, key, now), now))
}

// sessionLimitAttemptRequest is the refresh/claim JSON body.
type sessionLimitAttemptRequest struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
}

func decodeSessionLimitAttempt(w http.ResponseWriter, r *http.Request) (sessionLimitAttemptRequest, bool) {
	var in sessionLimitAttemptRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminJSONBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return in, false
	}
	in.Provider = strings.TrimSpace(in.Provider)
	in.Key = strings.TrimSpace(in.Key)
	if in.Provider == "" || in.Key == "" {
		writeError(w, http.StatusBadRequest, "provider and key are required")
		return in, false
	}
	return in, true
}

// runSessionLimitAttempt runs one claim attempt and answers with the
// listing, mapping the attempt's outcome to an honest status:
// not-applicable 422, backoff 429, upstream failure 502 (the listing
// still answers, carrying the backoff the failure recorded).
func (s *Server) runSessionLimitAttempt(w http.ResponseWriter, r *http.Request, claim bool) {
	tracker := s.sessionLimitTrackerOr503(w)
	if tracker == nil {
		return
	}
	in, ok := decodeSessionLimitAttempt(w, r)
	if !ok {
		return
	}
	attempt, err := tracker.AttemptSessionLimitReset(r.Context(), in.Provider, in.Key)
	now := time.Now()
	listing := listingFromStatus(tracker.Status(in.Provider, in.Key, now), now)
	switch {
	case err == nil:
		if claim && attempt.Claimable {
			listing.Program = attempt.Program
			listing.Redeem = fmt.Sprintf("POST https://api.anthropic.com/api/organizations/%s/reset_rate_limits", attempt.OrgUUID)
			listing.Note = "a reset credit is claimable for this limited credential; the router does not spend it automatically (the upstream redeem body shape is not reproducibly public and spending is irreversible) — spend it at claude.ai Settings > Usage"
		}
		writeJSON(w, http.StatusOK, listing)
	case errors.Is(err, oauth.ErrNoSessionLimitClaimCredential):
		writeError(w, http.StatusUnprocessableEntity, "the reset-credit claim half does not apply to this credential (not a Claude OAuth credential)")
	case errors.Is(err, oauth.ErrSessionLimitClaimBackoff):
		listing.Note = "the last claim attempt could not complete; the next attempt may run after backoff_until"
		writeJSON(w, http.StatusTooManyRequests, listing)
	default:
		listing.Note = "the claim attempt could not complete: " + errSafe(err)
		writeJSON(w, http.StatusBadGateway, listing)
	}
}

// handleSessionLimitResetCreditRefresh serves
// POST /api/session-limits/reset-credits/refresh.
func (s *Server) handleSessionLimitResetCreditRefresh(w http.ResponseWriter, r *http.Request) {
	s.runSessionLimitAttempt(w, r, false)
}

// handleSessionLimitResetCreditClaim serves
// POST /api/session-limits/reset-credits/claim.
func (s *Server) handleSessionLimitResetCreditClaim(w http.ResponseWriter, r *http.Request) {
	s.runSessionLimitAttempt(w, r, true)
}

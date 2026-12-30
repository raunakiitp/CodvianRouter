package server

// Operator reset-credit surface tests (G11 claim half): the listing,
// refresh and claim handlers over the real tracker, behind the real
// guard table with an admin-scoped key.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/oauth"
)

func newSessionLimitAPIServer(t *testing.T, tracker *oauth.SessionLimitTracker) (*Server, string) {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir()}
	admin, adminRaw, err := config.IssueKey("b6-sessionlimit-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("IssueKey admin: %v", err)
	}
	if err := cfg.AddGatewayKey(admin); err != nil {
		t.Fatalf("AddGatewayKey admin: %v", err)
	}
	opts := []Option{WithConfig(cfg)}
	if tracker != nil {
		opts = append(opts, WithSessionLimitTracker(tracker))
	}
	return newTestServer(t, &fakeEngine{}, opts...), adminRaw
}

func decodeListing(t *testing.T, body []byte) sessionLimitListing {
	t.Helper()
	var listing sessionLimitListing
	if err := json.Unmarshal(body, &listing); err != nil {
		t.Fatalf("decode listing: %v (body %q)", err, string(body))
	}
	return listing
}

func TestSessionLimitResetCreditsListing(t *testing.T) {
	tracker := oauth.NewSessionLimitTracker()
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	tracker.RecordLimit("claude", "key-1", reset)
	tracker.MemoOrgUUID("claude", "key-1", "org-uuid-42")
	tracker.RecordResetCredits("claude", "key-1", []oauth.ResetCredit{
		{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, ResetsTotal: 1},
		{Program: "cedar_ember", Eligible: true, ResetsLeft: 0, ResetsTotal: 2, Paused: true},
	})
	srv, adminKey := newSessionLimitAPIServer(t, tracker)

	rec := doReq(t, srv, http.MethodGet, "/api/session-limits/reset-credits?provider=claude&key=key-1", "", adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("listing status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	listing := decodeListing(t, rec.Body.Bytes())
	if listing.OrgUUID != "org-uuid-42" {
		t.Fatalf("org_uuid = %q, want the memoised profile organization UUID", listing.OrgUUID)
	}
	if listing.ExcludedUntil == nil || !listing.ExcludedUntil.Equal(reset) {
		t.Fatalf("excluded_until = %v, want %s", listing.ExcludedUntil, reset)
	}
	if len(listing.Credits) != 2 {
		t.Fatalf("credits = %+v, want both recorded grants", listing.Credits)
	}
	if !listing.Credits[0].Available || listing.Credits[1].Available {
		t.Fatalf("credit availability = %+v, want first available, paused second not", listing.Credits)
	}
	if listing.AvailableResets != 1 || !listing.Claimable {
		t.Fatalf("listing = %+v, want 1 available reset, claimable while limited", listing)
	}

	// Missing identity parameters are a 400, never an invented listing.
	if rec := doReq(t, srv, http.MethodGet, "/api/session-limits/reset-credits?provider=claude", "", adminKey); rec.Code != http.StatusBadRequest {
		t.Fatalf("listing without key status = %d, want 400", rec.Code)
	}
	// The surface is management-auth: no key, no listing.
	if rec := doReq(t, srv, http.MethodGet, "/api/session-limits/reset-credits?provider=claude&key=key-1", "", ""); rec.Code == http.StatusOK {
		t.Fatalf("unauthenticated listing status = %d, want refusal", rec.Code)
	}
}

// With no tracker wired the surface is absent (503), never a
// zero-filled fake listing.
func TestSessionLimitResetCreditsUnwiredIs503(t *testing.T) {
	srv, adminKey := newSessionLimitAPIServer(t, nil)
	rec := doReq(t, srv, http.MethodGet, "/api/session-limits/reset-credits?provider=claude&key=key-1", "", adminKey)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired listing status = %d, want 503 (body %q)", rec.Code, rec.Body.String())
	}
}

func TestSessionLimitResetCreditRefreshAndClaim(t *testing.T) {
	tracker := oauth.NewSessionLimitTracker()
	tracker.RecordLimit("claude", "key-1", time.Now().Add(time.Hour))
	tracker.SetClaimFetcher(func(ctx context.Context, provider, key string) (string, []oauth.ResetCredit, error) {
		return "org-uuid-42", []oauth.ResetCredit{
			{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, ResetsTotal: 1},
		}, nil
	})
	srv, adminKey := newSessionLimitAPIServer(t, tracker)
	body := `{"provider":"claude","key":"key-1"}`

	rec := doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/refresh", body, adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	listing := decodeListing(t, rec.Body.Bytes())
	if listing.OrgUUID != "org-uuid-42" || len(listing.Credits) != 1 || !listing.Claimable {
		t.Fatalf("refresh listing = %+v, want org UUID + claimable credit", listing)
	}

	rec = doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/claim", body, adminKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	listing = decodeListing(t, rec.Body.Bytes())
	if !listing.Claimable || listing.Program != "cedar_ember" {
		t.Fatalf("claim listing = %+v, want claimable cedar_ember", listing)
	}
	wantRedeem := "POST https://api.anthropic.com/api/organizations/org-uuid-42/reset_rate_limits"
	if listing.Redeem != wantRedeem {
		t.Fatalf("redeem = %q, want %q", listing.Redeem, wantRedeem)
	}
	if listing.Note == "" {
		t.Fatal("claim answer carries no note explaining the spend stays a first-party operator action")
	}
}

// A failed attempt answers 502 with the backoff it recorded; the
// next attempt inside the window answers 429 without a new read.
func TestSessionLimitResetCreditClaimBackoff(t *testing.T) {
	tracker := oauth.NewSessionLimitTracker()
	calls := 0
	tracker.SetClaimFetcher(func(ctx context.Context, provider, key string) (string, []oauth.ResetCredit, error) {
		calls++
		return "", nil, errors.New("account endpoint returned HTTP 500")
	})
	srv, adminKey := newSessionLimitAPIServer(t, tracker)
	body := `{"provider":"claude","key":"key-1"}`

	rec := doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/claim", body, adminKey)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failed claim status = %d, want 502 (body %q)", rec.Code, rec.Body.String())
	}
	listing := decodeListing(t, rec.Body.Bytes())
	if listing.BackoffUntil == nil {
		t.Fatalf("failed claim listing = %+v, want backoff_until recorded", listing)
	}

	rec = doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/claim", body, adminKey)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("backed-off claim status = %d, want 429 (body %q)", rec.Code, rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("fetcher called %d times, want 1 (backoff gates the retry)", calls)
	}
}

// A credential the claim half does not apply to answers 422.
func TestSessionLimitResetCreditClaimNotApplicable(t *testing.T) {
	tracker := oauth.NewSessionLimitTracker()
	tracker.SetClaimFetcher(func(ctx context.Context, provider, key string) (string, []oauth.ResetCredit, error) {
		return "", nil, oauth.ErrNoSessionLimitClaimCredential
	})
	srv, adminKey := newSessionLimitAPIServer(t, tracker)

	rec := doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/claim",
		`{"provider":"openai","key":"key-1"}`, adminKey)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("not-applicable claim status = %d, want 422 (body %q)", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/claim", `{"provider":"openai"}`, adminKey); rec.Code != http.StatusBadRequest {
		t.Fatalf("claim without key status = %d, want 400", rec.Code)
	}
}

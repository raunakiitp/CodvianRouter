package server

// G11 claim half, end to end through the running server: a stub
// Anthropic-wire upstream answers a plan-limit 429, the engine
// records the reset, and the claim attempt triggered off that record
// reads the profile organization UUID + reset-credit listing from a
// stub account server. The operator listing then shows the claimable
// credit, and the claim endpoint answers with its redeem
// coordinates — while the limited credential is still never dialled
// a second time.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/oauth"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

func TestServerSessionLimitClaimEndToEnd(t *testing.T) {
	reset := time.Now().Add(30 * time.Minute).Truncate(time.Second)
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("anthropic-ratelimit-unified-status", "rejected")
		w.Header().Set("anthropic-ratelimit-unified-reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"session limit reached"}}`))
	}))
	defer upstream.Close()

	accountReads := 0
	account := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accountReads++
		switch r.URL.Path {
		case "/api/oauth/profile":
			_, _ = w.Write([]byte(`{"organization":{"uuid":"org-uuid-e2e"}}`))
		case "/api/oauth/usage":
			if r.URL.Query().Get("cedar_ember") != "1" {
				t.Errorf("usage read without cedar_ember=1: %s", r.URL.String())
			}
			_, _ = w.Write([]byte(`{"cedar_ember":{"eligible":true,"grants":[{"resets_left":1,"resets_total":1,"paused":false}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer account.Close()

	client, err := provider.NewClient(upstream.URL, "k",
		provider.WithWireFormat(provider.WireFormatAnthropic),
		provider.WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("provider client: %v", err)
	}
	cfg := router.Config{
		MaxAttempts: 1, HedgeDelay: -1,
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "p", Model: model, KeyID: "k1"}}
		},
	}
	eng := router.NewEngine(map[string]provider.Client{router.ClientKey("p", "k1"): client}, nil, cfg)
	tracker := oauth.NewSessionLimitTracker()
	tracker.SetClaimFetcher(oauth.NewClaudeResetCreditFetcher(
		func(providerID, key string) (string, string, bool, error) {
			return account.URL, "e2e-token", true, nil
		}, account.Client()))
	eng.SetSessionLimits(tracker)

	adminCfg := &config.Config{DataDir: t.TempDir()}
	admin, adminRaw, err := config.IssueKey("b6-e2e-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("IssueKey admin: %v", err)
	}
	if err := adminCfg.AddGatewayKey(admin); err != nil {
		t.Fatalf("AddGatewayKey admin: %v", err)
	}
	chatKey, chatRaw, err := config.IssueKey("b6-e2e-chat", []string{"chat", "models"}, 0)
	if err != nil {
		t.Fatalf("IssueKey chat: %v", err)
	}
	if err := adminCfg.AddGatewayKey(chatKey); err != nil {
		t.Fatalf("AddGatewayKey chat: %v", err)
	}
	srv := newTestServer(t, eng, WithConfig(adminCfg), WithSessionLimitTracker(tracker))

	body := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	if rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, chatRaw); rec.Code == http.StatusOK {
		t.Fatalf("the stub upstream refused the request, yet the server answered 200: %s", rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("the stub upstream was dialled %d time(s), want exactly 1", calls)
	}

	// The claim attempt triggered off the limit record reads the
	// account endpoints; poll the operator listing until it lands.
	deadline := time.Now().Add(10 * time.Second)
	var listing sessionLimitListing
	for {
		rec := doReq(t, srv, http.MethodGet, "/api/session-limits/reset-credits?provider=p&key=k1", "", adminRaw)
		if rec.Code != http.StatusOK {
			t.Fatalf("listing status = %d (body %q)", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &listing); err != nil {
			t.Fatalf("decode listing: %v", err)
		}
		if listing.OrgUUID == "org-uuid-e2e" && len(listing.Credits) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("claim attempt never landed in the listing: %+v (account reads %d)", listing, accountReads)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !listing.Claimable || listing.AvailableResets != 1 {
		t.Fatalf("listing = %+v, want the credit claimable while limited", listing)
	}
	if listing.ExcludedUntil == nil || !listing.ExcludedUntil.Equal(reset) {
		t.Fatalf("excluded_until = %v, want the upstream-named %s", listing.ExcludedUntil, reset)
	}
	if accountReads != 2 {
		t.Fatalf("account endpoint reads = %d, want profile + usage (2)", accountReads)
	}

	// The claim endpoint answers with the redeem coordinates for the
	// memoised organization.
	rec := doReq(t, srv, http.MethodPost, "/api/session-limits/reset-credits/claim",
		`{"provider":"p","key":"k1"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim status = %d (body %q)", rec.Code, rec.Body.String())
	}
	var claim sessionLimitListing
	if err := json.Unmarshal(rec.Body.Bytes(), &claim); err != nil {
		t.Fatalf("decode claim: %v", err)
	}
	if !claim.Claimable || !strings.Contains(claim.Redeem, "/api/organizations/org-uuid-e2e/reset_rate_limits") {
		t.Fatalf("claim = %+v, want claimable with the org redeem coordinates", claim)
	}

	// The exclusion still holds: a second chat request never dials
	// the limited credential again.
	if rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, chatRaw); rec.Code == http.StatusOK {
		t.Fatalf("a session-limited credential served a request: %s", rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("the session-limited credential was dialled again (%d calls)", calls)
	}
}

package oauth

// Fetcher tests for the reset-credit claim reads: the profile
// organization UUID and the cedar_ember listing, parsed fail-closed
// against a stub account server.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func claimAccountServer(t *testing.T, profileBody, usageBody string, profileStatus, usageStatus int) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q, want the lookup token", got)
		}
		if got := r.Header.Get("anthropic-beta"); got != "oauth-2025-04-20" {
			t.Errorf("anthropic-beta = %q, want oauth-2025-04-20", got)
		}
		switch r.URL.Path {
		case "/api/oauth/profile":
			w.WriteHeader(profileStatus)
			_, _ = w.Write([]byte(profileBody))
		case "/api/oauth/usage":
			w.WriteHeader(usageStatus)
			_, _ = w.Write([]byte(usageBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &paths
}

func claimLookup(base string) ClaudeCredentialLookup {
	return func(provider, key string) (string, string, bool, error) {
		return base, "test-token", true, nil
	}
}

const claimProfileBody = `{"account":{"uuid":"acct-1"},"organization":{"uuid":"org-uuid-42","name":"Personal"}}`

func TestClaudeResetCreditFetcherReadsProfileAndListing(t *testing.T) {
	usage := `{"five_hour":{"utilization":100},"cedar_ember":{"eligible":true,"grants":[` +
		`{"resets_left":1,"resets_total":1,"starts_at":"2026-12-18T00:00:00Z","ends_at":"2026-12-25T00:00:00Z","paused":false},` +
		`{"resets_left":0,"resets_total":2,"starts_at":"2026-12-01T00:00:00Z","ends_at":null,"paused":true}]}}`
	srv, paths := claimAccountServer(t, claimProfileBody, usage, 200, 200)

	fetcher := NewClaudeResetCreditFetcher(claimLookup(srv.URL), srv.Client())
	orgUUID, credits, err := fetcher(context.Background(), "claude", "key-1")
	if err != nil {
		t.Fatalf("fetcher: %v", err)
	}
	if orgUUID != "org-uuid-42" {
		t.Fatalf("org UUID = %q, want the profile organization.uuid", orgUUID)
	}
	if len(credits) != 2 {
		t.Fatalf("credits = %+v, want both reported grants", credits)
	}
	if credits[0].Program != "cedar_ember" || !credits[0].Eligible || credits[0].ResetsLeft != 1 || credits[0].Paused {
		t.Fatalf("first credit = %+v, want the eligible unpaused grant", credits[0])
	}
	if !credits[1].Paused || !credits[1].EndsAt.IsZero() {
		t.Fatalf("second credit = %+v, want paused with no stated end", credits[1])
	}
	wantPaths := []string{"/api/oauth/profile?", "/api/oauth/usage?cedar_ember=1"}
	if len(*paths) != 2 || (*paths)[0] != wantPaths[0] || (*paths)[1] != wantPaths[1] {
		t.Fatalf("account reads = %v, want profile then usage?cedar_ember=1", *paths)
	}
}

// A usage reply with no cedar_ember block is an honest empty listing.
func TestClaudeResetCreditFetcherNoBlockIsEmptyListing(t *testing.T) {
	srv, _ := claimAccountServer(t, claimProfileBody, `{"five_hour":{"utilization":50},"cedar_ember":null}`, 200, 200)
	fetcher := NewClaudeResetCreditFetcher(claimLookup(srv.URL), srv.Client())
	orgUUID, credits, err := fetcher(context.Background(), "claude", "key-1")
	if err != nil {
		t.Fatalf("fetcher: %v", err)
	}
	if orgUUID != "org-uuid-42" || len(credits) != 0 {
		t.Fatalf("org=%q credits=%+v, want org read with an empty listing", orgUUID, credits)
	}
}

// A grant with unreadable fields is dropped; readable siblings stay.
func TestClaudeResetCreditFetcherDropsUnreadableGrants(t *testing.T) {
	usage := `{"cedar_ember":{"eligible":true,"grants":[` +
		`{"resets_left":"one","resets_total":1,"paused":false},` +
		`{"resets_total":1,"paused":false},` +
		`{"resets_left":1,"resets_total":1,"paused":false,"starts_at":"not-a-time"},` +
		`{"resets_left":2,"resets_total":2,"paused":false}]}}`
	srv, _ := claimAccountServer(t, claimProfileBody, usage, 200, 200)
	fetcher := NewClaudeResetCreditFetcher(claimLookup(srv.URL), srv.Client())
	_, credits, err := fetcher(context.Background(), "claude", "key-1")
	if err != nil {
		t.Fatalf("fetcher: %v", err)
	}
	if len(credits) != 1 || credits[0].ResetsLeft != 2 {
		t.Fatalf("credits = %+v, want only the one readable grant", credits)
	}
}

// Fail-closed reads: a profile with no organization UUID, a non-200
// account reply, and a malformed usage body are errors — and the
// error never carries the token.
func TestClaudeResetCreditFetcherFailsClosed(t *testing.T) {
	cases := []struct {
		name          string
		profileBody   string
		usageBody     string
		profileStatus int
		usageStatus   int
	}{
		{"profile without org UUID", `{"organization":{}}`, `{}`, 200, 200},
		{"profile non-200", `{"error":"nope"}`, `{}`, 403, 200},
		{"usage non-200", claimProfileBody, `{"error":"slow down"}`, 200, 429},
		{"usage malformed", claimProfileBody, `{"cedar_ember":`, 200, 200},
	}
	for _, tc := range cases {
		srv, _ := claimAccountServer(t, tc.profileBody, tc.usageBody, tc.profileStatus, tc.usageStatus)
		fetcher := NewClaudeResetCreditFetcher(claimLookup(srv.URL), srv.Client())
		_, _, err := fetcher(context.Background(), "claude", "key-1")
		if err == nil {
			t.Errorf("%s: fetcher succeeded, want a fail-closed error", tc.name)
			continue
		}
		if strings.Contains(err.Error(), "test-token") {
			t.Errorf("%s: error leaks the token: %v", tc.name, err)
		}
	}
}

// Lookup outcomes: not-applicable is the claim half's no-op answer; a
// token resolution failure is an incomplete attempt (backoff), not
// a silent skip.
func TestClaudeResetCreditFetcherLookupOutcomes(t *testing.T) {
	notApplicable := NewClaudeResetCreditFetcher(func(provider, key string) (string, string, bool, error) {
		return "", "", false, nil
	}, nil)
	if _, _, err := notApplicable(context.Background(), "openai", "k"); !errors.Is(err, ErrNoSessionLimitClaimCredential) {
		t.Fatalf("not-applicable error = %v, want ErrNoSessionLimitClaimCredential", err)
	}

	tokenErr := errors.New("oauth: no connection for \"claude\"")
	failing := NewClaudeResetCreditFetcher(func(provider, key string) (string, string, bool, error) {
		return "", "", true, tokenErr
	}, nil)
	if _, _, err := failing(context.Background(), "claude", "k"); !errors.Is(err, tokenErr) {
		t.Fatalf("token failure = %v, want the lookup error surfaced", err)
	}

	if _, _, err := NewClaudeResetCreditFetcher(nil, nil)(context.Background(), "claude", "k"); !errors.Is(err, ErrNoSessionLimitClaimCredential) {
		t.Fatalf("nil lookup error = %v, want ErrNoSessionLimitClaimCredential", err)
	}
}

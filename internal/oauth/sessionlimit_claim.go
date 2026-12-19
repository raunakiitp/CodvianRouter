// Reset-credit claim reads for Claude OAuth session limits.
//
// When a Claude OAuth credential hits its session limit, the
// upstream may be holding a free reset credit for the account. This
// file reads that listing — and the profile organization UUID the
// credit belongs to — from the account endpoints the subscription
// login can call:
//
//	GET {base}/api/oauth/profile          -> organization.uuid
//	GET {base}/api/oauth/usage?cedar_ember=1
//	                                       -> cedar_ember grants
//
// Both are undocumented upstream endpoints (the ones the first-party
// CLI's own usage surface calls); their shapes can change without
// notice, so every parse here fails closed: a non-200, an unreadable
// body, or a profile with no organization UUID is an error the
// tracker answers with its 15-minute backoff, never a guessed
// listing. A usage reply with no cedar_ember block is an honest empty
// listing, not an error, and a grant with unreadable fields is
// dropped rather than guessed at. Eligibility is server-controlled;
// no first-party CLI user-agent is impersonated to influence it.
//
// Sources for the endpoint shapes (observed 2026-12-19):
//   - https://github.com/ayyssh/howcooked/issues/26 (usage
//     cedar_ember opt-in flag and grant fields: resets_left,
//     resets_total, starts_at, ends_at, paused)
//   - https://github.zuike.workers.dev/steipete/CodexBar/blob/main/docs/claude.md
//     (profile + usage endpoints, grant readability rules)
//
// The reads are read-only. Spending a credit (POST
// /api/organizations/{orgUUID}/reset_rate_limits) is an irreversible
// upstream action whose request body shape is not reproducibly
// public, so nothing here spends one; the listing is memoised for an
// operator surface to show and an operator to act on.
package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ClaudeCredentialLookup resolves one (provider, key) credential to
// the base URL and OAuth access token the account endpoints are read
// with. applicable is false when the credential is not a Claude
// OAuth credential — the claim half then does not apply and no
// backoff is recorded. A non-nil err means the credential is a
// Claude OAuth credential whose token could not be resolved, which
// the tracker treats as an incomplete attempt.
type ClaudeCredentialLookup func(provider, key string) (baseURL, token string, applicable bool, err error)

// NewClaudeResetCreditFetcher builds the production claim fetcher:
// profile organization UUID first (a listing that cannot be
// addressed to an organization is not memoised), then the
// reset-credit listing. A nil lookup yields a fetcher that always
// reports not-applicable; a nil client uses http.DefaultClient (the
// production wiring passes the SSRF-guarded egress client).
func NewClaudeResetCreditFetcher(lookup ClaudeCredentialLookup, client *http.Client) SessionLimitClaimFetcher {
	return func(ctx context.Context, provider, key string) (string, []ResetCredit, error) {
		if lookup == nil {
			return "", nil, ErrNoSessionLimitClaimCredential
		}
		baseURL, token, applicable, err := lookup(provider, key)
		if err != nil {
			return "", nil, err
		}
		if !applicable || strings.TrimSpace(baseURL) == "" || token == "" {
			return "", nil, ErrNoSessionLimitClaimCredential
		}
		base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
		orgUUID, err := fetchProfileOrgUUID(ctx, client, base, token)
		if err != nil {
			return "", nil, err
		}
		credits, err := fetchResetCredits(ctx, client, base, token)
		if err != nil {
			return "", nil, err
		}
		return orgUUID, credits, nil
	}
}

// fetchProfileOrgUUID reads GET /api/oauth/profile and returns
// organization.uuid. A profile without one is an error: the
// organization is never guessed.
func fetchProfileOrgUUID(ctx context.Context, client *http.Client, base, token string) (string, error) {
	body, err := getAccountEndpoint(ctx, client, base+"/api/oauth/profile", token)
	if err != nil {
		return "", fmt.Errorf("oauth: read Claude profile: %w", err)
	}
	var profile struct {
		Organization struct {
			UUID string `json:"uuid"`
		} `json:"organization"`
	}
	if err := json.Unmarshal(body, &profile); err != nil {
		return "", fmt.Errorf("oauth: decode Claude profile: %w", err)
	}
	if strings.TrimSpace(profile.Organization.UUID) == "" {
		return "", fmt.Errorf("oauth: Claude profile carried no organization UUID")
	}
	return profile.Organization.UUID, nil
}

// maxResetCreditGrants bounds one listing: more grants than this is
// not a shape any observed listing produces, so the read fails
// closed instead of memoising an unbounded payload.
const maxResetCreditGrants = 200

// fetchResetCredits reads GET /api/oauth/usage?cedar_ember=1 and
// returns the cedar_ember grants as reset credits. No block (or a
// null block) is an empty listing; a grant with unreadable fields is
// dropped; a malformed block is an error.
func fetchResetCredits(ctx context.Context, client *http.Client, base, token string) ([]ResetCredit, error) {
	body, err := getAccountEndpoint(ctx, client, base+"/api/oauth/usage?cedar_ember=1", token)
	if err != nil {
		return nil, fmt.Errorf("oauth: read Claude usage: %w", err)
	}
	var usage struct {
		CedarEmber *struct {
			Eligible bool              `json:"eligible"`
			Grants   []json.RawMessage `json:"grants"`
		} `json:"cedar_ember"`
	}
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, fmt.Errorf("oauth: decode Claude usage: %w", err)
	}
	if usage.CedarEmber == nil {
		return nil, nil
	}
	if len(usage.CedarEmber.Grants) > maxResetCreditGrants {
		return nil, fmt.Errorf("oauth: Claude usage carried %d reset-credit grants, more than the %d a listing can hold", len(usage.CedarEmber.Grants), maxResetCreditGrants)
	}
	credits := make([]ResetCredit, 0, len(usage.CedarEmber.Grants))
	for _, raw := range usage.CedarEmber.Grants {
		credit, ok := parseResetCreditGrant(raw, usage.CedarEmber.Eligible)
		if !ok {
			// An unreadable grant is dropped, never guessed:
			// the listing keeps only grants whose every field
			// the upstream stated readably.
			continue
		}
		credits = append(credits, credit)
	}
	return credits, nil
}

// parseResetCreditGrant parses one grant object. Pointer fields
// distinguish "absent" from a stated zero: resets_left,
// resets_total and paused must be stated readably or the grant is
// dropped; starts_at / ends_at may be absent or null (no bound), but
// a stated value that does not parse drops the grant.
func parseResetCreditGrant(raw json.RawMessage, eligible bool) (ResetCredit, bool) {
	var grant struct {
		ResetsLeft  *int    `json:"resets_left"`
		ResetsTotal *int    `json:"resets_total"`
		StartsAt    *string `json:"starts_at"`
		EndsAt      *string `json:"ends_at"`
		Paused      *bool   `json:"paused"`
	}
	if err := json.Unmarshal(raw, &grant); err != nil {
		return ResetCredit{}, false
	}
	if grant.ResetsLeft == nil || grant.ResetsTotal == nil || grant.Paused == nil {
		return ResetCredit{}, false
	}
	credit := ResetCredit{
		Program:     "cedar_ember",
		Eligible:    eligible,
		ResetsLeft:  *grant.ResetsLeft,
		ResetsTotal: *grant.ResetsTotal,
		Paused:      *grant.Paused,
	}
	if grant.StartsAt != nil && *grant.StartsAt != "" {
		starts, err := time.Parse(time.RFC3339, *grant.StartsAt)
		if err != nil {
			return ResetCredit{}, false
		}
		credit.StartsAt = starts
	}
	if grant.EndsAt != nil && *grant.EndsAt != "" {
		ends, err := time.Parse(time.RFC3339, *grant.EndsAt)
		if err != nil {
			return ResetCredit{}, false
		}
		credit.EndsAt = ends
	}
	return credit, true
}

// getAccountEndpoint performs one authenticated GET against an
// account endpoint. A transport error or a non-200 status is an
// error naming only the status — the token and the response body
// never appear in it.
func getAccountEndpoint(ctx context.Context, client *http.Client, url, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("account endpoint returned HTTP %d", resp.StatusCode)
	}
	return body, nil
}

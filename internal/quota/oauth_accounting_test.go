package quota_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/oauth/providers"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// TestOAuthQuotaAccountsCoverEveryOAuthID is the accounting guard:
// every id in the OAuth registry is accounted for by name in the
// quota accounting table, every Fetched account has a shipped spec
// that builds a fetcher, and every ScopedOut account has NO spec
// (so no fetcher can be built for it) and states its reason.
//
// Bite: deleting one account (or flipping a scoped-out id to
// Fetched without landing its spec) fails this test.
func TestOAuthQuotaAccountsCoverEveryOAuthID(t *testing.T) {
	registryIDs := map[string]bool{}
	for _, info := range providers.All() {
		registryIDs[info.ID] = true
	}
	if len(registryIDs) != 31 {
		t.Fatalf("OAuth registry has %d ids, want 31 (22 handlers + 2 import-only + 7 unimplemented)", len(registryIDs))
	}

	accounts := quota.OAuthQuotaAccounts()
	seen := map[string]bool{}
	for _, a := range accounts {
		if seen[a.ID] {
			t.Errorf("account %q is listed twice", a.ID)
		}
		seen[a.ID] = true
		if strings.TrimSpace(a.Reason) == "" {
			t.Errorf("account %q states no reason", a.ID)
		}
		switch a.Status {
		case quota.OAuthQuotaFetched:
			if a.SpecID == "" {
				t.Errorf("account %q is Fetched but names no spec", a.ID)
			}
			if _, ok := quota.SpecFor(a.SpecID); !ok {
				t.Errorf("account %q is Fetched via spec %q, but that spec is not shipped", a.ID, a.SpecID)
			}
			if f := quota.NewFetcher(a.SpecID, "https://example.test/v1", "k", nil); f == nil {
				t.Errorf("account %q is Fetched but NewFetcher(%q) = nil", a.ID, a.SpecID)
			}
		case quota.OAuthQuotaScopedOut:
			if a.SpecID != "" {
				t.Errorf("account %q is ScopedOut but names spec %q", a.ID, a.SpecID)
			}
			if _, ok := quota.SpecFor(a.ID); ok {
				t.Errorf("account %q is ScopedOut but a spec is shipped for it: flip the account to Fetched in the same change", a.ID)
			}
			if f := quota.NewFetcher(a.ID, "https://example.test/v1", "k", nil); f != nil {
				t.Errorf("account %q is ScopedOut but NewFetcher built a fetcher for it", a.ID)
			}
		default:
			t.Errorf("account %q has unknown status %q", a.ID, a.Status)
		}
	}
	for id := range registryIDs {
		if !seen[id] {
			t.Errorf("OAuth id %q has no quota account: every OAuth id must be fetched or scoped out by name", id)
		}
	}
	// cursor-api is the one non-OAuth account (recorded because its
	// Origin route is the same credential-kind trap as cursor's).
	for id := range seen {
		if !registryIDs[id] && id != "cursor-api" {
			t.Errorf("account %q is neither an OAuth registry id nor cursor-api", id)
		}
	}
	if got := len(accounts); got != 32 {
		t.Errorf("accounting table has %d entries, want 32 (31 OAuth ids + cursor-api)", got)
	}
}

// TestCursorAPINoFetcherForStoredKey pins the credential-kind fix:
// Cursor's documented rate-limit route is an Origin route whose
// accepted credential kinds (Origin app JWT, installation access
// token, installation user token, Cursor user credential) do not
// include the dashboard API key stored for cursor-api or the agent
// OAuth token stored for cursor. No spec and no fetcher may exist
// for either id until an Origin credential kind is stored.
//
// Bite: re-adding a cursor-api (or cursor) spec fails this test.
func TestCursorAPINoFetcherForStoredKey(t *testing.T) {
	for _, id := range []string{"cursor-api", "cursor"} {
		if spec, ok := quota.SpecFor(id); ok {
			t.Errorf("SpecFor(%q) = %+v: a fetcher presenting the stored credential to the Origin route reads the wrong budget with the wrong credential kind", id, spec)
		}
		if f := quota.NewFetcher(id, "https://api.cursor.com", "stored-key", nil); f != nil {
			t.Errorf("NewFetcher(%q) built a fetcher for the stored credential kind", id)
		}
		if f := quota.NewFetcherAt(id, "https://api.cursor.com/v1/origin/rate_limit", "stored-key", nil); f != nil {
			t.Errorf("NewFetcherAt(%q) built a fetcher for the stored credential kind", id)
		}
		a, ok := quota.OAuthQuotaAccountFor(id)
		if !ok {
			t.Fatalf("no quota account for %q", id)
		}
		if a.Status != quota.OAuthQuotaScopedOut {
			t.Errorf("account %q status = %q, want scoped-out", id, a.Status)
		}
		if !strings.Contains(a.Reason, "Origin") {
			t.Errorf("account %q reason does not name the Origin credential kinds: %q", id, a.Reason)
		}
	}
}

// TestSpecDocURLCoveragePinned pins the DocURL coverage figure the
// README states: 16 of the 33 shipped specs carry the provider's
// own documentation URL, and the 17 that predate the field are
// exactly the pinned set below. A spec gaining or losing a DocURL
// must update this pin and the README sentence in the same change.
//
// Bite: removing one backfilled DocURL (or adding an unpinned one)
// fails this test.
func TestSpecDocURLCoveragePinned(t *testing.T) {
	specs := quota.Specs()
	if got := len(specs); got != 33 {
		t.Fatalf("Specs() has %d providers, want exactly 33", got)
	}
	var lacking []string
	withDoc := 0
	for id, spec := range specs {
		if spec.DocURL == "" {
			lacking = append(lacking, id)
			continue
		}
		withDoc++
		if !strings.HasPrefix(spec.DocURL, "https://") {
			t.Errorf("spec %q cites a non-https documentation URL %q", id, spec.DocURL)
		}
	}
	if withDoc != 16 {
		t.Errorf("%d specs carry a DocURL, want the pinned 16 (README states 16 of 33)", withDoc)
	}
	sort.Strings(lacking)
	wantLacking := []string{
		"bigmodel", "cohere", "glm", "kilocode", "kimi", "kimi-code-plan-global",
		"kimi-coding", "lyceum", "minimax", "minimax-cn", "ollama-cloud",
		"opencode-go", "pollinations", "requesty", "stepfun", "synthetic", "zai",
	}
	if strings.Join(lacking, ",") != strings.Join(wantLacking, ",") {
		t.Errorf("specs without a DocURL = %v, want the pinned set %v", lacking, wantLacking)
	}
	// The six backfilled citations are the providers' own
	// documentation pages for the exact endpoints read.
	backfilled := map[string]string{
		"openrouter":  "https://openrouter.ai/docs/api_reference/limits.md",
		"deepseek":    "https://api-docs.deepseek.com/api/get-user-balance/",
		"siliconflow": "https://docs.siliconflow.com/en/api-reference/userinfo/get-user-info",
		"chutes":      "https://chutes.ai/docs/api-reference/users/",
		"moonshot":    "https://platform.kimi.ai/docs/api/balance",
		"deepinfra":   "https://docs.deepinfra.com/api-reference/billing/get-checklist.md",
	}
	for id, want := range backfilled {
		spec, ok := quota.SpecFor(id)
		if !ok {
			t.Fatalf("SpecFor(%q) missing", id)
		}
		if spec.DocURL != want {
			t.Errorf("spec %q cites %q, want its provider's own documentation %q", id, spec.DocURL, want)
		}
	}
}

// TestNewFetcherInstanceKeysByInstanceID pins the CatalogID wiring
// contract at the quota layer: the spec is found by the catalog id
// while the fetcher reports (and is cached under) the instance id.
//
// Bite: looking the spec up by the instance id (the pre-fix wiring)
// returns nil here and fails this test.
func TestNewFetcherInstanceKeysByInstanceID(t *testing.T) {
	f := quota.NewFetcherInstance("my-kie", "kie", "https://api.kie.ai/openai/v1", "k", nil)
	if f == nil {
		t.Fatal("NewFetcherInstance(my-kie, kie) = nil: the spec must be found by catalog id")
	}
	if f.Provider() != "my-kie" {
		t.Errorf("fetcher provider = %q, want the instance id %q", f.Provider(), "my-kie")
	}
	if f := quota.NewFetcherInstance("my-kie", "my-kie", "https://api.kie.ai/openai/v1", "k", nil); f != nil {
		t.Error("NewFetcherInstance with the instance id as spec id built a fetcher: spec lookup must use the catalog id")
	}
	if f := quota.NewFetcherInstance("", "kie", "https://api.kie.ai/openai/v1", "k", nil); f == nil || f.Provider() != "kie" {
		t.Errorf("empty instance id: fetcher = %v, want provider %q", f, "kie")
	}
}

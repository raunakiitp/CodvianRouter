package quota

// The subscription / OAuth quota accounting.
//
// Every catalog OAuth provider id (the 31 ids the OAuth registry in
// internal/oauth/providers lists: 22 implemented handlers, 2
// paste-import entries and 7 honestly-unimplemented entries) is
// accounted for here BY NAME. Each id is in exactly one of two
// states:
//
//   - Fetched: the provider's own documentation states a
//     remaining-allowance endpoint that the stored credential can
//     read, and a shipped spec + parser reads it. The account names
//     the spec id.
//   - ScopedOut: no such endpoint is documented for the stored
//     credential, so NO fetcher is built and the quota stays
//     unknown — never read as headroom. The account states why.
//
// An endpoint is never invented to move an id out of ScopedOut: the
// day a provider documents one, its spec lands and its account
// flips to Fetched in the same change. The guard test
// (TestOAuthQuotaAccountsCoverEveryOAuthID) cross-checks this table
// against the OAuth registry itself, so an id added to the registry
// without an account — or an account claiming Fetched without a
// shipped spec — fails the build's tests.
//
// cursor-api is not an OAuth id, but it is recorded here too: its
// documented rate-limit route is an Origin route whose credential
// kinds (Origin app JWT, installation access token, installation
// user token, Cursor user credential) are not the dashboard API
// key stored for cursor-api, so it is scoped out for the same
// reason the cursor OAuth entry is.

// OAuthQuotaStatus is the quota state of one OAuth provider id.
type OAuthQuotaStatus string

const (
	// OAuthQuotaFetched: a shipped spec reads the provider's
	// documented remaining-allowance endpoint with the stored
	// credential.
	OAuthQuotaFetched OAuthQuotaStatus = "fetched"
	// OAuthQuotaScopedOut: no documented remaining-allowance
	// endpoint exists for the stored credential; no fetcher is
	// built and the quota stays unknown.
	OAuthQuotaScopedOut OAuthQuotaStatus = "scoped-out"
)

// OAuthQuotaAccount is the quota accounting entry for one provider
// id.
type OAuthQuotaAccount struct {
	// ID is the catalog provider id.
	ID string
	// Status is Fetched or ScopedOut.
	Status OAuthQuotaStatus
	// SpecID is the shipped spec that fetches this id (Fetched
	// only; empty when scoped out).
	SpecID string
	// Reason states, for a scoped-out id, why no fetcher is built.
	// For a fetched id it names the documented endpoint read.
	Reason string
	// DocURL is the provider's own documentation page for the
	// endpoint or flow named in Reason, where the repo already
	// references one. Empty when no such page is referenced —
	// never a guessed URL.
	DocURL string
}

// noDocumentedQuotaEndpoint is the shared scoped-out reason for an
// implemented OAuth flow whose provider documents no
// remaining-allowance endpoint for the stored credential.
func noDocumentedQuotaEndpoint(flow string) string {
	return "the stored credential is a " + flow + " token for inference; the provider's documentation referenced by its catalog entry and OAuth handler states no remaining-allowance endpoint that token can read, so no fetcher is built and the quota stays unknown"
}

// oauthQuotaAccounts is the accounting table, in OAuth-registry
// order (implemented handlers, paste-import entries, then the
// honestly-unimplemented entries), with cursor-api last.
var oauthQuotaAccounts = []OAuthQuotaAccount{
	{ID: "claude", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("subscription OAuth")},
	{ID: "github-copilot", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Copilot OAuth")},
	{ID: "cline", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Cline OAuth")},
	{ID: "clinepass", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("ClinePass OAuth")},
	{ID: "codex", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("ChatGPT/Codex OAuth")},
	{ID: "chatgpt", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("ChatGPT OAuth")},
	{
		ID: "kimi-coding", Status: OAuthQuotaFetched, SpecID: "kimi-coding",
		Reason: "fetched: GET https://api.kimi.com/coding/v1/usages publishes the coding-plan limit/remaining windows the stored coding credential reads",
		DocURL: "https://github.com/MoonshotAI/kimi-cli/blob/main/klips/klip-14-kimi-code-oauth-login.md",
	},
	{ID: "gitlab-duo", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("GitLab Duo OAuth")},
	{ID: "kiro", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("AWS device OAuth")},
	{ID: "amazon-q", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("AWS device OAuth")},
	{
		ID: "cursor", Status: OAuthQuotaScopedOut,
		Reason: "the documented rate-limit route GET /v1/origin/rate_limit is an Origin route accepting an Origin app JWT, an installation access token, an installation user token or a Cursor user credential; the stored cursor credential is an agent OAuth token (scope agent:*), which is none of those kinds, and no Origin credential kind is stored, so no fetcher is built",
		DocURL: "https://cursor.com/docs/api/origin.md",
	},
	{ID: "ghe-copilot", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("GitHub Enterprise Copilot OAuth")},
	{ID: "xai-oauth", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("xAI device OAuth")},
	{ID: "grok-cli", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("xAI device OAuth")},
	{ID: "zed", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Zed OAuth")},
	{ID: "zed-hosted", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Zed hosted OAuth")},
	{ID: "trae", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Trae OAuth")},
	{ID: "freebuff", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Freebuff OAuth")},
	{ID: "openference", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("Openference OAuth")},
	{ID: "workbuddy", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("WorkBuddy OAuth")},
	{
		ID: "kilocode", Status: OAuthQuotaFetched, SpecID: "kilocode",
		Reason: "fetched: GET https://api.kilo.ai/api/profile/balance publishes the account balance the stored Kilo gateway token reads",
		DocURL: "https://github.com/Kilo-Org/kilocode/blob/main/packages/kilo-docs/pages/gateway/api-reference.md",
	},
	{ID: "megabrain", Status: OAuthQuotaScopedOut, Reason: noDocumentedQuotaEndpoint("MegaBrain gateway device")},
	{
		ID: "antigravity", Status: OAuthQuotaScopedOut,
		Reason: "paste-token import only (no interactive flow); the imported token's provider documents no remaining-allowance endpoint for it in the referenced docs, so no fetcher is built",
	},
	{
		ID: "agy", Status: OAuthQuotaScopedOut,
		Reason: "paste-token import only (no interactive flow); the imported token's provider documents no remaining-allowance endpoint for it in the referenced docs, so no fetcher is built",
	},
	{
		ID: "renderhour", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented (the registry records no authorize/token endpoint paths or client registration), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "qoder", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented (the registry records no authorize/token endpoint paths or client registration for third parties), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "devin-desktop", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented (the registry records the token exchange as internal), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "devin-cli", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented (the registry records the token exchange as internal), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "codebuddy-cn", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented for the CN deployment (the registry records API-key IAM only), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "codebuddy-intl", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented for the international deployment (the registry records API-key IAM only), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "muse-code", Status: OAuthQuotaScopedOut,
		Reason: "the OAuth flow itself is not publicly documented (the registry records the flow's endpoints as internal to the CLI), so there is no stored credential kind a documented quota endpoint could be read with",
	},
	{
		ID: "cursor-api", Status: OAuthQuotaScopedOut,
		Reason: "not an OAuth id, recorded here because its documented rate-limit route GET /v1/origin/rate_limit is an Origin route accepting an Origin app JWT, an installation access token, an installation user token or a Cursor user credential; the stored cursor-api credential is a Cursor dashboard API key, which is none of those kinds, so presenting it there would read the wrong budget with the wrong credential kind and no fetcher is built",
		DocURL: "https://cursor.com/docs/api/origin.md",
	},
}

// OAuthQuotaAccounts returns the accounting table (a copy).
func OAuthQuotaAccounts() []OAuthQuotaAccount {
	out := make([]OAuthQuotaAccount, len(oauthQuotaAccounts))
	copy(out, oauthQuotaAccounts)
	return out
}

// OAuthQuotaAccountFor returns the accounting entry for one id.
func OAuthQuotaAccountFor(id string) (OAuthQuotaAccount, bool) {
	for _, a := range oauthQuotaAccounts {
		if a.ID == id {
			return a, true
		}
	}
	return OAuthQuotaAccount{}, false
}

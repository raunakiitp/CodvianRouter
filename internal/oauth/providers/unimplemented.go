package providers

// pasteImportDocsURL cites the registry's own policy: the paste-token
// import path is an in-router capability (see ImportPasteToken), not a
// provider-documented OAuth flow.
const pasteImportDocsURL = "internal/oauth/providers/import.go (in-router paste-token import, allowlist enforced)"

// unimplementedInfo is one honestly-unimplemented provider: no
// interactive handler because its OAuth surface is not publicly
// documented. The reason string is the registry's public explanation.
type unimplementedInfo struct {
	id, name, alias, reason string
}

// unimplemented lists the 6 catalog OAuth providers whose flow is not
// publicly documented as of this registry's research (2026-12). The
// seventh provider from that research set, renderhour, is implemented
// as FlowPKCE in renderhour.go and is not listed here. Each
// reason records WHAT WAS CHECKED and what was missing — the proof the
// entry stays honest. Endpoints are never invented for these — the
// provider gets added the day its docs (or an official open-source
// client) publish the surface.
var unimplemented = []unimplementedInfo{
	{
		id:    "qoder",
		name:  "Qoder",
		alias: "if",
		reason: "docs.qoder.com (cli/authentication, qoderwake/cli-reference) documents the IDE/CLI browser sign-in at /login and a Personal Access Token (QODER_PERSONAL_ACCESS_TOKEN), " +
			"but publishes no authorize/token endpoint paths and no client registration for third parties. The device-flow endpoints (openapi.qoder.sh) appear only in third-party " +
			"reverse-engineered clients (CLIProxyAPI and its plugin ports), which is not a provider-published surface — encoding that private protocol would be inventing a flow, not documenting one.",
	},
	{
		id:     "devin-desktop",
		name:   "Devin Desktop",
		reason: "docs.devin.ai documents `devin auth login` (browser login, --force-manual-token-flow) but publishes no OAuth client registration surface: its own discovery document (fetched https://api.devin.ai/.well-known/oauth-authorization-server on 2026-12-15, HTTP 200) returns authorize https://app.devin.ai/oauth/authorize, token https://api.devin.ai/oauth/token, grants authorization_code + refresh_token, PKCE S256, public client (token_endpoint_auth_methods none) — but NO registration_endpoint and NO published client_id, so there is no client id to build the authorize URL against and no end-user OAuth flow can be implemented without inventing one; checked docs.devin.ai/cli/reference, /cli/enterprise/devin-auth and /cli/troubleshooting.",
	},
	{
		id:     "devin-cli",
		name:   "Devin CLI",
		alias:  "dv",
		reason: "docs.devin.ai documents `devin auth login` (browser login, --force-manual-token-flow) but publishes no OAuth client registration surface: its own discovery document (fetched https://api.devin.ai/.well-known/oauth-authorization-server on 2026-12-15, HTTP 200) returns authorize https://app.devin.ai/oauth/authorize, token https://api.devin.ai/oauth/token, grants authorization_code + refresh_token, PKCE S256, public client (token_endpoint_auth_methods none) — but NO registration_endpoint and NO published client_id, so there is no client id to build the authorize URL against and no end-user OAuth flow can be implemented without inventing one; checked docs.devin.ai/cli/reference, /cli/enterprise/devin-auth and /cli/troubleshooting.",
	},
	{
		id:    "codebuddy-cn",
		name:  "CodeBuddy CN",
		alias: "cbcn",
		reason: "Tencent's CodeBuddy docs (codebuddy.ai, tencentcloud.com) document IAM with API keys for the CLI, and OAuth Client Credentials at copilot.tencent.com/oauth2/token for enterprise users only. The Client Credentials grant is not among this handler's supported flows (PKCE / device / browser); no authorize endpoint or end-user OAuth login flow is published " +
			"for the CN deployment.",
	},
	{
		id:    "codebuddy-intl",
		name:  "CodeBuddy Intl",
		alias: "cbai",
		reason: "Tencent's CodeBuddy docs (codebuddy.ai, tencentcloud.com) document IAM with API keys for the CLI, and OAuth Client Credentials at copilot.tencent.com/oauth2/token for enterprise users only. The Client Credentials grant is not among this handler's supported flows (PKCE / device / browser); no authorize endpoint or end-user OAuth login flow is published " +
			"for the international deployment.",
	},
	{
		id:     "muse-code",
		name:   "Muse Code (Meta)",
		alias:  "mc",
		reason: "dev.meta.ai/docs/muse-code/auth documents a browser sign-in or API key on first run, but publishes no OAuth endpoint paths, client ID or registration: its own discovery document (fetched https://dev.meta.ai/.well-known/oauth-authorization-server on 2026-12-15, HTTP 404) returns no provider-published OAuth discovery (api.meta.ai/.well-known/oauth-authorization-server also returns 404: {\"title\":\"Not Found\",\"detail\":\"Path '/.well-known/oauth-authorization-server' was not found\",\"status\":404}; the musemuse.dev mirror also 404s), so no authorize/token surface exists to implement; the endpoints seen in third-party clients (CLIProxyAPI) are reverse-engineered, not provider-published — encoding that private protocol would be inventing a flow, not documenting one.",
	},
}

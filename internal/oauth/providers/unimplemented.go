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

// unimplemented lists the 7 catalog OAuth providers whose flow is not
// publicly documented as of this registry's research (2026-12). Each
// reason records WHAT WAS CHECKED and what was missing — the proof the
// entry stays honest. Endpoints are never invented for these — the
// provider gets added the day its docs (or an official open-source
// client) publish the surface.
var unimplemented = []unimplementedInfo{
	{
		id:   "renderhour",
		name: "RenderHour",
		reason: "renderhour.com/docs documents its MCP sign-in only as 'OAuth with PKCE' driven by MCP client discovery; it publishes no authorize/token endpoint paths, " +
			"no client ID and no client registration for third-party applications, so no fixed flow can be implemented.",
	},
	{
		id:    "qoder",
		name:  "Qoder",
		alias: "if",
		reason: "docs.qoder.com (cli/authentication, qoderwake/cli-reference) documents the IDE/CLI browser sign-in at /login and a Personal Access Token (QODER_PERSONAL_ACCESS_TOKEN), " +
			"but publishes no authorize/token endpoint paths and no client registration for third parties. The device-flow endpoints (openapi.qoder.sh) appear only in third-party " +
			"reverse-engineered clients (CLIProxyAPI and its plugin ports), which is not a provider-published surface — encoding that private protocol would be inventing a flow, not documenting one.",
	},
	{
		id:   "devin-desktop",
		name: "Devin Desktop",
		reason: "docs.devin.ai documents `devin auth login` (browser login, --force-manual-token-flow) but publishes no OAuth endpoint paths or client registration; " +
			"the token exchange is internal. Checked docs.devin.ai/cli/reference, /cli/enterprise/devin-auth and /cli/troubleshooting.",
	},
	{
		id:    "devin-cli",
		name:  "Devin CLI",
		alias: "dv",
		reason: "docs.devin.ai documents `devin auth login` (browser login, --force-manual-token-flow) but publishes no OAuth endpoint paths or client registration; " +
			"the token exchange is internal. Checked docs.devin.ai/cli/reference, /cli/enterprise/devin-auth and /cli/troubleshooting.",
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
		id:    "muse-code",
		name:  "Muse Code (Meta)",
		alias: "mc",
		reason: "dev.meta.ai/docs/muse-code/auth documents a browser sign-in or API key on first run, but publishes no OAuth endpoint paths, client ID or registration " +
			"(checked dev.meta.ai and its musemuse.dev mirror); the flow's endpoints are internal to the CLI.",
	},
}

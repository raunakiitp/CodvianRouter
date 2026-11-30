# A5-R3 - mcp:connect route scope

Status: built 2026-11-30. Branch area/a5-r3-connect, base main 731c1e5.

The MCP transport surface (GET/POST /api/mcp/sse, GET/POST /api/mcp/stream,
DELETE /api/mcp/stream/{id}) is gated by one shared front, mcpTransportGate.
Before this slice the gate checked key presence, the transport toggle, that
every scope on the key was a valid MCP scope, and the rate limit. No scope
was required to open a session, so a key with any one read family could
connect, and was only denied tool by tool.

Now the gate also requires mcp:connect. It is a separate grant in the mcp:
namespace, checked with the existing wildcard-aware ScopeMatches, so a bare
star, mcp:* and an explicit mcp:connect satisfy it while mcp:read:* does not.

A key with no MCP scope, including an empty-scope key, is refused with 403
before a session exists. mcp:connect alone connects but still denies every
tool at dispatch, so the connect grant never widens tool access.

Divergence recorded: the requirement is NOT implied by holding any other
mcp: scope. Provisioning is explicit.

A verifier that cannot name scopes at all (the static-key test/fallback verifier) is not asked: its keys already fail closed on every tool, and inventing a connect grant for them would widen access.

Enforcement: internal/server/mcp_http.go, mcpTransportGate, after identity
validation and before the rate-limit bucket. Constant: ScopeConnect in
internal/mcp/scopes.go, included in AllScopes and thus IsKnownScope.

Tests: TestMCPConnectScopeGatesTransport (no-connect key 403 naming
mcp:connect; connect key establishes the session 200) and
TestMCPHTTPEmptyScopeKey (zero-scope key refused at initialize). Both fail
when the gate check is removed: without it the stream opens with status 200.


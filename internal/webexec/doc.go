// Package webexec — A3 Item 4: web-cookie session storage and
// headless-browser execution for the 37 catalog WebCookie providers.
//
// What this package provides:
//
//   - SessionState: a browser storage state (cookies + per-origin
//     localStorage), compatible in shape with Playwright's storageState
//     format so an operator-exported state can be imported verbatim.
//   - SessionStore: per-catalog-ID storage of that state, ENCRYPTED at
//     rest with the per-data-dir Vault (Argon2id-derived key) following
//     exactly the sealing conventions of internal/server/oauth_conn.go:
//     sealed ciphertext is stored in memory only when no vault is
//     configured, plaintext never touches disk unsealed, and stored
//     secrets are never included in any status/list output.
//   - The executor harness: an Executor interface, an HTTP-level session
//     executor as the DEFAULT implementation, and a pluggable
//     BrowserSessionFactory seam for a real headless browser.
//
// Security model (non-negotiable, mirrors the repo's ToS posture):
//   - NO MITM proxy, NO root-CA installation, NO stealth/anti-detection
//     tricks — EVER. The operator hands over their OWN browser session
//     state for their OWN account, by their own choice; the executor
//     replays it verbatim and nothing else.
//   - A stale storage state (expired/replayed cookies that the provider
//     rejects with 401) surfaces as ErrStaleSession, which the
//     provider-client adapter maps to an upstream 401 so the router
//     fails over instead of retrying a dead session.
//   - A provider quota answer (429) passes through as
//     provider.RateLimitError (with Retry-After when present) so account
//     fallback / pacing sees the real upstream signal.
//   - Temporary chat (no history) is requested where the provider's web
//     UI supports it, so executed prompts leave no persistent
//     conversation in the operator's account.
//
// Headless-browser driver (real): the harness seam
// (BrowserSessionFactory/RegisterBrowserFactory in harness.go) is wired to
// a real headless-browser driver — chromedp drives a real headless Chrome
// through the Chrome DevTools Protocol (see browser.go). It is CAPTURE
// ONLY: the operator logs in in the browser, and ImportStorageState hands
// back exactly the browser's storage state (cookies + localStorage) for
// the origin as a SessionState. No MITM, no root-CA, no stealth: the
// driver reads what the operator's own browser holds; execution always
// goes through the surface executor, never through the browser. Session
// capture answers ErrNoBrowser if no factory is registered (this package
// registers "chromedp" at init), and never fakes a state. Driver tests
// launch/load/close a real Chrome against loopback mock surfaces —
// never against live provider web UIs; the driver requires a Chrome/Edge
// binary on the machine. All executor behavior is exercised in tests
// against mock web surfaces (httptest), never against live provider web UIs.
package webexec

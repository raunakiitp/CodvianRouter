package webexec

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// ---------------------------------------------------------------------------
// Headless-browser driver: chromedp
// ---------------------------------------------------------------------------

// chromedpDriverName is the name under which the real headless-browser
// driver registers itself. "chromedp" drives a real headless Chrome through
// the Chrome DevTools Protocol; it is CAPTURE-ONLY by design: it lets an
// operator log in in a real browser and then hands back exactly what the
// browser holds for an origin (cookies + localStorage) as a SessionState.
// Execution never goes through this driver — a web-cookie execution always
// replays the captured SessionState through the surface executor (and the
// risk-acknowledgement gate still refuses undocumented live endpoints).
const chromedpDriverName = "chromedp"

// chromedpSession is a BrowserSession backed by a real headless Chrome
// process (chromedp, Chrome DevTools Protocol). No MITM proxy, no root-CA
// installation, no stealth/anti-detection tricks — the browser is the
// operator's own environment, driven only to read the session state the
// operator established by logging in.
//
// The session owns a chromedp context whose lifetime is the browser's
// lifetime; operations are run on it so the same browser page is reused,
// and the caller's cancellation is joined so a dead caller cannot orphan
// a live page.
type chromedpSession struct {
	// ctx is the chromedp context that owns the browser and its current
	// page target.
	ctx context.Context
	// cancelBrowser cancels the chromedp context (detaches the page and
	// shuts the browser connection down).
	cancelBrowser context.CancelFunc
	// cancelAlloc kills the Chrome process and removes its profile.
	cancelAlloc context.CancelFunc

	once sync.Once
}

// noSandboxEnabled reports whether CODVIAN_WEBEXEC_NO_SANDBOX opts the
// capture-only headless Chrome driver into --no-sandbox: "1", "true",
// "yes" or "on" (case-insensitive, trimmed). Every other value — unset,
// "0", "false", anything else — leaves the sandbox on. The CI runner sets
// "1" because ubuntu-24.04 disables unprivileged user namespaces; the
// semantics match the other router boolean knobs (see gctune.ParseLowEndBool
// and CompressDescriptionsEnabled) so "yes"/"on" cannot silently be ignored.
func noSandboxEnabled(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// browserLaunchAttempts bounds how many times newChromedpSession starts
// Chrome when a start times out. A start timeout means the Chrome process
// started but never answered on the DevTools pipe within the allocator's
// limit — on a contended machine a single wedged or starved start is a
// transient environment failure, not proof the browser cannot run, so the
// launch is retried with a fresh process and profile. Every other launch
// failure (missing binary, bad flags, dead context) is returned at once.
const browserLaunchAttempts = 3

// launchChromedpAttempt performs one Chrome launch. It is a variable so
// tests can drive the retry policy in newChromedpSession without a real
// browser; production always runs launchChromedpOnce.
var launchChromedpAttempt = launchChromedpOnce

// newChromedpSession launches headless Chrome and returns a BrowserSession
// bound to it. A missing Chrome binary, a launch failure, or a browser that
// cannot be started is returned as an error — a session is never faked.
// A start that times out (chromedp.ErrStartTimeout) is retried up to
// browserLaunchAttempts times; each failed attempt's process and profile
// are cleaned up before the next try.
func newChromedpSession(parent context.Context) (BrowserSession, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Headless,
		chromedp.DisableGPU,
		chromedp.WindowSize(1280, 900),
	)
	// CI runners on Ubuntu 23.10+ ship with unprivileged user namespaces
	// disabled (AppArmor), which kills Chrome's sandbox before the
	// browser starts. CODVIAN_WEBEXEC_NO_SANDBOX=1 opts into --no-sandbox
	// for exactly that environment: the driver is capture-only, loads
	// operator-configured or loopback mock origins, and holds no secrets
	// beyond the session it was given — the trade-off is documented in
	// doc.go. Outside CI the sandbox stays on.
	if noSandboxEnabled(os.Getenv("CODVIAN_WEBEXEC_NO_SANDBOX")) {
		opts = append(opts, chromedp.Flag("no-sandbox", true))
	}
	var lastErr error
	for attempt := 1; attempt <= browserLaunchAttempts; attempt++ {
		session, err := launchChromedpAttempt(parent, opts)
		if err == nil {
			return session, nil
		}
		lastErr = err
		if !errors.Is(err, chromedp.ErrStartTimeout) || parent.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

// launchChromedpOnce starts one headless Chrome process and opens its
// initial page, so a broken/browser-less environment fails here, at
// launch, instead of at the first real navigation. On any failure the
// browser context and allocator are cancelled — the process is killed and
// its profile removed — before the error is returned.
func launchChromedpOnce(parent context.Context, opts []chromedp.ExecAllocatorOption) (BrowserSession, error) {
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(parent, opts...)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	if _, err := chromedp.Run(browserCtx, chromedp.Navigate("about:blank")); err != nil {
		cancelBrowser()
		cancelAlloc()
		return nil, fmt.Errorf("webexec: launch headless chrome: %w", err)
	}
	return &chromedpSession{
		ctx:           browserCtx,
		cancelBrowser: cancelBrowser,
		cancelAlloc:   cancelAlloc,
	}, nil
}

// op builds a run context for one operation: the browser context, joined to
// the caller's cancellation so a dead caller cannot orphan a live page.
func (s *chromedpSession) op(ctx context.Context) (context.Context, context.CancelFunc) {
	opCtx, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(ctx, cancel)
	return opCtx, func() {
		stop()
		cancel()
	}
}

// ImportStorageState captures the current storage state for an origin:
// every cookie that applies to the origin's host plus the origin's
// localStorage, read back verbatim from the live browser. The caller is
// expected to have logged in already (CaptureSessionState's waitLoggedIn
// callback drives that).
func (s *chromedpSession) ImportStorageState(ctx context.Context, origin string) (*SessionState, error) {
	u, err := url.Parse(origin)
	if err != nil {
		return nil, fmt.Errorf("webexec: import storage state: invalid origin %q: %w", origin, err)
	}
	if u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("webexec: import storage state: invalid origin %q (need an http(s) URL with a host)", origin)
	}
	host := u.Hostname()

	opCtx, cancelOp := s.op(ctx)
	defer cancelOp()

	// Load the origin so the page is same-origin with the storage read
	// below and origin-scoped cookies are present to be captured.
	if _, err := chromedp.Run(opCtx, chromedp.Navigate(origin)); err != nil {
		return nil, fmt.Errorf("webexec: load %s in headless chrome: %w", origin, err)
	}

	// Cookies: every cookie that applies to the origin's host.
	res, err := chromedp.Call(opCtx, network.GetCookies, network.GetCookiesParams{URLs: []string{origin}})
	if err != nil {
		return nil, fmt.Errorf("webexec: read browser cookies for %s: %w", origin, err)
	}
	state := &SessionState{CapturedAt: time.Now()}
	for _, c := range res.Cookies {
		if !cookieDomainApplies(c.Domain, host) {
			continue
		}
		state.Cookies = append(state.Cookies, Cookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   c.Domain,
			Path:     c.Path,
			Expires:  c.Expires,
			HTTPOnly: c.HTTPOnly,
			Secure:   c.Secure,
			SameSite: string(c.SameSite),
		})
	}
	sort.Slice(state.Cookies, func(i, j int) bool { return state.Cookies[i].Name < state.Cookies[j].Name })

	// localStorage of the origin, read in the loaded (same-origin) page.
	entries, err := s.localStorage(opCtx, origin)
	if err != nil {
		return nil, fmt.Errorf("webexec: read localStorage for %s: %w", origin, err)
	}
	if len(entries) > 0 {
		state.Origins = []OriginStorage{{Origin: origin, LocalStorage: entries}}
	}
	return state, nil
}

// localStorage reads the origin's localStorage via a same-origin evaluate.
// Returns an error only when localStorage is unavailable (e.g. a blocked
// origin); an empty origin yields an empty slice, not an error.
func (s *chromedpSession) localStorage(ctx context.Context, origin string) ([]LocalStorageEntry, error) {
	expr := `(() => { try { const out = {}; for (let i = 0; i < localStorage.length; i++) { const k = localStorage.key(i); if (k !== null) out[k] = localStorage.getItem(k); } return out; } catch (e) { return {__error: String(e)}; } })()`
	values, err := chromedp.Run(ctx, chromedp.Evaluate[map[string]string](expr))
	if err != nil {
		return nil, err
	}
	if errMsg, ok := values["__error"]; ok && len(values) == 1 {
		return nil, fmt.Errorf("localStorage unavailable: %s", errMsg)
	}
	entries := make([]LocalStorageEntry, 0, len(values))
	for k, v := range values {
		entries = append(entries, LocalStorageEntry{Key: k, Value: v})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	return entries, nil
}

// navigate loads urlstr in the browser's current page. It is the
// operator-facing seam (used by capture waitLoggedIn callbacks): the
// operator drives the browser to log in, then ImportStorageState reads the
// state back. It does not touch any provider endpoint — navigation is
// exactly what the operator does by hand in the browser.
func (s *chromedpSession) navigate(ctx context.Context, urlstr string) error {
	opCtx, cancelOp := s.op(ctx)
	defer cancelOp()
	_, err := chromedp.Run(opCtx, chromedp.Navigate(urlstr))
	return err
}

// Close terminates the browser and its Chrome process. Idempotent: closing
// twice succeeds and closes once.
func (s *chromedpSession) Close() error {
	var err error
	s.once.Do(func() {
		s.cancelBrowser()
		s.cancelAlloc()
	})
	return err
}

// cookieDomainApplies reports whether a cookie with domain cDomain applies
// to host. Leading-dot cookie domains (".example.com") cover the host and
// its subdomains.
func cookieDomainApplies(cDomain, host string) bool {
	if cDomain == "" {
		return false
	}
	if strings.EqualFold(cDomain, host) {
		return true
	}
	return strings.HasPrefix(cDomain, ".") &&
		strings.HasSuffix(strings.ToLower(host), strings.ToLower(strings.TrimPrefix(cDomain, ".")))
}

// init registers the real headless-browser driver with the harness seam.
// Registration is non-test code: once this package is linked, the "chromedp"
// factory is available to CaptureSessionState and every executor that
// holds a session.
func init() {
	RegisterBrowserFactory(chromedpDriverName, newChromedpSession)
}

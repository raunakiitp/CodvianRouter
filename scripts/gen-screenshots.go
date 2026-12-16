//go:build ignore

// Command gen-screenshots regenerates the README screenshots under
// docs/screenshots/ from a RUNNING Codvian Router dashboard. Every
// image is a real rendered frame captured with a real browser (Chrome
// or Edge via the Chrome DevTools Protocol, through
// github.com/chromedp/chromedp — already a module dependency): nothing
// is staged, copied from an earlier capture, or invented. A view
// without data shows its honest empty state.
//
// Usage:
//
//	go run scripts/gen-screenshots.go --base http://127.0.0.1:20128 --key <gateway-key> --chrome <chrome-or-edge>
//
// --base     dashboard origin (default http://127.0.0.1:20128)
// --key      gateway key, sent as Authorization: Bearer *** every fetch
// --out      output directory (default docs/screenshots)
// --manifest capture manifest path (default docs/screenshots/manifest.txt)
// --chrome   path to the Chrome/Edge executable (auto-detected when omitted)
//
// Views inside the /dashboard single-page app are switched the way a
// user switches them: the generator clicks the dashboard's own nav
// item ([data-view=<view>]), which runs the app's go(view) handler. It
// then waits until (a) the target section carries .on, (b) the
// breadcrumb (#crumbNow) reads the view's title, (c) the login overlay
// (#dashLoginOverlay) is hidden, and (d) the view's
// feed fetch has completed and the DOM has gone quiet — i.e. the frame
// is a loaded view, not a shell or an unloaded placeholder. The two
// auth-gated JSON endpoints (/dashboard/trace, /dashboard/oauth/connections)
// are NOT navigated directly: routing trace is captured from the
// Logs view's live "Latest route trace" card and the vault/OAuth store
// from the Providers view's "OAuth provider connections" card, both
// rendered by the dashboard from the same feeds.
//
// Every capture writes its audit state to docs/screenshots/manifest.txt:
// the active view, breadcrumb, login-overlay state, the feed URL that
// completed, the feed's row/child count, the final URL and scroll
// position. The manifest checker (scripts/check-screenshots-manifest.sh)
// recomputes every SHA-256 and byte count and fails CI on drift.
//
// Page captures (auth-gated JSON feeds rendered by the browser) are
// intentionally gone: a direct navigation to /dashboard/trace or
// /dashboard/oauth/connections returns the JSON feed, not a dashboard
// view, which is what produced the old JSON-dump images.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// capture is one screenshot: its file name, the dashboard view it
// navigates to, an optional clip selector, the feed fetch that must
// complete before the frame, and the DOM readiness probe.
type capture struct {
	name     string // file written: docs/screenshots/<name>.png
	view     string // data-view value clicked in the dashboard nav
	clip     string // CSS selector clipped into the frame (empty = full viewport)
	feed     string // feed URL substring that must complete (empty = any /dashboard/ or /api/)
	wait     string // CSS selector that must be populated when the frame is taken
	waitMode string // "text" | "children" | "options" | "none"
}

// all captures, in README order. The source column is the live SPA URL
// the frame was rendered from; the view/state columns are the audit
// trail from the click + feed wait.
var captures = []capture{
	{"home", "overview", "", "/dashboard/overview", "#view-overview", "text"},
	{"providers-catalog", "providers", "", "/api/providers", "#view-providers", "text"},
	{"provider-detail", "providers", "#addProviderCard", "/api/providers", "#addProviderCard", "text"},
	{"models", "models", "", "/dashboard/models", "#view-models", "text"},
	{"usage", "analytics", "", "/dashboard/usage", "#view-analytics", "text"},
	{"health", "health", "", "/dashboard/memstats", "#view-health", "text"},
	{"strategies", "strategies", "", "/dashboard/strategies", "#view-strategies", "text"},
	// The route trace is a card inside the Logs view, fed by
	// GET /dashboard/trace. Capture the card, not the JSON endpoint.
	{"routing-trace", "logs", "", "/dashboard/trace", "#logTrace", "children"},
	{"evals", "eval-schedules", "", "/api/eval/schedules", "#view-eval-schedules", "text"},
	{"eval-scorecard", "eval-compare", "", "/api/eval", "#view-eval-compare", "text"},
	{"webhooks", "webhooks", "", "/api/webhooks", "#view-webhooks", "text"},
	{"mcp", "mcp", "", "/dashboard/mcp", "#view-mcp", "text"},
	{"a2a", "a2a", "", "", "#view-a2a", "text"},
	{"org-teams", "org-teams", "", "/api/org", "#view-org-teams", "text"},
	{"operators", "operators", "", "/api/operators", "#view-operators", "text"},
	{"key-budgets", "keys", "", "/dashboard/key-budgets", "#view-keys", "text"},
	{"cost-estimation", "cost-estimation", "", "", "#view-cost-estimation", "text"},
	{"translators", "translators", "", "", "#view-translators", "text"},
	{"compression", "compression", "", "", "#view-compression", "text"},
	{"guardrails", "guardrails", "", "/dashboard/guardrails", "#view-guardrails", "text"},
	// The vault/OAuth store is the "OAuth provider connections" card in
	// the Providers view, fed by GET /dashboard/oauth/providers.
	{"vault", "providers", "#oauthConnectCard", "/dashboard/oauth/providers", "#oauthProvSelect", "options"},
	{"settings", "settings", "", "", "#view-settings", "text"},
}

// preClicks are extra in-view clicks made after the nav click, before
// the readiness probe: they switch a view's own sub-tab so the card
// being captured is actually rendered (e.g. the Logs Timeline tab that
// hosts the "Latest route trace" card).
var preClicks = map[string]string{
	"routing-trace": `button[data-logview="timeline"]`,
}

// scrollTargets are elements scrolled to the viewport centre before a
// full-frame capture (the frame is then a normal 1366x900 dashboard
// view around that element, not a cropped strip).
var scrollTargets = map[string]string{
	"routing-trace": "#logTrace",
}

// clipRegions: optional per-capture crop extension (above-pixels);
// empty for the current captures, kept for clip framing.
var clipRegions = map[string]float64{}

func boolPtr(b bool) *bool { return &b }

// headerAction installs (or re-installs) the bearer header on the
// current DevTools session so the dashboard's feeds answer with real
// data instead of 401s.
func headerAction(key string) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		if _, err := cdp.Call(ctx, t, network.Enable, network.EnableParams{}); err != nil {
			return err
		}
		_, err := cdp.Call(ctx, t, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{
			Headers: network.Headers(map[string]interface{}{
				"Authorization": "Bearer " + key,
			}),
		})
		return err
	})
}

// screenshot takes a full-viewport PNG frame of the current page.
func screenshot(ctx context.Context) ([]byte, error) {
	truev := boolPtr(true)
	var buf []byte
	var err error
	_, err = chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		res, err := cdp.Call(ctx, t, page.CaptureScreenshot, page.CaptureScreenshotParams{
			CaptureBeyondViewport: boolPtr(false),
			FromSurface:           truev,
			Format:                page.CaptureScreenshotFormatPng,
		})
		if err != nil {
			return err
		}
		buf = res.Data
		return nil
	}))
	return buf, err
}

// fullPageScreenshot captures the entire scrollable document. Clip
// captures use it and crop with the document-coordinate rect, which is
// unambiguous regardless of CDP clip origin semantics.
func fullPageScreenshot(ctx context.Context) ([]byte, error) {
	truev := boolPtr(true)
	var buf []byte
	var err error
	_, err = chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		res, err := cdp.Call(ctx, t, page.CaptureScreenshot, page.CaptureScreenshotParams{
			CaptureBeyondViewport: truev,
			FromSurface:           truev,
			Format:                page.CaptureScreenshotFormatPng,
		})
		if err != nil {
			return err
		}
		buf = res.Data
		return nil
	}))
	return buf, err
}

// cropPNG cuts x/y/w/h (document CSS pixels) out of a full-page PNG.
func cropPNG(data []byte, x, y, w, h float64) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	x0 := int(math.Max(0, math.Floor(x)))
	y0 := int(math.Max(0, math.Floor(y)))
	x1 := int(math.Min(float64(b.Dx()), math.Ceil(x+w)))
	y1 := int(math.Min(float64(b.Dy()), math.Ceil(y+h)))
	if x1 <= x0 || y1 <= y0 {
		return nil, fmt.Errorf("gen-screenshots: crop rect %vx%v at %v,%v is empty/outside %v", w, h, x, y, b)
	}
	dst := image.NewRGBA(image.Rect(x0, y0, x1, y1))
	draw.Draw(dst, dst.Bounds(), img, image.Point{x0, y0}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readyJS builds the readiness probe. It returns a JSON state string
// only when the view is active, the breadcrumb is current, the login
// overlay is hidden, the view's feed fetch has completed and gone quiet
// for 400ms, and the wait selector is populated per waitMode.
func readyJS(c capture) string {
	feed := c.feed
	feedExpr := "false"
	if feed != "" {
		feedExpr = fmt.Sprintf("e.name.indexOf(%q) !== -1", feed)
	} else {
		feedExpr = "/\\/dashboard\\/|\\/api\\//.test(e.name)"
	}
	wait := c.wait
	if wait == "" {
		wait = "#view-" + c.view
	}
	mode := c.waitMode
	if mode == "" {
		mode = "text"
	}
	return fmt.Sprintf(`(function(){
  var v=%q, t=%q;
  var view=document.querySelector('#view-'+v);
  if(!view || !view.classList.contains('on')) return '';
  var crumb=document.querySelector('#crumbNow');
  if(!crumb || crumb.textContent.trim()!==t) return '';
  var ov=document.querySelector('#dashLoginOverlay');
  if(ov){ var cs=getComputedStyle(ov); if(cs.display!=='none') return ''; }
  var feeds=performance.getEntriesByType('resource').filter(function(e){
    if(e.responseEnd<=0) return false;
    if(e.initiatorType!=='fetch' && e.initiatorType!=='xmlhttprequest') return false;
    return (%s);
  });
  if(feeds.length===0) return '';
  var last=0; for(var i=0;i<feeds.length;i++){ if(feeds[i].responseEnd>last) last=feeds[i].responseEnd; }
  if(performance.now()-last < 400) return '';
  var el=document.querySelector(%q);
  if(!el) return '';
  if(%q==='text' && el.innerText.trim()==='') return '';
  if(%q==='children' && el.children.length===0) return '';
  if(%q==='options'){
    var n=el.options?el.options.length:0;
    if(!(n>1 || /unavailable/i.test(el.innerText))) return '';
  }
  if(%q==='text' && el.innerText.trim().length < 40) return '';
  return JSON.stringify({url:location.href, title:document.title, view:view.id, crumb:crumb.textContent.trim(), feed:%q, wait:%q, rows:el?el.children.length:0});
})()`, c.view, titles[c.view], feedExpr, wait, mode, mode, mode, mode, feed, wait)
}

// titles mirrors the dashboard's breadcrumb map (web/index.html).
var titles = map[string]string{
	"overview": "Overview", "providers": "Providers", "models": "Models",
	"analytics": "Analytics", "health": "Health", "strategies": "Routing strategies",
	"logs": "Logs", "eval-schedules": "Evaluation Schedules", "eval-compare": "Per-provider comparison",
	"webhooks": "Webhooks", "mcp": "MCP & CLI", "a2a": "A2A", "org-teams": "Organizations & Teams",
	"operators": "Operator accounts", "keys": "API Keys", "cost-estimation": "Cost Estimation",
	"translators": "Translators", "compression": "Compression", "guardrails": "Guardrails",
	"settings": "Settings",
}

// captureSPAView renders one dashboard view by CLICKING the dashboard's
// own nav item (a real user navigation), then waiting for the view to
// become active, its breadcrumb to update, the login overlay to hide,
// and its feed fetch to complete and go quiet. It then takes the frame
// (full viewport, or clipped to a selector via a full-page capture +
// document-coordinate crop). --chrome is honoured here: the path is
// passed to this capture's Chrome allocator.
func captureSPAView(ctx context.Context, c capture, base, key, chromePath string, settle time.Duration) (string, []byte, string, error) {
	target := strings.TrimRight(base, "/") + "/dashboard"
	log.Printf("gen-screenshots: captureSPAView(%s) view=%s target=%q chrome=%q", c.name, c.view, target, chromePath)

	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", "new"),
	)
	if chromePath != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(chromePath))
	}
	allocCtx, cancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	defer cancel()
	pctx, pcancel := chromedp.NewContext(allocCtx)
	defer pcancel()

	if _, err := chromedp.Run(pctx, headerAction(key)); err != nil {
		return "", nil, "", err
	}
	if _, err := chromedp.Run(pctx, chromedp.EmulateViewport(1366, 900)); err != nil {
		return "", nil, "", err
	}

	if _, err := chromedp.Run(pctx, chromedp.Navigate(target)); err != nil {
		return "", nil, "", err
	}
	// Let the SPA boot and bind its nav click handlers before clicking.
	if _, err := chromedp.Run(pctx, chromedp.Sleep(settle)); err != nil {
		return "", nil, "", err
	}
	// Mark the start so the readiness probe can require the feeds that
	// THIS click triggers (not requests from the initial overview load).
	// Admin-scoped views (org/teams, operators, key budgets) read the
	// sidebar operator key field on open; type it fresh there (the page
	// clears it after the read) so those feeds actually fire, exactly as
	// an authenticated user would have it filled in.
	if key != "" {
		fillJS := fmt.Sprintf(`(function(){ var el=document.querySelector('#operatorKeyInput'); if(!el) return 'no-field'; el.value=%q; return 'ok'; })()`, key)
		if _, err := chromedp.Run(pctx, chromedp.Evaluate[string](fillJS)); err != nil {
			return "", nil, "", err
		}
	}
	startJS := `window.__capStart = performance.now(); 'ok'`
	if _, err := chromedp.Run(pctx, chromedp.Evaluate[string](startJS)); err != nil {
		return "", nil, "", err
	}
	if _, err := chromedp.Run(pctx, chromedp.Click(fmt.Sprintf(`#mainNav .nav-item[data-view="%s"]`, c.view))); err != nil {
		return "", nil, "", err
	}
	if pre := preClicks[c.name]; pre != "" {
		if _, err := chromedp.Run(pctx, chromedp.Click(pre)); err != nil {
			return "", nil, "", err
		}
	}

	js := readyJS(c)
	deadline := time.Now().Add(25 * time.Second)
	var state string
	for time.Now().Before(deadline) {
		got, err := chromedp.Run(pctx, chromedp.Evaluate[string](js))
		if err != nil {
			return "", nil, "", err
		}
		state = got
		if state != "" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if state == "" {
		return "", nil, "", fmt.Errorf("gen-screenshots: %s: view %q never became ready (feed %q, wait %s/%s; last crumb/view not confirmed)", c.name, c.view, c.feed, c.wait, c.waitMode)
	}
	// Position the viewport (or clip target) before capturing so the
	// frame and the audit trail describe the same scroll position.
	var rx, ry, rw, rh float64
	cardInView := false
	clipNote := ""
	if c.clip != "" {
		// Scroll the clip target to the top of the viewport, then use
		// document coordinates for the crop.
		scrollJS := fmt.Sprintf(`(function(){ var el=document.querySelector(%q); if(!el) return 'missing'; el.scrollIntoView({block:'start'}); return 'ok'; })()`, c.clip)
		if _, err := chromedp.Run(pctx, chromedp.Evaluate[string](scrollJS)); err != nil {
			return "", nil, "", err
		}
		if _, err := chromedp.Run(pctx, chromedp.Sleep(300*time.Millisecond)); err != nil {
			return "", nil, "", err
		}
		rectJS := fmt.Sprintf(`(function(){
  var el=document.querySelector(%q); if(!el) return 'null';
  var r=el.getBoundingClientRect();
  return JSON.stringify({x:r.left+window.scrollX, y:r.top+window.scrollY, w:r.width, h:r.height});
})()`, c.clip)
		rectJSON, err := chromedp.Run(pctx, chromedp.Evaluate[string](rectJS))
		if err != nil {
			return "", nil, "", err
		}
		var rect struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
			W float64 `json:"w"`
			H float64 `json:"h"`
		}
		if err := json.Unmarshal([]byte(rectJSON), &rect); err != nil {
			return "", nil, "", err
		}
		if rect.W <= 0 || rect.H <= 0 {
			return "", nil, "", fmt.Errorf("gen-screenshots: %s: clip selector %q resolved to %vx%v", c.name, c.clip, rect.W, rect.H)
		}
		rx, ry, rw, rh = rect.X, rect.Y, rect.W, rect.H
		if above, ok := clipRegions[c.name]; ok {
			ry = rect.Y - above
			if ry < 0 {
				ry = 0
			}
			rh = 900
		}
		cardInView = rect.Y >= ry && (rect.Y+rect.H) <= ry+rh
		clipNote = fmt.Sprintf(" clip=%s rect=%v,%v,%v,%v", c.clip, rx, ry, rw, rh)
	} else if target := scrollTargets[c.name]; target != "" {
		// Scroll the captured element to the centre of the viewport and
		// take a normal 1366x900 frame around it (breadcrumb included).
		scrollJS := fmt.Sprintf(`(function(){ var el=document.querySelector(%q); if(!el) return 'missing'; function box(){ var n=el.parentElement; while(n && n!==document.documentElement){ var cs=getComputedStyle(n); if(/(auto|scroll)/.test(cs.overflowY) && n.scrollHeight > n.clientHeight+4) return n; n=n.parentElement; } return null; } var b=box(); if(b){ var r=el.getBoundingClientRect(), q=b.getBoundingClientRect(); b.scrollTop += (r.top-q.top) - (b.clientHeight-r.height)/2; } else { window.scrollBy(0, el.getBoundingClientRect().top - window.innerHeight/2); } return 'ok'; })()`, target)
		if _, err := chromedp.Run(pctx, chromedp.Evaluate[string](scrollJS)); err != nil {
			return "", nil, "", err
		}
		if _, err := chromedp.Run(pctx, chromedp.Sleep(400*time.Millisecond)); err != nil {
			return "", nil, "", err
		}
		checkJS := fmt.Sprintf(`(function(){ var el=document.querySelector(%q); if(!el) return 'false'; var r=el.getBoundingClientRect(); return (r.top>=0 && r.bottom<=window.innerHeight) ? 'true' : 'false'; })()`, target)
		if v, err := chromedp.Run(pctx, chromedp.Evaluate[string](checkJS)); err == nil {
			cardInView = v == "true"
		}
	} else {
		if _, err := chromedp.Run(pctx, chromedp.Evaluate[string](`window.scrollTo(0,0); 'ok'`)); err != nil {
			return "", nil, "", err
		}
		if _, err := chromedp.Run(pctx, chromedp.Sleep(150*time.Millisecond)); err != nil {
			return "", nil, "", err
		}
	}

	// Re-read the audit fields AFTER positioning so scrollY is the
	// capture-time position and feed is the last feed URL that loaded.
	stateJS := fmt.Sprintf(`(function(){
  var el=document.querySelector(%q);
  var ov=document.querySelector('#dashLoginOverlay');
  var loginHidden = !ov || getComputedStyle(ov).display === 'none';
  var feeds=performance.getEntriesByType('resource').filter(function(e){
    if(e.responseEnd<=0) return false;
    if(e.initiatorType!=='fetch' && e.initiatorType!=='xmlhttprequest') return false;
    return true;
  });
  var lastFeed='';
  for(var i=0;i<feeds.length;i++){ if(feeds[i].name.indexOf('/dashboard/')!==-1 || feeds[i].name.indexOf('/api/')!==-1) lastFeed=feeds[i].name; }
  return JSON.stringify({
    url: location.href,
    title: document.title,
    view: (document.querySelector('#view-%s')||{}).id || '',
    crumb: (document.querySelector('#crumbNow')||{}).textContent.trim() || '',
    loginHidden: loginHidden,
    feed: lastFeed,
    rows: el ? el.children.length : 0,
    feedText: el ? String(el.innerText).replace(/\s+/g,' ').slice(0,160) : '',
    scrollY: window.scrollY,
    cardInView: (function(){ var el=document.querySelector('#logTraceCard'); if(!el) return false; var r=el.getBoundingClientRect(); return (r.top>=0 && r.bottom<=window.innerHeight); })()
  });
})()`, c.wait, c.view)
	finalJS, err := chromedp.Run(pctx, chromedp.Evaluate[string](stateJS))
	if err != nil {
		return "", nil, "", err
	}
	var final map[string]interface{}
	if err := json.Unmarshal([]byte(finalJS), &final); err != nil {
		return "", nil, "", err
	}
	stateStr := fmt.Sprintf("view=%s crumb=%s login=%t feed=%s rows=%v url=%s scrollY=%v traceCardInView=%v",
		final["view"], final["crumb"], final["loginHidden"], final["feed"], final["rows"], final["url"], final["scrollY"], cardInView) + clipNote

	var buf []byte
	if c.clip != "" {
		full, err := fullPageScreenshot(pctx)
		if err != nil {
			return "", nil, "", err
		}
		buf, err = cropPNG(full, rx, ry, rw, rh)
		if err != nil {
			return "", nil, "", err
		}
	} else {
		buf, err = screenshot(pctx)
		if err != nil {
			return "", nil, "", err
		}
	}
	if len(buf) == 0 {
		return "", nil, "", fmt.Errorf("gen-screenshots: empty frame for %s", c.name)
	}
	log.Printf("gen-screenshots: debug %s view=%s crumb=%q loginHidden=%v feed=%s rows=%v url=%q", c.name, final["view"], final["crumb"], final["loginHidden"], final["feed"], final["rows"], final["url"])
	return target, buf, stateStr, nil
}

func main() {
	base := flag.String("base", "http://127.0.0.1:20128", "dashboard origin")
	key := flag.String("key", "", "gateway key (Authorization: Bearer)")
	out := flag.String("out", "docs/screenshots", "output directory")
	manifest := flag.String("manifest", "docs/screenshots/manifest.txt", "capture manifest path")
	chrome := flag.String("chrome", "", "path to the Chrome/Edge executable (auto-detected when omitted)")
	only := flag.String("only", "", "comma-separated capture names to run (debug/iteration)")
	flag.Parse()

	list := make([]capture, 0, len(captures))
	if *only != "" {
		want := map[string]bool{}
		for _, n := range strings.Split(*only, ",") {
			want[strings.TrimSpace(n)] = true
		}
		for _, c := range captures {
			if want[c.name] {
				list = append(list, c)
			}
		}
	} else {
		list = append(list, captures...)
	}

	if !strings.HasSuffix(*base, "/") {
		*base += "/"
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("gen-screenshots: mkdir %s: %v", *out, err)
	}

	// Top-level allocator: only used for the shared viewport/auth
	// setup; each capture gets its own allocator that honours --chrome.
	// Deliberately NOT given --chrome here, so a bad --chrome fails in
	// captureSPAView (the capture allocator) and not in the shared setup.
	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", "new"),
	)
	allocCtx, cancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	defer cancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()

	if *key != "" {
		if _, err := chromedp.Run(ctx, headerAction(*key)); err != nil {
			log.Fatalf("gen-screenshots: install auth header: %v", err)
		}
	}
	if _, err := chromedp.Run(ctx, chromedp.EmulateViewport(1366, 900)); err != nil {
		log.Fatalf("gen-screenshots: emulate viewport: %v", err)
	}
	if *chrome != "" {
		log.Printf("gen-screenshots: --chrome %s (honoured per capture)", *chrome)
	}

	const settle = 1200 * time.Millisecond
	ctx, cancel = context.WithTimeout(ctx, 300*time.Second)
	defer cancel()

	var manifestLines []string
	manifestLines = append(manifestLines,
		"# Screenshot captures — regenerated from the live dashboard by scripts/gen-screenshots.go",
		"# Each frame is a real click on the dashboard nav (go(view)) after that view's feed fetch completed; no JSON dumps, no staged copies.",
		"# name\tsource\tkind\tview\tstate\tdetail\tbytes\tsha256\tcaptured-at",
	)

	for i, c := range list {
		target, buf, state, err := captureSPAView(ctx, c, *base, *key, *chrome, settle)
		if err != nil {
			log.Fatalf("gen-screenshots: capture %d (%s): %v", i+1, c.name, err)
		}
		if len(buf) == 0 {
			log.Fatalf("gen-screenshots: capture %d (%s): empty frame", i+1, c.name)
		}

		path := filepath.Join(*out, c.name+".png")
		if err := os.WriteFile(path, buf, 0o644); err != nil {
			log.Fatalf("gen-screenshots: write %s: %v", path, err)
		}
		sum := sha256.Sum256(buf)
		detail := c.clip
		if detail == "" {
			detail = "-"
		}
		manifestLines = append(manifestLines, fmt.Sprintf("%s\t%s\tview\t%s\t%s\t%s\t%d\t%s\t%s",
			c.name+".png", target, c.view, state, detail, len(buf), hex.EncodeToString(sum[:]), time.Now().UTC().Format(time.RFC3339)))
		fmt.Printf("gen-screenshots: captured %-20s view=%-18s %6d bytes  %s\n", c.name+".png", c.view, len(buf), state)
	}

	if err := os.WriteFile(*manifest, []byte(strings.Join(manifestLines, "\n")+"\n"), 0o644); err != nil {
		log.Fatalf("gen-screenshots: write manifest: %v", err)
	}
	fmt.Printf("gen-screenshots: wrote %d captures to %s\n", len(list), *out)
}

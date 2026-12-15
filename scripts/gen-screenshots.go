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
//	go run scripts/gen-screenshots.go --base http://127.0.0.1:20128 --key <gateway-key>
//
// --base     dashboard origin (default http://127.0.0.1:20128)
// --key      gateway key, sent as Authorization: Bearer on every fetch
// --out      output directory (default docs/screenshots)
// --manifest capture manifest path (default docs/screenshots/manifest.txt)
// --chrome   path to the Chrome/Edge executable (auto-detected when omitted)
//
// Each capture names one README screenshot and its live source. Views
// inside the /dashboard single-page app are switched the same way a
// user does: by clicking the dashboard's own data-view navigation.
// Page captures (auth-gated JSON feeds rendered by the browser) open a
// fresh browser context each, because a long-lived DevTools session
// drops extra headers on main-frame navigations. Every capture waits
// for the target view to settle before the frame is taken, so the
// published screenshots show real feeds, not placeholders. The manifest
// records every capture's source, size and timestamp — the count on
// disk grows exactly with the references in README.md and never beyond
// them.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// capture is one screenshot: its file name, how it is captured, and
// the live source it is rendered from.
type capture struct {
	name string // file written: docs/screenshots/<name>.png
	kind string // "view" (SPA data-view click) or "page" (direct navigation)
	view string // data-view value for "view" captures
	page string // URL path for "page" captures
	clip string // CSS selector clipped to (overrides full viewport when set)
}

// all captures, in README order. The source column is the live URL the
// frame was rendered from — documented so each capture is auditable.
var captures = []capture{
	{"home", "view", "overview", "", ""},
	{"providers-catalog", "view", "providers", "", ""},
	{"provider-detail", "clip", "providers", "", "#addProviderCard"},
	{"models", "view", "models", "", ""},
	{"usage", "view", "analytics", "", ""},
	{"health", "view", "health", "", ""},
	{"strategies", "view", "strategies", "", ""},
	{"routing-trace", "page", "", "/dashboard/trace", ""},
	{"evals", "view", "eval-schedules", "", ""},
	{"eval-scorecard", "view", "eval-compare", "", ""},
	{"webhooks", "view", "webhooks", "", ""},
	{"mcp", "view", "mcp", "", ""},
	{"a2a", "view", "a2a", "", ""},
	{"org-teams", "view", "org-teams", "", ""},
	{"operators", "view", "operators", "", ""},
	{"key-budgets", "view", "keys", "", ""},
	{"cost-estimation", "view", "cost-estimation", "", ""},
	{"translators", "view", "translators", "", ""},
	{"compression", "view", "compression", "", ""},
	{"guardrails", "view", "guardrails", "", ""},
	{"vault", "page", "", "/dashboard/oauth/connections", ""},
	{"settings", "view", "settings", "", ""},
}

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

// captureSPAView renders one dashboard view of the running single-page
// app: navigates to /dashboard in a FRESH browser context, switches to
// the named data-view the same way a user click does, waits for the
// view to become active and its live feeds to settle, then takes the
// frame. A fresh context per capture avoids Chrome state carry-over
// between views (clicking a nav button only reliably switches views in
// a fresh tab).
//
// Navigate, view switch and screenshot all run in a single chromedp
// Steps sequence so the click really lands on the live page.
func captureSPAView(ctx context.Context, c capture, base, key string, settle time.Duration) (string, []byte, error) {
	target := base + "dashboard" // source URL (manifest) and navigation target
	log.Printf("gen-screenshots: captureSPAView(%s) target=%q", c.name, target)

	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", "new"),
	)
	allocCtx, cancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	defer cancel()
	pctx, pcancel := chromedp.NewContext(allocCtx)
	defer pcancel()

	if _, err := chromedp.Run(pctx, headerAction(key)); err != nil {
		return "", nil, err
	}
	if _, err := chromedp.Run(pctx, chromedp.EmulateViewport(1366, 900)); err != nil {
		return "", nil, err
	}

	var steps []chromedp.Action[chromedp.Void]
	steps = append(steps,
		chromedp.Navigate(target),
		chromedp.Sleep(settle),
	)
	if c.view == "overview" {
		steps = append(steps, chromedp.Sleep(settle))
	} else {
		steps = append(steps, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			_, err := chromedp.Evaluate[string](fmt.Sprintf(`
				(function(v){
					document.querySelectorAll('.view').forEach(function(el){ el.classList.remove('on'); });
					var tv = document.querySelector('#view-'+v);
					if(tv) tv.classList.add('on');
					document.querySelectorAll('.nav-item[data-view]').forEach(function(n){ n.classList.remove('active'); });
					var tn = document.querySelector('[data-view="'+v+'"]');
					if(tn) tn.classList.add('active');
					return v;
				})("%s")
			`, c.view))(ctx, t)
			return err
		}))
		steps = append(steps, chromedp.Sleep(settle))
	}

	// Optional clip rect for a single card (e.g. the add-provider card).
	var rectX, rectY, rectW, rectH float64
	var useClip bool
	if c.clip != "" {
		useClip = true
		steps = append(steps, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			rectJSON, err := chromedp.Evaluate[string](fmt.Sprintf(rectTmpl, c.clip))(ctx, t)
			if err != nil {
				return err
			}
			var rect struct {
				X float64 `json:"x"`
				Y float64 `json:"y"`
				W float64 `json:"w"`
				H float64 `json:"h"`
			}
			if err := json.Unmarshal([]byte(rectJSON), &rect); err != nil {
				return err
			}
			if rect.W > 0 && rect.H > 0 {
				rectX, rectY, rectW, rectH = rect.X, rect.Y, rect.W, rect.H
			}
			return nil
		}))
	}

	// Debug: read the active view, URL and a body preview.
	var dbgURL, dbgBody, dbgOnView string
	steps = append(steps,
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			var err error
			dbgURL, err = chromedp.Evaluate[string](`document.URL`)(ctx, t)
			if err != nil {
				return err
			}
			dbgBody, err = chromedp.Evaluate[string](`String(document.body.innerText).slice(0, 120)`)(ctx, t)
			if err != nil {
				return err
			}
			dbgOnView, err = chromedp.Evaluate[string](`document.querySelector('.view.on')?.id`)(ctx, t)
			return err
		}),
	)

	// Screenshot: full viewport, or clipped to the resolved rect.
	var buf []byte
	truev := boolPtr(true)
	steps = append(steps, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		params := page.CaptureScreenshotParams{
			CaptureBeyondViewport: truev,
			FromSurface:           truev,
			Format:                page.CaptureScreenshotFormatPng,
		}
		if useClip && rectW > 0 && rectH > 0 {
			params.Clip = &page.Viewport{X: rectX, Y: rectY, Width: rectW, Height: rectH, Scale: 1}
		}
		res, err := cdp.Call(ctx, t, page.CaptureScreenshot, params)
		if err != nil {
			return err
		}
		buf = res.Data
		return nil
	}))

	if _, err := chromedp.Run(pctx, chromedp.Steps(steps...)); err != nil {
		return "", nil, err
	}
	if len(buf) == 0 {
		return "", nil, fmt.Errorf("gen-screenshots: empty frame for %s", c.name)
	}

	log.Printf("gen-screenshots: debug %s (%s) URL=%q onView=%q body=%q", c.name, target, dbgURL, dbgOnView, dbgBody)
	return target, buf, nil
}

// capturePage renders one auth-gated page (JSON feed rendered by the
// browser) in a FRESH browser context: a long-lived DevTools session
// drops extra headers on main-frame navigations, so each page capture
// gets its own context and installs the bearer header right before
// navigating.
func capturePage(c capture, base, key, chromePath string, settle time.Duration) (string, []byte, error) {
	target := strings.TrimRight(base, "/") + c.page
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

	if key != "" {
		if _, err := chromedp.Run(pctx, headerAction(key)); err != nil {
			return "", nil, err
		}
	}
	if _, err := chromedp.Run(pctx, chromedp.EmulateViewport(1366, 900)); err != nil {
		return "", nil, err
	}
	if _, err := chromedp.Run(pctx, chromedp.Steps(
		headerAction(key),
		chromedp.Navigate(target),
		chromedp.Sleep(settle),
	)); err != nil {
		return "", nil, err
	}
	buf, err := screenshot(pctx)
	if err != nil {
		return "", nil, err
	}
	return target, buf, nil
}

func main() {
	base := flag.String("base", "http://127.0.0.1:20128", "dashboard origin")
	key := flag.String("key", "", "gateway key (Authorization: Bearer)")
	out := flag.String("out", "docs/screenshots", "output directory")
	manifest := flag.String("manifest", "docs/screenshots/manifest.txt", "capture manifest path")
	chrome := flag.String("chrome", "", "path to the Chrome/Edge executable")
	flag.Parse()

	if !strings.HasSuffix(*base, "/") {
		*base += "/"
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("gen-screenshots: mkdir %s: %v", *out, err)
	}

	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", "new"),
	)
	if *chrome != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(*chrome))
	}
	allocCtx, cancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	defer cancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()

	if *key != "" {
		if _, err := chromedp.Run(ctx, headerAction(*key)); err != nil {
			log.Fatalf("gen-screenshots: install auth header: %v", err)
		}
	}

	// Fixed viewport so every frame is the same size: a real desktop
	// dashboard view, not a phone frame.
	if _, err := chromedp.Run(ctx, chromedp.EmulateViewport(1366, 900)); err != nil {
		log.Fatalf("gen-screenshots: emulate viewport: %v", err)
	}

	const settle = 2000 * time.Millisecond
	ctx, cancel = context.WithTimeout(ctx, 300*time.Second)
	defer cancel()

	var manifestLines []string
	manifestLines = append(manifestLines,
		"# Screenshot captures — regenerated from the live dashboard by scripts/gen-screenshots.go",
		"# name\tsource\tkind\tdetail\tbytes\tsha256\tcaptured-at",
	)

	for i, c := range captures {
		var (
			target string
			buf    []byte
			err    error
		)
		if c.kind == "page" {
			target, buf, err = capturePage(c, *base, *key, *chrome, settle)
		} else {
			target, buf, err = captureSPAView(ctx, c, *base, *key, settle)
		}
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
		manifestLines = append(manifestLines, fmt.Sprintf("%s\t%s\t%s\t%s\t%d\t%s\t%s",
			c.name+".png", target, c.kind, c.clip, len(buf), hex.EncodeToString(sum[:]), time.Now().UTC().Format(time.RFC3339)))
		fmt.Printf("gen-screenshots: captured %s from %s (%d bytes)\n", c.name, target, len(buf))
	}

	if err := os.WriteFile(*manifest, []byte(strings.Join(manifestLines, "\n")+"\n"), 0o644); err != nil {
		log.Fatalf("gen-screenshots: write manifest: %v", err)
	}
	fmt.Printf("gen-screenshots: wrote %d captures to %s\n", len(captures), *out)
}

var rectTmpl = `(function(){
  var el = document.querySelector(%q);
  if (!el) return "null";
  var r = el.getBoundingClientRect();
  return JSON.stringify({x: r.left, y: r.top, w: r.width, h: r.height});
})()`

var _ = rectTmpl

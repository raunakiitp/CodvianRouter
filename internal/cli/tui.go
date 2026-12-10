// The terminal UI (lane G34 item 2): `codvian tui`.
//
// The TUI renders LIVE data fetched over HTTP from a running gateway:
// the provider feed (GET /api/providers), the liveness probe
// (GET /healthz), the redacted recent server log lines (GET /api/logs,
// admin scope — needs the operator key in the environment) and the
// route trace of the most recent request (GET /dashboard/trace). A
// section whose endpoint cannot be reached is reported as unavailable
// with the real transport error — nothing is invented to fill the
// screen.
//
// With an interactive terminal it refreshes every 2 seconds until
// Ctrl-C. Without a terminal (piped/redirected stdin) it renders one
// snapshot and exits, so scripts and tests get the same view without
// hanging. `codvian tui --help` prints usage and exits 0 without
// touching the terminal at all.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// tuiProvider is one row of the live provider feed (fields from the
// GET /api/providers payload; absent fields stay honestly empty).
type tuiProvider struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	WireFormat   string `json:"wire_format"`
	HealthStatus string `json:"health_status"`
	LastError    string `json:"last_error"`
}

// tuiSnapshot is one rendered frame's data, fetched live.
type tuiSnapshot struct {
	HealthStatus int
	HealthBody   string
	Providers    []tuiProvider
	Recent       []string
	RecentNote   string
	TraceStatus  int
	TraceNote    string
	FetchedAt    time.Time
	Errors       []string
}

// fetchTUISnapshot performs the live HTTP calls for one frame. Every
// failure is recorded, never swallowed.
func fetchTUISnapshot(gc *GatewayClient) tuiSnapshot {
	snap := tuiSnapshot{FetchedAt: time.Now()}
	if hc, err := gc.Do("GET", "/healthz", nil); err != nil {
		snap.Errors = append(snap.Errors, fmt.Sprintf("healthz: %v", err))
	} else {
		snap.HealthStatus = hc.Status
		snap.HealthBody = strings.TrimSpace(string(hc.Body))
	}
	if pr, err := gc.Do("GET", "/api/providers", nil); err != nil {
		snap.Errors = append(snap.Errors, fmt.Sprintf("providers: %v", err))
	} else if pr.Status != 200 {
		snap.Errors = append(snap.Errors, fmt.Sprintf("providers: HTTP %d", pr.Status))
	} else {
		var feed struct {
			Providers []tuiProvider `json:"providers"`
		}
		if err := json.Unmarshal(pr.Body, &feed); err != nil {
			snap.Errors = append(snap.Errors, fmt.Sprintf("providers: cannot decode feed: %v", err))
		} else {
			snap.Providers = feed.Providers
			sort.Slice(snap.Providers, func(i, j int) bool { return snap.Providers[i].ID < snap.Providers[j].ID })
		}
	}
	if lg, err := gc.Do("GET", "/api/logs?limit=10", nil); err != nil {
		snap.RecentNote = fmt.Sprintf("recent requests unavailable: %v", err)
	} else if lg.Status != 200 {
		snap.RecentNote = fmt.Sprintf("recent requests unavailable: HTTP %d (the admin scope needs the operator key in CODVIAN_ROUTER_GATEWAY_KEY or CODVIAN_ROUTER_API_KEY)", lg.Status)
	} else {
		var feed struct {
			Lines []struct {
				At   time.Time `json:"at"`
				Line string    `json:"line"`
			} `json:"lines"`
		}
		if err := json.Unmarshal(lg.Body, &feed); err != nil {
			snap.RecentNote = fmt.Sprintf("recent requests: cannot decode: %v", err)
		} else {
			for _, l := range feed.Lines {
				snap.Recent = append(snap.Recent, l.Line)
			}
			if len(snap.Recent) == 0 {
				snap.RecentNote = "no log lines captured yet"
			}
		}
	}
	if tr, err := gc.Do("GET", "/dashboard/trace", nil); err != nil {
		snap.TraceNote = fmt.Sprintf("trace unavailable: %v", err)
	} else {
		snap.TraceStatus = tr.Status
		if tr.Status == 200 {
			body := strings.TrimSpace(string(tr.Body))
			if len(body) > 200 {
				body = body[:200] + "…"
			}
			snap.TraceNote = body
		} else {
			snap.TraceNote = fmt.Sprintf("HTTP %d", tr.Status)
		}
	}
	return snap
}

// renderTUI writes one frame to w. live selects the alternate-screen
// clear used in the refresh loop (never on a one-shot snapshot).
func renderTUI(w io.Writer, snap tuiSnapshot, live bool) {
	var b strings.Builder
	if live {
		b.WriteString("\033[H\033[2J")
	}
	fmt.Fprintf(&b, "codvian tui — live gateway view (fetched %s)\n", snap.FetchedAt.Format("15:04:05"))
	b.WriteString("════ health ════\n")
	if snap.HealthStatus == 0 && snap.HealthBody == "" {
		b.WriteString("  healthz unreachable\n")
	} else {
		fmt.Fprintf(&b, "  /healthz → HTTP %d %s\n", snap.HealthStatus, snap.HealthBody)
	}
	b.WriteString("════ providers ════\n")
	if len(snap.Providers) == 0 {
		b.WriteString("  (no providers in the live feed)\n")
	}
	for _, p := range snap.Providers {
		state := "disabled"
		if p.Enabled {
			state = "enabled"
		}
		line := fmt.Sprintf("  %-24s %-8s %-10s health=%s", p.ID, state, p.WireFormat, p.HealthStatus)
		if p.LastError != "" {
			line += " last_error=" + p.LastError
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("════ recent requests ════\n")
	for _, l := range snap.Recent {
		fmt.Fprintf(&b, "  %s\n", l)
	}
	if snap.RecentNote != "" {
		fmt.Fprintf(&b, "  %s\n", snap.RecentNote)
	}
	b.WriteString("════ last request trace ════\n")
	if snap.TraceNote != "" {
		fmt.Fprintf(&b, "  %s\n", snap.TraceNote)
	}
	if len(snap.Errors) > 0 {
		b.WriteString("════ fetch errors ════\n")
		for _, e := range snap.Errors {
			fmt.Fprintf(&b, "  %s\n", e)
		}
	}
	io.WriteString(w, b.String())
}

// stdinIsTerminal reports whether stdin is an interactive terminal
// (character device) — the refresh loop only runs when it is.
func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// RunTUI is the `codvian tui` entry point.
func RunTUI(opts CLIOptions, args []string) int {
	out := opts.outw()
	args, configPath := consumeGlobalFlags(args)
	if configPath != "" {
		opts.ConfigPath = configPath
	}
	for _, a := range args {
		if a == "--help" || a == "-h" {
			fmt.Fprintf(out, `codvian tui — terminal UI over the live gateway

Usage:
  codvian tui [--config PATH]

Renders LIVE data from the running gateway: the provider feed
(GET /api/providers), the liveness probe (GET /healthz), the recent
redacted server log lines (GET /api/logs — admin scope, needs the
operator key in CODVIAN_ROUTER_GATEWAY_KEY or CODVIAN_ROUTER_API_KEY)
and the route trace of the most recent request (GET /dashboard/trace).

With a terminal it refreshes every 2 seconds until Ctrl-C. Without a
terminal it renders one snapshot and exits, so it is safe to pipe.
`)
			return 0
		}
	}
	gc, _, path, err := gatewayClientFor(opts)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian tui: cannot load config %s: %v\n", path, err)
		return 1
	}
	interval := 2 * time.Second
	for _, a := range args {
		if strings.HasPrefix(a, "--interval=") {
			if d, err := time.ParseDuration(strings.TrimPrefix(a, "--interval=")); err == nil && d > 0 {
				interval = d
			}
		}
	}
	if stdinIsTerminal() && opts.In == nil {
		fmt.Fprintf(out, "codvian tui: refreshing every %s — Ctrl-C to quit\n", interval)
		for {
			renderTUI(out, fetchTUISnapshot(gc), true)
			time.Sleep(interval)
		}
	}
	renderTUI(out, fetchTUISnapshot(gc), false)
	return 0
}

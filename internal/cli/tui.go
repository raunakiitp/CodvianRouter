// The terminal UI (lane G34 item 2): `codvian tui`.
//
// The TUI renders LIVE data fetched over HTTP from a running gateway:
// the provider feed (GET /api/providers), the liveness probe
// (GET /healthz), the redacted recent server log lines (GET /api/logs,
// admin scope — needs the operator key in the environment) and the
// route trace of the most recent request (GET /dashboard/trace), plus
// the gateway keys (GET /dashboard/tokens) and the live routing
// strategies (GET /dashboard/strategies). A section whose endpoint
// cannot be reached is reported as unavailable with the real transport
// error — nothing is invented to fill the screen.
//
// With an interactive terminal it enters a keyboard-driven loop:
//   - 1-6 switch views, Left/Right (or h/l) move between views,
//   - Up/Down (or j/k) scroll within the current view,
//   - r re-fetches and re-renders live data, q or Ctrl-C quits.
//
// Every render re-fetches all endpoints, so the screen always shows
// current router state. Without a terminal (piped/redirected stdin) it
// renders one overview snapshot and exits, so scripts and tests get the
// same view without hanging. `codvian tui --help` prints usage and
// exits 0 without touching the terminal at all.
package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// tuiView is one screen of the TUI.
type tuiView int

const (
	viewOverview tuiView = iota
	viewProviders
	viewLogs
	viewTrace
	viewKeys
	viewStrategies
	numTuiViews
)

// viewLabel returns the short label shown in the TUI status line.
func (v tuiView) viewLabel() string {
	switch v {
	case viewOverview:
		return "overview"
	case viewProviders:
		return "providers"
	case viewLogs:
		return "recent requests"
	case viewTrace:
		return "last trace"
	case viewKeys:
		return "gateway keys"
	case viewStrategies:
		return "routing strategies"
	}
	return "?"
}

// viewSelectLabel returns the one-line help text mapping digits to views.
func viewSelectLabel() string {
	return "1=overview 2=providers 3=recent 4=trace 5=keys 6=strategies"
}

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

// tuiKey is one masked gateway key record from GET /dashboard/tokens.
type tuiKey struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Scopes   []string `json:"scopes"`
	Budget   float64  `json:"budget_usd"`
	Expired  bool     `json:"expired"`
	Disabled bool     `json:"disabled"`
}

// tuiChain is one model -> strategy row from GET /dashboard/strategies.
type tuiChain struct {
	Model    string `json:"model"`
	Strategy string `json:"strategy"`
}

// tuiStrategies is the live routing-strategies summary.
type tuiStrategies struct {
	Global         string
	DeadlineBudget int64
	Chains         []tuiChain
	PricedModels   int
	LastStrategy   string
	LastModel      string
	LastProvider   string
}

// tuiSnapshot is one rendered frame's data, fetched live.
type tuiSnapshot struct {
	FetchedAt      time.Time
	Errors         []string
	HealthStatus   int
	HealthBody     string
	Providers      []tuiProvider
	Recent         []string
	RecentNote     string
	TraceStatus    int
	TraceNote      string
	Keys           []tuiKey
	KeysNote       string
	Strategies     *tuiStrategies
	StrategiesNote string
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
	keys, keysNote := fetchKeys(gc)
	snap.Keys = keys
	snap.KeysNote = keysNote
	strat, stratNote := fetchStrategies(gc)
	snap.Strategies = strat
	snap.StrategiesNote = stratNote
	return snap
}

// fetchKeys returns the live gateway keys from GET /dashboard/tokens.
func fetchKeys(gc *GatewayClient) ([]tuiKey, string) {
	tr, err := gc.Do("GET", "/dashboard/tokens", nil)
	if err != nil {
		return nil, fmt.Sprintf("keys: %v", err)
	}
	if tr.Status != 200 {
		return nil, fmt.Sprintf("keys: HTTP %d", tr.Status)
	}
	var feed struct {
		Keys []struct {
			ID       string   `json:"id"`
			Name     string   `json:"name"`
			Scopes   []string `json:"scopes"`
			Budget   float64  `json:"budget_usd"`
			Expired  bool     `json:"expired"`
			Disabled bool     `json:"disabled"`
		} `json:"keys"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(tr.Body, &feed); err != nil {
		return nil, fmt.Sprintf("keys: cannot decode: %v", err)
	}
	keys := make([]tuiKey, 0, len(feed.Keys))
	for _, k := range feed.Keys {
		keys = append(keys, tuiKey{
			ID:       k.ID,
			Name:     k.Name,
			Scopes:   k.Scopes,
			Budget:   k.Budget,
			Expired:  k.Expired,
			Disabled: k.Disabled,
		})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].ID < keys[j].ID })
	if len(keys) == 0 {
		return keys, "no gateway keys configured"
	}
	return keys, ""
}

// fetchStrategies returns the live routing strategies from
// GET /dashboard/strategies.
func fetchStrategies(gc *GatewayClient) (*tuiStrategies, string) {
	tr, err := gc.Do("GET", "/dashboard/strategies", nil)
	if err != nil {
		return nil, fmt.Sprintf("strategies: %v", err)
	}
	if tr.Status != 200 {
		return nil, fmt.Sprintf("strategies: HTTP %d", tr.Status)
	}
	var feed struct {
		Global         string `json:"global_strategy"`
		DeadlineBudget int64  `json:"deadline_budget_ms"`
		PricedModels   int    `json:"priced_models"`
		Chains         []struct {
			// "strategy" in the feed is the per-model override only: blank
			// when no override is set. Decode "effective_strategy", the
			// strategy actually applied (override or the global fallback),
			// so the view never renders blank rows.
			Model string `json:"model"`
			// "strategy" in the feed is the per-model override only: blank
			// when no override is set. Decode "effective_strategy", the
			// strategy actually applied (override or the global fallback),
			// so the view never renders blank rows.
			Strategy string `json:"effective_strategy"`
		} `json:"chains"`
		Last *struct {
			Strategy string `json:"strategy"`
			Model    string `json:"model"`
			Provider string `json:"provider"`
		} `json:"last"`
	}
	if err := json.Unmarshal(tr.Body, &feed); err != nil {
		return nil, fmt.Sprintf("strategies: cannot decode: %v", err)
	}
	s := &tuiStrategies{
		Global:         feed.Global,
		DeadlineBudget: feed.DeadlineBudget,
		PricedModels:   feed.PricedModels,
		Chains:         []tuiChain{},
	}
	for _, c := range feed.Chains {
		s.Chains = append(s.Chains, tuiChain{Model: c.Model, Strategy: c.Strategy})
	}
	if feed.Last != nil {
		s.LastStrategy = feed.Last.Strategy
		s.LastModel = feed.Last.Model
		s.LastProvider = feed.Last.Provider
	}
	return s, ""
}

// renderView writes one frame's view to w.
func renderView(w io.Writer, v tuiView, snap tuiSnapshot, scroll int) {
	var b strings.Builder
	fmt.Fprintf(&b, "codvian tui — live gateway view (fetched %s)\n", snap.FetchedAt.Format("15:04:05"))
	fmt.Fprintf(&b, "view: %-18s  %s\n", v.viewLabel(), viewSelectLabel())
	if len(snap.Errors) > 0 {
		b.WriteString("════ fetch errors ════\n")
		for _, e := range snap.Errors {
			fmt.Fprintf(&b, "  %s\n", e)
		}
	}
	switch v {
	case viewOverview:
		renderOverview(&b, snap)
	case viewProviders:
		renderProviders(&b, snap, scroll)
	case viewLogs:
		renderLogs(&b, snap, scroll)
	case viewTrace:
		renderTrace(&b, snap)
	case viewKeys:
		renderKeys(&b, snap)
	case viewStrategies:
		renderStrategies(&b, snap)
	}
	io.WriteString(w, b.String())
}

// renderOverview is the default screen: health, providers, recent and
// trace in one compact view.
func renderOverview(b *strings.Builder, snap tuiSnapshot) {
	b.WriteString("════ health ════\n")
	if snap.HealthStatus == 0 && snap.HealthBody == "" {
		b.WriteString("  healthz unreachable\n")
	} else {
		fmt.Fprintf(b, "  /healthz → HTTP %d %s\n", snap.HealthStatus, snap.HealthBody)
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
	if len(snap.Recent) == 0 && snap.RecentNote == "" {
		b.WriteString("  (no recent requests)\n")
	}
	for _, l := range snap.Recent {
		fmt.Fprintf(b, "  %s\n", l)
	}
	if snap.RecentNote != "" {
		fmt.Fprintf(b, "  %s\n", snap.RecentNote)
	}
	b.WriteString("════ last request trace ════\n")
	if snap.TraceNote != "" {
		fmt.Fprintf(b, "  %s\n", snap.TraceNote)
	} else {
		b.WriteString("  (no trace)\n")
	}
}

// renderProviders shows the full live provider table.
func renderProviders(b *strings.Builder, snap tuiSnapshot, scroll int) {
	b.WriteString("════ providers (live feed) ════\n")
	if len(snap.Providers) == 0 {
		b.WriteString("  (no providers in the live feed)\n")
		return
	}
	fmt.Fprintf(b, "  %-24s %-8s %-10s %-10s %s\n", "id", "state", "wire", "health", "last_error")
	start := scroll
	if start < 0 {
		start = 0
	}
	if start > len(snap.Providers) {
		start = len(snap.Providers)
	}
	for i := start; i < len(snap.Providers); i++ {
		p := snap.Providers[i]
		state := "disabled"
		if p.Enabled {
			state = "enabled"
		}
		fmt.Fprintf(b, "  %-24s %-8s %-10s %-10s %s\n", p.ID, state, p.WireFormat, p.HealthStatus, p.LastError)
	}
}

// renderLogs shows the live recent-request log lines.
func renderLogs(b *strings.Builder, snap tuiSnapshot, scroll int) {
	b.WriteString("════ recent requests (live log feed) ════\n")
	if len(snap.Recent) == 0 {
		if snap.RecentNote != "" {
			fmt.Fprintf(b, "  %s\n", snap.RecentNote)
		} else {
			b.WriteString("  (no recent requests)\n")
		}
		return
	}
	start := scroll
	if start < 0 {
		start = 0
	}
	if start > len(snap.Recent) {
		start = len(snap.Recent)
	}
	for i := start; i < len(snap.Recent); i++ {
		fmt.Fprintf(b, "  %d. %s\n", i+1, snap.Recent[i])
	}
	if snap.RecentNote != "" {
		fmt.Fprintf(b, "  %s\n", snap.RecentNote)
	}
}

// renderTrace shows the live route trace of the last request.
func renderTrace(b *strings.Builder, snap tuiSnapshot) {
	b.WriteString("════ last request trace ════\n")
	if snap.TraceNote != "" {
		fmt.Fprintf(b, "  %s\n", snap.TraceNote)
	} else {
		b.WriteString("  (no trace)\n")
	}
	if snap.TraceStatus != 0 {
		fmt.Fprintf(b, "  trace endpoint: HTTP %d\n", snap.TraceStatus)
	}
}

// renderKeys shows the live gateway keys from /dashboard/tokens.
func renderKeys(b *strings.Builder, snap tuiSnapshot) {
	b.WriteString("════ gateway keys (live) ════\n")
	if snap.KeysNote != "" {
		fmt.Fprintf(b, "  %s\n", snap.KeysNote)
	}
	if len(snap.Keys) == 0 {
		return
	}
	fmt.Fprintf(b, "  %-20s %-16s %-12s %s\n", "id", "name", "scopes", "budget")
	for _, k := range snap.Keys {
		fmt.Fprintf(b, "  %-20s %-16s %-12s %g\n", k.ID, k.Name, strings.Join(k.Scopes, ","), k.Budget)
		if k.Expired {
			fmt.Fprintf(b, "      [expired]\n")
		}
		if k.Disabled {
			fmt.Fprintf(b, "      [disabled]\n")
		}
	}
}

// renderStrategies shows the live routing strategies from
// /dashboard/strategies.
func renderStrategies(b *strings.Builder, snap tuiSnapshot) {
	b.WriteString("════ routing strategies (live) ════\n")
	if snap.StrategiesNote != "" {
		fmt.Fprintf(b, "  %s\n", snap.StrategiesNote)
	}
	s := snap.Strategies
	if s == nil {
		b.WriteString("  (no strategy data)\n")
		return
	}
	fmt.Fprintf(b, "  global strategy: %s\n", s.Global)
	if s.DeadlineBudget > 0 {
		fmt.Fprintf(b, "  deadline budget: %d ms\n", s.DeadlineBudget)
	}
	fmt.Fprintf(b, "  priced models: %d\n", s.PricedModels)
	if len(s.Chains) == 0 {
		b.WriteString("  (no per-model chains)\n")
	} else {
		b.WriteString("  per-model chains:\n")
		for _, c := range s.Chains {
			fmt.Fprintf(b, "    %-40s %s\n", c.Model, c.Strategy)
		}
	}
	if s.LastStrategy != "" {
		fmt.Fprintf(b, "  last route: strategy=%s model=%s provider=%s\n", s.LastStrategy, s.LastModel, s.LastProvider)
	}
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

// tuiModel is the keyboard-navigation state of the interactive TUI.
type tuiModel struct {
	view    tuiView
	scroll  int
	quit    bool
	refresh bool
}

// applyKey applies one normalized keypress to the navigation model.
func (m *tuiModel) applyKey(k string) {
	switch k {
	case "q", "Q", "\u0003": // q or Ctrl-C
		m.quit = true
	case "r", "R":
		m.refresh = true
	case "Up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "Down", "j":
		m.scroll++
	case "Left", "h":
		if m.view > 0 {
			m.view--
			m.scroll = 0
		}
	case "Right", "l":
		if m.view < numTuiViews-1 {
			m.view++
			m.scroll = 0
		}
	default:
		if len(k) == 1 {
			switch k[0] {
			case '1':
				m.view, m.scroll = viewOverview, 0
			case '2':
				m.view, m.scroll = viewProviders, 0
			case '3':
				m.view, m.scroll = viewLogs, 0
			case '4':
				m.view, m.scroll = viewTrace, 0
			case '5':
				m.view, m.scroll = viewKeys, 0
			case '6':
				m.view, m.scroll = viewStrategies, 0
			}
		}
	}
}

// tuiReadKey is the key/tick source runTUIInteractive reads from. It is
// a variable so tests can drive the refresh loop without a terminal:
// a timed-refresh tick arrives as ("", nil).
var tuiReadKey = readKey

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
and the route trace of the most recent request (GET /dashboard/trace),
plus gateway keys (GET /dashboard/tokens) and routing strategies
(GET /dashboard/strategies). Nothing displayed is invented; a section
whose endpoint cannot be reached reports the real transport error.

With a terminal it opens a keyboard-driven live view:
  %s
  q/Ctrl-C quit, r re-fetches live data, arrows scroll within a view.
Without a terminal it renders one snapshot and exits, so it is safe to
pipe.
`, viewSelectLabel())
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
		return runTUIInteractive(os.Stdin, out, gc, interval)
	}
	renderTUI(out, fetchTUISnapshot(gc), false, viewOverview, 0)
	return 0
}

// renderTUI writes one frame to w. live selects the alternate-screen
// clear used in the refresh loop (never on a one-shot snapshot).
func renderTUI(w io.Writer, snap tuiSnapshot, live bool, view tuiView, scroll int) {
	var b strings.Builder
	if live {
		b.WriteString("\033[H\033[2J")
	}
	renderView(&b, view, snap, scroll)
	io.WriteString(w, b.String())
}

// tuiWrapReader wraps the interactive loop's stdin in a single
// bufio.Reader for the whole session: readKey is fed one reader and
// must never construct one per call (a fresh reader would discard
// lookahead already pulled from the stream). It is a variable so the
// wrap-once contract can be tested.
var tuiWrapReader = func(in io.Reader) *bufio.Reader { return bufio.NewReader(in) }

// runTUIInteractive runs the keyboard-driven live view loop. Every
// frame re-fetches all endpoints, so the screen always shows current
// router state; when no key arrives within interval the loop ticks and
// re-renders on a timer instead of blocking on readKey forever.
func runTUIInteractive(in io.Reader, out io.Writer, gc *GatewayClient, interval time.Duration) int {
	// Put the terminal the keys come from into raw mode, not
	// necessarily os.Stdin: tests drive the loop through a PTY slave.
	fd := os.Stdin.Fd()
	if f, ok := in.(*os.File); ok {
		fd = f.Fd()
	}
	restore, err := enterRawModeFD(fd, interval)
	if err == nil {
		defer func() { _ = restore() }()
	}
	// Hide the cursor while the live view runs; restore on exit.
	fmt.Fprintf(out, "\033[?25l")
	defer fmt.Fprintf(out, "\033[?25h")

	model := tuiModel{view: viewOverview}
	input := tuiWrapReader(in)
	for {
		// Every frame re-fetches all endpoints, so the screen always
		// shows current router state.
		snap := fetchTUISnapshot(gc)
		fmt.Fprintf(out, "\033[H\033[2J")
		renderTUI(out, snap, true, model.view, model.scroll)
		if model.quit {
			return 0
		}
		k, err := tuiReadKey(input, interval)
		if err != nil {
			// A real read error (the terminal closed, say) ends the
			// loop; continuing would spin on the same error. EOF is a
			// clean shutdown, anything else is a non-zero exit.
			if err == io.EOF {
				return 0
			}
			return 1
		}
		if k == "" {
			// Timed-refresh tick: interval elapsed with no keypress,
			// so the loop re-fetches and re-renders without waiting
			// for a key.
			continue
		}
		model.applyKey(k)
	}
}

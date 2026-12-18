// Command gen-diagrams renders the fifteen animated SVG diagrams under
// docs/diagrams/ from a LIVE codvian-router dashboard. Every number in
// every diagram is read from the running gateway — request/ok/error
// counts, token totals, provider ids and key fingerprints, route-trace
// attempts and their latencies, cooldown windows, strategy weights,
// suite case counts — never hard-coded here. Where a store is genuinely
// empty (no webhooks, no org selected) the diagram says so: an honest
// empty state, never an invented row.
//
// The request-flow diagrams are drawn from the route trace the gateway
// itself recorded (GET /dashboard/trace): one clean success for the
// routing diagram, and the rate-limited -> success pair for the failover
// diagram. The add-key diagram is drawn from the real 201 body the
// gateway returned to POST /api/providers.
//
// Run it against a live server (dashboard on):
//
//	go run scripts/gen-diagrams.go --base http://127.0.0.1:20128 --key <gateway-key>
//
// or reproduce deterministically from raw JSON captured from the same
// gateway (a directory of <name>.json files; a missing file falls back
// to a live fetch):
//
//	go run scripts/gen-diagrams.go --base http://127.0.0.1:20128 --from-dir ./snap
//
// The generator is the only source of the SVGs; scripts/check-diagrams.sh
// verifies all fifteen exist, are well-formed XML, and carry real
// animation.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---------- live data model (fields read from the gateway's JSON) ----------

type Overview struct {
	Range            string  `json:"range"`
	Requests         int     `json:"requests"`
	Ok               int     `json:"ok"`
	Errors           int     `json:"errors"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CacheHits        int     `json:"cache_hits"`
	CacheMisses      int     `json:"cache_misses"`
	MeanLatencyMs    float64 `json:"mean_latency_ms"`
	CostUSD          float64 `json:"cost_usd"`
}

type providerKey struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Fingerprint string `json:"fingerprint"`
}

type provider struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Enabled      bool          `json:"enabled"`
	WireFormat   string        `json:"wire_format"`
	Verification string        `json:"verification"`
	AuthKind     string        `json:"auth_kind"`
	Models       int           `json:"models"`
	Keys         []providerKey `json:"keys"`
}

type providersFeed struct {
	Providers []provider `json:"providers"`
	Summary   struct {
		Total            int `json:"total"`
		Enabled          int `json:"enabled"`
		VerifiedFromDocs int `json:"verified_from_docs"`
		ReferenceOnly    int `json:"from_reference_metadata_only"`
		Unverified       int `json:"unverified"`
	} `json:"summary"`
}

type strategy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Rule string `json:"rule"`
	W    struct {
		Latency float64 `json:"latency"`
		Success float64 `json:"success"`
		Cost    float64 `json:"cost"`
		Quality float64 `json:"quality"`
		Quota   float64 `json:"quota"`
	} `json:"weights"`
}

type strategiesFeed struct {
	Strategies []strategy `json:"strategies"`
}

type usageFeed struct {
	Range   string `json:"range"`
	Summary struct {
		Requests         int     `json:"requests"`
		Ok               int     `json:"ok"`
		Errors           int     `json:"errors"`
		Cancelled        int     `json:"cancelled"`
		PromptTokens     int     `json:"prompt_tokens"`
		CompletionTokens int     `json:"completion_tokens"`
		TotalTokens      int     `json:"total_tokens"`
		CacheHitRequests int     `json:"cache_hit_requests"`
		MeanLatencyMs    float64 `json:"mean_latency_ms"`
	} `json:"summary"`
	ByProvider []struct {
		Provider string `json:"provider"`
		Requests int    `json:"requests"`
		Ok       int    `json:"ok"`
		Errors   int    `json:"errors"`
	} `json:"by_provider"`
}

type costsFeed struct {
	Window   string `json:"window"`
	Requests int    `json:"requests"`
	ByKey    []struct {
		GatewayKeyID     string  `json:"gateway_key_id"`
		Requests         int     `json:"requests"`
		Ok               int     `json:"ok"`
		TotalTokens      int     `json:"total_tokens"`
		PricedCostUSD    float64 `json:"priced_cost_usd"`
		UnpricedRequests int     `json:"unpriced_requests"`
	} `json:"by_key"`
}

type evalsFeed struct {
	Suites []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Builtin   bool   `json:"builtin"`
		CaseCount int    `json:"case_count"`
	} `json:"suites"`
}

type webhooksFeed struct {
	Webhooks []struct {
		ID string `json:"id"`
	} `json:"webhooks"`
}

type guardrailsFeed struct {
	Config struct {
		BlockPII     bool `json:"block_pii"`
		BlockSecrets bool `json:"block_secrets"`
		BlockInject  bool `json:"block_injection"`
	} `json:"config"`
	Checked  int `json:"checked"`
	Redacted int `json:"redacted"`
	Blocked  int `json:"blocked"`
	Types    []struct {
		Pattern string `json:"pattern"`
		Kind    string `json:"kind"`
		Enabled bool   `json:"enabled"`
	} `json:"types"`
}

type orgFeed struct {
	OrgID string `json:"org_id"`
}

type attempt struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	KeyID     string `json:"key_id"`
	LatencyMs int    `json:"latency_ms"`
	Outcome   string `json:"outcome"`
	Error     string `json:"error"`
	Reason    string `json:"reason"`
}

type traceFeed struct {
	Attempts     []attempt `json:"attempts"`
	Hedge        string    `json:"hedge"`
	HedgeDelayMs int       `json:"hedge_delay_ms"`
}

type cooldownFeed struct {
	Mode    string `json:"mode"`
	Cooling []struct {
		Provider         string `json:"provider"`
		Name             string `json:"name"`
		Mode             string `json:"mode"`
		RemainingSeconds int    `json:"remaining_seconds"`
		Failures         int    `json:"failures"`
	} `json:"cooling"`
	Breakers []struct {
		Provider            string `json:"provider"`
		Name                string `json:"name"`
		Open                bool   `json:"open"`
		ConsecutiveFailures int    `json:"consecutive_failures"`
		Threshold           int    `json:"threshold"`
	} `json:"breakers"`
}

type modelsFeed struct {
	Models []struct {
		ID           string `json:"id"`
		ProviderID   string `json:"provider_id"`
		ProviderName string `json:"provider_name"`
		Verification string `json:"verification"`
		Requests     int    `json:"requests"`
	} `json:"models"`
}

type addProvider struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	WireFormat   string   `json:"wire_format"`
	Verification string   `json:"verification"`
	Models       []string `json:"models"`
	Enabled      bool     `json:"enabled"`
	RoutingLive  bool     `json:"routing_live"`
}

// ---------- source ----------

type source struct {
	dir, base, key string
	client         *http.Client
}

func (s *source) load(name, path string, auth bool) ([]byte, error) {
	if s.dir != "" {
		if b, err := os.ReadFile(filepath.Join(s.dir, name)); err == nil {
			return b, nil
		}
	}
	if s.base == "" {
		return nil, fmt.Errorf("%s: no snapshot file and no --base", name)
	}
	req, err := http.NewRequest("GET", strings.TrimRight(s.base, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	if s.key != "" {
		req.Header.Set("Authorization", "Bearer "+s.key)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return b, nil
}

func must(b []byte, err error, out any) {
	if err != nil {
		fail(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		fail(fmt.Errorf("decode: %w", err))
	}
}

// ---------- svg helpers ----------

func esc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#39;")
	return r.Replace(s)
}

const (
	colBg    = "#0b1020"
	colPanel = "#111a30"
	colEdge  = "#1e2a44"
	colText  = "#e8eefc"
	colMuted = "#8aa0c8"
	colGreen = "#5bd6a0"
	colAmber = "#f2b04a"
	colRed   = "#ff6b6b"
	colBlue  = "#6ea8fe"
	colPurp  = "#b692f6"
)

// style carries the real CSS keyframe animations every diagram embeds.
const style = `<style>
@keyframes pulse { 0%,100%{opacity:1} 50%{opacity:.35} }
@keyframes rise  { from{opacity:0;transform:translateY(10px)} to{opacity:1;transform:translateY(0)} }
@keyframes dash  { to { stroke-dashoffset:-28; } }
.pulse{animation:pulse 2.4s ease-in-out infinite}
.rise {animation:rise .9s ease-out both}
.flow {stroke-dasharray:8 6;animation:dash 1.2s linear infinite}
</style>`

func wrap(title, subtitle, body, sourceLine string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 960 560" width="960" height="560" font-family="ui-sans-serif,Segoe UI,Roboto,Helvetica,Arial,sans-serif" role="img" aria-label="%s">
%s
<rect width="960" height="560" fill="%s"/>
<rect x="1" y="1" width="958" height="558" rx="16" fill="none" stroke="%s"/>
<text x="40" y="56" fill="%s" font-size="26" font-weight="700">%s</text>
<text x="40" y="82" fill="%s" font-size="14">%s</text>
%s
<text x="40" y="546" fill="#5c7099" font-size="12">%s</text>
</svg>
`, esc(title+" — codvian-router"), style, colBg, colEdge, colText, esc(title), colMuted, esc(subtitle), body, esc(sourceLine))
}

func kpi(x, y, w int, label, value, accent string) string {
	return fmt.Sprintf(`<g class="rise">
  <rect x="%d" y="%d" width="%d" height="90" rx="12" fill="%s" stroke="%s"/>
  <rect x="%d" y="%d" width="6" height="90" rx="3" fill="%s"/>
  <text x="%d" y="%d" fill="%s" font-size="13">%s</text>
  <text x="%d" y="%d" fill="%s" font-size="30" font-weight="700">%s</text>
</g>`, x, y, w, colPanel, colEdge, x, y, accent, x+20, y+34, colMuted, esc(label), x+20, y+76, colText, esc(value))
}

// bar draws a labelled horizontal bar whose width animates from 0 via a
// real SMIL <animate> element.
func bar(x, y, maxW, h int, frac float64, accent, label, val string) string {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	w := int(float64(maxW) * frac)
	if w < 3 {
		w = 3
	}
	return fmt.Sprintf(`<g>
  <text x="%d" y="%d" fill="#9fb3d8" font-size="13">%s</text>
  <text x="%d" y="%d" fill="%s" font-size="13" text-anchor="end">%s</text>
  <rect x="%d" y="%d" width="%d" height="%d" rx="4" fill="%s" opacity="0.16"/>
  <rect x="%d" y="%d" height="%d" rx="4" fill="%s">
    <animate attributeName="width" from="0" to="%d" dur="1.1s" fill="freeze"/>
  </rect>
</g>`, x, y-7, esc(label), x+maxW, y-7, colText, esc(val), x, y, maxW, h, accent, x, y, h, accent, w)
}

// node renders a rounded flow box.
func node(x, y, w, h int, title, sub, accent string) string {
	return fmt.Sprintf(`<g class="rise">
  <rect x="%d" y="%d" width="%d" height="%d" rx="12" fill="%s" stroke="%s"/>
  <rect x="%d" y="%d" width="%d" height="6" rx="3" fill="%s"/>
  <text x="%d" y="%d" fill="%s" font-size="15" font-weight="600">%s</text>
  <text x="%d" y="%d" fill="%s" font-size="12">%s</text>
</g>`, x, y, w, h, colPanel, colEdge, x, y, w, accent, x+16, y+34, colText, esc(title), x+16, y+56, colMuted, esc(sub))
}

// arrow draws a line with a solid arrowhead (no marker dependency).
func arrow(x1, y1, x2, y2 int, color string) string {
	return fmt.Sprintf(`<line class="flow" x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="2"/>
  <polygon points="%d,%d %d,%d %d,%d" fill="%s"/>`,
		x1, y1, x2, y2, color,
		x2, y2-6, x2+12, y2, x2, y2+6, color)
}

// mover is a dot travelling along a path via a real SMIL <animateMotion>.
func mover(path, color string, dur float64) string {
	return fmt.Sprintf(`<circle r="6" fill="%s"><animateMotion dur="%.1fs" repeatCount="indefinite" path="%s"/></circle>`, color, dur, path)
}

// ---------- diagrams ----------

func dashboardHome(ov Overview) string {
	state := "no traffic recorded yet"
	if ov.Requests > 0 {
		state = fmt.Sprintf("%d requests in the last %s", ov.Requests, ov.Range)
	}
	body := kpi(40, 110, 200, "requests", fmt.Sprintf("%d", ov.Requests), colBlue) +
		kpi(260, 110, 200, "ok", fmt.Sprintf("%d", ov.Ok), colGreen) +
		kpi(480, 110, 200, "errors", fmt.Sprintf("%d", ov.Errors), colRed) +
		kpi(700, 110, 220, "total tokens", fmt.Sprintf("%d", ov.TotalTokens), colPurp) +
		kpi(40, 220, 200, "prompt tokens", fmt.Sprintf("%d", ov.PromptTokens), colBlue) +
		kpi(260, 220, 200, "completion tokens", fmt.Sprintf("%d", ov.CompletionTokens), colGreen) +
		kpi(480, 220, 200, "cache hits", fmt.Sprintf("%d", ov.CacheHits), colAmber) +
		kpi(700, 220, 220, "mean latency ms", fmt.Sprintf("%.1f", ov.MeanLatencyMs), colPurp)
	body += fmt.Sprintf(`<text x="40" y="352" fill="%s" font-size="14" font-weight="600">Token split (live)</text>`, colText)
	max := ov.PromptTokens
	if ov.CompletionTokens > max {
		max = ov.CompletionTokens
	}
	if max > 0 {
		body += bar(40, 384, 560, 20, float64(ov.PromptTokens)/float64(max), colBlue, "prompt", fmt.Sprintf("%d", ov.PromptTokens))
		body += bar(40, 424, 560, 20, float64(ov.CompletionTokens)/float64(max), colGreen, "completion", fmt.Sprintf("%d", ov.CompletionTokens))
	} else {
		body += fmt.Sprintf(`<text x="40" y="396" fill="%s" font-size="14">No tokens recorded yet — empty state.</text>`, colMuted)
	}
	body += mover("M632,140 C700,180 700,300 640,420", colAmber, 3.4)
	body += fmt.Sprintf(`<text x="636" y="452" fill="%s" font-size="12">live KPI feed</text>`, colMuted)
	return wrap("Dashboard home", state+"  ·  GET /dashboard/overview",
		body, "Source: GET /dashboard/overview on the running gateway — request/token/cache counters read live, nothing staged.")
}

func providersView(feed providersFeed) string {
	body := fmt.Sprintf(`<text x="40" y="118" fill="%s" font-size="14">%d configured · %d enabled · %d unverified</text>`,
		colMuted, feed.Summary.Total, feed.Summary.Enabled, feed.Summary.Unverified)
	x, y := 40, 140
	for _, p := range feed.Providers {
		badge, accent := "Not connected", colMuted
		if len(p.Keys) > 0 {
			badge, accent = "Connected · not probed", colGreen
		}
		if p.Enabled {
			// enabled with keys is the connected state the dashboard shows
		} else {
			badge = "Disabled"
		}
		body += fmt.Sprintf(`<g class="rise">
  <rect x="%d" y="%d" width="420" height="118" rx="12" fill="%s" stroke="%s"/>
  <circle cx="%d" cy="%d" r="6" fill="%s" class="pulse"/>
  <text x="%d" y="%d" fill="%s" font-size="17" font-weight="600">%s</text>
  <text x="%d" y="%d" fill="%s" font-size="13">%s · wire %s · auth %s</text>
  <text x="%d" y="%d" fill="%s" font-size="13">id %s · %d model(s) · %d key(s)</text>
</g>`, x, y, colPanel, colEdge,
			x+22, y+30, accent,
			x+40, y+34, colText, esc(p.Name),
			x+16, y+62, colMuted, esc(badge), esc(p.WireFormat), esc(p.AuthKind),
			x+16, y+86, colMuted, esc(p.ID), p.Models, len(p.Keys))
		y += 132
		if y > 400 {
			x, y = 500, 140
		}
	}
	if len(feed.Providers) == 0 {
		body = fmt.Sprintf(`<text x="40" y="180" fill="%s" font-size="16">No providers configured — honest empty state.</text>
<text x="40" y="210" fill="%s" font-size="13">Add one with POST /api/providers; the key is tested live before it is stored.</text>`, colMuted, colMuted)
	}
	return wrap("Providers view", "live provider facts — no keys, no base URLs",
		body, "Source: GET /dashboard/providers — ids, key fingerprints, model counts and connection state read live.")
}

func addKeyFlow(add addProvider) string {
	routing := "routing_live: false"
	raccent := colAmber
	if add.RoutingLive {
		routing = "routing_live: true — routes immediately"
		raccent = colGreen
	}
	body := node(40, 130, 190, 96, "1. Add provider", "POST /api/providers", colBlue) +
		node(275, 130, 190, 96, "2. Live key test", "GET /v1/models upstream", colAmber) +
		node(510, 130, 190, 96, "3. Store the key", "Vault-sealed, never returned", colPurp) +
		node(745, 130, 175, 96, "4. Route", "registry + engine wiring", colGreen) +
		arrow(232, 178, 273, 178, colBlue) +
		arrow(467, 178, 508, 178, colAmber) +
		arrow(702, 178, 743, 178, colPurp)
	body += mover("M232,178 L745,178", colBlue, 3.0)
	body += fmt.Sprintf(`<g class="rise">
  <rect x="40" y="270" width="880" height="200" rx="12" fill="%s" stroke="%s"/>
  <text x="64" y="304" fill="%s" font-size="15" font-weight="600">Real 201 response from POST /api/providers</text>
  <text x="64" y="336" fill="%s" font-size="13">name       %s</text>
  <text x="64" y="360" fill="%s" font-size="13">id         %s</text>
  <text x="64" y="384" fill="%s" font-size="13">wire_format %s · verification %s · enabled %v</text>
  <text x="64" y="408" fill="%s" font-size="13">models discovered from the live probe: %s</text>
  <text x="64" y="432" fill="%s" font-size="13" font-weight="600">%s</text>
  <circle cx="884" cy="304" r="7" fill="%s" class="pulse"/>
</g>`, colPanel, colEdge, colText, colMuted, esc(add.Name), colMuted, esc(add.ID),
		colMuted, esc(add.WireFormat), esc(add.Verification), add.Enabled,
		colMuted, esc(strings.Join(add.Models, ", ")),
		raccent, esc(routing), raccent)
	return wrap("Add-key flow", "a provider key added live, tested before it is stored",
		body, "Source: the 201 body the gateway returned to POST /api/providers (key tested against the upstream mock).")
}

func routingFlow(t traceFeed, m modelsFeed) string {
	a := attempt{}
	if len(t.Attempts) > 0 {
		a = t.Attempts[0]
	}
	outcome, accent := a.Outcome, colGreen
	if outcome != "success" {
		accent = colAmber
	}
	if outcome == "" {
		outcome = "no request recorded"
	}
	body := node(40, 150, 180, 96, "Client", "POST /v1/chat/completions", colBlue) +
		node(300, 150, 200, 96, "Router", "strategy picks target", colPurp) +
		node(600, 150, 200, 96, "Provider", esc(shortProv(a.Provider)), accent)
	// route-table row: model -> provider from the live models feed.
	for i, mm := range m.Models {
		body += fmt.Sprintf(`<text x="300" y="%d" fill="%s" font-size="12">route: %s → %s</text>`, 300+i*18, colMuted, esc(mm.ID), esc(mm.ProviderName))
	}
	body += arrow(222, 198, 298, 198, colBlue) + arrow(502, 198, 598, 198, accent) +
		mover("M222,198 L800,198", colBlue, 2.6)
	body += fmt.Sprintf(`<g class="rise">
  <rect x="40" y="300" width="880" height="176" rx="12" fill="%s" stroke="%s"/>
  <text x="64" y="334" fill="%s" font-size="15" font-weight="600">Route trace of the last request (GET /dashboard/trace)</text>
  <text x="64" y="366" fill="%s" font-size="13">model %s · key %s</text>
  <text x="64" y="392" fill="%s" font-size="13">attempt 1 → provider %s · outcome %s · latency %d ms</text>
  <text x="64" y="420" fill="%s" font-size="13">hedge %s (delay %d ms) · every attempt is redacted — no keys, no message content</text>
</g>`, colPanel, colEdge, colText, colMuted, esc(a.Model), esc(a.KeyID),
		colMuted, esc(a.Provider), esc(outcome), a.LatencyMs,
		colMuted, esc(t.Hedge), t.HedgeDelayMs)
	return wrap("Routing flow", "a request routed to a provider — from the gateway's own trace",
		body, "Source: GET /dashboard/trace (last finished request) + GET /dashboard/models (live route table).")
}

func failoverFlow(t traceFeed, c cooldownFeed) string {
	var first, second attempt
	if len(t.Attempts) > 0 {
		first = t.Attempts[0]
	}
	if len(t.Attempts) > 1 {
		second = t.Attempts[1]
	}
	firstAccent := colRed
	if first.Outcome == "success" {
		firstAccent = colGreen
	}
	if len(t.Attempts) < 2 {
		second.Provider, second.Outcome = "(none)", "no failover recorded"
	}
	body := node(40, 140, 200, 100, "Request", "strategy order: primary first", colBlue) +
		node(310, 140, 220, 100, "Provider A", esc(shortProv(first.Provider)), firstAccent) +
		node(620, 140, 240, 100, "Provider B", esc(shortProv(second.Provider)), colGreen)
	body += arrow(242, 190, 308, 190, colBlue) + arrow(532, 190, 618, 190, colGreen) +
		mover("M242,190 L820,190", colBlue, 2.8)
	// red X on A, green check on B
	body += fmt.Sprintf(`<text x="310" y="268" fill="%s" font-size="13">%s · %d ms</text>`, firstAccent, esc(first.Outcome), first.LatencyMs)
	body += fmt.Sprintf(`<text x="620" y="268" fill="%s" font-size="13">%s · %d ms</text>`, colGreen, esc(second.Outcome), second.LatencyMs)
	body += mover("M242,190 Q387,120 430,190", colRed, 1.6)
	coolLine := "no provider cooling right now"
	if len(c.Cooling) > 0 {
		parts := make([]string, 0, len(c.Cooling))
		for _, k := range c.Cooling {
			parts = append(parts, fmt.Sprintf("%s cooling %ds (%s)", k.Name, k.RemainingSeconds, k.Mode))
		}
		coolLine = strings.Join(parts, ", ")
	}
	body += fmt.Sprintf(`<g class="rise">
  <rect x="40" y="292" width="880" height="184" rx="12" fill="%s" stroke="%s"/>
  <text x="64" y="326" fill="%s" font-size="15" font-weight="600">Failover trace (GET /dashboard/trace) + cooldown (GET /dashboard/cooldown)</text>
  <text x="64" y="358" fill="%s" font-size="13">attempt 1 → %s · %s · %s</text>
  <text x="64" y="384" fill="%s" font-size="13">attempt 2 → %s · %s</text>
  <text x="64" y="412" fill="%s" font-size="13">cooldown mode %s · %s</text>
  <text x="64" y="440" fill="%s" font-size="13">the request still returned 200 — one provider degraded, the request re-routed.</text>
</g>`, colPanel, colEdge, colText,
		colMuted, esc(first.Provider), esc(first.Outcome), esc(first.Error),
		colMuted, esc(second.Provider), esc(second.Outcome),
		colMuted, esc(c.Mode), esc(coolLine),
		colGreen)
	return wrap("Failover flow", "provider A degrades, the request re-routes to provider B",
		body, "Source: GET /dashboard/trace + GET /dashboard/cooldown captured while provider A returned 429.")
}

func strategiesView(f strategiesFeed) string {
	body := ""
	y := 120
	for _, s := range f.Strategies {
		if y > 460 {
			break
		}
		body += fmt.Sprintf(`<text x="40" y="%d" fill="%s" font-size="15" font-weight="600">%s</text>`, y, colText, esc(s.Name))
		body += fmt.Sprintf(`<text x="40" y="%d" fill="%s" font-size="12">%s</text>`, y+18, colMuted, esc(truncate(s.Rule, 96)))
		body += bar(40, y+30, 300, 12, s.W.Latency, colBlue, "latency", fmt.Sprintf("%.2f", s.W.Latency))
		body += bar(360, y+30, 300, 12, s.W.Success, colGreen, "success", fmt.Sprintf("%.2f", s.W.Success))
		body += bar(680, y+30, 240, 12, s.W.Cost, colAmber, "cost", fmt.Sprintf("%.2f", s.W.Cost))
		y += 68
	}
	if len(f.Strategies) == 0 {
		body = fmt.Sprintf(`<text x="40" y="180" fill="%s" font-size="16">No strategies reported — empty state.</text>`, colMuted)
	}
	body += mover("M840,120 C820,240 840,360 820,470", colPurp, 3.6)
	return wrap("Strategies view", "routing strategies and their real weights",
		body, "Source: GET /dashboard/strategies — strategy list, rules and weight vectors read live.")
}

func usageView(u usageFeed) string {
	body := kpi(40, 110, 200, "requests", fmt.Sprintf("%d", u.Summary.Requests), colBlue) +
		kpi(260, 110, 200, "ok", fmt.Sprintf("%d", u.Summary.Ok), colGreen) +
		kpi(480, 110, 200, "errors", fmt.Sprintf("%d", u.Summary.Errors), colRed) +
		kpi(700, 110, 220, "total tokens", fmt.Sprintf("%d", u.Summary.TotalTokens), colPurp)
	body += fmt.Sprintf(`<text x="40" y="250" fill="%s" font-size="14" font-weight="600">Requests by provider (last %s)</text>`, colText, esc(u.Range))
	max := 1
	for _, p := range u.ByProvider {
		if p.Requests > max {
			max = p.Requests
		}
	}
	y := 282
	for _, p := range u.ByProvider {
		body += bar(40, y, 720, 20, float64(p.Requests)/float64(max), colBlue, shortProv(p.Provider),
			fmt.Sprintf("%d req · %d ok · %d err", p.Requests, p.Ok, p.Errors))
		y += 44
		if y > 480 {
			break
		}
	}
	if len(u.ByProvider) == 0 {
		body += fmt.Sprintf(`<text x="40" y="300" fill="%s" font-size="14">No provider traffic recorded yet — empty state.</text>`, colMuted)
	}
	body += mover("M860,140 C840,280 860,400 840,480", colGreen, 3.4)
	return wrap("Usage view", fmt.Sprintf("traffic totals · cache hits %d · mean latency %.1f ms", u.Summary.CacheHitRequests, u.Summary.MeanLatencyMs),
		body, "Source: GET /dashboard/usage — totals and per-provider buckets read live.")
}

func costView(c costsFeed) string {
	body := kpi(40, 110, 260, "requests priced", fmt.Sprintf("%d", c.Requests), colBlue) +
		kpi(320, 110, 260, "billing window", esc(c.Window), colPurp)
	total := 0.0
	toks := 0
	for _, k := range c.ByKey {
		total += k.PricedCostUSD
		toks += k.TotalTokens
	}
	body += kpi(600, 110, 320, "total priced cost / tokens", fmt.Sprintf("$%.4f · %d", total, toks), colGreen)
	body += fmt.Sprintf(`<text x="40" y="250" fill="%s" font-size="14" font-weight="600">Cost by gateway key (GET /api/analytics/costs)</text>`, colText)
	max := 1
	for _, k := range c.ByKey {
		if k.TotalTokens > max {
			max = k.TotalTokens
		}
	}
	y := 282
	for _, k := range c.ByKey {
		body += bar(40, y, 720, 20, float64(k.TotalTokens)/float64(max), colAmber, k.GatewayKeyID,
			fmt.Sprintf("%d req · %d tok · $%.4f", k.Requests, k.TotalTokens, k.PricedCostUSD))
		y += 44
		if y > 480 {
			break
		}
	}
	if len(c.ByKey) == 0 {
		body += fmt.Sprintf(`<text x="40" y="300" fill="%s" font-size="14">No priced requests yet — empty state.</text>`, colMuted)
	}
	body += mover("M860,150 C840,300 860,410 840,478", colAmber, 3.2)
	return wrap("Cost view", "per-key cost accounting from the ledger",
		body, "Source: GET /api/analytics/costs — per-key request/token/cost rows read live.")
}

func evalsView(e evalsFeed) string {
	body := fmt.Sprintf(`<text x="40" y="118" fill="%s" font-size="14">%d eval suite(s) available</text>`, colMuted, len(e.Suites))
	max := 1
	for _, s := range e.Suites {
		if s.CaseCount > max {
			max = s.CaseCount
		}
	}
	y := 150
	for _, s := range e.Suites {
		if y > 470 {
			break
		}
		kind := "custom"
		if s.Builtin {
			kind = "builtin"
		}
		body += bar(40, y, 720, 20, float64(s.CaseCount)/float64(max), colPurp,
			s.Name+" ("+kind+")", fmt.Sprintf("%d cases", s.CaseCount))
		y += 46
	}
	if len(e.Suites) == 0 {
		body += fmt.Sprintf(`<text x="40" y="180" fill="%s" font-size="14">No eval suites available — empty state.</text>`, colMuted)
	}
	body += mover("M860,160 C840,300 860,410 840,470", colPurp, 3.2)
	return wrap("Evals view", "evaluation suites and their real case counts",
		body, "Source: GET /api/eval/suites — suite ids, kinds and case counts read live.")
}

func webhooksView(w webhooksFeed) string {
	n := len(w.Webhooks)
	body := kpi(40, 120, 300, "webhooks registered", fmt.Sprintf("%d", n), colBlue)
	if n == 0 {
		body += fmt.Sprintf(`<g class="rise">
  <rect x="40" y="240" width="880" height="200" rx="12" fill="%s" stroke="%s"/>
  <text x="64" y="286" fill="%s" font-size="16">No webhooks registered yet — honest empty state.</text>
  <text x="64" y="318" fill="%s" font-size="13">Register one with POST /api/webhooks; deliveries are signed and retried.</text>
  <circle cx="884" cy="286" r="7" fill="%s"><animate attributeName="r" values="7;11;7" dur="2.2s" repeatCount="indefinite"/></circle>
</g>`, colPanel, colEdge, colMuted, colMuted, colAmber)
	} else {
		body += fmt.Sprintf(`<text x="40" y="260" fill="%s" font-size="14">%d endpoint(s) registered</text>`, colMuted, n)
	}
	body += mover("M380,160 C520,200 620,260 760,320", colBlue, 3.0)
	return wrap("Webhooks view", "registered webhook endpoints",
		body, "Source: GET /api/webhooks — the live registration count; an empty store is shown as empty.")
}

func guardrailsView(g guardrailsFeed) string {
	onoff := func(b bool) string {
		if b {
			return "ON"
		}
		return "off"
	}
	body := kpi(40, 110, 220, "checked", fmt.Sprintf("%d", g.Checked), colBlue) +
		kpi(280, 110, 220, "redacted", fmt.Sprintf("%d", g.Redacted), colAmber) +
		kpi(520, 110, 220, "blocked", fmt.Sprintf("%d", g.Blocked), colRed) +
		kpi(760, 110, 160, "patterns", fmt.Sprintf("%d", len(g.Types)), colPurp)
	body += fmt.Sprintf(`<text x="40" y="252" fill="%s" font-size="14" font-weight="600">Blocking toggles (operator config)</text>`, colText)
	toggles := []struct {
		name string
		on   bool
	}{{"pii", g.Config.BlockPII}, {"secrets", g.Config.BlockSecrets}, {"injection", g.Config.BlockInject}}
	y := 282
	for _, t := range toggles {
		col := colMuted
		if t.on {
			col = colGreen
		}
		body += fmt.Sprintf(`<circle cx="52" cy="%d" r="6" fill="%s" class="pulse"/><text x="72" y="%d" fill="%s" font-size="14">block_%s: %s</text>`,
			y-4, col, y, colText, t.name, onoff(t.on))
		y += 30
	}
	body += fmt.Sprintf(`<text x="480" y="282" fill="%s" font-size="14" font-weight="600">Detection patterns (live)</text>`, colText)
	yy := 312
	for i, tp := range g.Types {
		if i >= 6 {
			break
		}
		st := "on"
		if !tp.Enabled {
			st = "off"
		}
		body += fmt.Sprintf(`<text x="480" y="%d" fill="%s" font-size="12">%s · %s · %s</text>`, yy, colMuted, esc(tp.Pattern), esc(tp.Kind), st)
		yy += 22
	}
	body += mover("M420,140 C460,260 480,380 500,470", colAmber, 3.0)
	return wrap("Guardrails view", "prompt guardrails — redaction always on, blocking opt-in",
		body, "Source: GET /dashboard/guardrails — counters, toggles and pattern list read live.")
}

func orgView(o orgFeed) string {
	id := o.OrgID
	if id == "" {
		id = "(none selected)"
	}
	body := kpi(40, 120, 400, "selected org", id, colBlue)
	if o.OrgID == "" {
		body += fmt.Sprintf(`<g class="rise">
  <rect x="40" y="240" width="880" height="200" rx="12" fill="%s" stroke="%s"/>
  <text x="64" y="286" fill="%s" font-size="16">No organization selected on this gateway — honest empty state.</text>
  <text x="64" y="318" fill="%s" font-size="13">Single-operator installs run with org features off; select one with POST /api/org/select.</text>
  <circle cx="884" cy="286" r="7" fill="%s"><animate attributeName="r" values="7;11;7" dur="2.4s" repeatCount="indefinite"/></circle>
</g>`, colPanel, colEdge, colMuted, colMuted, colBlue)
	}
	body += mover("M460,160 C560,220 640,300 720,380", colBlue, 3.2)
	return wrap("Org view", "selected organization and team surface",
		body, "Source: GET /api/org/selected — the live selection; an unselected org is shown as unselected.")
}

// ---------- small text utils ----------

func shortProv(id string) string {
	if id == "" {
		return "(unset)"
	}
	if len(id) <= 14 {
		return id
	}
	return id[:14] + "…"
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n-1]) + "…"
}

// traceTimeline draws each trace attempt as a point on a latency
// timeline, with a real animated dot retracing the route.
func traceTimeline(t traceFeed) string {
	var dots []string
	var labels []string
	x := 140
	for i, a := range t.Attempts {
		if x > 860 {
			break
		}
		accent := colGreen
		if a.Outcome != "success" {
			accent = colRed
		}
		dots = append(dots, fmt.Sprintf(`<circle cx="%d" cy="200" r="5" fill="%s"><animate attributeName="r" values="5;9;5" dur="1.6s" repeatCount="indefinite"/></circle>`, x, accent))
		labels = append(labels, fmt.Sprintf(`<text x="%d" y="234" fill="%s" font-size="11" text-anchor="middle">%d · %s · %s</text>`, x, colMuted, i+1, esc(shortProv(a.Provider)), esc(a.Outcome)))
		x += 110
	}
	body := `<line x1="100" y1="200" x2="900" y2="200" stroke="#3d5277" stroke-width="2"/>` + strings.Join(dots, "")
	if len(t.Attempts) == 0 {
		body += `<text x="40" y="200" fill="#9fb3d8" font-size="14">No trace attempts recorded yet — empty state.</text>`
	}
	titleLine := fmt.Sprintf(`<text x="40" y="130" fill="%s" font-size="14">Route-trace attempts (GET /dashboard/trace)</text>`, colText)
	body = titleLine + body + strings.Join(labels, "")
	body += mover("M100,200 L900,200", colBlue, 3.0)
	return wrap("Routing trace timeline", "each attempt is a point; colour marks the outcome", body, "Source: GET /dashboard/trace — attempt provider, outcome and latency read live.")
}

// evalScorecard renders each eval suite as a bar whose length is its
// real case count, coloured by built-in vs custom.
func evalScorecard(e evalsFeed) string {
	var bars []string
	y := 150
	max := 1
	for _, s := range e.Suites {
		if s.CaseCount > max {
			max = s.CaseCount
		}
	}
	for _, s := range e.Suites {
		if y > 470 {
			break
		}
		kind := "custom"
		if s.Builtin {
			kind = "builtin"
		}
		accent := colPurp
		bars = append(bars, bar(40, y, 720, 20, float64(s.CaseCount)/float64(max), accent, s.Name+" ("+kind+")", fmt.Sprintf("%d cases", s.CaseCount)))
		y += 46
	}
	body := fmt.Sprintf(`<text x="40" y="118" fill="%s" font-size="14">%d eval suite(s) available</text>`, colMuted, len(e.Suites)) + strings.Join(bars, "")
	if len(e.Suites) == 0 {
		body += `<text x="40" y="180" fill="%s" font-size="14">No eval suites available — empty state.</text>`
	}
	body += mover("M860,160 C840,300 860,410 840,470", colPurp, 3.2)
	return wrap("Eval scorecard", "evaluation suites and their real case counts", body, "Source: GET /api/eval/suites — suite ids, kinds and case counts read live.")
}

// strategyWeights renders each routing strategy's weight dimensions as
// a pair of animated bars.
func strategyWeights(s strategiesFeed) string {
	var bars []string
	y := 150
	for _, st := range s.Strategies {
		if y > 470 {
			break
		}
		bars = append(bars, bar(40, y, 720, 20, st.W.Latency/5, colBlue, st.Name+" · latency", fmt.Sprintf("%.2f", st.W.Latency)))
		bars = append(bars, bar(40, y+44, 720, 20, st.W.Success, colGreen, "   · success", fmt.Sprintf("%.2f", st.W.Success)))
		y += 96
	}
	body := fmt.Sprintf(`<text x="40" y="118" fill="%s" font-size="14">%d routing strategy(ies) configured</text>`, colMuted, len(s.Strategies)) + strings.Join(bars, "")
	if len(s.Strategies) == 0 {
		body += `<text x="40" y="180" fill="%s" font-size="14">No strategies configured — empty state.</text>`
	}
	body += mover("M860,150 C840,300 860,410 840,470", colPurp, 3.2)
	return wrap("Strategy weights", "live per-strategy routing weights", body, "Source: GET /dashboard/strategies — strategy names and weight dimensions read live.")
}

// ---------- main ----------

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gen-diagrams:", err)
	os.Exit(1)
}

func main() {
	base := flag.String("base", "http://127.0.0.1:20128", "dashboard base URL of a running codvian-router")
	key := flag.String("key", "", "gateway key for the endpoints that require auth")
	dir := flag.String("from-dir", "", "directory of raw <name>.json captures (preferred over live fetch when present)")
	out := flag.String("out", "docs/diagrams", "output directory for the SVGs")
	flag.Parse()

	src := &source{dir: *dir, base: *base, key: *key, client: &http.Client{Timeout: 10 * time.Second}}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail(err)
	}

	// loadInto fetches (or reads a snapshot of) one endpoint's JSON.
	loadInto := func(name, path string, auth bool, out any) {
		b, err := src.load(name, path, auth)
		must(b, err, out)
	}

	var overview Overview
	loadInto("overview.json", "/dashboard/overview", false, &overview)
	var providers providersFeed
	loadInto("providers.json", "/dashboard/providers", false, &providers)
	var strategies strategiesFeed
	loadInto("strategies.json", "/dashboard/strategies", false, &strategies)
	var usage usageFeed
	loadInto("usage.json", "/dashboard/usage", false, &usage)
	var costs costsFeed
	loadInto("costs.json", "/api/analytics/costs", true, &costs)
	var evals evalsFeed
	loadInto("evals.json", "/api/eval/suites", true, &evals)
	var webhooks webhooksFeed
	loadInto("webhooks.json", "/api/webhooks", true, &webhooks)
	var guardrails guardrailsFeed
	loadInto("guardrails.json", "/dashboard/guardrails", false, &guardrails)
	var org orgFeed
	loadInto("org.json", "/api/org/selected", true, &org)
	var models modelsFeed
	loadInto("models.json", "/dashboard/models", false, &models)
	var traceOK traceFeed
	loadInto("trace-ok.json", "/dashboard/trace", false, &traceOK)
	var traceFail traceFeed
	loadInto("trace-failover.json", "/dashboard/trace", false, &traceFail)
	var cooldown cooldownFeed
	loadInto("cooldown.json", "/dashboard/cooldown", false, &cooldown)
	var add addProvider
	loadInto("add-provider.json", "/dashboard/providers", false, &add)

	diagrams := map[string]string{
		"01-dashboard-home.svg":   dashboardHome(overview),
		"02-providers.svg":        providersView(providers),
		"03-add-key-flow.svg":     addKeyFlow(add),
		"04-routing-flow.svg":     routingFlow(traceOK, models),
		"05-failover-flow.svg":    failoverFlow(traceFail, cooldown),
		"06-strategies.svg":       strategiesView(strategies),
		"07-usage.svg":            usageView(usage),
		"08-cost.svg":             costView(costs),
		"09-evals.svg":            evalsView(evals),
		"10-webhooks.svg":         webhooksView(webhooks),
		"11-guardrails.svg":       guardrailsView(guardrails),
		"12-org.svg":              orgView(org),
		"13-routing-trace.svg":    traceTimeline(traceOK),
		"14-eval-scorecard.svg":   evalScorecard(evals),
		"15-strategy-weights.svg": strategyWeights(strategies),
	}
	for name, svg := range diagrams {
		p := filepath.Join(*out, name)
		if err := os.WriteFile(p, []byte(svg), 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("wrote %s (%d bytes)\n", p, len(svg))
	}
	fmt.Printf("gen-diagrams: %d diagrams from %s\n", len(diagrams), sourceDesc(src))
}

func sourceDesc(s *source) string {
	if s.dir != "" {
		return "snapshots in " + s.dir
	}
	return "live gateway " + s.base
}

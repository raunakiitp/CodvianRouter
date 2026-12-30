package server

// Lane G35 acceptance tests: one test per dashboard view. Each asserts
// three things —
//
//  1. the view renders: its nav slot (data-view="...") and its
//     id="view-..." section are both present in the served dashboard;
//  2. its feed endpoint returns LIVE data matching the underlying
//     store (the usage ledger, the catalog, the registry, the access-log
//     ring, the chaos controller, the server's own setup state) — with
//     an empty store reading as an honest empty state;
//  3. the view's section carries no placeholder marker.
//
// The markers are the borrowed-words that would betray a hard-coded or
// invented row: todo / fixme / lorem / sample / placeholder / coming
// soon / fake / stub (case-insensitive) inside the view's section.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/a2a"
	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// g35ViewNames are the fourteen views in nav order (ten G35 + four D9).
var g35ViewNames = []string{
	"gamification", "free-tiers", "conductor", "playground", "relay",
	"log-export", "chaos", "onboarding", "tokens", "tools",
	"radar", "traffic-inspector", "agent-skills", "media-providers",
}

// g35PlaceholderRe matches every marker that would betray an invented
// row inside a view section.
var g35PlaceholderRe = regexp.MustCompile(`(?i)TODO|FIXME|LOREM|SAMPLE|PLACEHOLDER|coming soon|STUB|FAKE`)

// g35DashboardBody fetches the served dashboard HTML.
func g35DashboardBody(t *testing.T) string {
	t.Helper()
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/dashboard", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard status = %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

// g35ViewSection extracts one view's section (from its id to its
// closing </section>) out of the served dashboard HTML.
func g35ViewSection(t *testing.T, body, view string) string {
	t.Helper()
	marker := `id="view-` + view + `"`
	start := strings.Index(body, marker)
	if start < 0 {
		t.Fatalf("view section %s missing from served dashboard", marker)
	}
	end := strings.Index(body[start:], "</section>")
	if end < 0 {
		t.Fatalf("view section %s has no closing </section>", view)
	}
	return body[start : start+end]
}

// g35AssertViewRenders asserts the nav slot, the section and the clean
// section content for one view.
func g35AssertViewRenders(t *testing.T, body, view string) {
	t.Helper()
	if !strings.Contains(body, `data-view="`+view+`"`) {
		t.Errorf("nav slot data-view=%q missing", view)
	}
	section := g35ViewSection(t, body, view)
	if m := g35PlaceholderRe.FindString(section); m != "" {
		t.Errorf("view %s section carries placeholder marker %q", view, m)
	}
}

// g35GetFeed GETs one feed endpoint and decodes the JSON response.
func g35GetFeed(t *testing.T, srv *Server, path string) map[string]any {
	t.Helper()
	rec := doReq(t, srv, http.MethodGet, path, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200 (body: %s)", path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s returned invalid JSON: %v", path, err)
	}
	return out
}

// g35PostFeed POSTs a JSON body with the test gateway key.
func g35PostFeed(t *testing.T, srv *Server, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doReq(t, srv, http.MethodPost, path, body, "test-key-123")
}

func g35FeedJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("feed returned invalid JSON: %v (%s)", err, rec.Body.String())
	}
	return out
}

func g35Count(t *testing.T, m map[string]any, key string) float64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("feed field %q missing or not a number: %#v", key, m[key])
	}
	return v
}

// g35NewLedgerServer builds a test server with a real ledger wired.
func g35NewLedgerServer(t *testing.T) (*Server, *ledger.Ledger) {
	t.Helper()
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })
	srv := newTestServer(t, &fakeEngine{}, WithLedger(led))
	return srv, led
}

// TestG35GamificationView: the leaderboard computes real points and
// ranks from recorded ledger usage — an empty ledger reads as empty.
func TestG35GamificationView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "gamification")

	srv, led := g35NewLedgerServer(t)
	// Empty ledger: honest empty state.
	empty := g35GetFeed(t, srv, "/dashboard/gamification")
	if empty["has_events"] != false {
		t.Errorf("empty ledger has_events = %v, want false", empty["has_events"])
	}
	if entries, ok := empty["entries"].([]any); !ok || len(entries) != 0 {
		t.Errorf("empty ledger entries = %#v, want empty", empty["entries"])
	}

	// Record two real usage rows for key "g35-k1" (1 OK, 1 error) and
	// one for "g35-k2" (1 OK). Points: k1 = 1*10 + 0 = 10 (completion
	// tokens 500 -> 0 kilopoints), k2 = 1*10 + 1 (1500 tokens) = 11.
	prices := ledger.Prices{}
	seed := func(key string, ok bool, completion int) {
		t.Helper()
		if _, err := led.RecordUsage(context.Background(), ledger.Usage{
			GatewayKeyID: key, Provider: "g35-prov", Model: "g35-model",
			PromptTokens: 10, CompletionTokens: completion, TotalTokens: 10 + completion,
			SplitKnown: true, OK: ok,
		}, prices); err != nil {
			t.Fatalf("RecordUsage: %v", err)
		}
	}
	seed("g35-k1", true, 500)
	seed("g35-k1", false, 100)
	seed("g35-k2", true, 1500)

	feed := g35GetFeed(t, srv, "/dashboard/gamification")
	if feed["has_events"] != true {
		t.Errorf("has_events = %v, want true", feed["has_events"])
	}
	if got := g35Count(t, feed, "total_events"); got != 3 {
		t.Errorf("total_events = %v, want 3 (every recorded row counted)", got)
	}
	raw, ok := feed["entries"].([]any)
	if !ok || len(raw) != 2 {
		t.Fatalf("entries = %#v, want 2 keys", feed["entries"])
	}
	first, _ := raw[0].(map[string]any)
	second, _ := raw[1].(map[string]any)
	if first["key"] != "g35-k2" || first["rank"] != float64(1) || first["points"] != float64(11) {
		t.Errorf("rank 1 = %#v, want g35-k2 rank 1 points 11 (10 per OK + 1 per 1k tokens)", first)
	}
	if second["key"] != "g35-k1" || second["rank"] != float64(2) || second["points"] != float64(10) {
		t.Errorf("rank 2 = %#v, want g35-k1 rank 2 points 10 (errors score nothing)", second)
	}
}

// TestG35FreeTiersView: the feed mirrors the catalog's free-tier store.
func TestG35FreeTiersView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "free-tiers")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/free-tiers")
	summary, _ := feed["summary"].(map[string]any)
	if summary == nil {
		t.Fatal("summary missing from free-tiers feed")
	}
	if got := summary["total"].(float64); got != float64(len(catalog.FreeTierProviders())) {
		t.Errorf("summary.total = %v, want %d (the catalog's live free-tier count)", got, len(catalog.FreeTierProviders()))
	}
	entries, ok := feed["entries"].([]any)
	if !ok {
		t.Fatal("entries missing from free-tiers feed")
	}
	if len(entries) != int(got2(t, summary["total"])) {
		t.Errorf("entries = %d, want %d (one row per free-tier provider)", len(entries), int(got2(t, summary["total"])))
	}
	pools, ok := feed["pools"].([]any)
	if !ok {
		t.Fatal("pools missing from free-tiers feed")
	}
	if len(pools) == 0 {
		t.Error("pools empty — the catalog's pools must come through")
	}
	// Every entry's key_creation_fallback must mirror the catalog
	// flag for that provider, so the view can label website
	// fallbacks as provider-site links instead of key pages. The
	// feed must actually exercise both buckets when the catalog
	// ranking contains both, or the label branch is unproven.
	wantFallback := map[string]bool{}
	wantSpecific, wantFallbackN := 0, 0
	for _, cp := range catalog.FreeTierRanking() {
		wantFallback[cp.ID] = cp.KeyCreationFallback
		if cp.KeyCreationURL != "" {
			if cp.KeyCreationFallback {
				wantFallbackN++
			} else {
				wantSpecific++
			}
		}
	}
	gotSpecific, gotFallbackN := 0, 0
	for _, raw := range entries {
		e, _ := raw.(map[string]any)
		if e == nil {
			t.Fatal("free-tiers entry is not an object")
		}
		id, _ := e["id"].(string)
		fb, present := e["key_creation_fallback"].(bool)
		if !present {
			t.Errorf("entry %q missing boolean key_creation_fallback", id)
			continue
		}
		if fb != wantFallback[id] {
			t.Errorf("entry %q key_creation_fallback = %v, want catalog flag %v", id, fb, wantFallback[id])
		}
		if u, _ := e["key_creation_url"].(string); u != "" {
			if fb {
				gotFallbackN++
			} else {
				gotSpecific++
			}
		}
	}
	if gotSpecific != wantSpecific || gotFallbackN != wantFallbackN {
		t.Errorf("free-tiers key-link split = %d specific / %d fallback, want catalog's %d / %d",
			gotSpecific, gotFallbackN, wantSpecific, wantFallbackN)
	}
	if wantFallbackN == 0 {
		t.Error("catalog free-tier ranking has no fallback key link — fallback labelling unproven")
	}
}

func got2(t *testing.T, v any) float64 {
	t.Helper()
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("not a number: %#v", v)
	}
	return f
}

// TestG35ConductorView: the fleet is the catalog cloud-agent list with
// live connection state and recorded dispatch counts.
func TestG35ConductorView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "conductor")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/conductor")
	fleet, ok := feed["fleet"].([]any)
	if !ok {
		t.Fatal("fleet missing from conductor feed")
	}
	if len(fleet) != len(catalog.ByCategory(catalog.CategoryCloudAgent)) {
		t.Errorf("fleet = %d entries, want %d (every catalog cloud-agent profile)",
			len(fleet), len(catalog.ByCategory(catalog.CategoryCloudAgent)))
	}
	for i, e := range fleet {
		m, _ := e.(map[string]any)
		if m["id"] == "" {
			t.Errorf("fleet[%d] has no id", i)
		}
		// A fresh server with no registry and no ledger: honest zeros.
		if m["connected"] != false || m["dispatches"] != float64(0) {
			t.Errorf("fleet[%d] = %#v, want connected=false dispatches=0 on a fresh server", i, m)
		}
	}
	if got := g35Count(t, feed, "total"); got != float64(len(fleet)) {
		t.Errorf("total = %v, want %d", got, len(fleet))
	}
}

// TestG35PlaygroundView: the form's POST makes a REAL routed call
// through the engine and the feed records its outcome.
func TestG35PlaygroundView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "playground")

	srv := newTestServer(t, &fakeEngine{})
	// No call yet: honest empty state.
	feed := g35GetFeed(t, srv, "/dashboard/playground")
	if feed["has_call"] != false {
		t.Errorf("fresh server has_call = %v, want false", feed["has_call"])
	}
	if feed["engine_configured"] != true {
		t.Errorf("engine_configured = %v, want true", feed["engine_configured"])
	}

	// Unauthenticated POST must 401 (the route is not exempt).
	rec := doReq(t, srv, http.MethodPost, "/dashboard/playground/call",
		`{"model":"m","prompt":"hi"}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated playground call = %d, want 401", rec.Code)
	}

	// A real routed call through the engine (fakeEngine stands in for
	// the provider in tests; the routing machinery is this server's).
	rec = g35PostFeed(t, srv, "/dashboard/playground/call",
		`{"model":"g35-model","prompt":"ping the router","max_tokens":16}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("playground call = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	out := g35FeedJSON(t, rec)
	if out["ok"] != true {
		t.Errorf("routed call ok = %v, want true (%s)", out["ok"], rec.Body.String())
	}
	call, _ := out["call"].(map[string]any)
	if call == nil || call["model"] != "g35-model" || call["max_tokens"] != float64(16) {
		t.Errorf("call record = %#v, want model g35-model max_tokens 16", call)
	}

	// The GET feed now reports the recorded call.
	feed = g35GetFeed(t, srv, "/dashboard/playground")
	if feed["has_call"] != true {
		t.Errorf("after a call has_call = %v, want true", feed["has_call"])
	}
	last, _ := feed["last_call"].(map[string]any)
	if last == nil || last["model"] != "g35-model" || last["ok"] != true {
		t.Errorf("last_call = %#v, want the recorded g35-model call", last)
	}

	// A call without model/prompt is refused — never silently routed.
	rec = g35PostFeed(t, srv, "/dashboard/playground/call", `{"model":"","prompt":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("empty playground call = %d, want 400", rec.Code)
	}
}

// TestG35RelayView: relay status from the live resolver + the recorded
// /v1/messages rows; no resolver reads as an honest not-configured.
func TestG35RelayView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "relay")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/relay")
	if feed["resolver_configured"] != false {
		t.Errorf("no resolver wired: resolver_configured = %v, want false", feed["resolver_configured"])
	}
	targets, ok := feed["targets"].([]any)
	if !ok || len(targets) != 0 {
		t.Errorf("targets = %#v, want empty with no resolver", feed["targets"])
	}
	if feed["note"] == "" {
		t.Error("no-resolver relay feed must carry an honest note")
	}
	recent, ok := feed["recent"].([]any)
	if !ok || len(recent) != 0 {
		t.Errorf("recent = %#v, want empty with no relay traffic", feed["recent"])
	}

	// A routed chat call must NOT appear in the relay feed (its ledger
	// rows are endpoint "chat", not the verbatim "messages" path).
	srv, led := g35NewLedgerServer(t)
	prices := ledger.Prices{}
	if _, err := led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: "g35-k", Provider: "g35-prov", Model: "m", Endpoint: "chat",
		TotalTokens: 10, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	feed = g35GetFeed(t, srv, "/dashboard/relay")
	recent, _ = feed["recent"].([]any)
	if len(recent) != 0 {
		t.Errorf("recent = %#v, want 0 (a chat row is not a relay row)", recent)
	}
	// And a real relay row DOES appear.
	if _, err := led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: "g35-k", Provider: "g35-prov", Model: "m", Endpoint: "messages",
		TotalTokens: 7, SplitKnown: true, OK: true, LatencyMS: 12,
	}, prices); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	feed = g35GetFeed(t, srv, "/dashboard/relay")
	recent, _ = feed["recent"].([]any)
	if len(recent) != 1 {
		t.Fatalf("recent = %#v, want exactly the 1 recorded messages row", recent)
	}
	if feed["ok_count"] != float64(1) {
		t.Errorf("ok_count = %v, want 1", feed["ok_count"])
	}
}

// TestG35LogExportView: the export carries the actual captured access
// lines, matching what the ring holds.
func TestG35LogExportView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "log-export")

	// No ring attached: honest unavailable state.
	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/log-export")
	if feed["available"] != false {
		t.Errorf("no ring attached: available = %v, want false", feed["available"])
	}

	// Attach the ring, make a real request, export must carry it.
	srv = newTestServer(t, &fakeEngine{}, WithAPILogCapture(NewAPILogRing(100)))
	if rec := doReq(t, srv, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", rec.Code)
	}
	feed = g35GetFeed(t, srv, "/dashboard/log-export")
	if feed["available"] != true {
		t.Errorf("ring attached: available = %v, want true", feed["available"])
	}
	lines, ok := feed["lines"].([]any)
	if !ok || len(lines) == 0 {
		t.Fatalf("lines = %#v, want the captured access lines", feed["lines"])
	}
	if got := g35Count(t, feed, "count"); got != float64(len(lines)) {
		t.Errorf("count = %v, want %d (every captured line exported)", got, len(lines))
	}
	found := false
	for _, l := range lines {
		if s, _ := l.(string); strings.Contains(s, "path=/healthz") {
			found = true
		}
	}
	if !found {
		t.Error("export does not contain the actual /healthz access line")
	}
}

// TestG35ChaosView: the controls are real — enabling the controller
// injects faults into routed calls; the status feed reports the real
// config and counters.
func TestG35ChaosView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "chaos")

	srv := newTestServer(t, &fakeEngine{})
	// Default: disabled, zero counters.
	feed := g35GetFeed(t, srv, "/dashboard/chaos")
	cfg, _ := feed["config"].(map[string]any)
	if cfg == nil || cfg["enabled"] != false {
		t.Errorf("fresh chaos config = %#v, want enabled=false", cfg)
	}
	stats, _ := feed["stats"].(map[string]any)
	if stats == nil || stats["injected_errors"] != float64(0) {
		t.Errorf("fresh chaos stats = %#v, want zero injections", stats)
	}

	// Unauthenticated POST must 401.
	rec := doReq(t, srv, http.MethodPost, "/dashboard/chaos",
		`{"enabled":true,"mode":"error","probability":1}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated chaos POST = %d, want 401", rec.Code)
	}

	// Enable mode=error at probability 1 with the operator key.
	rec = g35PostFeed(t, srv, "/dashboard/chaos",
		`{"enabled":true,"mode":"error","probability":1,"delay_ms":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chaos POST = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// A real routed call is now injected: 503 chaos_fault, engine untouched.
	chatBody := `{"model":"g35-model","messages":[{"role":"user","content":"hi"}]}`
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions", chatBody, "test-key-123")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("chaos-injected call = %d, want 503 (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "chaos_fault") {
		t.Errorf("injected body = %s, want a chaos_fault error", rec.Body.String())
	}

	// The status feed reports the real injection.
	feed = g35GetFeed(t, srv, "/dashboard/chaos")
	stats, _ = feed["stats"].(map[string]any)
	if stats["injected_errors"] != float64(1) {
		t.Errorf("injected_errors = %v, want 1 (the real injected call)", stats["injected_errors"])
	}

	// Disable: the same routed call reaches the engine again.
	rec = g35PostFeed(t, srv, "/dashboard/chaos", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chaos disable = %d, want 200", rec.Code)
	}
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions", chatBody, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Errorf("disabled-chaos call = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
}

// TestG35OnboardingView: the checklist reflects the server's actual
// setup state, and recording a real request flips the real step.
func TestG35OnboardingView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "onboarding")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/onboarding")
	steps, ok := feed["steps"].([]any)
	if !ok || len(steps) == 0 {
		t.Fatal("onboarding steps missing")
	}
	if got := g35Count(t, feed, "total"); got != float64(len(steps)) {
		t.Errorf("total = %v, want %d", got, len(steps))
	}
	states := map[string]bool{}
	for _, s := range steps {
		m, _ := s.(map[string]any)
		id, _ := m["id"].(string)
		states[id] = m["done"] == true
		if m["label"] == "" || m["detail"] == "" {
			t.Errorf("step %q missing label or evidence: %#v", id, m)
		}
	}
	// Fresh static-key server: the key step is really done (the static
	// key set exists), the rest really is not.
	if !states["keys"] {
		t.Error("keys step = false, want true (static keys are configured)")
	}
	if states["password"] || states["providers"] || states["first-request"] {
		t.Errorf("fresh server onboarding = %#v, want password/providers/first-request all pending", states)
	}

	// Record a real usage row: the first-request step flips for real.
	srv2, led := g35NewLedgerServer(t)
	prices := ledger.Prices{}
	if _, err := led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: "g35-k", Provider: "g35-prov", Model: "m",
		TotalTokens: 5, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	feed = g35GetFeed(t, srv2, "/dashboard/onboarding")
	steps, _ = feed["steps"].([]any)
	for _, s := range steps {
		m, _ := s.(map[string]any)
		if m["id"] == "first-request" && m["done"] != true {
			t.Errorf("first-request step = %#v, want done after a recorded request", m)
		}
	}
}

// TestG35TokensView: the tokens feed is the real config key set, masked.
func TestG35TokensView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "tokens")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/tokens")
	if got := g35Count(t, feed, "total"); got != 0 {
		t.Errorf("no config wired: total = %v, want 0", got)
	}
	if feed["config_loaded"] != false {
		t.Errorf("no config wired: config_loaded = %v, want false", feed["config_loaded"])
	}

	// With a config: every configured key appears, masked (never a raw
	// key or hash anywhere in the payload).
	cfg := &config.Config{
		GatewayKeys: []config.GatewayKey{
			{ID: "tok-key-a", Name: "Key A", Scopes: []string{"chat", "admin"}},
			{ID: "tok-key-b", Name: "Key B", Scopes: []string{"chat"}},
		},
	}
	srv = newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	feed = g35GetFeed(t, srv, "/dashboard/tokens")
	keys, ok := feed["keys"].([]any)
	if !ok {
		t.Fatal("keys missing from tokens feed")
	}
	if len(keys) != 2 {
		t.Fatalf("keys = %#v, want the 2 configured gateway keys", keys)
	}
	ids := map[string]bool{}
	for _, k := range keys {
		m, _ := k.(map[string]any)
		id, _ := m["id"].(string)
		ids[id] = true
		if strings.Contains(rec2str(m), "secret") || strings.Contains(rec2str(m), "hash") {
			t.Errorf("tokens feed leaks key material: %#v", m)
		}
	}
	for _, want := range []string{"tok-key-a", "tok-key-b"} {
		if !ids[want] {
			t.Errorf("configured key %q missing from the tokens feed", want)
		}
	}
}

func rec2str(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestG35ToolsView: the tools feed is the real MCP tool catalog this
// server offers — the same list the /dashboard/mcp feed serves.
func TestG35ToolsView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "tools")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/tools")
	tools, ok := feed["tools"].([]any)
	if !ok {
		t.Fatal("tools missing from tools feed")
	}
	if got := g35Count(t, feed, "total"); got != float64(len(tools)) {
		t.Errorf("total = %v, want %d", got, len(tools))
	}
	srvTools, _ := srv.mcpToolsPayload()
	if len(tools) != len(srvTools) {
		t.Errorf("tools feed = %d, want %d (the server's real MCP tool catalog)", len(tools), len(srvTools))
	}
	for i, tl := range tools {
		m, _ := tl.(map[string]any)
		if m["name"] == "" {
			t.Errorf("tools[%d] has no name", i)
		}
	}
}

// TestG35RadarView: the radar computes hourly buckets from real ledger
// usage — an empty ledger reads as empty buckets with has_events:false.
func TestG35RadarView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "radar")

	srv, led := g35NewLedgerServer(t)
	// Empty ledger: honest empty state.
	empty := g35GetFeed(t, srv, "/dashboard/radar")
	if empty["has_events"] != false {
		t.Errorf("empty ledger has_events = %v, want false", empty["has_events"])
	}
	if buckets, ok := empty["buckets"].([]any); !ok || len(buckets) != 0 {
		t.Errorf("empty ledger buckets = %#v, want empty", empty["buckets"])
	}

	// Record three real usage rows across two different hours.
	prices := ledger.Prices{}
	seed := func(ok bool, completion int) {
		t.Helper()
		if _, err := led.RecordUsage(context.Background(), ledger.Usage{
			GatewayKeyID:     "d9-k1",
			Provider:         "d9-prov",
			Model:            "d9-model",
			PromptTokens:     10,
			CompletionTokens: completion,
			TotalTokens:      10 + completion,
			SplitKnown:       true,
			OK:               ok,
		}, prices); err != nil {
			t.Fatalf("RecordUsage: %v", err)
		}
	}
	seed(true, 1000) // this hour: 1 OK, 1k tokens
	seed(false, 500) // same hour: 1 error
	seed(true, 2000) // next hour: 1 OK, 2k tokens

	feed := g35GetFeed(t, srv, "/dashboard/radar")
	if feed["has_events"] != true {
		t.Errorf("has_events = %v, want true", feed["has_events"])
	}
	if got := g35Count(t, feed, "total_requests"); got != 3 {
		t.Errorf("total_requests = %v, want 3", got)
	}
	if got := g35Count(t, feed, "total_ok"); got != 2 {
		t.Errorf("total_ok = %v, want 2", got)
	}
	if got := g35Count(t, feed, "total_errors"); got != 1 {
		t.Errorf("total_errors = %v, want 1", got)
	}
	// 1000 + 500 + 2000 = 3500 completion tokens across all 3 events.
	if got := g35Count(t, feed, "total_completion_tokens"); got != 3500 {
		t.Errorf("total_completion_tokens = %v, want 3500", got)
	}
	buckets, _ := feed["buckets"].([]any)
	if len(buckets) == 0 {
		t.Error("buckets empty — expected at least one hour bucket")
	}

	// The dashboard JS reads the backend's total_errors field name.
	if !strings.Contains(body, "d.total_errors") {
		t.Error("dashboard JS does not read d.total_errors")
	}
	if strings.Contains(body, "d.total_err)") {
		t.Error("dashboard JS still reads the stale d.total_err field")
	}

	// A ledger failure surfaces as an honest 500, never a 200 empty state.
	if err := led.Close(); err != nil {
		t.Fatalf("ledger Close: %v", err)
	}
	if rec := doReq(t, srv, http.MethodGet, "/dashboard/radar", "", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("closed ledger radar = %d, want 500 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestG35TrafficInspectorView: the inspector reads the live access-log
// capture ring — no ring attached answers available:false with an honest
// note; a ring with no lines answers an empty list.
func TestG35TrafficInspectorView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "traffic-inspector")

	// No ring attached: honest unavailable state.
	srv := newTestServer(t, &fakeEngine{})
	empty := g35GetFeed(t, srv, "/dashboard/traffic-inspector")
	if empty["available"] != false {
		t.Errorf("no ring: available = %v, want false", empty["available"])
	}
	if empty["note"] == "" {
		t.Error("no-ring inspector feed must carry an honest note")
	}
	if lines, ok := empty["lines"].([]any); !ok || len(lines) != 0 {
		t.Errorf("no ring: lines = %#v, want empty", empty["lines"])
	}

	// Attach the ring, make a real request, export must carry it. A
	// non-access log line in the ring must never render as a blank row.
	ring := NewAPILogRing(100)
	ring.append("codvian-router starting")
	srv = newTestServer(t, &fakeEngine{}, WithAPILogCapture(ring))
	if rec := doReq(t, srv, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", rec.Code)
	}
	feed := g35GetFeed(t, srv, "/dashboard/traffic-inspector")
	if feed["available"] != true {
		t.Errorf("ring attached: available = %v, want true", feed["available"])
	}
	lines, _ := feed["lines"].([]any)
	if len(lines) == 0 {
		t.Error("lines empty — expected the captured /healthz access line")
	}
	found := false
	for _, l := range lines {
		m, _ := l.(map[string]any)
		if m["method"] == "" || m["path"] == "" {
			t.Errorf("inspector row has blank method/path (non-access line leaked): %#v", m)
		}
		if p, _ := m["path"].(string); strings.Contains(p, "/healthz") {
			found = true
		}
	}
	if !found {
		t.Error("inspector does not contain the actual /healthz access line")
	}
	if got := g35Count(t, feed, "count"); got != float64(len(lines)) {
		t.Errorf("count = %v, want %d (every captured line exported)", got, len(lines))
	}
}

// TestG35AgentSkillsView: the skills feed lists the live A2A skill
// catalog — names, input/output modes only, never invented skills.
func TestG35AgentSkillsView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "agent-skills")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/agent-skills")
	skills, ok := feed["skills"].([]any)
	if !ok {
		t.Fatal("skills missing from agent-skills feed")
	}
	want := a2a.SkillDescriptorsFor(srv.a2aSkillSource(context.Background()))
	if len(skills) != len(want) {
		t.Errorf("skills = %d, want %d (live SkillDescriptorsFor)", len(skills), len(want))
	}
	// The feed's skill ids must match the live source-derived list
	// exactly, in order — a static-list regression drops any
	// source-bound skill the moment the source exposes one.
	for i, d := range want {
		if i >= len(skills) {
			break
		}
		m, _ := skills[i].(map[string]any)
		if m["id"] != d.ID {
			t.Errorf("skills[%d].id = %v, want %q (live SkillDescriptorsFor order)", i, m["id"], d.ID)
		}
	}
	if len(skills) < 13 {
		t.Errorf("skills = %d, want at least the thirteen static skills", len(skills))
	}
	conductor := false
	for i, s := range skills {
		m, _ := s.(map[string]any)
		if m["id"] == "conductor" {
			conductor = true
		}
		for _, field := range []string{"input_modes", "output_modes"} {
			modes, _ := m[field].([]any)
			if len(modes) != 1 || modes[0] != "text" {
				t.Errorf("skills[%d].%s = %#v, want [text]", i, field, m[field])
			}
		}
	}
	if !conductor {
		t.Error("conductor skill missing from agent-skills feed")
	}
	if got := g35Count(t, feed, "total"); got != float64(len(skills)) {
		t.Errorf("total = %v, want %d", got, len(skills))
	}
	if feed["source_live"] != true {
		t.Errorf("source_live = %v, want true", feed["source_live"])
	}
	for i, s := range skills {
		m, _ := s.(map[string]any)
		if m["name"] == "" {
			t.Errorf("skills[%d] has no name", i)
		}
	}
}

// TestG35MediaProvidersView: the media-providers feed lists catalog
// providers in media categories joined with live registry state — no
// media-category providers reads as an honest empty state.
func TestG35MediaProvidersView(t *testing.T) {
	body := g35DashboardBody(t)
	g35AssertViewRenders(t, body, "media-providers")

	srv := newTestServer(t, &fakeEngine{})
	feed := g35GetFeed(t, srv, "/dashboard/media-providers")
	providers, ok := feed["providers"].([]any)
	if !ok {
		t.Fatal("providers missing from media-providers feed")
	}
	// Count how many media-category providers the catalog actually has.
	want := 0
	for _, cat := range []catalog.Category{catalog.CategoryAudio, catalog.CategorySearch} {
		want += len(catalog.ByCategory(cat))
	}
	if len(providers) != want {
		t.Errorf("providers = %d, want %d (one row per media-category catalog provider)", len(providers), want)
	}
	if got := g35Count(t, feed, "total"); got != float64(want) {
		t.Errorf("total = %v, want %d", got, want)
	}
	for i, p := range providers {
		m, _ := p.(map[string]any)
		if m["id"] == "" {
			t.Errorf("providers[%d] has no id", i)
		}
		// Fresh server with no registry: honest connected=false.
		if m["connected"] != false {
			t.Errorf("providers[%d] = %#v, want connected=false on a fresh server", i, m)
		}
	}
	if feed["catalog_wired"] != true {
		t.Errorf("catalog_wired = %v, want true (catalog is the wired source)", feed["catalog_wired"])
	}

	// A present-but-disabled provider is never connected; an enabled
	// one is. Deepgram and AssemblyAI are real audio-category providers.
	srv2 := newTestServer(t, &fakeEngine{}, WithDashboardProviders(g35MediaLister{provs: []provider.DashboardProvider{
		{ID: "deepgram", Name: "Deepgram", Enabled: false},
		{ID: "assemblyai", Name: "AssemblyAI", Enabled: true},
	}}))
	feed2 := g35GetFeed(t, srv2, "/dashboard/media-providers")
	byID := map[string]map[string]any{}
	for _, p := range feed2["providers"].([]any) {
		m, _ := p.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if dg := byID["deepgram"]; dg == nil || dg["connected"] != false || dg["present"] != true || dg["enabled"] != false {
		t.Errorf("deepgram = %#v, want present=true enabled=false connected=false", dg)
	}
	if aa := byID["assemblyai"]; aa == nil || aa["connected"] != true || aa["enabled"] != true {
		t.Errorf("assemblyai = %#v, want enabled=true connected=true", aa)
	}
}

// TestG35MediaProvidersJoinArms isolates each join arm: CatalogID-only
// (production shape: generated registry id, unrelated display name),
// Name-only (no CatalogID, unrelated id), and a disabled CatalogID
// match that must read present but never connected.
func TestG35MediaProvidersJoinArms(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithDashboardProviders(g35MediaLister{provs: []provider.DashboardProvider{
		{ID: "prov_catalogonly", Name: "Renamed By Operator", CatalogID: "deepgram", Enabled: true},
		{ID: "prov_nameonly", Name: "AssemblyAI", Enabled: true},
		{ID: "prov_disabled", Name: "Also Renamed", CatalogID: "perplexity-search", Enabled: false},
	}}))
	feed := g35GetFeed(t, srv, "/dashboard/media-providers")
	byID := map[string]map[string]any{}
	for _, p := range feed["providers"].([]any) {
		m, _ := p.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if dg := byID["deepgram"]; dg == nil || dg["present"] != true || dg["enabled"] != true || dg["connected"] != true {
		t.Errorf("deepgram = %#v, want present/enabled/connected=true via CatalogID arm alone", dg)
	}
	if aa := byID["assemblyai"]; aa == nil || aa["present"] != true || aa["enabled"] != true || aa["connected"] != true {
		t.Errorf("assemblyai = %#v, want present/enabled/connected=true via Name arm alone", aa)
	}
	if ps := byID["perplexity-search"]; ps == nil || ps["present"] != true || ps["enabled"] != false || ps["connected"] != false {
		t.Errorf("perplexity-search = %#v, want present=true enabled=false connected=false via disabled CatalogID arm", ps)
	}
}

// g35MediaLister feeds fixed dashboard providers to the media join test.
type g35MediaLister struct {
	provs []provider.DashboardProvider
}

func (l g35MediaLister) DashboardProviders() []provider.DashboardProvider { return l.provs }

// TestG35ViewsNoCrossViewPlaceholder: every view section on the served
// dashboard is free of placeholder markers — the borrowed-words sweep
// runs over all fourteen at once so a later edit cannot quietly introduce one.
func TestG35ViewsNoCrossViewPlaceholder(t *testing.T) {
	body := g35DashboardBody(t)
	for _, view := range g35ViewNames {
		g35AssertViewRenders(t, body, view)
	}
	if got := strings.Count(body, `id="view-`); got < 52 {
		t.Errorf("served dashboard has %d view sections, want at least 52 (38 pre-G35 + 10 G35 + 4 D9)", got)
	}
}

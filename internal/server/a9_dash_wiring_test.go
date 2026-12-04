// Lane DASH-1 (A9.3 item 1): quota-view credential + duplicate id fixes.
//
// Proves, against the SERVED dashboard and the real HTTP handler chain:
//   - the Quota Intelligence view has its own pools element
//     (#quotaViewPoolsBody): #quotaPoolsBody now exists exactly once
//     (the Overview widget), so the Quota pools card can no longer
//     render into the wrong view;
//   - the quota view carries its own key card + Load button (like the
//     other admin views), wired to loadQuotaIntelligence(true);
//   - loadQuotaIntelligence sends the sidebar operator key on the
//     admin-scoped GET /api/quota/intelligence (adminHeaders() on the
//     keyed Load, adminGetHeaders() on Refresh/Clear/go()) — asserted
//     as the real statements, mirroring how the M10 admin-load tests
//     assert the Authorization pattern;
//   - GET /api/quota/intelligence through srv.ServeHTTP: 401/403
//     without a key, 200 with the admin key.
package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func a9DashServedBody(t *testing.T) string {
	t.Helper()
	return m10_0DashboardBody(t)
}

func a9DashScript(t *testing.T) string {
	t.Helper()
	return m10_0InlineScript(t, a9DashServedBody(t))
}

// TestA9DashQuotaViewOwnPoolsElement: the Quota view markup has its own
// unique pools element and its own key card + Load button.
func TestA9DashQuotaViewOwnPoolsElement(t *testing.T) {
	body := a9DashServedBody(t)
	start := strings.Index(body, `id="view-quota"`)
	if start < 0 {
		t.Fatal("served dashboard has no view-quota section")
	}
	rest := body[start:]
	end := strings.Index(rest, "</section>")
	if end < 0 {
		t.Fatal("view-quota section is not closed")
	}
	section := rest[:end]
	for _, want := range []string{
		`id="quotaViewPoolsBody"`,
		`id="quotaKeyCard"`,
		`id="quotaLoadBtn"`,
	} {
		if !strings.Contains(section, want) {
			t.Errorf("view-quota section missing %q", want)
		}
	}
	if n := strings.Count(body, `id="quotaPoolsBody"`); n != 1 {
		t.Errorf(`id="quotaPoolsBody" appears %d times in the served page, want exactly 1 (the Overview widget)`, n)
	}
	if n := strings.Count(body, `id="quotaViewPoolsBody"`); n != 1 {
		t.Errorf(`id="quotaViewPoolsBody" appears %d times in the served page, want exactly 1`, n)
	}
}

// TestA9DashQuotaLoadSendsAdminKey: the loader carries the operator key
// pattern on the admin-scoped GET, and the endpoint behaves as the UI
// assumes through the real handler chain.
func TestA9DashQuotaLoadSendsAdminKey(t *testing.T) {
	script := a9DashScript(t)

	// The loader reads the key once per action: keyed Load through the
	// shared adminHeaders() helper (read + clear + toast when absent),
	// Refresh/Clear/go() through adminGetHeaders() (read + clear, no
	// toast on a read-only GET).
	start := strings.Index(script, "function loadQuotaIntelligence(")
	if start < 0 {
		t.Fatal("served script has no loadQuotaIntelligence")
	}
	fn := script[start : start+2200]
	if !strings.Contains(fn, "adminHeaders()") || !strings.Contains(fn, "adminGetHeaders()") {
		t.Error("loadQuotaIntelligence does not send the operator key via adminHeaders()/adminGetHeaders()")
	}
	if !strings.Contains(fn, `fetch(url, fetchOpts)`) {
		t.Error("loadQuotaIntelligence fetch does not pass the keyed options")
	}

	gh := strings.Index(script, "function adminGetHeaders()")
	if gh < 0 {
		t.Fatal("served script has no adminGetHeaders helper")
	}
	helper := script[gh : gh+520]
	for _, want := range []string{
		`$("#operatorKeyInput")`,
		`Authorization`,
		`"Bearer " + key`,
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("adminGetHeaders missing %q", want)
		}
	}

	// The key card Load button loads WITH the key; Refresh and Clear
	// load with the key when the field holds one (useKey false).
	for _, want := range []string{
		`quotaLoadBtn.addEventListener("click", function(){ loadQuotaIntelligence(true); })`,
		`quotaRefreshBtn.addEventListener("click", function(){ loadQuotaIntelligence(false); })`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("quota view wiring missing %q", want)
		}
	}

	// Real handler chain: no key is refused, the admin key is served.
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/api/quota/intelligence", "", "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("GET /api/quota/intelligence without key status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodGet, "/api/quota/intelligence", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/quota/intelligence with admin key status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var d map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&d); err != nil {
		t.Fatalf("decode /api/quota/intelligence: %v", err)
	}
	if _, ok := d["pools"]; !ok {
		t.Error("/api/quota/intelligence response has no pools field")
	}
}

// TestA9DashBareIdSelectorsFixed (A9.3 item 2): every bare-id selector
// is a real querySelector. $ is document.querySelector, so $("id")
// matched nothing — the six known calls are now $("#id"), and the
// served script contains NO string argument to $( ...) that does not
// start with "#", "." or "[".
func TestA9DashBareIdSelectorsFixed(t *testing.T) {
	script := a9DashScript(t)
	for _, want := range []string{
		`$("#modelSyncStatus")`,
		`$("#modelFitSummary")`,
		`$("#catalogAuditBody")`,
		`$("#groupsBody")`,
		`$("#streamLifetimeLine")`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("served script missing fixed selector %q", want)
		}
	}
	bare := regexp.MustCompile(`\$\("(?:[^#.\["])`)
	for _, m := range bare.FindAllString(script, -1) {
		t.Errorf("bare-id selector remains in the served script: %q...", m)
	}
}

// TestA9DashCatalogAuditFeedLive (A9.3 item 2): loadCatalogAudit now
// targets a real element (so the fetch is not dead code) and the
// /dashboard/catalog-audit feed answers through the real handler chain.
func TestA9DashCatalogAuditFeedLive(t *testing.T) {
	script := a9DashScript(t)
	if !strings.Contains(script, `fetch("/dashboard/catalog-audit")`) {
		t.Error(`served script never fetches "/dashboard/catalog-audit"`)
	}
	start := strings.Index(script, "function loadCatalogAudit(){")
	if start < 0 {
		t.Fatal("served script has no loadCatalogAudit")
	}
	if !strings.Contains(script[start:start+80], `$("#catalogAuditBody")`) {
		t.Error(`loadCatalogAudit does not reference $("#catalogAuditBody")`)
	}
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/dashboard/catalog-audit", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/catalog-audit status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
}

// TestA9DashEvalSchedulesSingleLoader (A9.3 item 3): the eval-schedules
// view has ONE loader — go() dispatches it exactly once, the A12
// suites/comparisons/trends ride the same call via a12EvalLoadWith,
// and each Refresh/Load button is wired exactly once.
func TestA9DashEvalSchedulesSingleLoader(t *testing.T) {
	script := a9DashScript(t)
	if n := strings.Count(script, `if(view === "eval-schedules")`); n != 1 {
		t.Errorf("go() dispatches eval-schedules %d times, want exactly 1", n)
	}
	if strings.Contains(script, "a12EvalLoad(false); a12EvalLoad(true)") {
		t.Error("the old double wiring (a12EvalLoad(false); a12EvalLoad(true)) survives in the served script")
	}
	start := strings.Index(script, "function evalSchedLoadAll(")
	if start < 0 {
		t.Fatal("served script has no evalSchedLoadAll")
	}
	fn := script[start : start+900]
	for _, want := range []string{"evalSchedLoadRuns(", "evalSchedLoadSchedulesWith(", "a12EvalLoadWith("} {
		if !strings.Contains(fn, want) {
			t.Errorf("evalSchedLoadAll does not load %q — the A12 feeds are not in the single loader", want)
		}
	}
	for _, sel := range []string{`$("#evalSchedRefreshBtn")`, `$("#evalSchedLoadBtn")`} {
		if n := strings.Count(script, sel); n != 1 {
			t.Errorf("%s is wired %d times in the served script, want exactly 1", sel, n)
		}
	}
	if !strings.Contains(script, `if(loadBtn) loadBtn.addEventListener("click", function(){ evalSchedLoadAll(true); })`) {
		t.Error("the Load-schedules button is not wired to the single keyed loader")
	}
}

// TestA9DashEvalSchedulesKeyedFeedsLive (A9.3 item 3): every feed the
// single loader opens — schedules, runs, suites, comparisons, both
// trends — answers 200 with the admin key and 401/403 without, through
// the real HTTP handler chain (ServeHTTP), so the view's needs-key
// path is real and the keyed path has no spurious error.
func TestA9DashEvalSchedulesKeyedFeedsLive(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	for _, path := range []string{
		"/api/eval/schedules",
		"/api/eval/runs?limit=100",
		"/api/eval/suites",
		"/api/eval/comparisons?limit=20",
		"/api/eval/trends/models?limit=20",
		"/api/eval/trends/cost?limit=50",
	} {
		rec := doReq(t, srv, http.MethodGet, path, "", "")
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Errorf("GET %s without key status = %d, want 401/403", path, rec.Code)
		}
		rec = doReq(t, srv, http.MethodGet, path, "", "test-key-123")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s with admin key status = %d, want 200 (body %q)", path, rec.Code, rec.Body.String())
		}
	}
}

// TestA9DashBudgetTemplatesListSendsKey (A9.3 item 4): the budget
// templates list load carries the operator key when one is typed, and
// the feed answers through the real handler chain.
func TestA9DashBudgetTemplatesListSendsKey(t *testing.T) {
	script := a9DashScript(t)
	start := strings.Index(script, "function a12btLoad(")
	if start < 0 {
		t.Fatal("served script has no a12btLoad")
	}
	fn := script[start : start+700]
	if !strings.Contains(fn, "adminGetHeaders()") {
		t.Error("a12btLoad does not send the operator key on the list load")
	}
	if !strings.Contains(fn, `a12btFetch("/admin/budget-templates", opts)`) {
		t.Error(`a12btFetch("/admin/budget-templates", undefined) still sends no key`)
	}
	if n := strings.Count(script, "a12btLoad(headers)"); n < 2 {
		t.Errorf("save/delete reload the list with the reused headers %d times, want >= 2", n)
	}
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/admin/budget-templates", "", "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Errorf("GET /admin/budget-templates without key status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodGet, "/admin/budget-templates", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Errorf("GET /admin/budget-templates with admin key status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
}

// TestA9DashConsoleEmptyStateHonest (A9.3 item 5): the console view
// never claims the capture feature is missing. Real capture IS wired —
// the shipped binary attaches a capture ring (WithAPILogCapture in the
// main entrypoint) — so the served page states the honest per-instance
// empty condition, and a server with the ring attached serves real,
// redacted lines through the full HTTP chain.
func TestA9DashConsoleEmptyStateHonest(t *testing.T) {
	body := a9DashServedBody(t)
	if strings.Contains(body, "not wired in this build") {
		t.Error("the dead not-wired message survives in the served dashboard")
	}
	if !strings.Contains(body, "No server log lines captured yet") {
		t.Error("served dashboard has no honest empty state for captured:false")
	}
	// Same wiring the main entrypoint uses: a real capture ring. The
	// server logs three lines, GET /api/logs (admin scope, ServeHTTP)
	// answers captured:true with real lines.
	ring := NewAPILogRing(100)
	srv := newTestServer(t, &fakeEngine{}, WithAPILogCapture(ring))
	srv.logger.Printf("lane-dash1 capture probe line one")
	srv.logger.Printf("lane-dash1 capture probe line two")
	rec := doReq(t, srv, http.MethodGet, "/api/logs?limit=100", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/logs with admin key status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var d struct {
		Captured bool `json:"captured"`
		Lines    []struct {
			Line string `json:"line"`
		} `json:"lines"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&d); err != nil {
		t.Fatalf("decode /api/logs: %v", err)
	}
	if !d.Captured || len(d.Lines) < 2 {
		t.Fatalf("captured=%v lines=%d, want captured:true with the logged lines", d.Captured, len(d.Lines))
	}
	if !strings.Contains(d.Lines[0].Line, "line two") {
		t.Errorf("newest-first violated: first line = %q", d.Lines[0].Line)
	}
}

// TestA9DashBreadcrumbTitlesMap (A9.5 item 2): the breadcrumb titles
// map names every view added here — org-teams, eval-schedules,
// guardrails, cost-estimation — with the same title the section's own
// <h1> carries, so the topbar crumb never falls back to a raw view id.
func TestA9DashBreadcrumbTitlesMap(t *testing.T) {
	body := a9DashServedBody(t)
	script := a9DashScript(t)
	for _, e := range []struct{ view, title, h1 string }{
		{"org-teams", "Organizations & Teams", "<h1>Organizations & Teams</h1>"},
		{"eval-schedules", "Evaluation Schedules", "<h1>Evaluation Schedules</h1>"},
		{"guardrails", "Guardrails", "<h1>Guardrails</h1>"},
		{"cost-estimation", "Cost Estimation", "<h1>Cost Estimation</h1>"},
	} {
		entry := `"` + e.view + `":"` + e.title + `"` // keys must be quoted (hyphenated ids are not valid bare keys)
		if !strings.Contains(script, entry) {
			t.Errorf("titles map missing %s", entry)
		}
		if !strings.Contains(body, e.h1) {
			t.Errorf("view %s h1 is not %q — the breadcrumb must match the heading", e.view, e.title)
		}
	}
}

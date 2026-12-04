// Lane DASH-2 (A9.1/A9.2/A9.5 dashboard items). Proves, against the
// SERVED dashboard and the real HTTP handler chain (ServeHTTP), that:
//
//   - A9.1.1 the dedicated Guardrails view is wired, not dead markup:
//     it has its own loader over the live GET /dashboard/guardrails
//     feed, a go("guardrails") dispatch and every button bound;
//   - A9.1.2 the Cost Estimation view is wired to the real backend:
//     the estimate form POSTs /api/cost/estimate and the reconciliation
//     card POSTs /api/cost/reconcile (its label no longer names a
//     not-implemented route);
//   - A9.2 the Organization / Team actions view is reachable: a nav
//     button, a go("org-actions") case, and a per-org Manage action in
//     the Organizations list that opens it with that org selected;
//   - A9.5.1 the try-it explorer (web/tryit.html) is served at
//     GET /dashboard/tryit, linked from the dashboard nav, and the
//     SERVED page's embedded route list is exactly the guard table.
//
// Every endpoint is driven through the real handler chain: 200 with the
// admin key, 401/403 without, so the view's keyed path is real.
package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// a9d2Script is the served dashboard's inline script.
func a9d2Script(t *testing.T) string {
	t.Helper()
	return m10_0InlineScript(t, m10_0DashboardBody(t))
}

// a9d2Section returns the served HTML of <section id="view-...">.
func a9d2Section(t *testing.T, body, id string) string {
	t.Helper()
	start := strings.Index(body, `id="`+id+`"`)
	if start < 0 {
		t.Fatalf("served dashboard has no section id=%q", id)
	}
	rest := body[start:]
	end := strings.Index(rest, "</section>")
	if end < 0 {
		t.Fatalf("section id=%q is not closed", id)
	}
	return rest[:end]
}

// ---- A9.1.1 Guardrails dedicated view ----

func TestA9Dash2GuardrailsViewWired(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := a9d2Script(t)
	section := a9d2Section(t, body, "view-guardrails")

	for _, want := range []string{
		`id="view-guardrails"`, `data-view="guardrails"`,
		`id="gvGuardrailsRefreshBtn"`, `id="gvGuardrailsLoadBtn"`,
		`id="guardrailsRefreshConfigBtn"`,
		`id="gvGrChecked"`, `id="gvGrRedacted"`, `id="gvGrBlocked"`,
		`id="gvGrRefusalChain"`, `id="gvGrFailover243"`, `id="gvGrFailover257"`,
		`id="gvGrKeyScoping"`, `id="gvGrConfigBody"`, `id="gvGrAsyncBody"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("served dashboard missing guardrails marker %q", want)
		}
	}
	// The broken markup the wire-up replaces must be gone: a stray
	// "</" followed by whitespace then a tag is malformed HTML.
	for _, bad := range []string{"</            <div", "yet.</            </div>"} {
		if strings.Contains(section, bad) {
			t.Errorf("guardrails view still carries malformed markup %q", bad)
		}
	}
	// The view has its own loader + a go() dispatch + button bindings —
	// the exact things the dead markup lacked.
	for _, want := range []string{
		"function gvLoadGuardrails(",
		`fetch("/dashboard/guardrails"`,
		`if(view === "guardrails"){ gvLoadGuardrails(false); }`,
		`$("#gvGuardrailsRefreshBtn").addEventListener("click", function(){ gvLoadGuardrails(false); })`,
		`$("#gvGuardrailsLoadBtn").addEventListener("click", function(){ gvLoadGuardrails(true); })`,
		`$("#guardrailsRefreshConfigBtn").addEventListener("click", function(){ gvLoadGuardrails(false); })`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("served script missing guardrails wiring %q", want)
		}
	}
	// The loader keys the admin GET the same way the Settings view does.
	if !strings.Contains(script, "function gvLoadGuardrails(useKey)") {
		t.Error("gvLoadGuardrails must take the useKey flag like the other admin loaders")
	}
}

func TestA9Dash2GuardrailsFeedLive(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/dashboard/guardrails", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/guardrails status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var feed struct {
		Config map[string]any `json:"config"`
		Types  []any          `json:"types"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode /dashboard/guardrails: %v", err)
	}
	for _, k := range []string{"block_pii", "block_secrets", "block_injection"} {
		if _, ok := feed.Config[k]; !ok {
			t.Errorf("guardrails feed config lacks %q (the dedicated config table renders from it)", k)
		}
	}
	if feed.Types == nil {
		t.Error("guardrails feed types is nil; the config table renders its rows from it")
	}
}

// ---- A9.1.2 Cost Estimation ----

func TestA9Dash2CostEstimateWired(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := a9d2Script(t)

	for _, want := range []string{
		`id="costEstimateBtn"`, `id="costEstimateClearBtn"`, `id="costEstLoadBtn"`,
		`id="costEstModel"`, `id="costEstMessages"`,
		`id="costEstOutPromptTokens"`, `id="costEstOutEstCompletion"`,
		`id="costEstOutCost"`, `id="costEstOutCostKnown"`, `id="costEstOutPriceSource"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("served dashboard missing cost-estimate marker %q", want)
		}
	}
	for _, want := range []string{
		"function costEstimateRun(",
		`fetch("/api/cost/estimate"`,
		`$("#costEstimateBtn").addEventListener("click", costEstimateRun)`,
		`$("#costEstLoadBtn").addEventListener("click", costEstimateRun)`,
		`$("#costEstimateClearBtn").addEventListener("click"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("served script missing cost-estimate wiring %q", want)
		}
	}
	if n := strings.Count(script, `fetch("/api/cost/estimate"`); n != 1 {
		t.Errorf("served script fetches /api/cost/estimate %d times, want 1", n)
	}
}

func TestA9Dash2CostEstimateFeedLive(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	body := `{"model":"test-model","messages":[{"role":"user","content":"Hello there"}]}`
	// Without a key the admin-scoped endpoint refuses — which is why
	// the view carries a key card.
	rec := doReq(t, srv, http.MethodPost, "/api/cost/estimate", body, "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/cost/estimate without key status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodPost, "/api/cost/estimate", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/cost/estimate with admin key status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var est struct {
		Model              string `json:"model"`
		PromptTokens       int    `json:"prompt_tokens"`
		PromptTokensSource string `json:"prompt_tokens_source"`
		EstCompletion      int    `json:"estimated_completion_tokens"`
		CostKnown          bool   `json:"cost_known"`
		EstimateNote       string `json:"estimate_note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &est); err != nil {
		t.Fatalf("decode estimate: %v (body %q)", err, rec.Body.String())
	}
	if est.Model != "test-model" {
		t.Errorf("estimate model = %q, want test-model", est.Model)
	}
	if est.PromptTokens <= 0 || est.PromptTokensSource == "" {
		t.Errorf("estimate prompt_tokens = %d source = %q, want >0 with a source", est.PromptTokens, est.PromptTokensSource)
	}
	if est.EstCompletion <= 0 {
		t.Errorf("estimate estimated_completion_tokens = %d, want >0", est.EstCompletion)
	}
	if est.EstimateNote == "" {
		t.Error("estimate carries no estimate_note (the view renders it as the basis)")
	}
}

func TestA9Dash2CostReconcileWired(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := a9d2Script(t)

	// The card names the REAL route and never claims it is unimplemented.
	if !strings.Contains(body, "POST /api/cost/reconcile") {
		t.Error("reconciliation card does not name the real route POST /api/cost/reconcile")
	}
	if strings.Contains(body, "not yet implemented") {
		t.Error("served page still claims the reconciliation feature is not implemented")
	}
	if strings.Contains(body, "GET /api/cost/reconciliation") {
		t.Error("served page still names the non-existent route GET /api/cost/reconciliation")
	}
	for _, want := range []string{
		`id="costReconBtn"`, `id="costReconModel"`, `id="costReconEstCost"`,
		`id="costReconPromptTokens"`, `id="costReconCompletionTokens"`,
		`id="costReconOutStatus"`, `id="costReconOutVariance"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("served dashboard missing reconciliation marker %q", want)
		}
	}
	for _, want := range []string{
		"function costReconcileRun(",
		`fetch("/api/cost/reconcile"`,
		`$("#costReconBtn").addEventListener("click", costReconcileRun)`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("served script missing reconciliation wiring %q", want)
		}
	}
}

func TestA9Dash2CostReconcileFeedLive(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	body := `{"model":"test-model","estimated_cost_usd":0.01,"estimate_known":true,"usage":{"prompt_tokens":10,"completion_tokens":5},"split_known":true}`
	rec := doReq(t, srv, http.MethodPost, "/api/cost/reconcile", body, "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/cost/reconcile without key status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodPost, "/api/cost/reconcile", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/cost/reconcile with admin key status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var r struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode reconcile: %v (body %q)", err, rec.Body.String())
	}
	switch r.Status {
	case "reconciled", "estimate_unknown", "actual_unknown", "usage_missing":
	default:
		t.Errorf("reconcile status = %q, want one of the documented statuses", r.Status)
	}
}

// ---- A9.2 Organization / Team actions reachability ----

func TestA9Dash2OrgActionsReachable(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := a9d2Script(t)

	// A nav button exists and points at a real section.
	if !strings.Contains(body, `data-view="org-actions"`) {
		t.Error("no nav button for org-actions (data-view=\"org-actions\")")
	}
	if !strings.Contains(body, `id="view-org-actions"`) {
		t.Error("no view-org-actions section")
	}
	// A go() case exists for it.
	if !strings.Contains(script, `if(view === "org-actions")`) {
		t.Error("go() has no org-actions case")
	}
	// The Organizations list carries a visible Manage action per row.
	if !strings.Contains(script, "data-org-manage") {
		t.Error("org rows carry no data-org-manage action")
	}
	if !strings.Contains(script, `go("org-actions")`) {
		t.Error("the Manage action does not open org-actions")
	}
	if !strings.Contains(body, `id="orgActionsSelected"`) {
		t.Error("org-actions view has no selected-org line")
	}
	// The Manage action pre-selects the org in the forms the view uses.
	for _, want := range []string{`$("#teamCreateOrgId")`, `$("#roleOrgId")`} {
		if !strings.Contains(script, want) {
			t.Errorf("Manage action does not prefill %s", want)
		}
	}
}

func TestA9Dash2OrgFeedLive(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/api/org", "", "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("GET /api/org without key status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodGet, "/api/org", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/org with admin key status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("decode /api/org: %v", err)
	}
	if _, ok := d["orgs"]; !ok {
		t.Errorf("/api/org response has no orgs field (body %q)", rec.Body.String())
	}
}

// ---- A9.5.1 try-it explorer served + linked ----

func TestA9Dash2TryItServedAndLinked(t *testing.T) {
	dash := m10_0DashboardBody(t)
	if !strings.Contains(dash, `href="/dashboard/tryit"`) {
		t.Error("dashboard nav has no link to the try-it explorer")
	}

	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/dashboard/tryit", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/tryit status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("GET /dashboard/tryit Content-Type = %q, want text/html", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "API Try-It") || !strings.Contains(body, "const ROUTES = ") {
		t.Fatal("served try-it page is not the explorer (no title / ROUTES blob)")
	}

	// The SERVED page's embedded route list is exactly the guard table —
	// the explorer lists only routes that exist, nothing stale.
	start := strings.Index(body, "const ROUTES = ")
	if start < 0 {
		t.Fatal("served try-it page has no embedded ROUTES blob")
	}
	blob := body[start+len("const ROUTES = "):]
	end := strings.Index(blob, "// END TRYIT-ROUTES-JSON")
	if end < 0 {
		t.Fatal("served try-it ROUTES blob has no END marker")
	}
	jsonText := strings.TrimSuffix(strings.TrimSpace(blob[:end]), ";")
	var routes []GuardRoute
	if err := json.Unmarshal([]byte(jsonText), &routes); err != nil {
		t.Fatalf("served try-it ROUTES JSON does not parse: %v", err)
	}
	want := RouteTable()
	if len(routes) != len(want) {
		t.Fatalf("served try-it lists %d routes, guard table has %d", len(routes), len(want))
	}
	for i, w := range want {
		g := routes[i]
		if g.Method != w.Method || g.Path != w.Path {
			t.Fatalf("served try-it route %d = %s %s, guard table = %s %s (stale entry)", i, g.Method, g.Path, w.Method, w.Path)
		}
	}
}

// TestA9Dash2DashboardStillBare confirms the try-it route did not shadow
// the dashboard: GET /dashboard still serves index.html.
func TestA9Dash2DashboardStillBare(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, http.MethodGet, "/dashboard", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `id="view-guardrails"`) {
		t.Error("GET /dashboard no longer serves the dashboard page")
	}
}

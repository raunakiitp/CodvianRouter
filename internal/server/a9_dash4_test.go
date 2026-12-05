// Lane DASH-4 (§A9.4 items 6-12): the operator-accounts, translators,
// compression-analytics, A2A task-control, price-book and per-model
// latency surfaces, plus the recorded A9.4 §12 resilience decision.
//
// Every surface is proven the way the DASH-1..3 lanes proved theirs:
// against the SERVED dashboard (the section markup + the inline-script
// wiring) AND against the real HTTP handler chain (ServeHTTP), so a
// markup-only render, a hardcoded number or a dead button is never
// accepted as proof.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/observability"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// ---------------------------------------------------------------------------
// Helpers.
// ---------------------------------------------------------------------------

func a9d4Body(t *testing.T) string {
	t.Helper()
	return m10_0DashboardBody(t)
}

func a9d4Script(t *testing.T) string {
	t.Helper()
	return m10_0InlineScript(t, a9d4Body(t))
}

func a9d4Section(t *testing.T, id string) string {
	t.Helper()
	return a9d2Section(t, a9d4Body(t), id)
}

// a9d4Fn returns the source of one top-level dashboard function, from
// its "function <name>(" line to the next top-level function line.
func a9d4Fn(t *testing.T, name string) string {
	t.Helper()
	script := a9d4Script(t)
	start := strings.Index(script, "function "+name+"(")
	if start < 0 {
		t.Fatalf("served script has no function %s", name)
	}
	rest := script[start:]
	if end := strings.Index(rest, "\n  function "); end >= 0 {
		return rest[:end]
	}
	return rest
}

// a9d4Lister is a DashboardProviderLister for the translators test: it
// returns exactly the providers it was built with, so the live feed's
// wire formats are known and recountable.
type a9d4Lister struct{ provs []provider.DashboardProvider }

func (l a9d4Lister) DashboardProviders() []provider.DashboardProvider { return l.provs }

// ---------------------------------------------------------------------------
// §A9.4.6 Operator accounts.
// ---------------------------------------------------------------------------

func TestA9Dash4OperatorsViewWired(t *testing.T) {
	body := a9d4Body(t)
	view := a9d4Section(t, "view-operators")
	script := a9d4Script(t)
	for _, want := range []string{
		`id="view-operators"`, `id="opKeyCard"`, `id="opLoadBtn"`,
		`id="opListBtn"`, `id="opListBody"`, `id="opListEmpty"`, `id="opListMeta"`,
		`id="opCreateName"`, `id="opCreateRole"`, `id="opCreatePassword"`,
		`id="opCreateBtn"`, `id="opCreateMsg"`, `id="opListMsg"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("operator-accounts view missing %q", want)
		}
	}
	for _, want := range []string{
		"function opLoad(", "function opLoadWith(", "function opCreate(",
		`fetch("/api/operators"`,
		`+ "/disable"`, `+ "/enable"`, `+ "/password"`,
		`var opListBtn = $("#opListBtn"); if(opListBtn){ opListBtn.addEventListener("click", function(){ opLoad(false); }); }`,
		`var opCreateBtnEl = $("#opCreateBtn"); if(opCreateBtnEl){ opCreateBtnEl.addEventListener("click", opCreate); }`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("operator-accounts wiring missing %q", want)
		}
	}
	// The admin-scoped GET reads the sidebar operator key the same way
	// every other admin view does (keyed Load + unkeyed retry), and the
	// reload after a write reuses the key that write already consumed.
	loader := a9d4Fn(t, "opLoadWith")
	if !strings.Contains(loader, `fetch("/api/operators", opts)`) {
		t.Error(`opLoadWith does not fetch "/api/operators" with the keyed options`)
	}
	fn := a9d4Fn(t, "opLoad")
	if !strings.Contains(fn, "adminHeaders()") || !strings.Contains(fn, "adminGetHeaders()") {
		t.Error("opLoad does not send the operator key via adminHeaders()/adminGetHeaders()")
	}
	write := a9d4Fn(t, "opWrite")
	if !strings.Contains(write, "opLoadWith(headers)") {
		t.Error("opWrite does not reload the list with the key the write already consumed")
	}
	// Reachability: nav slot, go() dispatch, breadcrumb title.
	if !strings.Contains(body, `data-view="operators"`) {
		t.Error(`no nav slot for the operator-accounts view (data-view="operators")`)
	}
	if !strings.Contains(script, `if(view === "operators"){ opLoad(false); }`) {
		t.Error(`go() has no operators case`)
	}
	if !strings.Contains(script, `"operators":"Operator accounts"`) {
		t.Error(`the breadcrumb titles map has no "operators" entry`)
	}
	// The login form NAMES the operator: the session must bind to a named
	// identity, never ride the shared dashboard password alone.
	if !strings.Contains(body, `id="dashLoginOperator"`) {
		t.Error("the login overlay has no operator-name field")
	}
	if !strings.Contains(body, `{operator: op, password: pw}`) {
		t.Error("dashAuthLogin does not send the operator name with the login")
	}
}

func TestA9Dash4OperatorsRoundTripLive(t *testing.T) {
	_, srv, adminID, adminRaw, _, _, _, _, otherID, otherRaw := a11Setup(t)
	st, err := srv.ensureOperatorStore()
	if err != nil || st == nil {
		t.Fatalf("ensureOperatorStore: %v", err)
	}
	const ownerPass = "d4-owner-password-123456"
	const opPass = "d4-operator-password-123"

	// Create: the first create bootstraps as owner. Naming it after the
	// admin key id is what makes that key able to manage accounts.
	rec := a11Do(t, srv, http.MethodPost, "/api/operators",
		`{"name":"`+adminID+`","password":"`+ownerPass+`","role":"viewer"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("bootstrap create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Name      string `json:"name"`
		Role      string `json:"role"`
		Bootstrap bool   `json:"bootstrap"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if !created.Bootstrap || created.Role != "owner" || created.Name != adminID {
		t.Fatalf("create = %+v, want bootstrap owner named %s", created, adminID)
	}

	// List: names, roles and the disabled flag — never a hash.
	rec = a11Do(t, srv, http.MethodGet, "/api/operators", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), ownerPass) || strings.Contains(rec.Body.String(), "hash") {
		t.Fatalf("operator list leaks a secret: %s", rec.Body.String())
	}
	var list struct {
		Operators []struct {
			Name     string `json:"name"`
			Role     string `json:"role"`
			Disabled bool   `json:"disabled"`
		} `json:"operators"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Operators) != 1 || list.Operators[0].Name != adminID || list.Operators[0].Role != "owner" || list.Operators[0].Disabled {
		t.Fatalf("operators = %+v, want exactly the bootstrap owner", list.Operators)
	}

	// A second account, created by the owner.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators",
		`{"name":"d4-op","password":"`+opPass+`","role":"member"}`, adminRaw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("second create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	// Gate a real feed with the dashboard password so the session matters.
	dash, derr := srv.dashboardAuth()
	if derr != nil {
		t.Fatalf("dashboardAuth: %v", derr)
	}
	if err := dash.SetPassword("d4-feed-password-123456"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	// The named account logs in by name and its session is a live identity.
	rec = doReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		`{"operator":"d4-op","password":"`+opPass+`"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator login status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"operator":"d4-op"`) {
		t.Errorf("login response does not name the operator: %s", rec.Body.String())
	}
	ck := dashSessionCookieFrom(t, rec)
	readFeed := func() int {
		req := httptest.NewRequest(http.MethodGet, "/dashboard/overview", nil)
		req.AddCookie(ck)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := readFeed(); got != http.StatusOK {
		t.Fatalf("feed with the operator session status = %d, want 200", got)
	}

	// Disabling the account ends its dashboard session immediately.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/d4-op/disable", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := readFeed(); got != http.StatusUnauthorized {
		t.Fatalf("feed with a disabled operator's session status = %d, want 401 (session not revoked)", got)
	}

	// Re-enabling restores the account; the revoked session stays dead.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/d4-op/enable", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		`{"operator":"d4-op","password":"`+opPass+`"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("re-login after enable status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Owner-only: a non-owner gateway key can neither disable nor reset.
	for _, path := range []string{"/api/operators/d4-op/disable", "/api/operators/d4-op/password"} {
		rec = a11Do(t, srv, http.MethodPost, path, `{"password":"x-not-used-123"}`, otherRaw)
		if rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with a non-owner key status = %d, want 403: %s", path, rec.Code, rec.Body.String())
		}
	}
	if otherID == "" {
		t.Fatal("a11Setup returned no other key id")
	}

	// Password reset ends the operator's sessions again.
	rec = a11Do(t, srv, http.MethodPost, "/api/operators/d4-op/password",
		`{"password":"d4-operator-password-456"}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("password reset status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodPost, "/dashboard/auth/login",
		`{"operator":"d4-op","password":"d4-operator-password-456"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login with the reset password status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestA9Dash4OperatorListKeylessRefused(t *testing.T) {
	_, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	rec := doReq(t, srv, http.MethodGet, "/api/operators", "", "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("GET /api/operators keyless status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodGet, "/api/operators", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/operators with the admin key status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------
// §A9.4.7 Translators.
// ---------------------------------------------------------------------------

func TestA9Dash4TranslatorsViewWired(t *testing.T) {
	body := a9d4Body(t)
	view := a9d4Section(t, "view-translators")
	script := a9d4Script(t)
	for _, want := range []string{
		`id="view-translators"`, `id="trRefreshBtn"`,
		`id="trFormatBody"`, `id="trFormatEmpty"`, `id="trFormatMeta"`,
		`id="trPairBody"`, `id="trPairEmpty"`, `id="trPairMeta"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("translators view missing %q", want)
		}
	}
	fn := a9d4Fn(t, "loadTranslators")
	if !strings.Contains(fn, `fetch("/api/providers")`) {
		t.Error(`loadTranslators does not read the live GET /api/providers feed`)
	}
	// No number may be copied into the view: the wire formats and pairs are
	// counted from the live response at load time.
	for _, bad := range []string{"wire formats registered", "translation pairs registered", "AllFormats"} {
		if strings.Contains(script, bad) {
			t.Errorf("translators view hardcodes %q instead of counting the live feed", bad)
		}
	}
	if !strings.Contains(body, `data-view="translators"`) {
		t.Error(`no nav slot for the translators view`)
	}
	if !strings.Contains(script, `if(view === "translators"){ loadTranslators(); }`) {
		t.Error(`go() has no translators case`)
	}
	if !strings.Contains(script, `"translators":"Translators"`) {
		t.Error(`the breadcrumb titles map has no "translators" entry`)
	}
}

func TestA9Dash4TranslatorsLiveRecount(t *testing.T) {
	lister := a9d4Lister{provs: []provider.DashboardProvider{
		{ID: "p-openai", Name: "OpenAI-ish", Enabled: true, WireFormat: "openai", Verification: "verified-from-docs"},
		{ID: "p-claude", Name: "Claude-ish", Enabled: true, WireFormat: "claude", Verification: "verified-from-docs"},
		{ID: "p-gemini", Name: "Gemini-ish", Enabled: true, WireFormat: "gemini", Verification: "verified-from-docs"},
		{ID: "p-claude-2", Name: "Claude-ish 2", Enabled: true, WireFormat: "claude", Verification: "verified-from-docs"},
	}}
	srv := newTestServer(t, &fakeEngine{}, WithDashboardProviders(lister))
	// The feed the view reads is auth-exempt and answers 200 keyless.
	rec := doReq(t, srv, http.MethodGet, "/api/providers", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/providers status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var feed struct {
		Providers []struct {
			WireFormat string `json:"wire_format"`
			Name       string `json:"name"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode /api/providers: %v", err)
	}
	// RECOUNT from the live feed — never a copied number.
	perWire := map[string]int{}
	for _, p := range feed.Providers {
		if p.WireFormat == "" {
			continue
		}
		perWire[p.WireFormat]++
	}
	wantFormats := map[string]int{"openai": 1, "claude": 2, "gemini": 1}
	if !reflect.DeepEqual(perWire, wantFormats) {
		t.Fatalf("live wire-format recount = %v, want %v", perWire, wantFormats)
	}
	// The pairs the view derives: every distinct non-openai wire in use.
	pairs := []string{}
	for w := range perWire {
		if w != "openai" {
			pairs = append(pairs, w)
		}
	}
	if len(pairs) != 2 {
		t.Fatalf("derived translation pairs = %v, want 2 (claude, gemini)", pairs)
	}
}

// ---------------------------------------------------------------------------
// §A9.4.8 Compression analytics.
// ---------------------------------------------------------------------------

func TestA9Dash4CompressionViewWired(t *testing.T) {
	body := a9d4Body(t)
	view := a9d4Section(t, "view-compression")
	script := a9d4Script(t)
	for _, want := range []string{
		`id="view-compression"`, `id="caCompWindow"`, `id="caCompRefreshBtn"`,
		`id="caCompKeyCard"`, `id="caCompLoadBtn"`,
		`id="caCompRequests"`, `id="caCompBefore"`, `id="caCompSaved"`,
		`id="caCompRate"`, `id="caCompBody"`, `id="caCompEmpty"`, `id="caCompNote"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("compression view missing %q", want)
		}
	}
	fn := a9d4Fn(t, "loadCompressionAnalytics")
	if !strings.Contains(fn, `fetch("/api/analytics/compression?window="`) {
		t.Error(`loadCompressionAnalytics does not read the live GET /api/analytics/compression feed`)
	}
	if !strings.Contains(fn, "adminHeaders()") || !strings.Contains(fn, "adminGetHeaders()") {
		t.Error("loadCompressionAnalytics does not send the operator key via adminHeaders()/adminGetHeaders()")
	}
	if !strings.Contains(fn, "caCompKeyCard(") {
		t.Error("loadCompressionAnalytics does not show its own needs-key card on a 401/403")
	}
	// Per-provider savings rows come from the feed's by_provider list.
	if !strings.Contains(fn, "by_provider") || !strings.Contains(fn, "saving_rate") {
		t.Error("loadCompressionAnalytics does not render the feed's per-provider savings")
	}
	// Reachability: nav slot, go() dispatch, breadcrumb title.
	if !strings.Contains(body, `data-view="compression"`) {
		t.Error(`no nav slot for the compression view`)
	}
	if !strings.Contains(script, `if(view === "compression"){ loadCompressionAnalytics(false); }`) {
		t.Error(`go() does not load compression analytics when the Compression view opens`)
	}
	if !strings.Contains(script, `"compression":"Compression"`) {
		t.Error(`the breadcrumb titles map has no "compression" entry`)
	}
	// The M10-15 Analytics section stays pinned to its four feeds — the
	// savings roll-up is this view, not a card bolted onto Analytics.
	analytics := a9d4Section(t, "view-analytics")
	if strings.Contains(strings.ToLower(analytics), "compression") {
		t.Error("the Analytics section still carries a compression card (M10-15 cut scope)")
	}
}

func TestA9Dash4CompressionFeedLive(t *testing.T) {
	s, srv, _, adminRaw, _, _, _, _, _, _ := a11Setup(t)
	prices := ledger.Prices{}
	if _, err := s.led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: s.id, Provider: "comp-prov", Model: "m",
		PromptTokens: 25, CompletionTokens: 5, SplitKnown: true, OK: true,
		PromptBeforeCompression: 25, CompressionSavedTokens: 11,
	}, prices); err != nil {
		t.Fatalf("seed compressed row: %v", err)
	}
	if _, err := s.led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: s.id, Provider: "comp-prov", Model: "m",
		PromptTokens: 40, CompletionTokens: 5, SplitKnown: true, OK: true,
		PromptBeforeCompression: 40, CompressionSavedTokens: 20,
	}, prices); err != nil {
		t.Fatalf("seed second compressed row: %v", err)
	}
	// Uncompressed rows stay out of the compression feed.
	if _, err := s.led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: s.id, Provider: "plain-prov", Model: "m",
		PromptTokens: 9, CompletionTokens: 1, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("seed plain row: %v", err)
	}

	rec := doReq(t, srv, http.MethodGet, "/api/analytics/compression?window=day", "", "")
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("GET /api/analytics/compression keyless status = %d, want 401/403", rec.Code)
	}
	rec = doReq(t, srv, http.MethodGet, "/api/analytics/compression?window=day", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/analytics/compression with the admin key status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		HasData                 bool    `json:"has_data"`
		RequestsWithCompression int     `json:"requests_with_compression"`
		PromptBeforeTokens      int     `json:"prompt_before_tokens"`
		TokensSaved             int     `json:"tokens_saved"`
		SavingRate              float64 `json:"saving_rate"`
		ByProvider              []struct {
			Provider           string  `json:"provider"`
			Requests           int     `json:"requests"`
			PromptBeforeTokens int     `json:"prompt_before_tokens"`
			TokensSaved        int     `json:"tokens_saved"`
			SavingRate         float64 `json:"saving_rate"`
		} `json:"by_provider"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode compression feed: %v: %s", err, rec.Body.String())
	}
	if !out.HasData || len(out.ByProvider) != 1 {
		t.Fatalf("feed = %+v, want one comp-prov row", out)
	}
	row := out.ByProvider[0]
	if row.Provider != "comp-prov" || row.Requests != 2 || row.PromptBeforeTokens != 65 || row.TokensSaved != 31 {
		t.Fatalf("comp row = %+v, want comp-prov 2 requests / 65 before / 31 saved", row)
	}
	if out.RequestsWithCompression != 2 || out.PromptBeforeTokens != 65 || out.TokensSaved != 31 {
		t.Fatalf("totals = %d/%d/%d, want 2/65/31", out.RequestsWithCompression, out.PromptBeforeTokens, out.TokensSaved)
	}
}

// ---------------------------------------------------------------------------
// §A9.4.9 A2A task controls.
// ---------------------------------------------------------------------------

func TestA9Dash4A2ATaskControlsWired(t *testing.T) {
	body := a9d4Body(t)
	view := a9d4Section(t, "view-a2a")
	script := a9d4Script(t)
	for _, want := range []string{
		`id="a2aTaskOut"`, `id="a2aSubmitBtn"`, `id="a2aSubmitText"`,
		`id="a2aInspectId"`, `id="a2aInspectBtn"`, `id="a2aCancelBtn"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("a2a view missing task-control marker %q", want)
		}
	}
	fn := a9d4Fn(t, "a2aRpc")
	if !strings.Contains(fn, `fetch("/a2a"`) || !strings.Contains(fn, `method: "POST"`) {
		t.Error("a2aRpc does not POST the real /a2a JSON-RPC endpoint")
	}
	if !strings.Contains(fn, "adminHeaders()") {
		t.Error("a2aRpc does not carry the gateway key (adminHeaders)")
	}
	for _, method := range []string{`"message/send"`, `"tasks/get"`, `"tasks/cancel"`} {
		if !strings.Contains(script, "a2aRpc("+method) {
			t.Errorf("no task control calls a2aRpc(%s)", method)
		}
	}
	// The operators' aggregate status stays the only task listing: the view
	// never invents a per-owner task-list endpoint.
	if strings.Contains(body, "/api/a2a/tasks") {
		t.Error("served dashboard references /api/a2a/tasks (no such endpoint)")
	}
	for _, btn := range []string{
		`var a2aSubmitBtnEl = $("#a2aSubmitBtn"); if(a2aSubmitBtnEl){ a2aSubmitBtnEl.addEventListener("click", a2aSubmitTask); }`,
		`var a2aInspectBtnEl2 = $("#a2aInspectBtn"); if(a2aInspectBtnEl2){ a2aInspectBtnEl2.addEventListener("click", a2aInspectTask); }`,
		`var a2aCancelBtnEl = $("#a2aCancelBtn"); if(a2aCancelBtnEl){ a2aCancelBtnEl.addEventListener("click", a2aCancelTask); }`,
	} {
		if !strings.Contains(script, btn) {
			t.Errorf("task control not bound: %s", btn)
		}
	}
}

func TestA9Dash4A2ATaskControlsLive(t *testing.T) {
	eng := &a2aCaptureEngine{resp: provider.ChatResponse{Content: "d4 router reply", Model: "model-a"}}
	srv := newA2ATestServer(t, eng, t.TempDir(), true)
	// Submit — exactly the JSON-RPC the dashboard's Submit task control sends.
	rec, out := a2aPost(t, srv, a2aSendBody("message/send",
		`{"messages":[{"role":"user","content":"hello there"}]}`), a2aKeyOne)
	if rec != http.StatusOK {
		t.Fatalf("submit status = %d: %v", rec, out)
	}
	if code := a2aErrCode(t, out); code != -1 {
		t.Fatalf("submit: unexpected error %d: %v", code, out)
	}
	task := a2aTask(t, out)
	id, _ := task["id"].(string)
	if id == "" {
		t.Fatalf("submit returned no task id: %v", task)
	}
	if task["state"] != "completed" {
		t.Fatalf("submit state = %v, want completed", task["state"])
	}
	if !strings.Contains(fmt.Sprint(task), "d4 router reply") {
		t.Errorf("submit result does not carry the engine's reply: %v", task)
	}
	// Inspect — tasks/get with the id the submit returned.
	_, out = a2aPost(t, srv, a2aSendBody("tasks/get", fmt.Sprintf(`{"taskId":%q}`, id)), a2aKeyOne)
	if code := a2aErrCode(t, out); code != -1 {
		t.Fatalf("tasks/get: unexpected error %d: %v", code, out)
	}
	got := a2aTask(t, out)
	if got["id"] != id || got["state"] != "completed" {
		t.Fatalf("tasks/get = %v, want id %s completed", got, id)
	}
	// Cancel — a non-terminal task, created through the real service so it
	// is still cancellable, then cancelled with the exact JSON-RPC the
	// dashboard's Cancel task control sends.
	svc, err := srv.a2aService()
	if err != nil {
		t.Fatalf("a2aService: %v", err)
	}
	owner := a2aOwnerForKey(t, srv, a2aKeyOne)
	seeded, err := svc.CreateTask(owner, json.RawMessage(a2aHelloParams))
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	_, out = a2aPost(t, srv, a2aSendBody("tasks/cancel", fmt.Sprintf(`{"taskId":%q}`, seeded.ID)), a2aKeyOne)
	if code := a2aErrCode(t, out); code != -1 {
		t.Fatalf("tasks/cancel: unexpected error %d: %v", code, out)
	}
	if got := a2aTask(t, out); got["state"] != "cancelled" {
		t.Fatalf("tasks/cancel state = %v, want cancelled", got["state"])
	}
	// The live /api/a2a/status counts move with the task controls: one
	// completed + one cancelled across the owner.
	rec2 := doReq(t, srv, http.MethodGet, "/api/a2a/status", "", a2aKeyOne)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/a2a/status status = %d: %s", rec2.Code, rec2.Body.String())
	}
	var st struct {
		Enabled      bool           `json:"enabled"`
		TasksByState map[string]int `json:"tasks_by_state"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.Enabled || st.TasksByState["completed"] != 1 || st.TasksByState["cancelled"] != 1 {
		t.Fatalf("status = %+v, want enabled with completed:1 cancelled:1", st)
	}
}

// ---------------------------------------------------------------------------
// §A9.4.10 Price book.
// ---------------------------------------------------------------------------

func TestA9Dash4PricesViewWired(t *testing.T) {
	body := a9d4Body(t)
	view := a9d4Section(t, "view-prices")
	script := a9d4Script(t)
	for _, want := range []string{
		`id="view-prices"`, `id="pbRefreshBtn"`, `id="pbBody"`, `id="pbEmpty"`, `id="pbMeta"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("price-book view missing %q", want)
		}
	}
	fn := a9d4Fn(t, "loadPrices")
	if !strings.Contains(fn, `fetch("/dashboard/prices")`) {
		t.Error(`loadPrices does not read the live GET /dashboard/prices feed`)
	}
	if !strings.Contains(fn, "input_usd_per_1m") || !strings.Contains(fn, "output_usd_per_1m") || !strings.Contains(fn, "source") {
		t.Error("loadPrices does not render the feed's rate fields")
	}
	if !strings.Contains(body, `data-view="prices"`) {
		t.Error(`no nav slot for the price-book view`)
	}
	if !strings.Contains(script, `if(view === "prices"){ loadPrices(); }`) {
		t.Error(`go() has no prices case`)
	}
	if !strings.Contains(script, `"prices":"Price book"`) {
		t.Error(`the breadcrumb titles map has no "prices" entry`)
	}
	// The Models copy points at the real view instead of the raw-JSON link.
	models := a9d4Section(t, "view-models")
	if !strings.Contains(models, `data-goto="prices"`) {
		t.Error("the Models copy no longer opens the price-book view")
	}
	if strings.Contains(models, `<a href="/dashboard/prices">/dashboard/prices</a>`) {
		t.Error("the Models copy still links the raw-JSON feed instead of the price-book view")
	}
}

func TestA9Dash4PricesFeedLive(t *testing.T) {
	_, srv, _, _, _, _, _, _, _, _ := a11Setup(t)
	// Auth-exempt: the book is operator-set rates, no secrets, so it answers
	// 200 keyless exactly as the view's plain fetch assumes.
	rec := doReq(t, srv, http.MethodGet, "/dashboard/prices", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/prices status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Prices []struct {
			Provider       string   `json:"provider"`
			Model          string   `json:"model"`
			ModelLevel     bool     `json:"model_level"`
			InputUSDPer1M  *float64 `json:"input_usd_per_1m"`
			OutputUSDPer1M *float64 `json:"output_usd_per_1m"`
			Source         string   `json:"source"`
		} `json:"prices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode prices: %v: %s", err, rec.Body.String())
	}
	found := false
	for _, p := range out.Prices {
		if p.Model == "priced-model" {
			found = true
			if !p.ModelLevel {
				t.Errorf("priced-model row = %+v, want a model-level fallback row", p)
			}
			if p.InputUSDPer1M == nil || *p.InputUSDPer1M != 10 {
				t.Errorf("priced-model input = %v, want 10", p.InputUSDPer1M)
			}
			if p.OutputUSDPer1M == nil || *p.OutputUSDPer1M != 30 {
				t.Errorf("priced-model output = %v, want 30", p.OutputUSDPer1M)
			}
		}
	}
	if !found {
		t.Fatalf("price book = %+v, want a priced-model row", out.Prices)
	}
}

// ---------------------------------------------------------------------------
// §A9.4.11 Per-model latency.
// ---------------------------------------------------------------------------

func TestA9Dash4ModelLatencyViewWired(t *testing.T) {
	view := a9d4Section(t, "view-benchmark")
	script := a9d4Script(t)
	for _, want := range []string{
		`id="mlBody"`, `id="mlEmpty"`, `id="mlMeta"`, `id="mlRefreshBtn"`, `id="mlNote"`,
	} {
		if !strings.Contains(view, want) {
			t.Errorf("benchmark view missing per-model-latency marker %q", want)
		}
	}
	fn := a9d4Fn(t, "loadModelLatency")
	if !strings.Contains(fn, `fetch("/api/telemetry/model-latency-stats")`) {
		t.Error(`loadModelLatency does not read the live GET /api/telemetry/model-latency-stats feed`)
	}
	if !strings.Contains(fn, "model_latency_stats") || !strings.Contains(fn, "p95_ms") || !strings.Contains(fn, "samples") {
		t.Error("loadModelLatency does not render the feed's per-model percentiles")
	}
	// Telemetry off is never reported as empty data.
	if !strings.Contains(fn, "503") || !strings.Contains(fn, "Metrics are not enabled") {
		t.Error("loadModelLatency does not show the honest metrics-disabled state")
	}
	if !strings.Contains(script, "loadModelLatency();") {
		t.Error("go() does not load per-model latency when the Benchmark view opens")
	}
}

func TestA9Dash4ModelLatencyFeedLive(t *testing.T) {
	col := observability.NewCollector()
	for i := 0; i < 3; i++ {
		col.Record(observability.Observation{Provider: "prov-a", Model: "model-a", LatencyMs: float64(100 + i*10), Outcome: "ok"})
	}
	col.Record(observability.Observation{Provider: "prov-b", Model: "model-b", LatencyMs: 250, Outcome: "ok"})
	srv := newTestServer(t, &fakeEngine{}, WithTelemetryCollector(col))
	rec := doReq(t, srv, http.MethodGet, "/api/telemetry/model-latency-stats", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/telemetry/model-latency-stats status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Stats []struct {
			Provider string  `json:"provider"`
			Model    string  `json:"model"`
			P50Ms    float64 `json:"p50_ms"`
			P95Ms    float64 `json:"p95_ms"`
			P99Ms    float64 `json:"p99_ms"`
			Samples  uint64  `json:"samples"`
		} `json:"model_latency_stats"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode latency feed: %v: %s", err, rec.Body.String())
	}
	if out.Count != 2 || len(out.Stats) != 2 {
		t.Fatalf("latency feed = %+v, want 2 rows (one per provider/model)", out)
	}
	for _, row := range out.Stats {
		if row.Samples != 3 && row.Samples != 1 {
			t.Errorf("row %+v samples = %d, want 3 or 1", row, row.Samples)
		}
		if row.P50Ms <= 0 || row.P95Ms <= 0 || row.P99Ms <= 0 {
			t.Errorf("row %+v carries no measured percentiles", row)
		}
	}
	// Telemetry off: 503, never an empty list presented as data.
	srv2 := newTestServer(t, &fakeEngine{})
	srv2.obsCollector = nil
	rec = doReq(t, srv2, http.MethodGet, "/api/telemetry/model-latency-stats", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("latency feed with metrics off status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------
// §A9.4.12 Resilience settings decision.
//
// Decision (recorded here because it is enforced by this test): the three
// settings with no runtime backing — breaker threshold, breaker open-for
// and a global cooldown duration — stay UNBUILT and are REMOVED from the
// dashboard copy. The engine reads those values when it is built and
// exposes no setter, so implementing them would mean faking enforcement;
// and a dashboard control that answers 501 is not allowed. The removal is
// the honest choice: the Resilience view now offers only the settings the
// backend genuinely applies and persists (the global cooldown mode and the
// per-model overrides). These two tests are the fail-when-readded /
// fail-when-claimed proof: re-adding the fields to the copy fails the
// first, and claiming enforcement fails the second.
// ---------------------------------------------------------------------------

func TestA9Dash4ResilienceUnbackedFieldsRemoved(t *testing.T) {
	body := a9d4Body(t)
	for _, gone := range []string{"breaker_threshold", "breaker_open_for_seconds", "cooldown_seconds"} {
		if strings.Contains(body, gone) {
			t.Errorf("the served dashboard still names the unbacked field %q — A9.4 §12 removed it", gone)
		}
	}
	for _, want := range []string{
		"stay unbuilt and are not offered as controls",
		"exposes no runtime setter",
		"change them in the config file and restart",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the recorded A9.4 §12 decision is missing from the dashboard copy: %q", want)
		}
	}
	// And no control exists for them: the settings card carries only the
	// global cooldown-mode select the backend applies and persists.
	view := a9d4Section(t, "view-resilience")
	if !strings.Contains(view, `id="m10_11bSettingsModeSel"`) {
		t.Error("the resilience settings card lost its real control (the cooldown-mode select)")
	}
	script := a9d4Script(t)
	if !strings.Contains(script, "m10_11bSettingsPatchBody(mode)") {
		t.Error("the settings PATCH no longer sends the cooldown mode")
	}
	patchStart := strings.Index(script, "function m10_11bSettingsPatchBody(")
	if patchStart < 0 {
		t.Fatal("the served script has no m10_11bSettingsPatchBody")
	}
	marker := "return {cooldown_mode: mode};"
	patchEnd := strings.Index(script[patchStart:], marker)
	if patchEnd < 0 {
		t.Fatal("the settings PATCH body does not send the cooldown mode")
	}
	patch := script[patchStart : patchStart+patchEnd+len(marker)]
	for _, bad := range []string{"breaker", "cooldown_seconds", "open_for"} {
		if strings.Contains(patch, bad) {
			t.Errorf("the settings PATCH body still names an unbacked field: %q in %q", bad, patch)
		}
	}
}

func TestA9Dash4ResilienceUnbackedStillRefused(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	for _, field := range []string{"breaker_threshold", "breaker_open_for_seconds", "cooldown_seconds"} {
		rec := doReq(t, srv, http.MethodPatch, "/api/resilience/settings", `{"`+field+`":5}`, "test-key-123")
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("PATCH {\"%s\":5} status = %d, want 501 (the decision says these stay unbacked): %s", field, rec.Code, rec.Body.String())
		}
	}
	rec := doReq(t, srv, http.MethodGet, "/api/resilience/settings", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/resilience/settings status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Unsupported []struct {
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"unsupported"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode settings: %v: %s", err, rec.Body.String())
	}
	if len(out.Unsupported) != 3 {
		t.Fatalf("unsupported list = %+v, want the 3 unbacked settings", out.Unsupported)
	}
	seen := map[string]bool{}
	for _, u := range out.Unsupported {
		seen[u.Field] = true
		if u.Reason == "" {
			t.Errorf("unbacked setting %q carries no reason", u.Field)
		}
	}
	for _, field := range []string{"breaker_threshold", "breaker_open_for_seconds", "cooldown_seconds"} {
		if !seen[field] {
			t.Errorf("the settings feed no longer reports %q as unbacked — the decision record is stale", field)
		}
	}
}

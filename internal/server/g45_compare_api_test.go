// G45: per-provider comparison endpoint and scheduled wiring.
//
// The endpoint is driven through the real handler over a real eval.Store
// filled by a real multi-engine run of the real general-quality suite, so
// every number asserted here comes from a recorded run — never a seeded
// summary. The scheduled test drives the same path the nightly run takes:
// a multi-engine schedule whose legs come from the server's live provider
// registry.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// g45Registry is a live-model registry stub: it reports one model per
// connected provider so evalMultiEngineLegs can build a leg per provider.
type g45Registry struct{ models []provider.DashboardModel }

func (g45Registry) Models(context.Context) ([]Model, error) { return nil, nil }

func (r g45Registry) DashboardModels() []provider.DashboardModel { return r.models }

// g45Providers is a provider-lister stub for the dashboard/leg source.
type g45Providers struct{ list []provider.DashboardProvider }

func (p g45Providers) DashboardProviders() []provider.DashboardProvider { return p.list }

func g45CompareCall(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	srv.handleEvalProviderCompare(rec, req)
	return rec
}

// g45Engine answers per model so the two legs of one multi-engine run earn
// genuinely different scores from the same suite.
func g45Engine() *a12ModelEngine {
	return &a12ModelEngine{
		bodies: map[string]string{"m-alpha": "hello", "m-beta": "goodbye"},
		usage:  provider.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
	}
}

// TestG45ProviderCompareEndpoint proves GET /api/eval/compare/providers
// answers 200 with two provider rows for a two-provider run, each a real
// distinct per-provider score, and that an unknown suite/run is a 404 while
// a suite with no run is the honest empty state (runs 0, no rows).
func TestG45ProviderCompareEndpoint(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t, WithEvalEngine(g45Engine()))
	st, err := srv.ensureEvalStore()
	if err != nil {
		t.Fatalf("ensure eval store: %v", err)
	}
	eng := g45Engine()
	mer, err := st.CreateMultiEngineRun("general-quality", []eval.MultiEngineLeg{
		{Provider: "alpha", Model: "m-alpha"},
		{Provider: "beta", Model: "m-beta"},
	}, true)
	if err != nil {
		t.Fatalf("create multi-engine run: %v", err)
	}
	sched := srv.evalSchedulerForStore(st)
	if done := sched.RunMultiEngine(context.Background(), mer, func(eval.MultiEngineLeg) eval.Engine { return eng }); done.Status != eval.MultiEngineCompleted {
		t.Fatalf("multi-engine run status = %q, want completed", done.Status)
	}

	rec := g45CompareCall(t, srv, "/api/eval/compare/providers?suite=general-quality")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var pc eval.ProviderComparison
	if err := json.NewDecoder(rec.Body).Decode(&pc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if pc.Suite != "general-quality" || pc.MultiEngineRunID == "" {
		t.Fatalf("view = %+v, want suite + run id", pc)
	}
	if pc.Runs != 2 || len(pc.Providers) != 2 {
		t.Fatalf("providers = %d (runs %d), want 2 rows over 2 runs: %+v", len(pc.Providers), pc.Runs, pc)
	}
	scores := map[string]float64{}
	for _, ps := range pc.Providers {
		if ps.PassRate == nil {
			t.Fatalf("provider %q has no pass rate: %+v", ps.Provider, ps)
		}
		scores[ps.Provider] = *ps.PassRate
	}
	if scores["alpha"] <= scores["beta"] {
		t.Fatalf("per-provider scores not distinct: alpha=%v beta=%v", scores["alpha"], scores["beta"])
	}
	if len(pc.Models) != 2 {
		t.Fatalf("per-model rows = %d, want 2", len(pc.Models))
	}

	// An unknown suite and an unknown run id are 404 — not "no data".
	if rec := g45CompareCall(t, srv, "/api/eval/compare/providers?suite=ghost"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown suite status = %d, want 404", rec.Code)
	}
	if rec := g45CompareCall(t, srv, "/api/eval/compare/providers?run=mer-99999"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown run status = %d, want 404", rec.Code)
	}

	// A suite with no multi-engine run is the honest empty state.
	rec = g45CompareCall(t, srv, "/api/eval/compare/providers?suite=coding")
	if rec.Code != http.StatusOK {
		t.Fatalf("no-run suite status = %d, want 200", rec.Code)
	}
	var empty eval.ProviderComparison
	if err := json.NewDecoder(rec.Body).Decode(&empty); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if empty.Runs != 0 || len(empty.Providers) != 0 {
		t.Fatalf("no-run view = %+v, want runs 0 with no rows", empty)
	}

	// The route is MANAGEMENT: no key is refused, the admin key is served.
	adminKey := adminKeyFor(t, s)
	if rec := doReq(t, srv, http.MethodGet, "/api/eval/compare/providers?suite=general-quality", "", ""); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Errorf("no-key status = %d, want 401/403", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodGet, "/api/eval/compare/providers?suite=general-quality", "", adminKey); rec.Code != http.StatusOK {
		t.Errorf("admin-key status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestG45ScheduledProviderCompareAcrossConnectedProviders proves the
// scheduled wiring: the server derives one leg per connected provider, a
// multi-engine schedule (the nightly comparison) runs the general-quality
// suite once per leg, and the endpoint then reports two provider rows.
func TestG45ScheduledProviderCompareAcrossConnectedProviders(t *testing.T) {
	s := newKeyBudgetSetup(t)
	reg := g45Registry{models: []provider.DashboardModel{
		{ID: "m-alpha", ProviderID: "prov-a", Enabled: true},
		{ID: "m-beta", ProviderID: "prov-b", Enabled: true},
		// A disabled provider must not become a leg.
		{ID: "m-off", ProviderID: "prov-off", Enabled: false},
	}}
	provs := g45Providers{list: []provider.DashboardProvider{
		{ID: "prov-a", Enabled: true},
		{ID: "prov-b", Enabled: true},
		{ID: "prov-off", Enabled: false},
	}}
	srv := s.server(t, WithEvalEngine(g45Engine()), WithRegistry(reg), WithDashboardProviders(provs))

	legs := srv.evalMultiEngineLegs()
	if len(legs) != 2 {
		t.Fatalf("connected-provider legs = %+v, want prov-a and prov-b", legs)
	}

	// Create the nightly per-provider schedule through the API, then run
	// it the way a due tick would.
	rec := doReq(t, srv, http.MethodPost, "/api/eval/schedules",
		`{"id":"nightly-compare","suite":"general-quality","every":"24h","enabled":true,"multi_engine":true,"use_real_engine":true}`,
		adminKeyFor(t, s))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create schedule status = %d: %s", rec.Code, rec.Body.String())
	}
	st, err := srv.ensureEvalStore()
	if err != nil {
		t.Fatalf("ensure eval store: %v", err)
	}
	sched := srv.evalSchedulerForStore(st)
	if _, ok := sched.RunNowSync(context.Background(), "nightly-compare"); !ok {
		t.Fatal("the multi-engine schedule did not record a run")
	}

	rec = g45CompareCall(t, srv, "/api/eval/compare/providers?suite=general-quality")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var pc eval.ProviderComparison
	if err := json.NewDecoder(rec.Body).Decode(&pc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(pc.Providers) != 2 {
		t.Fatalf("providers = %+v, want one row per connected provider", pc.Providers)
	}
	seen := map[string]bool{}
	for _, ps := range pc.Providers {
		seen[ps.Provider] = true
	}
	if !seen["prov-a"] || !seen["prov-b"] {
		t.Fatalf("provider rows = %+v, want prov-a and prov-b", pc.Providers)
	}
}

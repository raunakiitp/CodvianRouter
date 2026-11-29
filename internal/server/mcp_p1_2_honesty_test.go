package server

// P1.2 honesty tests: CompressionStats, QuotaIntelligence and
// CapabilityEntries must read live sources (ledger + catalog) and
// report real values. Each test fails when its wiring is removed
// (zeros / nil / false / 0.0 or key_budget-only rows).

import (
	"context"
	"math"
	"github.com/raunakiitp/codvian-router/internal/mcp"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// newP12HonestyServer builds a test Server with a real ledger and a
// registry holding two models: model-a offered by minimax-code (a
// catalog provider with a recorded tool-calling fact) and model-b
// offered by a provider absent from the catalog.
func newP12HonestyServer(t *testing.T) (*Server, *ledger.Ledger, string) {
	t.Helper()
	s := newKeyBudgetSetup(t)
	reg := mcpTestRegistry{models: []Model{
		{ID: "model-a", ProviderID: "minimax-code", OwnedBy: "Minimax"},
		{ID: "model-b", ProviderID: "no-such-catalog-provider", OwnedBy: "Nobody"},
	}}
	return s.server(t, WithRegistry(reg)), s.led, s.id
}

func f64ptr(v float64) *float64 { return &v }

func TestCompressionStatsReadsLiveLedger(t *testing.T) {
	srv, led, keyID := newP12HonestyServer(t)
	ctx := context.Background()
	record := func(provider string, before, saved int) {
		t.Helper()
		if _, err := led.RecordUsage(ctx, ledger.Usage{
			GatewayKeyID:                keyID,
			Provider:                    provider,
			Model:                       "m",
			PromptTokens:                before,
			CompletionTokens:            0,
			TotalTokens:                 before,
			PromptBeforeCompression:     before,
			CompressionSavedTokens:      saved,
			SplitKnown:                  true,
			OK:                          true,
		}, nil); err != nil {
			t.Fatalf("RecordUsage: %v", err)
		}
	}
	record("p1", 25, 11) // compressed
	record("p1", 15, 0)  // uncompressed: excluded by the saved>0 filter
	record("p2", 40, 20) // compressed

	src := &serverMCPSource{srv: srv}
	st := src.CompressionStats()
	if st.Layers != 2 {
		t.Errorf("Layers = %d, want 2 (providers p1 and p2 with compressed requests)", st.Layers)
	}
	if st.OriginalTokens != 65 {
		t.Errorf("OriginalTokens = %d, want 65 (25 + 40; the saved=0 row is not compressed)", st.OriginalTokens)
	}
	if st.CompressedTokens != 34 {
		t.Errorf("CompressedTokens = %d, want 34 (65 - 31 saved)", st.CompressedTokens)
	}
	wantPct := float64(31) / float64(65) * 100
	if math.Abs(st.SavingsPct-wantPct) > 1e-9 {
		t.Errorf("SavingsPct = %v, want %v (31/65)", st.SavingsPct, wantPct)
	}
	if st.LastUpdated == "" {
		t.Error("LastUpdated is empty")
	}
	if st.InflationRate != 0 || st.BypassCount != 0 {
		t.Errorf("InflationRate = %v, BypassCount = %d, want 0 / 0", st.InflationRate, st.BypassCount)
	}
}

func TestCapabilityEntriesReadsLiveCatalog(t *testing.T) {
	srv, _, _ := newP12HonestyServer(t)
	src := &serverMCPSource{srv: srv}
	entries := src.CapabilityEntries()
	byModel := map[string]mcp.CapabilityEntry{}
	for _, e := range entries {
		byModel[e.ModelID] = e
	}

	p, ok := catalog.ByID("minimax-code")
	if !ok {
		t.Fatal("minimax-code missing from catalog; test fixture is stale")
	}
	wantNative := p.ToolCalling == catalog.ToolCallingSupported
	wantConf := catalogConfidence(p.Verification)
	e, ok := byModel["model-a"]
	if !ok {
		t.Fatal("model-a entry missing")
	}
	if e.ProviderID != "minimax-code" || e.Capability != "tool_calling" || e.Source != "catalog" {
		t.Errorf("model-a entry = %+v, want provider minimax-code / tool_calling / catalog", e)
	}
	if e.Supported == nil || *e.Supported != true {
		t.Errorf("model-a Supported = %v, want true (catalog fact, live-wired)", e.Supported)
	}
	if e.Native != wantNative {
		t.Errorf("model-a Native = %v, want %v", e.Native, wantNative)
	}
	if e.Confidence != wantConf {
		t.Errorf("model-a Confidence = %v, want %v (verification-graded)", e.Confidence, wantConf)
	}

	e2, ok := byModel["model-b"]
	if !ok {
		t.Fatal("model-b entry missing")
	}
	if e2.Supported != nil || e2.Native != false || e2.Confidence != 0.0 || e2.Source != "catalog" {
		t.Errorf("model-b entry = %+v, want Supported=nil Native=false Confidence=0 Source=catalog", e2)
	}
}

func TestQuotaIntelligenceReadsAllLiveSources(t *testing.T) {
	srv, led, keyID := newP12HonestyServer(t)
	ctx := context.Background()

	if err := led.SetKeyBudget(ctx, keyID, 10.0, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("SetKeyBudget: %v", err)
	}
	prices := ledger.Prices{ledger.PriceKey{Model: "priced-model"}: ledger.ModelPrice{PromptPerToken: 10.0 / 1e6, CompletionPerToken: 30.0 / 1e6}}
	if _, err := led.RecordUsage(ctx, ledger.Usage{
		GatewayKeyID: keyID, Provider: "p", Model: "priced-model",
		PromptTokens: 1000, CompletionTokens: 1000, TotalTokens: 2000,
		SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	wantSpent := 0.04

	if err := led.SetQuotaPool(ctx, ledger.QuotaPool{
		ID: "pool-alpha", Name: "Alpha Pool",
		Dimensions: []ledger.QuotaDimension{{Unit: "requests", Window: "daily", Limit: 1000}},
		Allocations: []ledger.PoolAllocation{{KeyID: keyID, Weight: 100, Policy: "hard"}},
	}); err != nil {
		t.Fatalf("SetQuotaPool: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := led.RecordUsage(ctx, ledger.Usage{
			GatewayKeyID: keyID, Provider: "p", Model: "m",
			PromptTokens: 10, CompletionTokens: 0, TotalTokens: 10,
			SplitKnown: true, OK: true,
		}, nil); err != nil {
			t.Fatalf("RecordUsage: %v", err)
		}
	}
	if err := led.SetQuotaSchedule(ctx, ledger.QuotaSchedule{
		ID: "sch-1", PoolID: "pool-alpha", Label: "daily cap",
		BudgetValue: f64ptr(50), BudgetUnit: "usd", BudgetWindow: "daily", Enabled: true,
	}); err != nil {
		t.Fatalf("SetQuotaSchedule: %v", err)
	}
	if err := led.SetInternalBudget(ctx, ledger.InternalBudget{
		ID: "ib-1", Scope: ledger.InternalBudgetScopeProvider, ProviderID: "p",
		Period: "daily", LimitType: ledger.InternalBudgetLimitCurrency, LimitValue: 100, Enabled: true,
	}); err != nil {
		t.Fatalf("SetInternalBudget: %v", err)
	}

	src := &serverMCPSource{srv: srv}
	rows, err := src.QuotaIntelligence("")
	if err != nil {
		t.Fatalf("QuotaIntelligence: %v", err)
	}
	byKind := map[string][]mcp.QuotaIntelEntry{}
	for _, r := range rows {
		byKind[r.Kind] = append(byKind[r.Kind], r)
	}

	var kb *mcp.QuotaIntelEntry
	for i := range byKind["key_budget"] {
		if byKind["key_budget"][i].Target == keyID {
			kb = &byKind["key_budget"][i]
		}
	}
	if kb == nil {
		t.Fatalf("no key_budget row for key %s; rows: %+v", keyID, byKind["key_budget"])
	}
	if kb.BudgetUSD != 10 || kb.Source != "ledger_budget" || kb.Confidence != 0.95 || kb.State != "healthy" {
		t.Errorf("key_budget = %+v, want BudgetUSD=10 Source=ledger_budget Confidence=0.95 State=healthy", *kb)
	}
	if math.Abs(kb.Consumed-wantSpent) > 1e-9 {
		t.Errorf("key_budget Consumed = %v, want %v (real ledger spend)", kb.Consumed, wantSpent)
	}
	if math.Abs(kb.UsedPct-0.4) > 1e-9 {
		t.Errorf("key_budget UsedPct = %v, want 0.4 (0.04/10)", kb.UsedPct)
	}

	var ib *mcp.QuotaIntelEntry
	for i := range byKind["internal_budget"] {
		if byKind["internal_budget"][i].ID == "ib-1" {
			ib = &byKind["internal_budget"][i]
		}
	}
	if ib == nil {
		t.Fatal("no internal_budget row ib-1")
	}
	if ib.BudgetUSD != 100 || ib.Source != "ledger_internal_budget" || ib.State != "healthy" {
		t.Errorf("internal_budget = %+v, want BudgetUSD=100 Source=ledger_internal_budget State=healthy", *ib)
	}
	if math.Abs(ib.Consumed-wantSpent) > 1e-9 {
		t.Errorf("internal_budget Consumed = %v, want %v (real ledger spend)", ib.Consumed, wantSpent)
	}

	var pool *mcp.QuotaIntelEntry
	for i := range byKind["pool"] {
		if byKind["pool"][i].ID == "pool-alpha" && byKind["pool"][i].Filters["unit"] == "requests" {
			pool = &byKind["pool"][i]
		}
	}
	if pool == nil {
		t.Fatal("no pool row for pool-alpha/requests")
	}
	if pool.Consumed != 4 {
		t.Errorf("pool Consumed = %v, want 4 (1 priced + 3 request rows)", pool.Consumed)
	}
	if math.Abs(pool.UsedPct-0.4) > 1e-9 {
		t.Errorf("pool UsedPct = %v, want 0.4 (4/1000)", pool.UsedPct)
	}
	if pool.State != "healthy" {
		t.Errorf("pool State = %v, want healthy", pool.State)
	}

	var sch *mcp.QuotaIntelEntry
	for i := range byKind["schedule"] {
		if byKind["schedule"][i].ID == "sch-1" {
			sch = &byKind["schedule"][i]
		}
	}
	if sch == nil {
		t.Fatal("no schedule row sch-1")
	}
	if sch.Source != "ledger_schedule" || sch.State != "unknown" || sch.BudgetUSD != 50 {
		t.Errorf("schedule = %+v, want Source=ledger_schedule State=unknown BudgetUSD=50", *sch)
	}

	free := byKind["free_tier"]
	if catalog.FreeTierCount() == 0 {
		t.Fatal("catalog.FreeTierCount() = 0; free-tier wiring cannot be exercised")
	}
	if len(free) != catalog.FreeTierCount() {
		t.Errorf("free_tier rows = %d, want %d (catalog.FreeTierCount)", len(free), catalog.FreeTierCount())
	}
	for _, r := range free {
		if r.Source != "catalog_free_tier" || r.State != "healthy" || r.Provider == "" {
			t.Errorf("free_tier row = %+v, want Source=catalog_free_tier State=healthy Provider set", r)
		}
	}
}

// A5-A2A skills end-to-end verification.
//
// Every test in this file drives the REAL A2A HTTP surface: a real
// *Server (newTestServer) with a real ledger, price book, registry
// and provider feed, a real authenticated gateway key, and a real
// POST /a2a carrying skills/invoke. The skill itself is never
// mocked — the assertions read the result payload the skill
// computed from live state, so removing the skill's wiring (the
// ledger read, the price lookup, the token counter, the registry
// read) turns each test red.
//
// The registered surface is derived from the code, never assumed:
// internal/a2a/skills.go builds skillDescriptors and skillHandlers,
// and TestA2ASkillsE2ECardMatchesInvokeSurface pins the agent card
// (GET /.well-known/agent.json) and the skills/invoke dispatch to
// the SAME name set, so a skill added to one and not the other
// fails loudly here.
package server

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/a2a"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/mcp"
	"github.com/raunakiitp/codvian-router/internal/org"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// a2aSkillsE2EKey is the gateway key every E2E test authenticates
// with. It is a static key: StaticKeyVerifier derives its stable
// identity, which is the key id the skills resolve from the
// authenticated caller.
const a2aSkillsE2EKey = "a2a-skills-e2e-key"

// a2aSkillsE2E is the live rig an E2E skill test runs against.
type a2aSkillsE2E struct {
	srv   *Server
	key   string // the bearer token
	keyID string // the caller identity the skills resolve
	led   *ledger.Ledger
	book  *config.PriceBook
}

// newA2ASkillsE2E builds a real server with:
//   - two configured providers (p-alpha enabled with a key, p-beta
//     disabled) exposed through the live dashboard provider feed and
//     the live registry (model-a on p-alpha);
//   - one routing group ("e2e-combo" over p-alpha) so smart-routing
//     has a real combo to rank;
//   - a real ledger and a price book where priced-model costs
//     $10/1M in + $30/1M out (1,000 + 1,000 tokens = $0.04);
//   - A2A enabled and a listen address so the agent card route is
//     registered;
//   - the authenticated caller's own key id.
func newA2ASkillsE2E(t *testing.T) *a2aSkillsE2E {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	cfg.A2AEnabled = true
	cfg.Providers = []config.ProviderConfig{
		{
			ID: "p-alpha", Name: "Alpha", Enabled: true, WireFormat: "openai",
			BaseURL: "https://alpha.invalid", APIKeyEncrypted: "sealed",
			Models: []provider.Model{{ID: "model-a"}},
		},
		{
			ID: "p-beta", Name: "Beta", Enabled: false, WireFormat: "openai",
			BaseURL: "https://beta.invalid", APIKeyEncrypted: "sealed",
			Models: []provider.Model{{ID: "model-b"}},
		},
	}
	cfg.Routing.Groups = map[string][]string{"e2e-combo": {"p-alpha"}}
	cfg.Routing.ChainStrategies = map[string]string{"e2e-combo": "cheapest"}

	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })

	book := config.NewPriceBook()
	book.Entries["priced-model"] = config.ModelPrice{
		InputUSDPer1M: usdPer1M(10), OutputUSDPer1M: usdPer1M(30),
	}
	// gpt-4o is priced too: cost-estimation's price-book verdict is
	// what the test asserts, and an unpriced model would make the
	// "cost_known=false" branch vacuous.
	book.Entries["gpt-4o"] = config.ModelPrice{
		InputUSDPer1M: usdPer1M(2.5), OutputUSDPer1M: usdPer1M(10),
	}
	prices := ledger.Prices{
		ledger.PriceKey{Model: "priced-model"}: {PromptPerToken: 10.0 / 1e6, CompletionPerToken: 30.0 / 1e6},
	}

	srv := newTestServer(t, &fakeEngine{},
		// WithConfig first (it installs the config verifier), then
		// the static verifier so this test's key is the only one.
		WithConfig(cfg),
		WithStaticKeys(a2aSkillsE2EKey),
		WithLedger(led),
		WithLedgerPrices(prices),
		WithPriceBook(book),
		WithRegistry(mcpTestRegistry{models: []Model{
			{ID: "model-a", ProviderID: "p-alpha", OwnedBy: "Alpha"},
			{ID: "model-b", ProviderID: "p-beta", OwnedBy: "Beta"},
		}}),
		WithDashboardProviders(mcpTestProviders{providers: []provider.DashboardProvider{
			{ID: "p-alpha", Name: "Alpha", Enabled: true, WireFormat: "openai"},
			{ID: "p-beta", Name: "Beta", Enabled: false, WireFormat: "openai"},
		}}),
		WithListenAddr("127.0.0.1:20128"),
	)

	keyID, ok := NewStaticKeyVerifier(a2aSkillsE2EKey).KeyID(t.Context(), a2aSkillsE2EKey)
	if !ok || keyID == "" {
		t.Fatal("static verifier cannot name its own key")
	}
	return &a2aSkillsE2E{srv: srv, key: a2aSkillsE2EKey, keyID: keyID, led: led, book: book}
}

// invoke posts one real skills/invoke request over the server's
// HTTP surface and returns the decoded result payload, failing the
// test on any JSON-RPC error (an error means the skill did not run).
func (e *a2aSkillsE2E) invoke(t *testing.T, skill, args string) map[string]any {
	t.Helper()
	status, out := a2aPost(t, e.srv, a2aSkillsBody(skill, args), e.key)
	if status != http.StatusOK {
		t.Fatalf("%s: HTTP status %d, want 200: %v", skill, status, out)
	}
	if code := a2aErrCode(t, out); code != -1 {
		t.Fatalf("%s: JSON-RPC error %d (%s): %v", skill, code, a2aErrMessage(t, out), out)
	}
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s: envelope has no result object: %v", skill, out)
	}
	return res
}

// seedPricedSpend records one priced usage row on the real ledger
// for keyID: 1,000 prompt + 1,000 completion tokens of priced-model
// = $0.04 at $10/1M in and $30/1M out.
func (e *a2aSkillsE2E) seedPricedSpend(t *testing.T, keyID string, prompt, completion int) {
	t.Helper()
	prices := ledger.Prices{
		ledger.PriceKey{Model: "priced-model"}: {PromptPerToken: 10.0 / 1e6, CompletionPerToken: 30.0 / 1e6},
	}
	if _, err := e.led.RecordUsage(t.Context(), ledger.Usage{
		GatewayKeyID: keyID, Provider: "p-alpha", Model: "priced-model",
		PromptTokens: prompt, CompletionTokens: completion,
		TotalTokens: prompt + completion, SplitKnown: true, OK: true,
	}, prices); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
}

// num reads a JSON number from a result payload.
func num(t *testing.T, payload map[string]any, key string) float64 {
	t.Helper()
	v, ok := payload[key]
	if !ok {
		t.Fatalf("result has no %q: %v", key, payload)
	}
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("result[%q] = %#v, want a number", key, v)
	}
	return f
}

// obj reads a nested JSON object from a result payload.
func obj(t *testing.T, payload map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := payload[key].(map[string]any)
	if !ok {
		t.Fatalf("result has no %q object: %v", key, payload)
	}
	return v
}

// TestA2ASkillsE2EInvokeSmartRouting: smart-routing over HTTP ranks
// the real combo and reports ONLY this key's measured metrics. A
// usage row recorded for a foreign key must not appear in the
// result (requests stays 0), which is what fails if the handler
// were served from the ledger-wide ComboMetrics.
func TestA2ASkillsE2EInvokeSmartRouting(t *testing.T) {
	e := newA2ASkillsE2E(t)
	// Foreign key's usage: present in the ledger, never in this
	// caller's result.
	e.seedPricedSpend(t, "some-other-key", 1000, 1000)

	res := e.invoke(t, "smart-routing", `{"task":"write some code"}`)
	if res["scope"] != "gateway-key" {
		t.Errorf("scope = %v, want gateway-key (the HTTP path is a remote key)", res["scope"])
	}
	if res["scoped_to_key"] != e.keyID {
		t.Errorf("scoped_to_key = %v, want the authenticated key %q", res["scoped_to_key"], e.keyID)
	}
	if res["preferred_strategy"] != "code" {
		t.Errorf("preferred_strategy = %v, want code for a coding task", res["preferred_strategy"])
	}
	if got := num(t, res, "candidates_seen"); got != 1 {
		t.Errorf("candidates_seen = %v, want 1 (the one configured combo)", got)
	}
	combo := obj(t, res, "combo")
	if combo["name"] != "e2e-combo" {
		t.Fatalf("combo.name = %v, want e2e-combo", combo["name"])
	}
	if combo["strategy"] != "cheapest" {
		t.Errorf("combo.strategy = %v, want cheapest (the group's chain strategy)", combo["strategy"])
	}
	metrics := obj(t, res, "metrics")
	if res["metrics_known"] != true {
		t.Errorf("metrics_known = %v, want true (the server source reports per-key metrics)", res["metrics_known"])
	}
	if got := num(t, metrics, "requests"); got != 0 {
		t.Errorf("metrics.requests = %v, want 0 — the seeded row belongs to another key and must not be counted", got)
	}
	if note, _ := res["scope_note"].(string); note == "" {
		t.Error("scope_note is empty; a gateway-key caller must be told what the metrics cover")
	}
}

// TestA2ASkillsE2EInvokeQuotaManagement: quota-management reads the
// real key budget from the ledger.
func TestA2ASkillsE2EInvokeQuotaManagement(t *testing.T) {
	e := newA2ASkillsE2E(t)
	if err := e.led.SetKeyBudget(t.Context(), e.keyID, 5.0, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("SetKeyBudget: %v", err)
	}
	e.seedPricedSpend(t, e.keyID, 1000, 1000) // $0.04 of $5.00

	quota := obj(t, e.invoke(t, "quota-management", `{}`), "quota")
	if quota["key_id"] != e.keyID {
		t.Errorf("quota.key_id = %v, want the authenticated key %q", quota["key_id"], e.keyID)
	}
	if quota["has_budget"] != true {
		t.Fatalf("quota.has_budget = %v, want true (the budget was written to the real ledger)", quota["has_budget"])
	}
	if got := num(t, quota, "limit_usd"); got != 5.0 {
		t.Errorf("quota.limit_usd = %v, want 5", got)
	}
	if got := num(t, quota, "spent_usd"); math.Abs(got-0.04) > 1e-9 {
		t.Errorf("quota.spent_usd = %v, want 0.04 from the real ledger row", got)
	}
	if got := num(t, quota, "remaining_usd"); math.Abs(got-4.96) > 1e-9 {
		t.Errorf("quota.remaining_usd = %v, want 4.96", got)
	}
}

// TestA2ASkillsE2EInvokeProviderDiscovery: provider-discovery lists
// the live provider feed, and its enabled_only filter really filters.
func TestA2ASkillsE2EInvokeProviderDiscovery(t *testing.T) {
	e := newA2ASkillsE2E(t)

	all := e.invoke(t, "provider-discovery", `{}`)
	if got := num(t, all, "count"); got != 2 {
		t.Fatalf("provider-discovery count = %v, want 2 configured providers", got)
	}
	if all["scope"] != "gateway-key" {
		t.Errorf("scope = %v, want gateway-key", all["scope"])
	}

	enabled := e.invoke(t, "provider-discovery", `{"enabled_only":true}`)
	if got := num(t, enabled, "count"); got != 1 {
		t.Fatalf("provider-discovery enabled_only count = %v, want 1 (p-beta is disabled)", got)
	}
	rows, ok := enabled["providers"].([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("provider-discovery providers = %#v, want exactly one row", enabled["providers"])
	}
	row, _ := rows[0].(map[string]any)
	if row["id"] != "p-alpha" || row["enabled"] != true {
		t.Errorf("provider row = %v, want the enabled p-alpha", row)
	}
	if models, ok := row["models"].([]any); !ok || len(models) != 1 || models[0] != "model-a" {
		t.Errorf("provider row models = %v, want [model-a] from the live registry", row["models"])
	}

	// A keyless caller cannot ask to see nothing: the query filter
	// is applied to the live set, not ignored.
	filtered := e.invoke(t, "provider-discovery", `{"query":"beta"}`)
	if got := num(t, filtered, "count"); got != 1 {
		t.Errorf("provider-discovery query=beta count = %v, want 1", got)
	}
}

// TestA2ASkillsE2EInvokeCostAnalysis: cost-analysis reports the real
// per-key ledger spend for the window.
func TestA2ASkillsE2EInvokeCostAnalysis(t *testing.T) {
	e := newA2ASkillsE2E(t)
	e.seedPricedSpend(t, e.keyID, 1000, 1000)

	rep := obj(t, e.invoke(t, "cost-analysis", `{"days":30}`), "cost_report")
	if rep["key_id"] != e.keyID {
		t.Errorf("cost_report.key_id = %v, want %q", rep["key_id"], e.keyID)
	}
	if got := num(t, rep, "cost_usd"); math.Abs(got-0.04) > 1e-9 {
		t.Errorf("cost_report.cost_usd = %v, want 0.04 (the priced row just recorded)", got)
	}
	if got := num(t, rep, "days"); got != 30 {
		t.Errorf("cost_report.days = %v, want the requested 30", got)
	}
	if rep["cost_known"] != true {
		t.Errorf("cost_report.cost_known = %v, want true for a priced model", rep["cost_known"])
	}
	byModel, ok := rep["by_model"].([]any)
	if !ok || len(byModel) != 1 {
		t.Fatalf("cost_report.by_model = %#v, want one priced model row", rep["by_model"])
	}
	mc, _ := byModel[0].(map[string]any)
	if mc["model"] != "priced-model" || mc["provider"] != "p-alpha" {
		t.Errorf("by_model row = %v, want p-alpha/priced-model", mc)
	}
	if got := num(t, mc, "prompt_tokens"); got != 1000 {
		t.Errorf("by_model prompt_tokens = %v, want 1000", got)
	}
}

// TestA2ASkillsE2EInvokeHealthReport: health-report reports the live
// router/provider/database state and, for a gateway-key caller, none
// of the operator-only router facts.
func TestA2ASkillsE2EInvokeHealthReport(t *testing.T) {
	e := newA2ASkillsE2E(t)

	res := e.invoke(t, "health-report", `{}`)
	if res["status"] != "ok" {
		t.Errorf("status = %v, want ok (every database is healthy)", res["status"])
	}
	if _, leaked := res["router"]; leaked {
		t.Errorf("result carries a router object %v — router facts are operator-only", res["router"])
	}
	provs := obj(t, res, "providers")
	if got := num(t, provs, "total"); got != 2 {
		t.Errorf("providers.total = %v, want 2", got)
	}
	if got := num(t, provs, "enabled"); got != 1 {
		t.Errorf("providers.enabled = %v, want 1", got)
	}
	disabled, ok := provs["disabled"].([]any)
	if !ok || len(disabled) != 1 || disabled[0] != "p-beta" {
		t.Errorf("providers.disabled = %v, want [p-beta]", provs["disabled"])
	}
	cache := obj(t, res, "cache")
	for _, layer := range []string{"exact", "semantic", "persistent"} {
		if _, ok := cache[layer].(map[string]any); !ok {
			t.Errorf("cache.%s is not an object: %v", layer, cache[layer])
		}
	}
	dbs := obj(t, res, "databases")
	if dbs["healthy"] != true {
		t.Errorf("databases.healthy = %v, want true", dbs["healthy"])
	}
	if files, ok := dbs["files"].([]any); !ok || len(files) == 0 {
		t.Errorf("databases.files = %v, want the live per-file facts", dbs["files"])
	}
}

// TestA2ASkillsE2EInvokeListCapabilities: list-capabilities reports
// the live registries — the skill list, strategies and MCP tool
// names — with no operator-only router block.
func TestA2ASkillsE2EInvokeListCapabilities(t *testing.T) {
	e := newA2ASkillsE2E(t)

	res := e.invoke(t, "list-capabilities", `{}`)
	if _, leaked := res["router"]; leaked {
		t.Errorf("result carries a router object %v — router facts are operator-only", res["router"])
	}
	skills, ok := res["skills"].([]any)
	if !ok || len(skills) != len(a2a.SkillDescriptors()) {
		t.Fatalf("skills = %#v, want the %d registered descriptors", res["skills"], len(a2a.SkillDescriptors()))
	}
	strategies, ok := res["strategies"].([]any)
	if !ok || len(strategies) == 0 {
		t.Fatalf("strategies = %#v, want the live strategy registry", res["strategies"])
	}
	tools := obj(t, res, "mcp_tools")
	if got := num(t, tools, "count"); int(got) != len(mcp.Tools()) {
		t.Errorf("mcp_tools.count = %v, want %d from mcp.Tools()", got, len(mcp.Tools()))
	}
	names, ok := tools["names"].([]any)
	if !ok || len(names) != len(mcp.Tools()) {
		t.Fatalf("mcp_tools.names = %#v, want %d names", tools["names"], len(mcp.Tools()))
	}
}

// TestA2ASkillsE2EInvokeBudgetForecasting: budget-forecasting reads
// the real stored limit and the real 1h/24h spend.
func TestA2ASkillsE2EInvokeBudgetForecasting(t *testing.T) {
	e := newA2ASkillsE2E(t)
	// A calendar limit is what the forecast projects against
	// (active budget window), so store a daily cap as well as the
	// rolling one.
	daily := 1.0
	if err := e.led.SetKeyBudgetConfig(t.Context(), ledger.KeyBudget{
		KeyID:          e.keyID,
		LimitUSD:       1.0,
		DailyLimitUSD:  &daily,
		UnpricedPolicy: ledger.UnpricedFailClosed,
		ResetInterval:  ledger.BudgetResetDaily,
		ResetTime:      "00:00",
	}); err != nil {
		t.Fatalf("SetKeyBudgetConfig: %v", err)
	}
	e.seedPricedSpend(t, e.keyID, 1000, 1000)

	res := e.invoke(t, "budget-forecasting", `{}`)
	if res["key_id"] != e.keyID {
		t.Errorf("key_id = %v, want %q", res["key_id"], e.keyID)
	}
	if res["limit_known"] != true {
		t.Fatalf("limit_known = %v, want true (a limit was stored)", res["limit_known"])
	}
	if got := num(t, res, "limit_usd"); got != 1.0 {
		t.Errorf("limit_usd = %v, want 1", got)
	}
	if got := num(t, res, "spend_usd_24h"); math.Abs(got-0.04) > 1e-9 {
		t.Errorf("spend_usd_24h = %v, want 0.04 from the real ledger", got)
	}
	if res["updated_at"] == "" {
		t.Error("updated_at is empty")
	}
}

// TestA2ASkillsE2EInvokeCostEstimation: cost-estimation reports REAL
// tiktoken token counts (internal/tokencount) plus the price-book
// verdict — never a flat estimate, never a fabricated price.
func TestA2ASkillsE2EInvokeCostEstimation(t *testing.T) {
	e := newA2ASkillsE2E(t)

	// The handler renders messages to "role: content\n" before
	// counting, so the expected count is computed the same way
	// through the same package — a hardcoded number would rot.
	const messages = `[{"role":"user","content":"hello world"},{"role":"assistant","content":"hi there"}]`
	prompt := "user: hello world\nassistant: hi there\n"
	want, err := tokencount.Count("gpt-4o", prompt)
	if err != nil {
		t.Fatalf("tokencount.Count: %v", err)
	}
	if want.Tokens <= 0 {
		t.Fatalf("tokencount.Count returned %d tokens; the fixture cannot prove a real count", want.Tokens)
	}

	args := `{"model":"gpt-4o","messages":` + quoteJSON(messages) + `,"max_tokens":256,"provider_id":"p-alpha"}`
	res := e.invoke(t, "cost-estimation", args)

	if got := num(t, res, "prompt_tokens"); int(got) != want.Tokens {
		t.Errorf("prompt_tokens = %v, want %d (the real tiktoken count of the rendered prompt)", got, want.Tokens)
	}
	if got := num(t, res, "est_completion_tokens"); got != 256 {
		t.Errorf("est_completion_tokens = %v, want the requested 256", got)
	}
	if res["token_encoding"] != want.Encoding {
		t.Errorf("token_encoding = %v, want %q", res["token_encoding"], want.Encoding)
	}
	if res["token_estimated"] != want.Estimated {
		t.Errorf("token_estimated = %v, want %v", res["token_estimated"], want.Estimated)
	}
	if res["cost_known"] != true || res["price_source"] != "price_book" {
		t.Errorf("cost_known/price_source = %v/%v, want true/price_book (priced-model is in the price book)",
			res["cost_known"], res["price_source"])
	}

	// An unknown price is reported unknown, never dollar-zero. The
	// price book is model-keyed, so an unpriced MODEL is what makes
	// the verdict unknown — not an unknown provider.
	unknown := e.invoke(t, "cost-estimation",
		`{"model":"gpt-4o-unpriced","messages":`+quoteJSON(messages)+`,"provider_id":"p-alpha"}`)
	if unknown["cost_known"] != false {
		t.Errorf("cost_known for an unpriced provider = %v, want false", unknown["cost_known"])
	}
	if unknown["price_source"] != "unknown" {
		t.Errorf("price_source for an unpriced provider = %v, want unknown", unknown["price_source"])
	}
}

// TestA2ASkillsE2EInvokeRoutePreview: route-preview lists the
// eligible candidates from the live capability registry.
func TestA2ASkillsE2EInvokeRoutePreview(t *testing.T) {
	e := newA2ASkillsE2E(t)

	res := e.invoke(t, "route-preview", `{"model":"model-a","prompt_tokens":42}`)
	if res["model"] != "model-a" {
		t.Errorf("model = %v, want model-a", res["model"])
	}
	if got := num(t, res, "prompt_tokens"); got != 42 {
		t.Errorf("prompt_tokens = %v, want the requested 42", got)
	}
	if res["cost_known"] != false || res["estimated_cost_usd"] != nil {
		t.Errorf("cost_known/estimated_cost_usd = %v/%v, want false/nil — a preview never invents a price",
			res["cost_known"], res["estimated_cost_usd"])
	}
	cands, ok := res["eligible_candidates"].([]any)
	if !ok || len(cands) != 1 {
		t.Fatalf("eligible_candidates = %#v, want exactly the one registry entry for model-a", res["eligible_candidates"])
	}
	cand, _ := cands[0].(map[string]any)
	if cand["provider_id"] != "p-alpha" || cand["model_id"] != "model-a" || cand["capability"] != "tool_calling" {
		t.Errorf("candidate = %v, want p-alpha/model-a/tool_calling", cand)
	}
	if cand["supported"] != nil {
		t.Errorf("candidate.supported = %v, want nil — p-alpha has no recorded capability fact", cand["supported"])
	}

	// A model nobody serves yields no candidates, never a guess.
	none := e.invoke(t, "route-preview", `{"model":"model-absent"}`)
	if cands, ok := none["eligible_candidates"].([]any); !ok || len(cands) != 0 {
		t.Errorf("eligible_candidates for an unserved model = %v, want []", none["eligible_candidates"])
	}
}

// TestA2ASkillsE2EInvokeCompressionAnalytics: compression-analytics
// aggregates the real compression rows in the ledger window.
func TestA2ASkillsE2EInvokeCompressionAnalytics(t *testing.T) {
	e := newA2ASkillsE2E(t)
	record := func(providerID string, before, saved int) {
		t.Helper()
		if _, err := e.led.RecordUsage(t.Context(), ledger.Usage{
			GatewayKeyID: e.keyID, Provider: providerID, Model: "m",
			PromptTokens: before, TotalTokens: before,
			PromptBeforeCompression: before, CompressionSavedTokens: saved,
			SplitKnown: true, OK: true,
		}, nil); err != nil {
			t.Fatalf("record compression row: %v", err)
		}
	}
	record("p-alpha", 25, 11)
	record("p-alpha", 15, 0) // uncompressed within the same provider
	record("p-beta", 40, 20)

	res := e.invoke(t, "compression-analytics", `{}`)
	if got := num(t, res, "layers"); got != 2 {
		t.Errorf("layers = %v, want 2 providers with compressed rows", got)
	}
	if got := num(t, res, "original_tokens"); got != 65 {
		t.Errorf("original_tokens = %v, want 65 (25 + 40; the saved=0 row is not compressed)", got)
	}
	if got := num(t, res, "compressed_tokens"); got != 34 {
		t.Errorf("compressed_tokens = %v, want 34 (65 - 31 saved)", got)
	}
	wantPct := float64(31) / float64(65) * 100
	if got := num(t, res, "savings_pct"); math.Abs(got-wantPct) > 1e-9 {
		t.Errorf("savings_pct = %v, want %v", got, wantPct)
	}
	if res["last_updated"] == "" {
		t.Error("last_updated is empty")
	}
}

// TestA2ASkillsE2EInvokeEvalManagement: eval-management lists the
// real persisted eval schedules.
func TestA2ASkillsE2EInvokeEvalManagement(t *testing.T) {
	e := newA2ASkillsE2E(t)
	store, err := e.srv.ensureEvalStore()
	if err != nil {
		t.Fatalf("ensureEvalStore: %v", err)
	}
	if err := store.Upsert(&eval.Schedule{
		ID: "nightly", Suite: "permanent", Every: time.Hour, Enabled: true,
		TimeZone: "UTC",
	}); err != nil {
		t.Fatalf("Upsert schedule: %v", err)
	}

	res := e.invoke(t, "eval-management", `{}`)
	// A fresh store is seeded with default-regression and (since G45)
	// the disabled provider-comparison schedule, so the persisted set is
	// the two seeds plus "nightly" — find the row the test created.
	if got := num(t, res, "count"); got != 3 {
		t.Fatalf("count = %v, want 3 schedules (two seeds + nightly)", got)
	}
	rows, ok := res["schedules"].([]any)
	if !ok || len(rows) != 3 {
		t.Fatalf("schedules = %#v, want three rows (two seeds + nightly)", res["schedules"])
	}
	var row map[string]any
	for _, r := range rows {
		if m, ok := r.(map[string]any); ok && m["id"] == "nightly" {
			row = m
		}
	}
	if row == nil {
		t.Fatalf("nightly schedule missing from %#v", rows)
	}
	if row["id"] != "nightly" || row["suite"] != "permanent" || row["enabled"] != true {
		t.Errorf("schedule row = %v, want nightly/permanent/enabled", row)
	}
	if got := num(t, row, "every_sec"); got != 3600 {
		t.Errorf("every_sec = %v, want 3600 (one hour)", got)
	}
	if row["timezone"] != "UTC" {
		t.Errorf("timezone = %v, want UTC", row["timezone"])
	}
}

// TestA2ASkillsE2EInvokeOrgReporting: org-reporting summarises the
// real org store (orgs, teams, member count, team budget).
func TestA2ASkillsE2EInvokeOrgReporting(t *testing.T) {
	e := newA2ASkillsE2E(t)
	store, err := e.srv.ensureOrgStore()
	if err != nil {
		t.Fatalf("ensureOrgStore: %v", err)
	}
	if err := store.AddOrg(&org.Organization{ID: "acme", Name: "Acme"}, org.RoleOwner); err != nil {
		t.Fatalf("AddOrg: %v", err)
	}
	if err := store.AddTeam(&org.Team{
		ID: "team-one", OrgID: "acme", Name: "Team One", BudgetUSD: 250,
		Roles: map[string]org.Role{"k1": org.RoleMember, "k2": org.RoleAdmin},
	}, org.RoleOwner); err != nil {
		t.Fatalf("AddTeam: %v", err)
	}

	res := e.invoke(t, "org-reporting", `{}`)
	if got := num(t, res, "orgs"); got != 1 {
		t.Errorf("orgs = %v, want 1", got)
	}
	if got := num(t, res, "teams"); got != 1 {
		t.Errorf("teams = %v, want 1", got)
	}
	if got := num(t, res, "keys"); got != 2 {
		t.Errorf("keys = %v, want 2 team members", got)
	}
	if got := num(t, res, "bound_keys"); got != 2 {
		t.Errorf("bound_keys = %v, want 2", got)
	}
	if got := num(t, res, "total_budget_usd"); got != 250 {
		t.Errorf("total_budget_usd = %v, want 250 (the team budget)", got)
	}
	if res["updated_at"] == "" {
		t.Error("updated_at is empty")
	}
}

// TestA2ASkillsE2EInvokeConductor: the G33 conductor is dispatchable
// over the real HTTP surface and fails HONESTLY when its source
// exposes no fleet profiles — a JSON-RPC error naming the gap, never
// a fabricated fleet result and never "unknown skill". (The server's
// live source does not implement ConductorSource yet, so the
// production rig has no profiles to dispatch to; the fleet dispatch
// itself is pinned against real HTTP in internal/a2a.) The skills/list
// response must also carry the conductor alongside the twelve.
func TestA2ASkillsE2EInvokeConductor(t *testing.T) {
	e := newA2ASkillsE2E(t)

	// skills/list advertises the conductor.
	status, out := a2aPost(t, e.srv, a2aSendBody("skills/list", `{}`), e.key)
	if status != http.StatusOK {
		t.Fatalf("skills/list: HTTP status %d, want 200: %v", status, out)
	}
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("skills/list has no result object: %v", out)
	}
	skills, ok := res["skills"].([]any)
	if !ok {
		t.Fatalf("skills/list has no skills list: %v", res)
	}
	found := false
	for _, s := range skills {
		if d, _ := s.(map[string]any); d["id"] == "conductor" {
			found = true
		}
	}
	if !found {
		t.Errorf("skills/list does not advertise the conductor skill: %v", res["skills"])
	}

	// Invoking it without any configured fleet profile is an honest
	// failure naming the gap — dispatched, not unknown, not faked.
	// The production rig's source does not implement ConductorSource
	// (yet), so the refusal names the missing capability; a source
	// that implements it with zero profiles refuses with "no fleet
	// profiles configured" instead (pinned in internal/a2a).
	status, out = a2aPost(t, e.srv, a2aSkillsBody("conductor", `{"task":"refactor the retry loop"}`), e.key)
	if status != http.StatusOK {
		t.Fatalf("conductor invoke: HTTP status %d, want 200: %v", status, out)
	}
	msg := a2aErrMessage(t, out)
	if containsUnknownSkill(msg) {
		t.Fatalf("conductor invoke rejected as unknown skill: %s", msg)
	}
	if code := a2aErrCode(t, out); code == -1 {
		t.Fatalf("conductor invoke succeeded without fleet profiles — a fabricated result: %v", out)
	} else if code != -32603 {
		t.Errorf("conductor invoke error code = %d, want -32603 (an external/backing failure, not bad input)", code)
	} else if !strings.Contains(msg, "ConductorSource") && !strings.Contains(msg, "no fleet profiles configured") {
		t.Errorf("conductor invoke error = %q, want an honest refusal naming the missing fleet capability", msg)
	}
}

// TestA2ASkillsE2EInvokeConductorDispatch: the conductor is
// dispatchable over the real HTTP surface against a stub fleet
// member. The production serverMCPSource implements ConductorSource
// (FleetProfiles read from the config's fleet block; FleetClient
// nil means the real HTTPFleetClient), so the dispatch runs over
// real HTTP to the configured endpoint with the profile's bearer
// token and returns the fleet's own result — nothing fabricated.
func TestA2ASkillsE2EInvokeConductorDispatch(t *testing.T) {
	var gotAuth, gotTask, gotProfile string
	fleet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dispatch" {
			http.Error(w, "unexpected fleet route "+r.URL.Path, http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer stub-fleet-token" {
			http.Error(w, "unauthorized fleet dispatch", http.StatusUnauthorized)
			return
		}
		var req struct {
			Task    string `json:"task"`
			Profile string `json:"profile"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad fleet request", http.StatusBadRequest)
			return
		}
		gotAuth, gotTask, gotProfile = r.Header.Get("Authorization"), req.Task, req.Profile
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":        "completed",
			"files_changed": []string{"internal/server/mcp_http.go"},
			"cost_usd":      3.25,
		})
	}))
	defer fleet.Close()

	cfg := config.DefaultConfig(t.TempDir())
	cfg.A2AEnabled = true
	cfg.Providers = []config.ProviderConfig{{
		ID:              "p-alpha",
		Name:            "Alpha",
		Enabled:         true,
		WireFormat:      "openai",
		BaseURL:         "https://alpha.invalid",
		APIKeyEncrypted: "sealed",
		Models:          []provider.Model{{ID: "model-a"}},
	}}
	cfg.Fleet = []config.FleetProfile{{
		Name:      "stub",
		Endpoint:  fleet.URL + "/dispatch",
		Token:     "stub-fleet-token",
		TimeoutMS: 5000,
	}}

	srv := newTestServer(t, &fakeEngine{},
		WithConfig(cfg),
		WithStaticKeys(a2aSkillsE2EKey),
		WithListenAddr("127.0.0.1:20131"),
	)

	status, out := a2aPost(t, srv, a2aSkillsBody("conductor-cli-stub", `{"task":"fix the retry loop"}`), a2aSkillsE2EKey)
	if status != http.StatusOK {
		t.Fatalf("conductor-cli-stub invoke: HTTP status %d, want 200: %v", status, out)
	}
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("conductor-cli-stub invoke has no result object: %v", out)
	}
	if want := "stub"; res["profile"] != want {
		t.Errorf("profile = %q, want %q", res["profile"], want)
	}
	if want := "bound-profile"; res["profile_selected_by"] != want {
		t.Errorf("profile_selected_by = %q, want %q", res["profile_selected_by"], want)
	}
	if want := "completed"; res["status"] != want {
		t.Errorf("status = %q, want %q", res["status"], want)
	}
	if want := []any{"internal/server/mcp_http.go"}; !reflect.DeepEqual(res["files_changed"], want) {
		t.Errorf("files_changed = %v, want %v", res["files_changed"], want)
	}
	if res["cost_known"] != true {
		t.Errorf("cost_known = %v, want true", res["cost_known"])
	}
	if got := res["cost_usd"]; got != 3.25 {
		t.Errorf("cost_usd = %v, want 3.25", got)
	}
	if gotTask != "fix the retry loop" {
		t.Errorf("fleet task = %q, want the invoke task verbatim", gotTask)
	}
	if gotProfile != "stub" {
		t.Errorf("fleet profile = %q, want %q", gotProfile, "stub")
	}
	if gotAuth != "Bearer stub-fleet-token" {
		t.Errorf("fleet Authorization = %q, want the profile's bearer token", gotAuth)
	}
}

// real HTTP. TestA2ASkillsE2ECardMatchesInvokeSurface checks it
// against the live registry, so a newly registered skill cannot slip
// in without an end-to-end test.
var a2aSkillsE2ECovered = map[string]bool{
	"smart-routing":         true,
	"quota-management":      true,
	"provider-discovery":    true,
	"cost-analysis":         true,
	"health-report":         true,
	"list-capabilities":     true,
	"budget-forecasting":    true,
	"cost-estimation":       true,
	"route-preview":         true,
	"compression-analytics": true,
	"eval-management":       true,
	"org-reporting":         true,
	// G33 conductor fleet delegation (exercised honestly-without-
	// profiles over HTTP above; the fleet dispatch itself is pinned
	// in internal/a2a/conductor_test.go).
	"conductor": true,
}

// TestA2ASkillsE2ECardMatchesInvokeSurface is the drift guard: the
// agent card MUST advertise exactly the skill names skills/invoke
// accepts. It fails in both directions —
//
//   - a descriptor added without a handler: the card names a skill
//     the dispatch answers "unknown skill" for;
//   - a handler added without a descriptor: the dispatch accepts a
//     name the card never advertises (pinned against
//     a2a.SkillNames(), the handler registry itself).
//
// Every assertion runs against the live server over HTTP, and the
// test's own probe is proven discriminating by the fake name at the
// end — without that, "not unknown" would be vacuously true.
func TestA2ASkillsE2ECardMatchesInvokeSurface(t *testing.T) {
	e := newA2ASkillsE2E(t)

	rec := doReq(t, e.srv, http.MethodGet, "/.well-known/agent.json", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /.well-known/agent.json: status %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var card struct {
		Skills []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("card is not valid JSON: %v", err)
	}
	cardNames := make([]string, 0, len(card.Skills))
	for _, s := range card.Skills {
		if s.ID == "" || s.Name == "" {
			t.Errorf("card skill %+v is missing an id or name", s)
		}
		cardNames = append(cardNames, s.ID)
	}
	if len(cardNames) == 0 {
		t.Fatal("card advertises no skills")
	}

	// The dispatch's own registry, straight from internal/a2a.
	registered := a2a.SkillNames()
	sort.Strings(cardNames)
	sort.Strings(registered)
	if len(cardNames) != len(registered) {
		t.Fatalf("card advertises %d skills %v, but skills/invoke accepts %d %v",
			len(cardNames), cardNames, len(registered), registered)
	}
	for i := range registered {
		if cardNames[i] != registered[i] {
			t.Fatalf("card/invoke skill sets differ at position %d: card %q, invoke %q\n card: %v\ninvoke: %v",
				i, cardNames[i], registered[i], cardNames, registered)
		}
	}

	// And every advertised skill really is dispatchable over HTTP:
	// the name reaches a handler (an argument error is fine, an
	// "unknown skill" is not).
	for _, name := range cardNames {
		status, out := a2aPost(t, e.srv, a2aSkillsBody(name, `{}`), e.key)
		if status != http.StatusOK {
			t.Errorf("%s: HTTP status %d, want 200", name, status)
			continue
		}
		if msg := a2aErrMessage(t, out); containsUnknownSkill(msg) {
			t.Errorf("card advertises %q but skills/invoke rejects it: %s", name, msg)
		}
	}

	// The probe discriminates: a name that is not registered is
	// rejected as an unknown skill.
	_, out := a2aPost(t, e.srv, a2aSkillsBody("not-a-registered-skill", `{}`), e.key)
	if msg := a2aErrMessage(t, out); !containsUnknownSkill(msg) {
		t.Fatalf("probe is not discriminating: invoking an unregistered skill answered %q, want an unknown-skill error", msg)
	}

	// The count is pinned to the code-derived registry size (12
	// today): a silent shrink must be a deliberate, visible edit.
	if len(registered) != len(a2aSkillsE2ECovered) {
		t.Errorf("registry has %d skills but %d have end-to-end tests: registered %v, covered %v",
			len(registered), len(a2aSkillsE2ECovered), registered, sortedMapKeys(a2aSkillsE2ECovered))
	}
	for _, name := range registered {
		if !a2aSkillsE2ECovered[name] {
			t.Errorf("skill %q has no end-to-end HTTP test in this file", name)
		}
	}
}

func containsUnknownSkill(msg string) bool {
	return len(msg) > 0 && (containsFold(msg, "unknown skill"))
}

func containsFold(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != sub[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func sortedMapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

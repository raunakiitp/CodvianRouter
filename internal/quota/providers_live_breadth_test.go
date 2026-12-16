package quota

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// breadthDocumentedProviders is the lane's own table: every provider
// this lane added, the endpoint its OWN documentation states, and the
// documentation URL that states it.
//
// The table is the rule, not a comment: a spec that drifts away from
// the documented endpoint (or loses its documentation URL) fails
// TestBreadthSpecsCiteTheDocumentedEndpoint.
var breadthDocumentedProviders = []struct {
	provider string
	endpoint string
	docURL   string
}{
	{"xkiro", "https://api.xkiro.com/v1/usage", "https://docs.xkiro.com/api/usage/"},
	{"kie", "https://api.kie.ai/api/v1/chat/credit", "https://docs.kie.ai/common-api/get-account-credits"},
	{"moonshotai", "https://api.moonshot.ai/v1/users/me/balance", "https://platform.kimi.ai/docs/api/balance"},
	{"moonshotai-cn", "https://api.moonshot.cn/v1/users/me/balance", "https://platform.kimi.com/docs/api/balance"},
	{"featherless-ai", "https://api.featherless.ai/v1/plan", "https://featherless.ai/docs/api-reference-plan"},
	{"hyperbolic", "https://api.hyperbolic.ai/v2/customer/balance", "https://hyperbolic.ai/docs/api-reference/balances/get-the-current-user-or-organization-accounts-balance"},
	{"atlascloud", "https://api.atlascloud.ai/public/v1/balance", "https://www.atlascloud.ai/docs/en/public-api/balance"},
	{"aihubmix", "https://aihubmix.com/api/user/self", "https://docs.aihubmix.com/cn/api/CliEndpoints/get-self"},
	{"novita-ai", "https://api.novita.ai/openapi/v1/billing/balance/detail", "https://docs.novita.ai/api-reference/basic-get-user-balance"},
	{"cursor-api", "https://api.cursor.com/v1/origin/rate_limit", "https://cursor.com/docs/api/origin.md"},
}

// TestBreadthSpecsCiteTheDocumentedEndpoint is the rule of this lane:
// a quota fetcher may only exist for a provider whose OWN
// documentation states the endpoint. Every spec added here must
// carry that documentation URL and read exactly that endpoint, and
// it must build a live fetcher.
func TestBreadthSpecsCiteTheDocumentedEndpoint(t *testing.T) {
	for _, tc := range breadthDocumentedProviders {
		tc := tc
		t.Run(tc.provider, func(t *testing.T) {
			spec, ok := SpecFor(tc.provider)
			if !ok {
				t.Fatalf("SpecFor(%q) is missing: the provider has no live fetcher", tc.provider)
			}
			if spec.URL != tc.endpoint {
				t.Errorf("spec %q reads %q, want the documented endpoint %q", tc.provider, spec.URL, tc.endpoint)
			}
			if spec.DocURL != tc.docURL {
				t.Errorf("spec %q cites %q, want the provider's own documentation %q", tc.provider, spec.DocURL, tc.docURL)
			}
			if !strings.HasPrefix(spec.DocURL, "https://") {
				t.Errorf("spec %q cites a non-https documentation URL %q", tc.provider, spec.DocURL)
			}
			if spec.Parse == nil {
				t.Errorf("spec %q has no dedicated parser", tc.provider)
			}
			if spec.Header == "" {
				t.Errorf("spec %q names no auth header", tc.provider)
			}
			if f := NewFetcher(tc.provider, "https://example.test/v1", "k", nil); f == nil {
				t.Errorf("NewFetcher(%q) = nil: every spec must build a fetcher", tc.provider)
			}
		})
	}
}

// TestQuotaSpecCountIsBroadEnough pins the breadth: the shipped set
// must cover the pre-lane 24 providers plus this lane's ten.
func TestQuotaSpecCountIsBroadEnough(t *testing.T) {
	if got := len(Specs()); got < 34 {
		t.Fatalf("Specs() has %d providers, want at least 34", got)
	}
}

// TestShippedNovitaReadsTheDocumentedEndpoint: Novita's own
// documentation states the balance-detail route (availableBalance in
// 1/10000 USD), so the shipped spec reads exactly that route.
func TestShippedNovitaReadsTheDocumentedEndpoint(t *testing.T) {
	spec, ok := SpecFor("novita")
	if !ok {
		t.Fatal("SpecFor(\"novita\") missing")
	}
	if spec.URL != "https://api.novita.ai/openapi/v1/billing/balance/detail" {
		t.Errorf("novita reads %q, want Novita's documented balance-detail route", spec.URL)
	}
	if spec.DocURL != "https://docs.novita.ai/api-reference/basic-get-user-balance" {
		t.Errorf("novita cites %q, want Novita's own documentation", spec.DocURL)
	}
}

// TestBreadthParsersReadTheDocumentedPayload proves every new parser
// reads the figure the provider's documentation publishes.
func TestBreadthParsersReadTheDocumentedPayload(t *testing.T) {
	cases := []struct {
		provider    string
		payload     string
		wantUnit    Unit
		wantRemain  float64
		wantLimit   float64
		wantFree    bool
		wantResetAt bool
	}{
		{
			provider: "xkiro",
			payload:  `{"object":"usage","plan":"ultra","windows":[{"kind":"short","window_sec":18000,"used_pct":12.4,"resets_at":"2026-12-01T18:00:00.000Z","cap_usd":"30.000000","remaining_usd":"26.280000"}],"free_tokens":{"used_today":412030,"limit_per_day":300000000,"remaining":299587970},"wallet":{"balance_usd":"683.950000","available_usd":"683.950000"}}`,
			wantUnit: UnitNone, wantRemain: 87.6, wantLimit: 100, wantResetAt: true,
		},
		{
			provider: "kie",
			payload:  `{"code":200,"msg":"success","data":100.5}`,
			wantUnit: UnitUSD, wantRemain: 100.5,
		},
		{
			provider: "moonshotai",
			payload:  `{"code":0,"status":true,"data":{"available_balance":123.45}}`,
			wantUnit: UnitUSD, wantRemain: 123.45,
		},
		{
			provider: "moonshotai-cn",
			payload:  `{"code":0,"status":true,"data":{"available_balance":123.45}}`,
			wantUnit: UnitCNY, wantRemain: 123.45,
		},
		{
			provider: "featherless-ai",
			payload:  `{"id":"feather_request_pricing","name":"Pay-As-You-Go","credits":"50.00"}`,
			wantUnit: UnitUSD, wantRemain: 50,
		},
		{
			provider: "hyperbolic",
			payload:  `{"balanceCents":4250,"maxOverdraftCents":0}`,
			wantUnit: UnitUSD, wantRemain: 42.5,
		},
		{
			provider: "atlascloud",
			payload:  `{"object":"balance","scope":"account","available":{"value":"125.500000","currency":"usd"}}`,
			wantUnit: UnitUSD, wantRemain: 125.5,
		},
		{
			provider: "aihubmix",
			payload:  `{"success":true,"data":{"quota":50000000,"username":"ada"}}`,
			wantUnit: UnitUSD, wantRemain: 100,
		},
		{
			provider: "novita-ai",
			payload:  `{"availableBalance":"1000000","cashBalance":"800000","creditLimit":"200000"}`,
			wantUnit: UnitUSD, wantRemain: 100,
		},
		{
			provider: "cursor-api",
			payload:  `{"resources":{"core":{"limit":6000,"remaining":5994,"reset":1785682800,"used":6}},"rate":{"limit":6000,"remaining":5994,"reset":1785682800,"used":6}}`,
			wantUnit: UnitPoints, wantRemain: 5994, wantLimit: 6000, wantResetAt: true,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.provider, func(t *testing.T) {
			spec, ok := SpecFor(tc.provider)
			if !ok {
				t.Fatalf("SpecFor(%q) missing", tc.provider)
			}
			r, err := spec.Parse([]byte(tc.payload), time.Now())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if r.Unit != tc.wantUnit {
				t.Errorf("unit = %q, want %q", r.Unit, tc.wantUnit)
			}
			if math.Abs(r.Remaining-tc.wantRemain) > 1e-6 {
				t.Errorf("remaining = %v, want %v", r.Remaining, tc.wantRemain)
			}
			if math.Abs(r.Limit-tc.wantLimit) > 1e-6 {
				t.Errorf("limit = %v, want %v", r.Limit, tc.wantLimit)
			}
			if r.Free != tc.wantFree {
				t.Errorf("free = %v, want %v", r.Free, tc.wantFree)
			}
			if tc.wantResetAt && r.ResetAt.IsZero() {
				t.Error("reset instant was not read from the documented payload")
			}
			if !tc.wantResetAt && !r.ResetAt.IsZero() {
				t.Errorf("reset instant = %v, want none", r.ResetAt)
			}
		})
	}
}

// TestXKiroUsageFallsBackToTheFreeTokenAllowance: a pay-as-you-go
// account has no plan windows, so the free-token allowance is read.
func TestXKiroUsageFallsBackToTheFreeTokenAllowance(t *testing.T) {
	payload := `{"object":"usage","plan":null,"windows":[],"free_tokens":{"used_today":124035,"limit_per_day":5000000,"remaining":4875965},"wallet":{"balance_usd":"4.812300","available_usd":"4.662300"}}`
	r, err := parseXKiroUsage([]byte(payload), time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Unit != UnitTokens || r.Remaining != 4875965 || r.Limit != 5000000 {
		t.Fatalf("reading = %+v, want the free-token allowance (4875965 of 5000000 tokens)", r)
	}
	if !r.Free {
		t.Error("free = false: the provider publishes this as a free-token allowance")
	}
}

// TestXKiroUsageFallsBackToTheWallet: with no windows and no free
// allowance the wallet balance is the only figure left.
func TestXKiroUsageFallsBackToTheWallet(t *testing.T) {
	payload := `{"object":"usage","plan":null,"windows":[],"free_tokens":{"limit_per_day":null,"remaining":null},"wallet":{"balance_usd":"4.812300","held_usd":"0.150000","available_usd":"4.662300"}}`
	r, err := parseXKiroUsage([]byte(payload), time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Unit != UnitUSD || math.Abs(r.Remaining-4.6623) > 1e-9 {
		t.Fatalf("reading = %+v, want the wallet balance (4.6623 USD)", r)
	}
	if r.Fraction != UnknownFraction {
		t.Errorf("fraction = %v, want unknown (the wallet publishes no limit)", r.Fraction)
	}
}

// TestBreadthParsersFailClosed proves the fail-closed rule for every
// new parser: a payload with no documented figure is an ERROR
// carrying the zero reading, never a fabricated zero balance.
func TestBreadthParsersFailClosed(t *testing.T) {
	cases := []struct {
		provider string
		payload  string
	}{
		{"xkiro", `{"windows":[],"free_tokens":{"limit_per_day":null},"wallet":{}}`},
		{"kie", `{"code":402,"msg":"insufficient credits","data":0}`},
		{"kie", `{"code":200,"msg":"success"}`},
		{"moonshotai", `{"data":{}}`},
		{"moonshotai-cn", `{"data":{}}`},
		{"featherless-ai", `{"id":"feather_pro_plus","name":"Feather Chat","credits":null}`},
		{"hyperbolic", `{}`},
		{"atlascloud", `{"available":{"value":"","currency":"usd"}}`},
		{"aihubmix", `{"success":true,"data":{}}`},
		{"novita-ai", `{}`},
		{"cursor-api", `{"resources":{}}`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.provider, func(t *testing.T) {
			spec, ok := SpecFor(tc.provider)
			if !ok {
				t.Fatalf("SpecFor(%q) missing", tc.provider)
			}
			r, err := spec.Parse([]byte(tc.payload), time.Now())
			if err == nil {
				t.Fatalf("%s: parse returned no error, reading %+v (a payload with no figure must fail closed)", tc.provider, r)
			}
			if r.Remaining != 0 || r.Limit != 0 {
				t.Fatalf("%s: failed parse produced a reading %+v, want the zero reading", tc.provider, r)
			}
		})
	}
}

// TestNewFetcherAtKeepsTheShippedParserAndAuthHeader proves the
// end-to-end test seam: the pinned endpoint changes only the HOST,
// never the parser, the auth header or the provider id.
func TestNewFetcherAtKeepsTheShippedParserAndAuthHeader(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"code":200,"msg":"success","data":100.5}`))
	}))
	defer srv.Close()

	f := NewFetcherAt("kie", srv.URL+"/api/v1/chat/credit", "secret", srv.Client())
	if f == nil {
		t.Fatal("NewFetcherAt returned nil for a shipped provider")
	}
	if f.Provider() != "kie" {
		t.Errorf("provider = %q, want %q", f.Provider(), "kie")
	}
	r, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotPath != "/api/v1/chat/credit" {
		t.Errorf("path = %q, want /api/v1/chat/credit", gotPath)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("authorization = %q, want %q", gotAuth, "Bearer secret")
	}
	if r.Remaining != 100.5 || r.Unit != UnitUSD {
		t.Errorf("reading = %+v, want the shipped parser's USD 100.5", r)
	}
	if r.Source != srv.URL+"/api/v1/chat/credit" {
		t.Errorf("source = %q, want the endpoint that was read", r.Source)
	}
}

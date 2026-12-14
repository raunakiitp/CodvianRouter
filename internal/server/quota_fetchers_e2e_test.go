package server

// The end-to-end proof for the widened quota fetchers.
//
// Every provider this lane added runs its REAL shipped spec and its
// REAL shipped parser against a local upstream, and the RUNNING
// server reports the live reading:
//
//	GET /v1/me/quota/{provider}   the live reading for one provider
//	GET /v1/me/usage              the rollup that lists it as live
//
// The upstream is local, so the test never depends on the network and
// never spends a provider's quota; the parser, the auth header and
// the endpoint path are the shipped ones. The shipped endpoint's own
// path is checked against the documented path, so a spec that drifts
// away from the provider's documentation fails here.

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// quotaE2ECases are the providers this lane added, each with the path
// of its documented endpoint and a payload in the shape the provider
// documents.
var quotaE2ECases = []struct {
	provider   string
	docPath    string
	payload    string
	wantUnit   quota.Unit
	wantRemain float64
	wantLimit  float64
}{
	{
		provider: "xkiro", docPath: "/v1/usage",
		payload:  `{"object":"usage","plan":"ultra","windows":[{"kind":"short","window_sec":18000,"used_pct":12.4,"resets_at":"2026-12-01T18:00:00.000Z","cap_usd":"30.000000","remaining_usd":"26.280000"}],"free_tokens":{"used_today":412030,"limit_per_day":300000000,"remaining":299587970},"wallet":{"balance_usd":"683.950000","available_usd":"683.950000"}}`,
		wantUnit: quota.UnitNone, wantRemain: 87.6, wantLimit: 100,
	},
	{
		provider: "kie", docPath: "/api/v1/chat/credit",
		payload:  `{"code":200,"msg":"success","data":100.5}`,
		wantUnit: quota.UnitUSD, wantRemain: 100.5,
	},
	{
		provider: "moonshotai", docPath: "/v1/users/me/balance",
		payload:  `{"code":0,"status":true,"data":{"available_balance":123.45}}`,
		wantUnit: quota.UnitUSD, wantRemain: 123.45,
	},
	{
		provider: "moonshotai-cn", docPath: "/v1/users/me/balance",
		payload:  `{"code":0,"status":true,"data":{"available_balance":123.45}}`,
		wantUnit: quota.UnitCNY, wantRemain: 123.45,
	},
	{
		provider: "featherless-ai", docPath: "/v1/plan",
		payload:  `{"id":"feather_request_pricing","name":"Pay-As-You-Go","credits":"50.00"}`,
		wantUnit: quota.UnitUSD, wantRemain: 50,
	},
	{
		provider: "hyperbolic", docPath: "/v2/customer/balance",
		payload:  `{"balanceCents":4250,"maxOverdraftCents":0}`,
		wantUnit: quota.UnitUSD, wantRemain: 42.5,
	},
	{
		provider: "atlascloud", docPath: "/public/v1/balance",
		payload:  `{"object":"balance","scope":"account","available":{"value":"125.500000","currency":"usd"}}`,
		wantUnit: quota.UnitUSD, wantRemain: 125.5,
	},
	{
		provider: "aihubmix", docPath: "/api/user/self",
		payload:  `{"success":true,"data":{"quota":50000000,"username":"ada"}}`,
		wantUnit: quota.UnitUSD, wantRemain: 100,
	},
	{
		provider: "novita-ai", docPath: "/openapi/v1/billing/balance/detail",
		payload:  `{"availableBalance":"1000000","cashBalance":"800000","creditLimit":"200000"}`,
		wantUnit: quota.UnitUSD, wantRemain: 100,
	},
	{
		provider: "cursor-api", docPath: "/v1/origin/rate_limit",
		payload:  `{"resources":{"core":{"limit":6000,"remaining":5994,"reset":1785682800,"used":6}},"rate":{"limit":6000,"remaining":5994,"reset":1785682800,"used":6}}`,
		wantUnit: quota.UnitPoints, wantRemain: 5994, wantLimit: 6000,
	},
}

func TestQuotaFetchersE2EThroughServer(t *testing.T) {
	for _, tc := range quotaE2ECases {
		tc := tc
		t.Run(tc.provider, func(t *testing.T) {
			var gotPath, gotAuth string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.payload))
			}))
			defer upstream.Close()

			cfg := config.DefaultConfig(t.TempDir())
			_, raw := issueScopedKey(t, cfg, "quota-operator", []string{"admin"})

			// The shipped spec, pinned to the local upstream: the
			// shipped parser, auth header and TTLs run unchanged.
			spec, ok := quota.SpecFor(tc.provider)
			if !ok {
				t.Fatalf("SpecFor(%q) missing: the provider has no live fetcher", tc.provider)
			}
			if !strings.HasSuffix(spec.URL, tc.docPath) {
				t.Errorf("the shipped endpoint %q does not end with the documented path %q", spec.URL, tc.docPath)
			}
			f := quota.NewFetcherAt(tc.provider, upstream.URL+tc.docPath, "secret", upstream.Client())
			if f == nil {
				t.Fatalf("NewFetcherAt(%q) = nil", tc.provider)
			}
			svc := quota.NewService(nil, map[string]quota.Fetcher{tc.provider: f},
				quota.NewCache(time.Minute, 5*time.Minute), nil)
			srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithQuotaService(svc))

			// 1. The provider's live reading, through the running server.
			rec := doReq(t, srv, http.MethodGet, "/v1/me/quota/"+tc.provider, "", raw)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /v1/me/quota/%s: status = %d, want 200: %s", tc.provider, rec.Code, rec.Body.String())
			}
			var one meQuotaResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
				t.Fatalf("decode quota response: %v: %s", err, rec.Body.String())
			}
			if one.Provider != tc.provider {
				t.Errorf("provider = %q, want %q", one.Provider, tc.provider)
			}
			if one.Reading.Unit != string(tc.wantUnit) {
				t.Errorf("unit = %q, want %q", one.Reading.Unit, tc.wantUnit)
			}
			if math.Abs(one.Reading.Remaining-tc.wantRemain) > 1e-6 {
				t.Errorf("remaining = %v, want %v", one.Reading.Remaining, tc.wantRemain)
			}
			if math.Abs(one.Reading.Limit-tc.wantLimit) > 1e-6 {
				t.Errorf("limit = %v, want %v", one.Reading.Limit, tc.wantLimit)
			}
			if one.Reading.Source == "" {
				t.Error("the reading carries no source: the endpoint it came from must be shown")
			}
			if gotPath != tc.docPath {
				t.Errorf("the upstream saw path %q, want the documented path %q", gotPath, tc.docPath)
			}
			if gotAuth != "Bearer secret" {
				t.Errorf("the upstream saw authorization %q, want %q", gotAuth, "Bearer secret")
			}

			// 2. The usage rollup lists the provider as live.
			rec = doReq(t, srv, http.MethodGet, "/v1/me/usage", "", raw)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /v1/me/usage: status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			var usage meUsageResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
				t.Fatalf("decode usage: %v: %s", err, rec.Body.String())
			}
			if usage.Summary.Providers != 1 || usage.Summary.Live != 1 || usage.Summary.Unavailable != 0 {
				t.Fatalf("usage summary = %+v, want 1 provider / 1 live / 0 unavailable", usage.Summary)
			}
			found := false
			for _, row := range usage.Providers {
				if row.Provider != tc.provider {
					continue
				}
				found = true
				if row.Status != "live" || row.Reading == nil {
					t.Fatalf("usage row = %+v, want a live reading", row)
				}
				if math.Abs(row.Reading.Remaining-tc.wantRemain) > 1e-6 {
					t.Errorf("usage row remaining = %v, want %v", row.Reading.Remaining, tc.wantRemain)
				}
			}
			if !found {
				t.Fatalf("the usage rollup does not list %q", tc.provider)
			}
		})
	}
}

// TestQuotaFetcherE2EFailedFetchIsNotAZeroBalance proves the
// end-to-end failure path: a provider whose documented endpoint
// answers with something else is reported as unavailable (502 on the
// single-provider route), never as a zero balance.
func TestQuotaFetcherE2EFailedFetchIsNotAZeroBalance(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	cfg := config.DefaultConfig(t.TempDir())
	_, raw := issueScopedKey(t, cfg, "quota-operator", []string{"admin"})
	f := quota.NewFetcherAt("kie", upstream.URL+"/api/v1/chat/credit", "secret", upstream.Client())
	svc := quota.NewService(nil, map[string]quota.Fetcher{"kie": f},
		quota.NewCache(time.Minute, 0), nil)
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithQuotaService(svc))

	rec := doReq(t, srv, http.MethodGet, "/v1/me/quota/kie", "", raw)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failed fetch: status = %d, want 502: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"remaining":0`) {
		t.Errorf("a failed fetch was reported as a zero balance: %s", rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodGet, "/v1/me/usage", "", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage with a failed provider: status = %d, want 200", rec.Code)
	}
	var usage meUsageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	if usage.Summary.Unavailable != 1 || usage.Summary.Live != 0 {
		t.Fatalf("summary = %+v, want 1 unavailable / 0 live", usage.Summary)
	}
	for _, row := range usage.Providers {
		if row.Provider == "kie" && row.Reading != nil {
			t.Fatalf("a failed provider was reported with a reading: %+v", row)
		}
	}
}

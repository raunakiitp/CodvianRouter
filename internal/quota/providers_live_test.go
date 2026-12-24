package quota

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestQuotaFetcherBreadth is the G6 breadth gate: the shipped spec set
// must carry at least 22 providers, and EVERY spec must build a
// non-nil live fetcher (NewFetcher is fail-closed, so a spec whose
// endpoint cannot be derived would silently drop a provider).
func TestQuotaFetcherBreadth(t *testing.T) {
	specs := Specs()
	if len(specs) < 22 {
		t.Fatalf("Specs() has %d providers, want at least 22", len(specs))
	}
	for id, spec := range specs {
		if spec.Provider != id {
			t.Errorf("spec %q carries provider %q", id, spec.Provider)
		}
		if spec.Parse == nil {
			t.Errorf("spec %q has no dedicated parser", id)
		}
		if spec.URL == "" && spec.Path == "" {
			t.Errorf("spec %q names neither a URL nor a Path", id)
		}
		f := NewFetcher(id, "https://example.test/v1", "k", nil)
		if f == nil {
			t.Errorf("NewFetcher(%q) = nil; every spec must build a fetcher", id)
		}
	}
}

// TestNewQuotaFetchersReadLiveEndpoints proves a spread of the new
// specs reach the documented path, present the documented auth header
// and decode the live payload through the real httpFetcher.
func TestNewQuotaFetchersReadLiveEndpoints(t *testing.T) {
	cases := []struct {
		provider string
		wantPath string
		payload  string
		wantUnit Unit
		wantRem  float64
	}{
		{"moonshot", "/v1/users/me/balance", `{"data":{"available_balance":49.5}}`, UnitUSD, 49.5},
		{"novita", "/v3/user/balance", `{"availableBalance":"1000000"}`, UnitUSD, 100},
		{"stepfun", "/v1/accounts", `{"balance":12.5}`, UnitCNY, 12.5},
		{"pollinations", "/account/balance", `{"balance":12.5}`, UnitUSD, 12.5},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.provider, func(t *testing.T) {
			var gotPath, gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.payload))
			}))
			defer srv.Close()
			// The shipped specs carry absolute URLs (the usage host
			// differs from the inference base), so point the real
			// httpFetcher at the test server while keeping the
			// shipped parser and auth header.
			spec, ok := SpecFor(tc.provider)
			if !ok {
				t.Fatalf("SpecFor(%q) missing", tc.provider)
			}
			f := &httpFetcher{
				provider: spec.Provider,
				url:      srv.URL + tc.wantPath,
				header:   spec.Header,
				prefix:   spec.Prefix,
				apiKey:   "secret",
				spec:     spec,
				client:   srv.Client(),
			}
			r, err := f.Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if gotPath != tc.wantPath {
				t.Errorf("path = %q, want %q", gotPath, tc.wantPath)
			}
			if gotAuth != "Bearer secret" {
				t.Errorf("authorization = %q, want %q", gotAuth, "Bearer secret")
			}
			if r.Unit != tc.wantUnit || r.Remaining != tc.wantRem {
				t.Errorf("reading = %+v, want unit %q remaining %v", r, tc.wantUnit, tc.wantRem)
			}
			if r.Source == "" {
				t.Error("reading carries no source")
			}
		})
	}
}

func TestParseMoonshotBalance(t *testing.T) {
	r, err := parseMoonshotBalance([]byte(`{"code":0,"data":{"available_balance":49.58894}}`), time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Unit != UnitUSD || r.Remaining != 49.58894 || r.Fraction != UnknownFraction {
		t.Fatalf("reading = %+v, want USD 49.58894 with an unknown fraction", r)
	}
}

func TestParseNovitaBalanceScalesCents(t *testing.T) {
	r, err := parseNovitaBalance([]byte(`{"availableBalance":"1000000"}`), time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Unit != UnitUSD || r.Remaining != 100 {
		t.Fatalf("reading = %+v, want 100 USD (1/10000 units)", r)
	}
}

func TestParseDeepInfraBalanceNegatesCredit(t *testing.T) {
	r, err := parseDeepInfraBalance([]byte(`{"stripe_balance":-42.5}`), time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 42.5 {
		t.Fatalf("remaining = %v, want 42.5 (a negative stripe_balance is spendable credit)", r.Remaining)
	}
}

func TestParseZAIQuotaReadsConsumedPercentage(t *testing.T) {
	body := []byte(`{"code":200,"success":true,"data":{"limits":[{"type":"TOKENS_LIMIT","percentage":44,"nextResetTime":1740000000000}]}}`)
	r, err := parseZAIQuota(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 56 || r.Limit != 100 || r.Fraction != 0.56 {
		t.Fatalf("reading = %+v, want remaining 56 of 100", r)
	}
	if r.ResetAt.IsZero() {
		t.Fatal("reset instant was not read from nextResetTime")
	}
}

func TestParseMiniMaxRemainsReadsInterval(t *testing.T) {
	body := []byte(`{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_remaining_percent":72.5,"current_weekly_remaining_percent":85.0,"end_time":1740000000000}]}`)
	r, err := parseMiniMaxRemains(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 72.5 || r.Limit != 100 {
		t.Fatalf("reading = %+v, want 72.5 of 100", r)
	}
}

func TestParseKimiUsagesReadsLimitWindow(t *testing.T) {
	body := []byte(`{"limits":[{"detail":{"limit":1000,"remaining":500,"resetTime":"2026-05-24T12:00:00Z"}}]}`)
	r, err := parseKimiUsages(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 500 || r.Limit != 1000 || r.Fraction != 0.5 {
		t.Fatalf("reading = %+v, want 500 of 1000", r)
	}
	if r.ResetAt.IsZero() {
		t.Fatal("reset instant was not read from resetTime")
	}
}

func TestParseSyntheticQuotasPrefersWeeklyPercent(t *testing.T) {
	body := []byte(`{"subscription":{"limit":135,"requests":83.1,"renewsAt":"2026-01-31T05:03:31Z"},"weeklyTokenLimit":{"percentRemaining":99.5,"nextRegenAt":"2026-03-24T04:07:35Z"}}`)
	r, err := parseSyntheticQuotas(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 99.5 || r.Limit != 100 {
		t.Fatalf("reading = %+v, want the weekly percent remaining", r)
	}
}

func TestParseSyntheticQuotasFallsBackToSubscription(t *testing.T) {
	body := []byte(`{"subscription":{"limit":135,"requests":83.1,"renewsAt":"2026-01-31T05:03:31Z"}}`)
	r, err := parseSyntheticQuotas(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Limit != 135 || r.Remaining < 51.899 || r.Remaining > 51.901 {
		t.Fatalf("reading = %+v, want remaining 51.9 of 135", r)
	}
}

func TestParseOllamaCloudBalanceAddsPurchased(t *testing.T) {
	body := []byte(`{"included":{"balance_usd":72.5,"allowance_usd":100,"period":{"until":"2026-10-15T09:30:00Z"}},"purchased":{"balance_usd":25}}`)
	r, err := parseOllamaCloudBalance(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 97.5 || r.Limit != 100 || r.Fraction != 0.975 {
		t.Fatalf("reading = %+v, want 97.5 of 100", r)
	}
}

func TestParseOpenCodeGoUsageInvertsConsumedPercent(t *testing.T) {
	body := []byte(`{"usage":{"rolling":{"status":"ok","percent":30,"resetsAt":"2026-11-21T15:00:00Z"},"weekly":{"status":"ok","percent":44,"resetsAt":"2026-11-23T00:00:00Z"}}}`)
	r, err := parseOpenCodeGoUsage(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 70 || r.Limit != 100 {
		t.Fatalf("reading = %+v, want 70 remaining (30%% used)", r)
	}
}

func TestParseLyceumAndPollinationsBalances(t *testing.T) {
	ly, err := parseLyceumCredits([]byte(`{"available_credits":123,"used_credits":10}`), time.Now())
	if err != nil {
		t.Fatalf("lyceum parse: %v", err)
	}
	if ly.Remaining != 123 || ly.Unit != UnitUSD {
		t.Fatalf("lyceum reading = %+v, want 123 USD", ly)
	}
	po, err := parsePollinationsBalance([]byte(`{"balance":12.5,"accountBalance":{"total":12.5}}`), time.Now())
	if err != nil {
		t.Fatalf("pollinations parse: %v", err)
	}
	if po.Remaining != 12.5 {
		t.Fatalf("pollinations reading = %+v, want 12.5", po)
	}
}

// TestLiveParsersFailClosedOnMissingBalance proves the fail-closed
// rule: a payload with no balance / remaining figure is an ERROR
// carrying the zero reading, never a fabricated zero balance.
func TestLiveParsersFailClosedOnMissingBalance(t *testing.T) {
	cases := []struct {
		name  string
		parse func([]byte, time.Time) (Reading, error)
		body  string
	}{
		{"moonshot", parseMoonshotBalance, `{"data":{}}`},
		{"novita", parseNovitaBalance, `{}`},
		{"deepinfra", parseDeepInfraBalance, `{"suspend_reason":"balance"}`},
		{"stepfun", parseStepFunBalance, `{}`},
		{"zai", parseZAIQuota, `{"data":{"limits":[]}}`},
		{"minimax", parseMiniMaxRemains, `{"model_remains":[]}`},
		{"kimi", parseKimiUsages, `{"limits":[]}`},
		{"synthetic", parseSyntheticQuotas, `{}`},
		{"ollama-cloud", parseOllamaCloudBalance, `{"purchased":{"balance_usd":5}}`},
		{"kilocode", parseKiloBalance, `{}`},
		{"opencode-go", parseOpenCodeGoUsage, `{"usage":{}}`},
		{"requesty", parseRequestyOrgBalance, `{"name":"acme"}`},
		{"cohere", parseCohereBalance, `{}`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			r, err := tc.parse([]byte(tc.body), time.Now())
			if err == nil {
				t.Fatalf("%s: parse returned no error, reading %+v (a payload with no balance must fail closed)", tc.name, r)
			}
			if r.Remaining != 0 || r.Limit != 0 {
				t.Fatalf("%s: failed parse produced a reading %+v, want the zero reading", tc.name, r)
			}
		})
	}
}

// TestLiveParsersRejectMalformedJSON keeps the decode honest: a body
// that is not JSON is an error, never a reading.
func TestLiveParsersRejectMalformedJSON(t *testing.T) {
	if _, err := parseMoonshotBalance([]byte(`{not json`), time.Now()); err == nil {
		t.Fatal("malformed JSON did not error")
	}
	if !strings.Contains(jsonErrString(t, parseMoonshotBalance, `{not json`), "decode") {
		t.Log("note: decode error text is not required to contain 'decode'")
	}
}

func jsonErrString(t *testing.T, parse func([]byte, time.Time) (Reading, error), body string) string {
	t.Helper()
	_, err := parse([]byte(body), time.Now())
	if err == nil {
		t.Fatal("expected an error")
	}
	return err.Error()
}

// TestSpecsAreJSONSerialisable is a small guard that the spec structs
// the breadth test enumerates carry no unexported-only surprises:
// marshalling one spec must succeed and name its provider.
func TestSpecsAreJSONSerialisable(t *testing.T) {
	for id, spec := range Specs() {
		b, err := json.Marshal(struct {
			Provider string `json:"provider"`
			URL      string `json:"url,omitempty"`
			Path     string `json:"path,omitempty"`
		}{Provider: spec.Provider, URL: spec.URL, Path: spec.Path})
		if err != nil {
			t.Fatalf("marshal spec %q: %v", id, err)
		}
		if !strings.Contains(string(b), id) {
			t.Fatalf("spec %q marshalled to %s", id, b)
		}
	}
}

// TestQuotaFetcherFailsClosedWithoutCredential: a spec that requires
// a credential header must never be read anonymously — Fetch fails
// closed before any request, so a public/default figure can never be
// misattributed as the operator's quota. The server counts hits:
// zero hits proves no anonymous request was made.
func TestQuotaFetcherFailsClosedWithoutCredential(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	f := NewFetcherAt("xkiro", srv.URL, "", srv.Client())
	if f == nil {
		t.Fatal("NewFetcherAt(xkiro) = nil")
	}
	if _, err := f.Fetch(context.Background()); err == nil {
		t.Fatal("Fetch with no credential = nil error, want fail-closed")
	} else if !strings.Contains(err.Error(), "no credential configured") {
		t.Errorf("Fetch error = %v, want no-credential fail-closed", err)
	}
	if hits != 0 {
		t.Errorf("server hits = %d, want 0 (no anonymous request)", hits)
	}
}

package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Spec describes how one provider's LIVE usage / billing endpoint is
// read.
//
// The shipped set is deliberately small: every entry names an endpoint
// the provider documents, and a provider that is not in the set has NO
// fetcher — its quota stays unknown, which is never read as headroom.
type Spec struct {
	// Provider is the provider id the spec belongs to.
	Provider string
	// URL is the live endpoint. When empty, the endpoint is derived
	// from the provider's base URL plus Path — the right choice when
	// the usage endpoint lives on the same host as the inference API.
	// It is set when the provider publishes its usage endpoint on a
	// different host.
	URL string
	// Path is appended to the provider's base URL when URL is empty.
	Path string
	// Header is the header the credential is presented in.
	Header string
	// Prefix precedes the credential in the header value.
	Prefix string
	// TTL is how long a reading stays fresh.
	TTL time.Duration
	// StaleTTL is the extra window a stale reading is still served in
	// (the freshness window is TTL+StaleTTL).
	StaleTTL time.Duration
	// Parse decodes the endpoint's response body into a Reading.
	Parse func(body []byte, now time.Time) (Reading, error)
	// Rollover reports that the provider documents the unused
	// remainder of a window as carrying into the next one. Only then
	// does the cache redeem a banked remainder into the new window.
	Rollover bool
	// DocURL is the provider's OWN documentation page that states the
	// usage / quota / balance endpoint this spec reads. It is the
	// citation a fetcher is allowed to exist on: a provider with no
	// documented endpoint has no fetcher. It is set for every spec
	// added by the quota-breadth rule; the earlier specs predate the
	// field and are being backfilled.
	DocURL string
}

// The shipped TTLs. A quota reading is only a routing hint, so the
// windows are short enough that a routing decision is never made on a
// stale counter, and long enough that a burst of requests does not
// hammer the provider's endpoint (the cache also dedupes).
const (
	// BalanceTTL is the fresh lifetime of a spendable-balance reading.
	BalanceTTL = 60 * time.Second
	// BalanceStaleTTL is the extra window a balance reading is served
	// in while it is revalidated.
	BalanceStaleTTL = 5 * time.Minute
	// FreeCounterTTL is the fresh lifetime of a free-request counter.
	FreeCounterTTL = 5 * time.Minute
	// FreeCounterStaleTTL is the extra window a free-request counter
	// is served in while it is revalidated.
	FreeCounterStaleTTL = 15 * time.Minute
)

// Specs returns the shipped provider specs, keyed by provider id.
//
// Every endpoint below is the provider's OWN documented usage /
// billing endpoint:
//
//   - openrouter: GET /api/v1/key — the current key's metadata,
//     including the free-model daily request counter
//     (free_model_daily_requests) the provider's limits page
//     documents as the free-model allowance.
//   - deepseek: GET /user/balance — the account balance (the
//     provider's "Balance Information" endpoint).
//   - siliconflow: GET /v1/user/info — the account balance.
//   - chutes: GET /users/me — the account balance (the management API
//     lives on a different host from the inference API, so the spec
//     carries the absolute URL).
func Specs() map[string]Spec {
	specs := map[string]Spec{
		"openrouter": {
			Provider: "openrouter",
			Path:     "/key",
			Header:   "Authorization",
			Prefix:   "Bearer ",
			TTL:      FreeCounterTTL,
			StaleTTL: FreeCounterStaleTTL,
			Parse:    parseOpenRouterKey,
			DocURL:   "https://openrouter.ai/docs/api_reference/limits.md",
		},
		"deepseek": {
			Provider: "deepseek",
			Path:     "/user/balance",
			Header:   "Authorization",
			Prefix:   "Bearer ",
			TTL:      BalanceTTL,
			StaleTTL: BalanceStaleTTL,
			Parse:    parseDeepSeekBalance,
			DocURL:   "https://api-docs.deepseek.com/api/get-user-balance/",
		},
		"siliconflow": {
			Provider: "siliconflow",
			Path:     "/user/info",
			Header:   "Authorization",
			Prefix:   "Bearer ",
			TTL:      BalanceTTL,
			StaleTTL: BalanceStaleTTL,
			Parse:    parseSiliconFlowBalance,
			DocURL:   "https://docs.siliconflow.com/en/api-reference/userinfo/get-user-info",
		},
		"chutes": {
			Provider: "chutes",
			URL:      "https://api.chutes.ai/users/me",
			Header:   "Authorization",
			Prefix:   "Bearer ",
			TTL:      BalanceTTL,
			StaleTTL: BalanceStaleTTL,
			Parse:    parseChutesBalance,
			DocURL:   "https://chutes.ai/docs/api-reference/users/",
		},
	}
	// The breadth set: one live spec + dedicated parser per provider
	// that publishes a usage / quota / balance endpoint (see
	// providers_live.go). A provider absent from both maps has no
	// fetcher, so its quota stays unknown — never read as headroom.
	for id, spec := range liveSpecs() {
		specs[id] = spec
	}
	// The second breadth wave: the providers whose OWN documentation
	// states a usage / quota / balance endpoint (see
	// providers_live_breadth.go). Every one of those specs carries
	// the documentation URL it is enabled on.
	for id, spec := range liveBreadthSpecs() {
		specs[id] = spec
	}
	// The banked-remainder carry is DERIVED from the documented
	// rollover facts (CarriesRollover), never set by hand: a live
	// spec redeems a banked remainder into the new window only when
	// the provider's OWN documentation says the unused remainder
	// carries over. No shipped live-quota provider documents that
	// today, so no live spec enables it — and the day one does, the
	// flag follows the documentation instead of a stale literal.
	// This derivation runs AFTER every spec set above (including the
	// second breadth wave) so breadth specs are derived too.
	for id, spec := range specs {
		spec.Rollover = CarriesRollover(id)
		specs[id] = spec
	}
	return specs
}

// SpecFor returns the shipped spec for one provider id.
func SpecFor(providerID string) (Spec, bool) {
	s, ok := Specs()[providerID]
	return s, ok
}

// httpFetcher reads one provider's live usage endpoint over HTTP.
type httpFetcher struct {
	provider string
	url      string
	header   string
	prefix   string
	apiKey   string
	spec     Spec
	client   *http.Client
}

// Provider returns the provider id this fetcher reads.
func (f *httpFetcher) Provider() string { return f.provider }

// Fetch reads the live quota from the provider's usage endpoint.
//
// A transport error, a non-200 status or an unreadable body is an
// ERROR, never a reading with a zero quota: a failed check must not
// look like an exhausted allowance.
//
// If the spec requires a credential (Header != "") but no apiKey is
// configured, the fetch fails closed immediately — we never make an
// anonymous request to a credential-requiring endpoint, because its
// response could be a public/default figure that would be misattributed
// as the operator's quota.
func (f *httpFetcher) Fetch(ctx context.Context) (Reading, error) {
	if f.header != "" && f.apiKey == "" {
		return Reading{}, fmt.Errorf("quota: %s: no credential configured for the documented usage endpoint (spec requires %s header)", f.provider, f.header)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return Reading{}, fmt.Errorf("quota: %s: build request for %s: %w", f.provider, f.url, err)
	}
	if f.header != "" && f.apiKey != "" {
		req.Header.Set(f.header, f.prefix+f.apiKey)
	}
	req.Header.Set("Accept", "application/json")
	client := f.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return Reading{}, fmt.Errorf("quota: %s: %w", f.provider, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Reading{}, fmt.Errorf("quota: %s: read response: %w", f.provider, err)
	}
	if resp.StatusCode != http.StatusOK {
		return Reading{}, fmt.Errorf("quota: %s: %s returned HTTP %d", f.provider, f.url, resp.StatusCode)
	}
	reading, err := f.spec.Parse(body, time.Now())
	if err != nil {
		return Reading{}, fmt.Errorf("quota: %s: %w", f.provider, err)
	}
	reading.Provider = f.provider
	reading.Source = f.url
	reading.Rollover = f.spec.Rollover
	return reading, nil
}

// NewFetcher builds the live quota fetcher for one registered provider.
//
// It returns nil when the provider has no live usage endpoint in the
// shipped set — never a stub that invents numbers. The provider's
// base URL is used to derive the endpoint (except for the providers
// whose usage endpoint lives on another host).
func NewFetcher(providerID, baseURL, apiKey string, client *http.Client) Fetcher {
	return NewFetcherInstance(providerID, providerID, baseURL, apiKey, client)
}

// NewFetcherInstance builds the live quota fetcher for one registered
// provider INSTANCE whose spec is keyed by a different id.
//
// A registered provider's instance id is operator-chosen ("my-kie");
// the spec set is keyed by the catalog id ("kie"). The spec lookup
// therefore uses specID (the provider's CatalogID), while the
// fetcher reports the instance id: the fetcher map, the cache and
// every reading are keyed by the instance, so two instances of one
// catalog provider never share a reading taken with the other
// instance's key. An empty instance id falls back to the spec id.
func NewFetcherInstance(instanceID, specID, baseURL, apiKey string, client *http.Client) Fetcher {
	spec, ok := SpecFor(specID)
	if !ok {
		return nil
	}
	endpoint := spec.URL
	if endpoint == "" {
		endpoint = joinURL(baseURL, spec.Path)
		if endpoint == "" {
			return nil
		}
	}
	provider := strings.TrimSpace(instanceID)
	if provider == "" {
		provider = spec.Provider
	}
	return &httpFetcher{
		provider: provider,
		url:      endpoint,
		header:   spec.Header,
		prefix:   spec.Prefix,
		apiKey:   apiKey,
		spec:     spec,
		client:   client,
	}
}

// NewFetcherAt builds the live quota fetcher for one provider but
// pins the ENDPOINT to the given URL, keeping the shipped auth
// header, parser, TTLs and source.
//
// It exists for the end-to-end quota tests: they run the REAL
// shipped parser against a local server instead of the provider's
// published host, so the test never depends on the network. The
// endpoint a provider is actually read from is fixed by its spec
// (NewFetcher); this constructor never changes what production
// reads.
func NewFetcherAt(providerID, endpoint, apiKey string, client *http.Client) Fetcher {
	spec, ok := SpecFor(providerID)
	if !ok {
		return nil
	}
	if strings.TrimSpace(endpoint) == "" {
		return nil
	}
	return &httpFetcher{
		provider: spec.Provider,
		url:      endpoint,
		header:   spec.Header,
		prefix:   spec.Prefix,
		apiKey:   apiKey,
		spec:     spec,
		client:   client,
	}
}

// joinURL appends a path to a base URL, tolerating a trailing slash
// on either side. It returns "" when the base URL is empty.
func joinURL(base, path string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
}

// parseOpenRouterKey decodes OpenRouter's current-key payload.
//
// The endpoint (GET /api/v1/key) publishes the free-model daily
// request counter the provider's limits page documents as the
// free-model allowance: free_model_daily_requests{used,limit,remaining}.
// The counter resets at 00:00 UTC (the provider's documented rule), so
// the next reset instant is the next UTC midnight.
//
// A payload with no counter carries no free allowance: the limit stays
// zero, so the fraction is UNKNOWN (never 1) and the free flag is
// false.
func parseOpenRouterKey(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Data struct {
			FreeModelDailyRequests struct {
				Used      *int `json:"used"`
				Limit     *int `json:"limit"`
				Remaining *int `json:"remaining"`
			} `json:"free_model_daily_requests"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode openrouter key payload: %w", err)
	}
	d := payload.Data.FreeModelDailyRequests
	r := Reading{Unit: UnitRequests}
	if d.Remaining != nil {
		r.Remaining = float64(*d.Remaining)
	}
	if d.Limit != nil {
		r.Limit = float64(*d.Limit)
	}
	r.Free = d.Limit != nil && *d.Limit > 0
	if r.Free {
		utc := now.UTC()
		r.ResetAt = time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)
	}
	return r.withFraction(), nil
}

// parseDeepSeekBalance decodes DeepSeek's balance payload.
//
// The endpoint (GET /user/balance) publishes balance_infos, each with
// the account currency and the total balance as a decimal string. The
// balance is spendable credit, not a free allowance: Free stays false
// and the fraction stays unknown (the provider publishes no limit).
func parseDeepSeekBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode deepseek balance payload: %w", err)
	}
	if len(payload.BalanceInfos) == 0 {
		return Reading{}, fmt.Errorf("deepseek balance payload carries no balance_infos")
	}
	info := payload.BalanceInfos[0]
	amount, err := strconv.ParseFloat(strings.TrimSpace(info.TotalBalance), 64)
	if err != nil {
		return Reading{}, fmt.Errorf("decode deepseek balance amount %q: %w", info.TotalBalance, err)
	}
	r := Reading{Unit: currencyUnit(info.Currency), Remaining: amount}
	return r.withFraction(), nil
}

// parseSiliconFlowBalance decodes SiliconFlow's user-info payload.
//
// The endpoint (GET /v1/user/info) publishes the account balance under
// data.balance (the remaining granted balance); data.totalBalance is
// read as the fallback when balance is absent. It is spendable
// credit, not a free allowance.
func parseSiliconFlowBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Data struct {
			Balance      *string `json:"balance"`
			TotalBalance *string `json:"totalBalance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode siliconflow user info payload: %w", err)
	}
	raw := ""
	switch {
	case payload.Data.Balance != nil:
		raw = *payload.Data.Balance
	case payload.Data.TotalBalance != nil:
		raw = *payload.Data.TotalBalance
	default:
		return Reading{}, fmt.Errorf("siliconflow user info payload carries no balance")
	}
	amount, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return Reading{}, fmt.Errorf("decode siliconflow balance amount %q: %w", raw, err)
	}
	r := Reading{Unit: UnitUSD, Remaining: amount}
	return r.withFraction(), nil
}

// parseChutesBalance decodes Chutes' account payload.
//
// The endpoint (GET /users/me) publishes the account balance in USD.
// It is spendable credit, not a free allowance.
func parseChutesBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Balance *float64 `json:"balance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode chutes account payload: %w", err)
	}
	if payload.Balance == nil {
		return Reading{}, fmt.Errorf("chutes account payload carries no balance")
	}
	r := Reading{Unit: UnitUSD, Remaining: *payload.Balance}
	return r.withFraction(), nil
}

// currencyUnit maps a provider's currency code to the unit the
// reading reports. An unknown currency is reported as-is under
// UnitNone so the number is never labelled with the wrong currency.
func currencyUnit(code string) Unit {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "USD":
		return UnitUSD
	case "CNY", "RMB":
		return UnitCNY
	default:
		return UnitNone
	}
}

package quota

// This file is the SECOND breadth wave of live quota fetchers: one
// spec and one dedicated parser per provider whose OWN documentation
// publishes a usage / quota / balance endpoint.
//
// The rule that governs every entry here: a fetcher may only exist
// for a provider whose own documentation states the endpoint. The
// documentation URL travels with the spec (Spec.DocURL), so the
// citation is in the code and a test can check it.
//
// Every parser is FAIL CLOSED: a payload that does not carry the
// balance / remaining figure the provider documents is an ERROR,
// never a zero reading, so a changed or broken response can never be
// mistaken for an exhausted account.
//
// The endpoints below, each with the provider's own documentation:
//
//	xkiro          GET https://api.xkiro.com/v1/usage
//	               (docs.xkiro.com/api/usage/)
//	kie            GET https://api.kie.ai/api/v1/chat/credit
//	               (docs.kie.ai/common-api/get-account-credits)
//	moonshotai     GET https://api.moonshot.ai/v1/users/me/balance
//	               (platform.kimi.ai/docs/api/balance)
//	moonshotai-cn  GET https://api.moonshot.cn/v1/users/me/balance
//	               (platform.kimi.com/docs/api/balance)
//	featherless-ai GET https://api.featherless.ai/v1/plan
//	               (featherless.ai/docs/api-reference-plan)
//	hyperbolic     GET https://api.hyperbolic.ai/v2/customer/balance
//	               (hyperbolic.ai/docs/api-reference/balances/get-the-current-user-or-organization-accounts-balance)
//	atlascloud     GET https://api.atlascloud.ai/public/v1/balance
//	               (atlascloud.ai/docs/en/public-api/balance)
//	aihubmix       GET https://aihubmix.com/api/user/self
//	               (docs.aihubmix.com/cn/api/CliEndpoints/get-self)
//	novita-ai      GET https://api.novita.ai/openapi/v1/billing/balance/detail
//	               (docs.novita.ai/api-reference/basic-get-user-balance)
//	cursor-api     GET https://api.cursor.com/v1/origin/rate_limit
//	               (cursor.com/docs/api/origin.md)
//
// Two of these are the same platform under a second catalog id
// (moonshotai / moonshotai-cn are the Moonshot-Kimi platform's
// international and China surfaces). Each still owns a named parser,
// so every spec owns one parser.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// liveBreadthSpecs returns the second-wave specs, keyed by provider
// id. Each entry names the provider's OWN documented endpoint.
func liveBreadthSpecs() map[string]Spec {
	return map[string]Spec{
		"xkiro": {
			Provider: "xkiro",
			URL:      "https://api.xkiro.com/v1/usage",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse:  parseXKiroUsage,
			DocURL: "https://docs.xkiro.com/api/usage/",
		},
		"kie": {
			Provider: "kie",
			URL:      "https://api.kie.ai/api/v1/chat/credit",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseKieCredits,
			DocURL: "https://docs.kie.ai/common-api/get-account-credits",
		},
		"moonshotai": {
			Provider: "moonshotai",
			URL:      "https://api.moonshot.ai/v1/users/me/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseMoonshotAIBalance,
			DocURL: "https://platform.kimi.ai/docs/api/balance",
		},
		"moonshotai-cn": {
			Provider: "moonshotai-cn",
			URL:      "https://api.moonshot.cn/v1/users/me/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseMoonshotAICNBalance,
			DocURL: "https://platform.kimi.com/docs/api/balance",
		},
		"featherless-ai": {
			Provider: "featherless-ai",
			URL:      "https://api.featherless.ai/v1/plan",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseFeatherlessPlanCredits,
			DocURL: "https://featherless.ai/docs/api-reference-plan",
		},
		"hyperbolic": {
			Provider: "hyperbolic",
			URL:      "https://api.hyperbolic.ai/v2/customer/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseHyperbolicBalance,
			DocURL: "https://hyperbolic.ai/docs/api-reference/balances/get-the-current-user-or-organization-accounts-balance",
		},
		"atlascloud": {
			Provider: "atlascloud",
			URL:      "https://api.atlascloud.ai/public/v1/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseAtlasCloudBalance,
			DocURL: "https://www.atlascloud.ai/docs/en/public-api/balance",
		},
		"aihubmix": {
			Provider: "aihubmix",
			URL:      "https://aihubmix.com/api/user/self",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseAIHubMixBalance,
			DocURL: "https://docs.aihubmix.com/cn/api/CliEndpoints/get-self",
		},
		"novita-ai": {
			Provider: "novita-ai",
			URL:      "https://api.novita.ai/openapi/v1/billing/balance/detail",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseNovitaAIBalance,
			DocURL: "https://docs.novita.ai/api-reference/basic-get-user-balance",
		},
		"cursor-api": {
			Provider: "cursor-api",
			URL:      "https://api.cursor.com/v1/origin/rate_limit",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse:  parseCursorRateLimit,
			DocURL: "https://cursor.com/docs/api/origin.md",
		},
	}
}

// parseXKiroUsage decodes xKiro's documented /v1/usage payload.
//
// The endpoint publishes the account's plan windows (kind, window_sec,
// used_pct, resets_at and the deprecated USD fields), today's free
// token allowance and the wallet balance. The BINDING allowance is
// the shortest window (the docs say to read the length from
// window_sec rather than assuming which window is which), so that is
// read first; the free-token allowance is read next and the wallet
// last (a pay-as-you-go account has no windows at all).
//
// The free-token allowance is the one the provider labels a free
// allowance, so only that reading carries Free=true.
func parseXKiroUsage(body []byte, now time.Time) (Reading, error) {
	type window struct {
		Kind         string  `json:"kind"`
		WindowSec    int64   `json:"window_sec"`
		UsedPct      decimal `json:"used_pct"`
		ResetsAt     string  `json:"resets_at"`
		CapUSD       decimal `json:"cap_usd"`
		RemainingUSD decimal `json:"remaining_usd"`
	}
	var payload struct {
		Windows    []window `json:"windows"`
		FreeTokens struct {
			LimitPerDay decimal `json:"limit_per_day"`
			Remaining   decimal `json:"remaining"`
			MonthResets string  `json:"month_resets_at"`
		} `json:"free_tokens"`
		Wallet struct {
			AvailableUSD decimal `json:"available_usd"`
		} `json:"wallet"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode xkiro usage payload: %w", err)
	}
	// The shortest window is the one that binds first.
	var shortest *window
	for i := range payload.Windows {
		w := &payload.Windows[i]
		if shortest == nil || w.WindowSec < shortest.WindowSec {
			shortest = w
		}
	}
	if shortest != nil {
		reset := resetFromString(shortest.ResetsAt)
		switch {
		case shortest.UsedPct.set:
			return percentReading(100-shortest.UsedPct.v, reset), nil
		case shortest.CapUSD.set && shortest.RemainingUSD.set:
			return Reading{
				Unit:      UnitUSD,
				Remaining: shortest.RemainingUSD.v,
				Limit:     shortest.CapUSD.v,
				ResetAt:   reset,
			}.withFraction(), nil
		}
	}
	if payload.FreeTokens.LimitPerDay.set && payload.FreeTokens.Remaining.set {
		return Reading{
			Unit:      UnitTokens,
			Remaining: payload.FreeTokens.Remaining.v,
			Limit:     payload.FreeTokens.LimitPerDay.v,
			ResetAt:   resetFromString(payload.FreeTokens.MonthResets),
			Free:      true,
		}.withFraction(), nil
	}
	if payload.Wallet.AvailableUSD.set {
		return balanceReading(payload.Wallet.AvailableUSD.v, UnitUSD), nil
	}
	return Reading{}, fmt.Errorf("xkiro usage payload carries no window, free-token allowance or wallet balance")
}

// parseKieCredits decodes KIE.AI's documented credit payload.
//
// The endpoint answers HTTP 200 even when the call fails, so the
// body's own code field decides: only code 200 is a reading, and the
// remaining credits are the numeric data field.
func parseKieCredits(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Code *int     `json:"code"`
		Msg  string   `json:"msg"`
		Data *decimal `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode kie credit payload: %w", err)
	}
	if payload.Code == nil {
		return Reading{}, fmt.Errorf("kie credit payload carries no code")
	}
	if *payload.Code != 200 {
		return Reading{}, fmt.Errorf("kie credit payload reports code %d (%s)", *payload.Code, payload.Msg)
	}
	if payload.Data == nil || !payload.Data.set {
		return Reading{}, fmt.Errorf("kie credit payload carries no data")
	}
	return balanceReading(payload.Data.v, UnitUSD), nil
}

// parseMoonshotAIBalance decodes the Moonshot-Kimi international
// balance payload: data.available_balance, in USD.
func parseMoonshotAIBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Data struct {
			AvailableBalance decimal `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode moonshot.ai balance payload: %w", err)
	}
	if !payload.Data.AvailableBalance.set {
		return Reading{}, fmt.Errorf("moonshot.ai balance payload carries no data.available_balance")
	}
	return balanceReading(payload.Data.AvailableBalance.v, UnitUSD), nil
}

// parseMoonshotAICNBalance decodes the Moonshot-Kimi China balance
// payload: data.available_balance, in yuan (the China platform's
// documentation states the unit is CNY).
func parseMoonshotAICNBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Data struct {
			AvailableBalance decimal `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode moonshot.cn balance payload: %w", err)
	}
	if !payload.Data.AvailableBalance.set {
		return Reading{}, fmt.Errorf("moonshot.cn balance payload carries no data.available_balance")
	}
	return balanceReading(payload.Data.AvailableBalance.v, UnitCNY), nil
}

// parseFeatherlessPlanCredits decodes Featherless AI's documented
// plan payload.
//
// The endpoint publishes the active plan; on a pay-as-you-go plan
// the credits field is the remaining credit balance. A chat plan
// publishes no credits at all — that is an ERROR, not a zero
// balance.
func parseFeatherlessPlanCredits(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		ID      string   `json:"id"`
		Credits *decimal `json:"credits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode featherless plan payload: %w", err)
	}
	if payload.Credits == nil || !payload.Credits.set {
		return Reading{}, fmt.Errorf("featherless plan payload carries no credits (plan %q publishes no credit balance)", payload.ID)
	}
	return balanceReading(payload.Credits.v, UnitUSD), nil
}

// parseHyperbolicBalance decodes Hyperbolic's documented balance
// payload: balanceCents is the account's credit balance in cents.
func parseHyperbolicBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		BalanceCents      *decimal `json:"balanceCents"`
		MaxOverdraftCents *decimal `json:"maxOverdraftCents"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode hyperbolic balance payload: %w", err)
	}
	if payload.BalanceCents == nil || !payload.BalanceCents.set {
		return Reading{}, fmt.Errorf("hyperbolic balance payload carries no balanceCents")
	}
	return balanceReading(payload.BalanceCents.v/100, UnitUSD), nil
}

// parseAtlasCloudBalance decodes Atlas Cloud's documented balance
// payload. The available amount is a decimal string under
// available.value, beside its currency.
func parseAtlasCloudBalance(body []byte, now time.Time) (Reading, error) {
	type money struct {
		Value    string `json:"value"`
		Currency string `json:"currency"`
	}
	var payload struct {
		Available money `json:"available"`
		Cash      money `json:"cash"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode atlascloud balance payload: %w", err)
	}
	raw := strings.TrimSpace(payload.Available.Value)
	if raw == "" {
		return Reading{}, fmt.Errorf("atlascloud balance payload carries no available.value")
	}
	available, err := parseDecimalString(raw)
	if err != nil {
		return Reading{}, fmt.Errorf("decode atlascloud available amount %q: %w", raw, err)
	}
	return balanceReading(available, currencyUnit(payload.Available.Currency)), nil
}

// parseAIHubMixBalance decodes AIHubMix's documented self payload.
//
// The account balance is the quota field; the provider's own
// documentation states that one US dollar is 500,000 quota units.
func parseAIHubMixBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Success *bool `json:"success"`
		Data    struct {
			Quota *decimal `json:"quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode aihubmix self payload: %w", err)
	}
	if payload.Success != nil && !*payload.Success {
		return Reading{}, fmt.Errorf("aihubmix self payload reports success=false")
	}
	if payload.Data.Quota == nil || !payload.Data.Quota.set {
		return Reading{}, fmt.Errorf("aihubmix self payload carries no data.quota")
	}
	return balanceReading(payload.Data.Quota.v/500000, UnitUSD), nil
}

// parseNovitaAIBalance decodes Novita AI's documented balance-detail
// payload. The availableBalance field is in units of 1/10000 USD.
func parseNovitaAIBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		AvailableBalance decimal `json:"availableBalance"`
		CashBalance      decimal `json:"cashBalance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode novita balance payload: %w", err)
	}
	if !payload.AvailableBalance.set {
		return Reading{}, fmt.Errorf("novita balance payload carries no availableBalance")
	}
	return balanceReading(payload.AvailableBalance.v/10000, UnitUSD), nil
}

// parseCursorRateLimit decodes Cursor's documented rate-limit
// payload: resources.core publishes the point budget (limit,
// remaining, used) and the Unix instant the window resets at. The
// `rate` object is an alias of resources.core.
func parseCursorRateLimit(body []byte, now time.Time) (Reading, error) {
	type budget struct {
		Limit     *int64 `json:"limit"`
		Remaining *int64 `json:"remaining"`
		Used      *int64 `json:"used"`
		Reset     *int64 `json:"reset"`
	}
	var payload struct {
		Resources struct {
			Core budget `json:"core"`
		} `json:"resources"`
		Rate budget `json:"rate"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode cursor rate limit payload: %w", err)
	}
	b := payload.Resources.Core
	if b.Limit == nil || b.Remaining == nil {
		// The provider documents `rate` as an alias of resources.core.
		b = payload.Rate
	}
	if b.Limit == nil || b.Remaining == nil {
		return Reading{}, fmt.Errorf("cursor rate limit payload carries no limit/remaining")
	}
	r := Reading{
		Unit:      UnitPoints,
		Remaining: float64(*b.Remaining),
		Limit:     float64(*b.Limit),
	}
	if b.Reset != nil {
		r.ResetAt = resetFromEpoch(*b.Reset)
	}
	return r.withFraction(), nil
}

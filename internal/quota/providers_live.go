package quota

// This file adds the breadth of LIVE quota fetchers: one spec and one
// dedicated parser per provider whose own documentation publishes a
// usage / quota / balance endpoint. Every parser is FAIL CLOSED — a
// payload that does not carry the balance / remaining figure the
// provider documents is an ERROR, never a zero reading, so a changed
// or broken response can never be mistaken for an exhausted account.
//
// The endpoints below are the providers' own published routes (or the
// route their own client ships):
//
//	moonshot      GET https://api.moonshot.ai/v1/users/me/balance
//	novita        GET https://api.novita.ai/openapi/v1/billing/balance/detail
//	deepinfra     GET https://api.deepinfra.com/payment/checklist
//	stepfun       GET https://api.stepfun.com/v1/accounts
//	zai           GET https://api.z.ai/api/monitor/usage/quota/limit
//	bigmodel/glm  GET https://open.bigmodel.cn/api/biz/account/query-customer-account-report
//	minimax       GET https://api.minimax.io/v1/token_plan/remains
//	minimax-cn    GET https://api.minimaxi.com/v1/token_plan/remains
//	kimi          GET https://api.kimi.com/coding/v1/usages
//	synthetic     GET https://api.synthetic.new/v2/quotas
//	pollinations  GET https://gen.pollinations.ai/account/balance
//	lyceum        GET https://api.lyceum.technology/api/v2/external/billing/credits
//	ollama-cloud  GET https://ollama.com/api/balance
//	kilocode      GET https://api.kilo.ai/api/profile/balance
//	opencode-go   GET https://opencode.ai/zen/go/v1/usage
//	requesty      GET https://api-v2.requesty.ai/v1/manage/org
//	cohere        GET https://api.cohere.com/v1/account/balance
//
// A few platforms register more than one provider id in this router's
// catalog (glm is the Zhipu BigModel console balance; kimi-coding and
// kimi-code-plan-global are the Kimi coding-plan credential). They
// share the platform's ONE documented endpoint, so they share the one
// parser — the parser is still dedicated to that provider's payload.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// decimal accepts a JSON number or a quoted decimal string, because
// several providers publish balances as strings ("1000000"). An
// absent field leaves set=false; a malformed value fails the decode,
// which the parser reports as an error (fail closed).
type decimal struct {
	set bool
	v   float64
}

func (d *decimal) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		return nil
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	d.set = true
	d.v = f
	return nil
}

// parseDecimalString parses a decimal published as a string (several
// providers publish balances that way). A malformed value is an
// error, never a zero.
func parseDecimalString(raw string) (float64, error) {
	return strconv.ParseFloat(strings.TrimSpace(raw), 64)
}

// balanceReading builds a spendable-credit reading. A balance carries
// no provider-published limit, so its fraction stays unknown.
func balanceReading(amount float64, unit Unit) Reading {
	return Reading{Unit: unit, Remaining: amount}.withFraction()
}

// percentReading builds a 0..100 percentage-window reading.
func percentReading(remainingPercent float64, reset time.Time) Reading {
	return Reading{Unit: UnitNone, Remaining: remainingPercent, Limit: 100, ResetAt: reset}.withFraction()
}

// resetFromString parses an RFC 3339 timestamp and returns the zero
// time when it is absent or unparsable (never a guessed instant).
func resetFromString(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// resetFromEpoch normalises an epoch seconds/milliseconds value.
func resetFromEpoch(v int64) time.Time {
	switch {
	case v <= 0:
		return time.Time{}
	case v > 1e12:
		return time.UnixMilli(v)
	default:
		return time.Unix(v, 0)
	}
}

func liveSpecs() map[string]Spec {
	return map[string]Spec{
		"moonshot": {
			Provider: "moonshot",
			URL:      "https://api.moonshot.ai/v1/users/me/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseMoonshotBalance,
			DocURL: "https://platform.kimi.ai/docs/api/balance",
		},
		"novita": {
			Provider: "novita",
			URL:      "https://api.novita.ai/openapi/v1/billing/balance/detail",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseNovitaBalance,
			DocURL: "https://docs.novita.ai/api-reference/basic-get-user-balance",
		},
		"deepinfra": {
			Provider: "deepinfra",
			URL:      "https://api.deepinfra.com/payment/checklist",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse:  parseDeepInfraBalance,
			DocURL: "https://docs.deepinfra.com/api-reference/billing/get-checklist.md",
		},
		"stepfun": {
			Provider: "stepfun",
			URL:      "https://api.stepfun.com/v1/accounts",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseStepFunBalance,
		},
		"zai": {
			Provider: "zai",
			URL:      "https://api.z.ai/api/monitor/usage/quota/limit",
			Header:   "Authorization", Prefix: "",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseZAIQuota,
		},
		"bigmodel": {
			Provider: "bigmodel",
			URL:      "https://open.bigmodel.cn/api/biz/account/query-customer-account-report",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseBigModelBalance,
		},
		"glm": {
			Provider: "glm",
			URL:      "https://open.bigmodel.cn/api/biz/account/query-customer-account-report",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseGLMBalance,
		},
		"minimax": {
			Provider: "minimax",
			URL:      "https://api.minimax.io/v1/token_plan/remains",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseMiniMaxRemains,
		},
		"minimax-cn": {
			Provider: "minimax-cn",
			URL:      "https://api.minimaxi.com/v1/token_plan/remains",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseMiniMaxCNRemains,
		},
		"kimi": {
			Provider: "kimi",
			URL:      "https://api.kimi.com/coding/v1/usages",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseKimiUsages,
		},
		"kimi-coding": {
			Provider: "kimi-coding",
			URL:      "https://api.kimi.com/coding/v1/usages",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseKimiCodingUsages,
		},
		"kimi-code-plan-global": {
			Provider: "kimi-code-plan-global",
			URL:      "https://api.kimi.com/coding/v1/usages",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseKimiCodePlanGlobalUsages,
		},
		"synthetic": {
			Provider: "synthetic",
			URL:      "https://api.synthetic.new/v2/quotas",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseSyntheticQuotas,
		},
		"pollinations": {
			Provider: "pollinations",
			URL:      "https://gen.pollinations.ai/account/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parsePollinationsBalance,
		},
		"lyceum": {
			Provider: "lyceum",
			URL:      "https://api.lyceum.technology/api/v2/external/billing/credits",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseLyceumCredits,
		},
		"ollama-cloud": {
			Provider: "ollama-cloud",
			URL:      "https://ollama.com/api/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseOllamaCloudBalance,
		},
		"kilocode": {
			Provider: "kilocode",
			URL:      "https://api.kilo.ai/api/profile/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseKiloBalance,
		},
		"opencode-go": {
			Provider: "opencode-go",
			URL:      "https://opencode.ai/zen/go/v1/usage",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: FreeCounterTTL, StaleTTL: FreeCounterStaleTTL,
			Parse: parseOpenCodeGoUsage,
		},
		"requesty": {
			Provider: "requesty",
			URL:      "https://api-v2.requesty.ai/v1/manage/org",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseRequestyOrgBalance,
		},
		"cohere": {
			Provider: "cohere",
			URL:      "https://api.cohere.com/v1/account/balance",
			Header:   "Authorization", Prefix: "Bearer ",
			TTL: BalanceTTL, StaleTTL: BalanceStaleTTL,
			Parse: parseCohereBalance,
		},
	}
}

// parseMoonshotBalance decodes Moonshot / Kimi's documented balance
// payload: data.available_balance in the platform's account currency.
func parseMoonshotBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Data struct {
			AvailableBalance decimal `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode moonshot balance payload: %w", err)
	}
	if !payload.Data.AvailableBalance.set {
		return Reading{}, fmt.Errorf("moonshot balance payload carries no data.available_balance")
	}
	return balanceReading(payload.Data.AvailableBalance.v, UnitUSD), nil
}

// parseNovitaBalance decodes Novita's balance payload. The published
// field is availableBalance in units of 1/10000 USD.
func parseNovitaBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		AvailableBalance decimal `json:"availableBalance"`
		AvailableCents   decimal `json:"available_balance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode novita balance payload: %w", err)
	}
	switch {
	case payload.AvailableBalance.set:
		return balanceReading(payload.AvailableBalance.v/10000, UnitUSD), nil
	case payload.AvailableCents.set:
		return balanceReading(payload.AvailableCents.v/10000, UnitUSD), nil
	default:
		return Reading{}, fmt.Errorf("novita balance payload carries no availableBalance")
	}
}

// parseDeepInfraBalance decodes DeepInfra's billing checklist. The
// documented stripe_balance is negative when funds are ready to spend
// and positive when money is owed, so the spendable credit is its
// negated value (clamped at zero).
func parseDeepInfraBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		StripeBalance decimal `json:"stripe_balance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode deepinfra checklist payload: %w", err)
	}
	if !payload.StripeBalance.set {
		return Reading{}, fmt.Errorf("deepinfra checklist payload carries no stripe_balance")
	}
	credit := -payload.StripeBalance.v
	if credit < 0 {
		credit = 0
	}
	return balanceReading(credit, UnitUSD), nil
}

// parseStepFunBalance decodes StepFun's accounts payload, whose
// balance is the account's remaining credit in CNY.
func parseStepFunBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Balance decimal `json:"balance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode stepfun accounts payload: %w", err)
	}
	if !payload.Balance.set {
		return Reading{}, fmt.Errorf("stepfun accounts payload carries no balance")
	}
	return balanceReading(payload.Balance.v, UnitCNY), nil
}

// parseZAIQuota decodes Z.AI's coding-plan quota payload. The
// documented limits array carries a TOKENS_LIMIT entry whose percentage
// is the consumed share of the window (nextResetTime is epoch ms).
func parseZAIQuota(body []byte, now time.Time) (Reading, error) {
	type limit struct {
		Type          string  `json:"type"`
		Percentage    decimal `json:"percentage"`
		Remaining     decimal `json:"remaining"`
		Usage         decimal `json:"usage"`
		NextResetTime int64   `json:"nextResetTime"`
	}
	var payload struct {
		Data struct {
			Limits []limit `json:"limits"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode zai quota payload: %w", err)
	}
	if len(payload.Data.Limits) == 0 {
		return Reading{}, fmt.Errorf("zai quota payload carries no limits")
	}
	var chosen *limit
	for i := range payload.Data.Limits {
		if strings.EqualFold(payload.Data.Limits[i].Type, "TOKENS_LIMIT") {
			chosen = &payload.Data.Limits[i]
			break
		}
	}
	if chosen == nil {
		chosen = &payload.Data.Limits[0]
	}
	reset := resetFromEpoch(chosen.NextResetTime)
	switch {
	case chosen.Percentage.set:
		return percentReading(100-chosen.Percentage.v, reset), nil
	case chosen.Remaining.set && chosen.Usage.set:
		total := chosen.Remaining.v + chosen.Usage.v
		if total <= 0 {
			return Reading{}, fmt.Errorf("zai quota limit carries no usable total")
		}
		return Reading{Unit: UnitNone, Remaining: chosen.Remaining.v, Limit: total, ResetAt: reset}.withFraction(), nil
	case chosen.Remaining.set:
		return Reading{Unit: UnitNone, Remaining: chosen.Remaining.v, ResetAt: reset}.withFraction(), nil
	default:
		return Reading{}, fmt.Errorf("zai quota limit carries no percentage or remaining amount")
	}
}

// parseBigModelBalance decodes the Zhipu BigModel console balance
// payload. The account report publishes the spendable balance in CNY
// under availableBalance (tolerating the nested and top-level forms
// the console uses).
func parseBigModelBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Data struct {
			AvailableBalance decimal `json:"availableBalance"`
			Balance          decimal `json:"balance"`
		} `json:"data"`
		AvailableBalance decimal `json:"availableBalance"`
		Balance          decimal `json:"balance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode bigmodel balance payload: %w", err)
	}
	switch {
	case payload.Data.AvailableBalance.set:
		return balanceReading(payload.Data.AvailableBalance.v, UnitCNY), nil
	case payload.Data.Balance.set:
		return balanceReading(payload.Data.Balance.v, UnitCNY), nil
	case payload.AvailableBalance.set:
		return balanceReading(payload.AvailableBalance.v, UnitCNY), nil
	case payload.Balance.set:
		return balanceReading(payload.Balance.v, UnitCNY), nil
	default:
		return Reading{}, fmt.Errorf("bigmodel balance payload carries no availableBalance")
	}
}

// parseMiniMaxRemains decodes MiniMax's Token Plan remains payload.
// model_remains[0] publishes the current interval and weekly remaining
// percentages (0..100) plus the interval end in epoch ms.
func parseMiniMaxRemains(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		ModelRemains []struct {
			IntervalRemaining decimal `json:"current_interval_remaining_percent"`
			WeeklyRemaining   decimal `json:"current_weekly_remaining_percent"`
			EndTime           int64   `json:"end_time"`
			WeeklyEndTime     int64   `json:"weekly_end_time"`
		} `json:"model_remains"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode minimax token-plan payload: %w", err)
	}
	if len(payload.ModelRemains) == 0 {
		return Reading{}, fmt.Errorf("minimax token-plan payload carries no model_remains")
	}
	m := payload.ModelRemains[0]
	if m.IntervalRemaining.set {
		return percentReading(m.IntervalRemaining.v, resetFromEpoch(m.EndTime)), nil
	}
	if m.WeeklyRemaining.set {
		return percentReading(m.WeeklyRemaining.v, resetFromEpoch(m.WeeklyEndTime)), nil
	}
	return Reading{}, fmt.Errorf("minimax token-plan payload carries no remaining percentage")
}

// parseKimiUsages decodes Kimi's coding-plan usages payload:
// limits[].detail{limit,remaining,resetTime} plus a top-level usage
// block with the same shape. The first limit with a usable detail is
// read; usage is the fallback.
func parseKimiUsages(body []byte, now time.Time) (Reading, error) {
	type window struct {
		Limit     decimal `json:"limit"`
		Remaining decimal `json:"remaining"`
		ResetTime string  `json:"resetTime"`
	}
	var payload struct {
		Limits []struct {
			Detail window `json:"detail"`
		} `json:"limits"`
		Usage window `json:"usage"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode kimi usages payload: %w", err)
	}
	for _, l := range payload.Limits {
		if l.Detail.Limit.set && l.Detail.Remaining.set && l.Detail.Limit.v > 0 {
			return Reading{
				Unit:      UnitRequests,
				Remaining: l.Detail.Remaining.v,
				Limit:     l.Detail.Limit.v,
				ResetAt:   resetFromString(l.Detail.ResetTime),
			}.withFraction(), nil
		}
	}
	if payload.Usage.Limit.set && payload.Usage.Remaining.set && payload.Usage.Limit.v > 0 {
		return Reading{
			Unit:      UnitRequests,
			Remaining: payload.Usage.Remaining.v,
			Limit:     payload.Usage.Limit.v,
			ResetAt:   resetFromString(payload.Usage.ResetTime),
		}.withFraction(), nil
	}
	return Reading{}, fmt.Errorf("kimi usages payload carries no limit/remaining window")
}

// parseSyntheticQuotas decodes Synthetic's documented /v2/quotas
// payload. The weeklyTokenLimit.percentRemaining figure is preferred
// (a 0..100 remaining share); the subscription request counter is the
// fallback (remaining = limit - requests).
func parseSyntheticQuotas(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Subscription *struct {
			Limit    decimal `json:"limit"`
			Requests decimal `json:"requests"`
			RenewsAt string  `json:"renewsAt"`
		} `json:"subscription"`
		WeeklyTokenLimit *struct {
			PercentRemaining decimal `json:"percentRemaining"`
			NextRegenAt      string  `json:"nextRegenAt"`
		} `json:"weeklyTokenLimit"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode synthetic quotas payload: %w", err)
	}
	if payload.WeeklyTokenLimit != nil && payload.WeeklyTokenLimit.PercentRemaining.set {
		return percentReading(payload.WeeklyTokenLimit.PercentRemaining.v, resetFromString(payload.WeeklyTokenLimit.NextRegenAt)), nil
	}
	if payload.Subscription != nil && payload.Subscription.Limit.set {
		remaining := payload.Subscription.Limit.v - payload.Subscription.Requests.v
		if remaining < 0 {
			remaining = 0
		}
		return Reading{
			Unit:      UnitRequests,
			Remaining: remaining,
			Limit:     payload.Subscription.Limit.v,
			ResetAt:   resetFromString(payload.Subscription.RenewsAt),
		}.withFraction(), nil
	}
	return Reading{}, fmt.Errorf("synthetic quotas payload carries no subscription or weeklyTokenLimit")
}

// parsePollinationsBalance decodes Pollinations' documented account
// balance payload, whose balance is the spendable amount in USD.
func parsePollinationsBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Balance        decimal `json:"balance"`
		AccountBalance struct {
			Total decimal `json:"total"`
		} `json:"accountBalance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode pollinations balance payload: %w", err)
	}
	switch {
	case payload.Balance.set:
		return balanceReading(payload.Balance.v, UnitUSD), nil
	case payload.AccountBalance.Total.set:
		return balanceReading(payload.AccountBalance.Total.v, UnitUSD), nil
	default:
		return Reading{}, fmt.Errorf("pollinations balance payload carries no balance")
	}
}

// parseLyceumCredits decodes Lyceum's documented billing credits
// payload: available_credits (with remaining_credits as the fallback).
func parseLyceumCredits(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		AvailableCredits decimal `json:"available_credits"`
		RemainingCredits decimal `json:"remaining_credits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode lyceum credits payload: %w", err)
	}
	switch {
	case payload.AvailableCredits.set:
		return balanceReading(payload.AvailableCredits.v, UnitUSD), nil
	case payload.RemainingCredits.set:
		return balanceReading(payload.RemainingCredits.v, UnitUSD), nil
	default:
		return Reading{}, fmt.Errorf("lyceum credits payload carries no available_credits")
	}
}

// parseOllamaCloudBalance decodes Ollama Cloud's documented balance
// payload: included.balance_usd against included.allowance_usd, plus
// the purchased balance. Legacy plans publish session/weekly
// remaining percentages instead.
func parseOllamaCloudBalance(body []byte, now time.Time) (Reading, error) {
	type window struct {
		RemainingPercent decimal `json:"remaining_percent"`
		ResetsAt         string  `json:"resets_at"`
	}
	var payload struct {
		Included struct {
			BalanceUSD   decimal `json:"balance_usd"`
			AllowanceUSD decimal `json:"allowance_usd"`
			Period       struct {
				Until string `json:"until"`
			} `json:"period"`
			Session *window `json:"session"`
			Weekly  *window `json:"weekly"`
		} `json:"included"`
		Purchased struct {
			BalanceUSD decimal `json:"balance_usd"`
		} `json:"purchased"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode ollama cloud balance payload: %w", err)
	}
	if payload.Included.Session != nil && payload.Included.Session.RemainingPercent.set {
		return percentReading(payload.Included.Session.RemainingPercent.v, resetFromString(payload.Included.Session.ResetsAt)), nil
	}
	if payload.Included.Weekly != nil && payload.Included.Weekly.RemainingPercent.set {
		return percentReading(payload.Included.Weekly.RemainingPercent.v, resetFromString(payload.Included.Weekly.ResetsAt)), nil
	}
	if !payload.Included.BalanceUSD.set {
		return Reading{}, fmt.Errorf("ollama cloud balance payload carries no included.balance_usd")
	}
	remaining := payload.Included.BalanceUSD.v + payload.Purchased.BalanceUSD.v
	limit := payload.Included.AllowanceUSD.v
	return Reading{
		Unit:      UnitUSD,
		Remaining: remaining,
		Limit:     limit,
		ResetAt:   resetFromString(payload.Included.Period.Until),
	}.withFraction(), nil
}

// parseKiloBalance decodes the Kilo profile balance payload.
func parseKiloBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Balance decimal `json:"balance"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode kilo balance payload: %w", err)
	}
	if !payload.Balance.set {
		return Reading{}, fmt.Errorf("kilo balance payload carries no balance")
	}
	return balanceReading(payload.Balance.v, UnitUSD), nil
}

// parseOpenCodeGoUsage decodes OpenCode's documented usage payload:
// usage.rolling / weekly / monthly, each a percent USED (0..100) with
// an ISO reset instant. The rolling (5-hour) window is read first.
func parseOpenCodeGoUsage(body []byte, now time.Time) (Reading, error) {
	type meter struct {
		Status   string  `json:"status"`
		Percent  decimal `json:"percent"`
		ResetsAt string  `json:"resetsAt"`
	}
	var payload struct {
		Usage struct {
			Rolling meter `json:"rolling"`
			Weekly  meter `json:"weekly"`
			Monthly meter `json:"monthly"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode opencode usage payload: %w", err)
	}
	switch {
	case payload.Usage.Rolling.Percent.set:
		return percentReading(100-payload.Usage.Rolling.Percent.v, resetFromString(payload.Usage.Rolling.ResetsAt)), nil
	case payload.Usage.Weekly.Percent.set:
		return percentReading(100-payload.Usage.Weekly.Percent.v, resetFromString(payload.Usage.Weekly.ResetsAt)), nil
	case payload.Usage.Monthly.Percent.set:
		return percentReading(100-payload.Usage.Monthly.Percent.v, resetFromString(payload.Usage.Monthly.ResetsAt)), nil
	default:
		return Reading{}, fmt.Errorf("opencode usage payload carries no percent window")
	}
}

// parseRequestyOrgBalance decodes Requesty's documented management
// org payload (name + current USD balance). The console nests the
// balance under data/org in some versions, so all documented shapes
// are accepted; anything else fails closed.
func parseRequestyOrgBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Balance decimal `json:"balance"`
		Data    struct {
			Balance decimal `json:"balance"`
		} `json:"data"`
		Organization struct {
			Balance decimal `json:"balance"`
		} `json:"organization"`
		Org struct {
			Balance decimal `json:"balance"`
		} `json:"org"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode requesty org payload: %w", err)
	}
	switch {
	case payload.Balance.set:
		return balanceReading(payload.Balance.v, UnitUSD), nil
	case payload.Data.Balance.set:
		return balanceReading(payload.Data.Balance.v, UnitUSD), nil
	case payload.Organization.Balance.set:
		return balanceReading(payload.Organization.Balance.v, UnitUSD), nil
	case payload.Org.Balance.set:
		return balanceReading(payload.Org.Balance.v, UnitUSD), nil
	default:
		return Reading{}, fmt.Errorf("requesty org payload carries no balance")
	}
}

// parseCohereBalance decodes Cohere's account balance payload.
func parseCohereBalance(body []byte, now time.Time) (Reading, error) {
	var payload struct {
		Balance decimal `json:"balance"`
		Data    struct {
			Balance decimal `json:"balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Reading{}, fmt.Errorf("decode cohere balance payload: %w", err)
	}
	switch {
	case payload.Balance.set:
		return balanceReading(payload.Balance.v, UnitUSD), nil
	case payload.Data.Balance.set:
		return balanceReading(payload.Data.Balance.v, UnitUSD), nil
	default:
		return Reading{}, fmt.Errorf("cohere balance payload carries no balance")
	}
}

// parseGLMBalance is glm's dedicated parser. The GLM catalog entry is
// the same Zhipu BigModel account as bigmodel, so it reads the same
// documented console payload — but it is a named parser of its own, so
// every spec owns one parser.
func parseGLMBalance(body []byte, now time.Time) (Reading, error) {
	return parseBigModelBalance(body, now)
}

// parseMiniMaxCNRemains is minimax-cn's dedicated parser: the China
// Token Plan route publishes the same model_remains shape as the
// international one.
func parseMiniMaxCNRemains(body []byte, now time.Time) (Reading, error) {
	return parseMiniMaxRemains(body, now)
}

// parseKimiCodingUsages is kimi-coding's dedicated parser: the coding
// plan credential reads the same documented usages payload.
func parseKimiCodingUsages(body []byte, now time.Time) (Reading, error) {
	return parseKimiUsages(body, now)
}

// parseKimiCodePlanGlobalUsages is kimi-code-plan-global's dedicated
// parser: the global coding-plan credential reads the same payload.
func parseKimiCodePlanGlobalUsages(body []byte, now time.Time) (Reading, error) {
	return parseKimiUsages(body, now)
}

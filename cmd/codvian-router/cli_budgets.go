package main

// `codvian-router budgets` — per-key budget management via the SAME
// enforcement path the HTTP API uses (the ledger budget rows the
// request gate reads), never a parallel rule:
//
//	budgets show <key-id>          GET  /api/usage/budget?apiKeyId=  calendar + 5h cap + spend vs budget
//	budgets set-calendar <key-id>  POST /api/usage/budget            daily/weekly/monthly limits + reset
//	budgets set-rolling <key-id>   POST /dashboard/key-budgets       the rolling 5-hour USD cap
//
// GET/POST /api/usage/budget and POST /dashboard/key-budgets are the
// exact routes the dashboard and the operator API use; they write the
// ledger rows CheckKeyBudget enforces on the live request path, so a
// limit set here caps real traffic. All three require a gateway key
// with the admin scope.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
)

func runBudgets(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: budgets requires an action: show, set-calendar, set-rolling")
		return 2
	}
	switch args[0] {
	case "show":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: budgets show <key-id>")
			return 2
		}
		return runBudgetsShow(opts, args[1])
	case "set-calendar":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: budgets set-calendar <key-id> [--limit USD] [--daily USD] [--weekly USD] [--monthly USD] [--warning F] [--reset-interval daily|weekly|monthly] [--reset-time HH:MM]")
			return 2
		}
		return runBudgetsSetCalendar(opts, args[1])
	case "set-rolling":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: budgets set-rolling <key-id> --limit USD [--unpriced-policy fail_closed|count_as_zero]")
			return 2
		}
		return runBudgetsSetRolling(opts, args[1])
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown budgets action %q (want show, set-calendar, set-rolling)\n", args[0])
		return 2
	}
}

// runBudgetsShow prints GET /api/usage/budget for one key: calendar
// limits, the rolling 5h cap, warning threshold, reset cadence, spend
// vs the active limit and the allow/warn/deny check.
func runBudgetsShow(opts options, keyID string) int {
	cli, rc := gatewayClientOrExit("budgets show", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("budgets show", cli.key); rc != 0 {
		return rc
	}
	path := "/api/usage/budget?apiKeyId=" + url.QueryEscape(keyID)
	status, body, err := cli.do(http.MethodGet, path, nil)
	if err != nil {
		return gatewayUnreachable("budgets show", cli.base, err)
	}
	return reportGatewayAnswer("budgets show", status, body)
}

// runBudgetsSetCalendar sets one key's calendar budget via POST
// /api/usage/budget. Only the flags the operator supplied are sent; an
// absent flag keeps the stored value. --limit is the rolling 5h cap
// the route also accepts (and requires when the key has no budget row
// yet). The ledger row is written first, then the config file.
func runBudgetsSetCalendar(opts options, keyID string) int {
	cli, rc := gatewayClientOrExit("budgets set-calendar", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("budgets set-calendar", cli.key); rc != 0 {
		return rc
	}
	body := map[string]any{"apiKeyId": keyID}
	if opts.budgetLimitSet {
		body["limitUsd"] = opts.budgetLimit
	}
	if opts.budgetDaily > 0 {
		body["dailyLimitUsd"] = opts.budgetDaily
	}
	if opts.budgetWeekly > 0 {
		body["weeklyLimitUsd"] = opts.budgetWeekly
	}
	if opts.budgetMonthly > 0 {
		body["monthlyLimitUsd"] = opts.budgetMonthly
	}
	if opts.budgetWarningSet {
		body["warningThreshold"] = opts.budgetWarning
	}
	if opts.budgetResetInterval != "" {
		body["resetInterval"] = opts.budgetResetInterval
	}
	if opts.budgetResetTime != "" {
		body["resetTime"] = opts.budgetResetTime
	}
	payload, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: budgets set-calendar: %v\n", err)
		return 1
	}
	status, respBody, err := cli.do(http.MethodPost, "/api/usage/budget", payload)
	if err != nil {
		return gatewayUnreachable("budgets set-calendar", cli.base, err)
	}
	return reportGatewayAnswer("budgets set-calendar", status, respBody)
}

// runBudgetsSetRolling sets one key's rolling 5-hour USD cap via POST
// /dashboard/key-budgets. --limit is required (0 means $0 — any spend
// is over the cap); --unpriced-policy defaults to the gateway's
// fail_closed when omitted.
func runBudgetsSetRolling(opts options, keyID string) int {
	cli, rc := gatewayClientOrExit("budgets set-rolling", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("budgets set-rolling", cli.key); rc != 0 {
		return rc
	}
	if !opts.budgetLimitSet {
		fmt.Fprintln(os.Stderr, "codvian-router: budgets set-rolling: --limit USD is required")
		return 2
	}
	body := map[string]any{"key_id": keyID, "limit_usd": opts.budgetLimit}
	if opts.budgetUnpricedPolicy != "" {
		body["unpriced_policy"] = opts.budgetUnpricedPolicy
	}
	payload, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: budgets set-rolling: %v\n", err)
		return 1
	}
	status, respBody, err := cli.do(http.MethodPost, "/dashboard/key-budgets", payload)
	if err != nil {
		return gatewayUnreachable("budgets set-rolling", cli.base, err)
	}
	return reportGatewayAnswer("budgets set-rolling", status, respBody)
}

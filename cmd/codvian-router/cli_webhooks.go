package main

// `codvian-router webhooks` — manage outbound webhook subscriptions
// through the running gateway's HTTP API (the M8.19 routes; the
// authoritative path list is the guard-tier table in
// internal/server/guard.go). The CLI never re-implements a webhook
// rule: URL/SSRF validation, the fixed event list and persistence all
// live in the gateway handlers.
//
//	webhooks list                       GET    /api/webhooks
//	webhooks add <url> <events> [secret] [kind]
//	                                     POST   /api/webhooks        (admin key)
//	webhooks remove <id>                DELETE /api/webhooks/{id}   (admin key)
//
// <events> is a comma-separated list of the fixed event names
// (quota.exceeded, budget.warning, ...). <secret>, when given, is the
// HMAC signing secret; the gateway never returns it. <kind> selects a
// chat-kind endpoint when the gateway supports one.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
)

func runWebhooks(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: webhooks requires an action: list, add, remove")
		return 2
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: webhooks list")
			return 2
		}
		return runWebhooksList(opts)
	case "add":
		if len(args) < 3 || len(args) > 5 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: webhooks add <url> <events> [secret] [kind]")
			return 2
		}
		secret, kind := "", ""
		if len(args) >= 4 {
			secret = args[3]
		}
		if len(args) == 5 {
			kind = args[4]
		}
		return runWebhooksAdd(opts, args[1], args[2], secret, kind)
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: webhooks remove <id>")
			return 2
		}
		return runWebhooksRemove(opts, args[1])
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown webhooks action %q (want list, add, remove)\n", args[0])
		return 2
	}
}

// runWebhooksList lists the registrations from GET /api/webhooks. The
// route is management-tier (not auth-exempt), so a key is sent when the
// caller supplied one.
func runWebhooksList(opts options) int {
	cli, rc := gatewayClientOrExit("webhooks list", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/api/webhooks", nil)
	if err != nil {
		return gatewayUnreachable("webhooks list", cli.base, err)
	}
	return reportGatewayAnswer("webhooks list", status, body)
}

// runWebhooksAdd registers a subscription via POST /api/webhooks. The
// events argument is a comma-separated list; the gateway rejects an
// empty list, an unknown event and a disallowed URL target, naming the
// cause.
func runWebhooksAdd(opts options, rawURL, eventsCSV, secret, kind string) int {
	cli, rc := gatewayClientOrExit("webhooks add", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("webhooks add", cli.key); rc != 0 {
		return rc
	}
	events := splitCSV(eventsCSV)
	if len(events) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: webhooks add: at least one event is required (e.g. quota.exceeded,budget.warning)")
		return 2
	}
	body := map[string]any{"url": rawURL, "events": events}
	if secret != "" {
		body["secret"] = secret
	}
	if kind != "" {
		body["kind"] = kind
	}
	payload, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: webhooks add: %v\n", err)
		return 1
	}
	status, resp, err := cli.do(http.MethodPost, "/api/webhooks", payload)
	if err != nil {
		return gatewayUnreachable("webhooks add", cli.base, err)
	}
	return reportGatewayAnswer("webhooks add", status, resp)
}

// runWebhooksRemove deletes a registration via DELETE
// /api/webhooks/{id}.
func runWebhooksRemove(opts options, id string) int {
	cli, rc := gatewayClientOrExit("webhooks remove", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("webhooks remove", cli.key); rc != 0 {
		return rc
	}
	status, body, err := cli.do(http.MethodDelete, "/api/webhooks/"+urlPathEscape(id), nil)
	if err != nil {
		return gatewayUnreachable("webhooks remove", cli.base, err)
	}
	return reportGatewayAnswer("webhooks remove", status, body)
}

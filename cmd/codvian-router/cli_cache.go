package main

// `codvian-router cache` — cache stats and flush via the exact
// endpoints the dashboard uses:
//
//	cache stats   GET    /api/cache/stats  per-layer entries/bytes/hits/misses/savings
//	cache flush   DELETE /api/cache        flush every cache layer, report evicted counts
//
// DELETE /api/cache requires a gateway key with the admin scope; the
// stats read is auth-exempt (a key is sent only when provided).

import (
	"fmt"
	"net/http"
	"os"
)

func runCache(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: cache requires an action: stats, flush")
		return 2
	}
	switch args[0] {
	case "stats":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: cache stats")
			return 2
		}
		return runCacheStats(opts)
	case "flush":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: cache flush")
			return 2
		}
		return runCacheFlush(opts)
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown cache action %q (want stats, flush)\n", args[0])
		return 2
	}
}

// runCacheStats prints GET /api/cache/stats: the live per-layer cache
// analytics (entries, bytes, hits, misses, ratio, savings) the
// dashboard Cache view reads.
func runCacheStats(opts options) int {
	cli, rc := gatewayClientOrExit("cache stats", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/api/cache/stats", nil)
	if err != nil {
		return gatewayUnreachable("cache stats", cli.base, err)
	}
	return reportGatewayAnswer("cache stats", status, body)
}

// runCacheFlush flushes every cache layer via DELETE /api/cache — the
// same destructive route the dashboard uses — and prints the real
// per-layer evicted counts.
func runCacheFlush(opts options) int {
	cli, rc := gatewayClientOrExit("cache flush", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("cache flush", cli.key); rc != 0 {
		return rc
	}
	status, body, err := cli.do(http.MethodDelete, "/api/cache", nil)
	if err != nil {
		return gatewayUnreachable("cache flush", cli.base, err)
	}
	return reportGatewayAnswer("cache flush", status, body)
}

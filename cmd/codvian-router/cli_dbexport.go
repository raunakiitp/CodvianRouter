package main

// `codvian-router db export [--out PATH]` — the inverse of
// `db import`: it asks the running gateway for a DB export via POST
// /admin/db/export (gateway-key auth + the typed phrase EXPORT; the
// export itself is read-only — usage history is never reset) and
// writes the returned JSON file to --out (or a timestamped default in
// the working directory).
//
// Export and backup are the SAME thing here: the gateway's export
// carries the redacted config plus the ledger usage history, which is
// exactly what `db import` consumes, so there is no separate "backup"
// verb to invent. The export file contains no provider keys, no
// gateway-key hashes and no base URLs.

import (
	"fmt"
	"os"
	"time"
)

func runDBExport(opts options, file string) int {
	cli, rc := gatewayClientOrExit("db export", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("db export", cli.key); rc != 0 {
		return rc
	}
	// The route reuses the danger-confirm check: the body must carry
	// the phrase EXPORT. Export is read-only, so the CLI supplies it
	// (it is a fixed, non-secret phrase).
	status, body, err := cli.do("POST", "/admin/db/export", []byte(`{"confirm":"EXPORT"}`))
	if err != nil {
		return gatewayUnreachable("db export", cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: db export: the gateway answered HTTP %d\n", status)
		return 1
	}
	out := file
	if out == "" {
		out = fmt.Sprintf("codvian-router-db-export-%s.json", time.Now().UTC().Format("20060102-150405"))
	}
	if err := os.WriteFile(out, []byte(body+"\n"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: db export: cannot write %s: %v\n", out, err)
		return 1
	}
	fmt.Printf("db export written to %s (0600) — read-only, usage history was not reset.\n", out)
	return 0
}

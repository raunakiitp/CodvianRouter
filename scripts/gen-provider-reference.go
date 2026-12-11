//go:build ignore

// Command gen-provider-reference regenerates docs/PROVIDERS.md from the
// live catalog registry (internal/catalog), via internal/providerref:
// one row per live provider with its ID, category, default-surface auth
// kind, first recorded base URL (or an em-dash when the catalog records
// none), static-models status, and the verification label. The writer
// fails if the written row count does not match the live catalog count,
// so a half-generated reference can never be committed.
//
// Usage:
//
//	go run scripts/gen-provider-reference.go [output-path]
//
// The output path defaults to docs/PROVIDERS.md. The file carries a
// `//go:build ignore` tag so it is a runnable helper, not a package the
// module builds or vets with `./...`.
package main

import (
	"fmt"
	"os"

	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/providerref"
)

func main() {
	out := providerref.DefaultPath
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	all := catalog.All()
	rows, err := providerref.Write(out, all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen-provider-reference:", err)
		os.Exit(1)
	}
	fmt.Printf("gen-provider-reference: wrote %d provider rows to %s (live catalog count %d)\n", rows, out, len(all))
}

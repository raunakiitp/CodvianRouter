//go:build ignore

// Command gen-growth-table rewrites the growth table in README.md with
// counts re-measured from the live Codvian Router tree.
//
// Usage:
//
//	go run scripts/gen-growth-table.go [release-label]
//
// The label defaults to "main". The row carrying that label is
// refreshed in place — its counts re-measured and re-dated — while a
// new label is appended as a fresh row after the last one. Numbers are
// never copied from docs or from an earlier row, and historical rows
// are never rewritten with guessed figures: a release row is added at
// release time with that release's measured counts.
//
// The file carries a `//go:build ignore` tag so it is a runnable
// helper, not a package the module builds or vets with `./...`.
package main

import (
	"fmt"
	"os"

	"github.com/raunakiitp/codvian-router/internal/growth"
)

func main() {
	label := "main"
	if len(os.Args) > 1 {
		label = os.Args[1]
	}
	if err := growth.UpdateReadme(label); err != nil {
		fmt.Fprintln(os.Stderr, "gen-growth-table:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stdout, "gen-growth-table: wrote growth row %q to %s\n", label, growth.ReadmePath())
}

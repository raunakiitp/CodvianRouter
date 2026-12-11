//go:build ignore

// Generator for docs/openapi.yaml — the complete OpenAPI 3.x YAML
// document for the Codvian Router HTTP surface.
//
// The document is GENERATED from the live guard route table
// (internal/server RouteTable() — guard.go), the same single source of
// truth the route guard enforces. No path is hand-written here: add a
// route to the table, run this command, commit the result.
//
// Documented command (repository root):
//
//	go run scripts/gen-openapi-yaml.go
//
// The output is deterministic (sorted paths, methods, parameters and
// responses), so regeneration is byte-identical on any machine.
// TestOpenAPIYAMLInSync (internal/server/openapi_test.go) fails when
// the committed docs/openapi.yaml drifts from a live regeneration.
package main

import (
	"fmt"
	"os"

	server "github.com/raunakiitp/codvian-router/internal/server"
)

func main() {
	const out = "docs/openapi.yaml"
	if err := server.WriteOpenAPIYAML(out); err != nil {
		fmt.Fprintln(os.Stderr, "gen-openapi-yaml:", err)
		os.Exit(1)
	}
	fmt.Println("wrote", out)
}

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	yaml "go.yaml.in/yaml/v3"
)

// TestOpenAPIConsistency is the OpenAPI consistency check
// (the sector-typical x-loopback-only / x-always-protected scripts,
// research-log entry 143): the spec generated live from the
// guard route table must agree with the table exactly — every
// registered route present, no extra operations, and every
// extension matching the route's tier and spawn flag.
func TestOpenAPIConsistency(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithVersion("9.9.9-test"))
	rec := doReq(t, srv, "GET", "/openapi.json", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json: status %d, want 200", rec.Code)
	}
	var spec struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"info"`
		Paths map[string]map[string]struct {
			Summary         string `json:"summary"`
			LoopbackOnly    *bool  `json:"x-loopback-only"`
			AlwaysProtected *bool  `json:"x-always-protected"`
			SpawnCapable    *bool  `json:"x-spawn-capable"`
			Parameters      []struct {
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			} `json:"parameters"`
			Responses map[string]json.RawMessage `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("openapi.json is not JSON: %v", err)
	}
	if spec.OpenAPI != "3.0.3" {
		t.Errorf("openapi = %q, want 3.0.3", spec.OpenAPI)
	}
	if spec.Info.Version != "9.9.9-test" {
		t.Errorf("info.version = %q, want the wired version", spec.Info.Version)
	}
	// The JSON document must be the same generated document the repo
	// commits at docs/openapi.yaml (one generator, two serialisations):
	// the live /openapi.json paths must match the committed YAML paths
	// exactly. The old hand-built JSON spec omitted path parameters,
	// responses and wildcard normalisation, which made the live document
	// invalid OpenAPI (schemathesis: "Path parameter ... is not defined").
	committed, err := os.ReadFile(filepath.Join("..", "..", "docs", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read committed docs/openapi.yaml: %v", err)
	}
	var yamlDoc struct {
		Paths map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(normLF(committed), &yamlDoc); err != nil {
		t.Fatalf("committed docs/openapi.yaml does not parse as YAML: %v", err)
	}
	if len(yamlDoc.Paths) != len(spec.Paths) {
		t.Errorf("live /openapi.json has %d paths, committed YAML has %d — the two serialisations diverged", len(spec.Paths), len(yamlDoc.Paths))
	}
	for yp := range yamlDoc.Paths {
		if _, ok := spec.Paths[yp]; !ok {
			t.Errorf("path %s is in the committed YAML but missing from the live /openapi.json", yp)
		}
	}
	// OpenAPI 3.0 requires every templated path parameter to be declared.
	pathParamRe := regexp.MustCompile(`\{(\w+)\}`)
	table := RouteTable()
	if len(spec.Paths) == 0 {
		t.Fatal("spec has no paths")
	}
	// Every table route: present (under the normalised path), with the
	// right extensions, declared path parameters and responses.
	seenOps := 0
	for _, route := range table {
		key := strings.ReplaceAll(route.Path, "...}", "}")
		methods, ok := spec.Paths[key]
		if !ok {
			t.Errorf("spec is missing path %s", route.Path)
			continue
		}
		op, ok := methods[strings.ToLower(route.Method)]
		if !ok {
			t.Errorf("spec path %s is missing method %s", route.Path, route.Method)
			continue
		}
		seenOps++
		if op.Summary == "" {
			t.Errorf("spec %s %s has no summary", route.Method, route.Path)
		}
		wantLoop := route.Tier == TierLocalOnly
		if (op.LoopbackOnly != nil && *op.LoopbackOnly) != wantLoop {
			t.Errorf("spec %s %s x-loopback-only = %v, want %v", route.Method, route.Path, op.LoopbackOnly, wantLoop)
		}
		wantProt := route.Tier == TierAlwaysProtected
		if (op.AlwaysProtected != nil && *op.AlwaysProtected) != wantProt {
			t.Errorf("spec %s %s x-always-protected = %v, want %v", route.Method, route.Path, op.AlwaysProtected, wantProt)
		}
		if (op.SpawnCapable != nil && *op.SpawnCapable) != route.SpawnCapable {
			t.Errorf("spec %s %s x-spawn-capable = %v, want %v", route.Method, route.Path, op.SpawnCapable, route.SpawnCapable)
		}
		// Every {word} in the path must be a declared, required, in=path
		// parameter — an undeclared one makes the operation invalid
		// OpenAPI and unusable for schema-driven testing.
		want := map[string]bool{}
		for _, m := range pathParamRe.FindAllStringSubmatch(key, -1) {
			want[m[1]] = true
		}
		got := map[string]bool{}
		for _, param := range op.Parameters {
			if param.In == "path" && param.Required {
				got[param.Name] = true
			}
		}
		for name := range want {
			if !got[name] {
				t.Errorf("spec %s %s: path parameter %q is not declared (in=path, required)", route.Method, route.Path, name)
			}
		}
		for name := range got {
			if !want[name] {
				t.Errorf("spec %s %s declares parameter %q that is not in the path template", route.Method, route.Path, name)
			}
		}
		if len(op.Responses) == 0 {
			t.Errorf("spec %s %s declares no responses", route.Method, route.Path)
		}
	}
	// No extra operations in the spec: every spec op must be a
	// table route (a stale spec entry would otherwise survive), with
	// one documented exception — the mirrored bare path of a trailing-
	// wildcard route (openAPIMirrorPaths): ServeMux redirects the bare
	// path onto the wildcard route, which matches the empty remainder,
	// so the same operations genuinely serve there too.
	mirrorOps := map[string]bool{}
	for _, route := range table {
		if !strings.HasSuffix(route.Path, "...}") {
			continue
		}
		wild := strings.ReplaceAll(route.Path, "...}", "}")
		bare := wild[:strings.LastIndex(wild, "/")]
		mirrorOps[strings.ToLower(route.Method)+" "+bare] = true
	}
	for path, methods := range spec.Paths {
		for method := range methods {
			found := false
			for _, route := range table {
				if strings.ReplaceAll(route.Path, "...}", "}") == path && strings.ToLower(route.Method) == method {
					found = true
					break
				}
			}
			if !found && !mirrorOps[method+" "+path] {
				t.Errorf("spec has extra operation %s %s with no table route", method, path)
			}
		}
	}
	if seenOps != len(table) {
		t.Errorf("spec covers %d operations, table has %d routes", seenOps, len(table))
	}
}

// TestOpenAPIIsAuthExempt proves the spec is reachable without a
// key, like the other dashboard feeds — it documents the public
// surface and carries no secrets.
func TestOpenAPIIsAuthExempt(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	rec := doReq(t, srv, "GET", "/openapi.json", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json without key: status %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "test-key") {
		t.Errorf("spec leaks test material: %s", rec.Body.String())
	}
}

// TestOpenAPIYAMLInSync pins the committed docs/openapi.yaml to the
// live guard route table, the same single source of truth the route
// guard enforces:
//
//  1. the document must be byte-identical to a fresh regeneration
//     (WriteOpenAPIYAML — the same call the documented
//     `go run scripts/gen-openapi-yaml.go` command makes);
//  2. it must parse as YAML;
//  3. its path count must equal the live distinct-path count, and
//     every live path must be present.
//
// Line endings are normalised before the byte comparison: git
// checkouts can carry CRLF without any content drift.
func TestOpenAPIYAMLInSync(t *testing.T) {
	// 1) Regenerate from the live table into a temp file.
	regenPath := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := WriteOpenAPIYAML(regenPath); err != nil {
		t.Fatalf("regenerate openapi.yaml: %v", err)
	}
	regen, err := os.ReadFile(regenPath)
	if err != nil {
		t.Fatalf("read regenerated file: %v", err)
	}

	// 2) The committed document must exist and match the regeneration.
	committedPath := filepath.Join("..", "..", "docs", "openapi.yaml")
	committed, err := os.ReadFile(committedPath)
	if err != nil {
		t.Fatalf("read %s: %v — regenerate it with: go run scripts/gen-openapi-yaml.go", committedPath, err)
	}
	if normLF(regen) == nil {
		t.Fatal("regenerated document is empty")
	}
	if !bytes.Equal(normLF(regen), normLF(committed)) {
		t.Fatalf("docs/openapi.yaml is out of sync with the live guard route table — regenerate with: go run scripts/gen-openapi-yaml.go, then commit the file")
	}

	// 3) The committed document must parse as YAML.
	var doc map[string]any
	if err := yaml.Unmarshal(committed, &doc); err != nil {
		t.Fatalf("docs/openapi.yaml does not parse as YAML: %v", err)
	}
	if doc["openapi"] != "3.0.3" {
		t.Errorf("docs/openapi.yaml openapi = %v, want 3.0.3", doc["openapi"])
	}

	// 4) Its path count must equal the live distinct-path count, and
	// every live path must be present.
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatal("docs/openapi.yaml has no paths mapping")
	}
	live := map[string]bool{}
	for _, route := range RouteTable() {
		live[route.Path] = true
	}
	if len(paths) != len(live) {
		t.Fatalf("docs/openapi.yaml has %d paths, the live guard route table has %d distinct paths", len(paths), len(live))
	}
	for path := range live {
		// Normalize {name...} to {name} to match the emitted OpenAPI document.
		emitPath := strings.ReplaceAll(path, "...}", "}")
		if _, ok := paths[emitPath]; !ok {
			t.Errorf("docs/openapi.yaml is missing live path %s (normalized: %s)", path, emitPath)
		}
	}
}

// normLF normalises CRLF line endings to LF so the committed file and
// a fresh regeneration compare equal regardless of checkout settings.
func normLF(b []byte) []byte {
	return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
}

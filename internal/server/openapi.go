// OpenAPI spec for Codvian Router (GET /openapi.json + docs/openapi.yaml).
//
// Both documents are GENERATED from guardRouteTable — the same single
// source of truth the route guard enforces — so they cannot drift
// from the routes the server actually serves. Every operation
// carries the guard tier as a vendor extension, exactly as
// the sector-typical OpenAPI consistency check does (research-log entry
// 143): x-loopback-only for Tier 1 (LOCAL_ONLY) and
// x-always-protected for Tier 2 (ALWAYS_PROTECTED); Tier 3
// operations carry neither. TestOpenAPIConsistency is the
// consistency script: it fails if any registered route is missing
// from the spec, any spec operation is missing from the table, or
// any extension disagrees with the tier.
//
// The JSON endpoint stays intentionally minimal — paths, methods, a
// one-line summary per operation, and the tier extensions. The fuller
// generated document, docs/openapi.yaml, is emitted by WriteOpenAPIYAML
// from the same table: one operation per route, path parameters taken
// from the route templates, and request/response shapes derived
// mechanically from the method and tier (generic JSON bodies, the
// shared error envelope, and the auth refusals the guard actually
// answers with). Regenerate it with one documented command:
//
//	go run scripts/gen-openapi-yaml.go
//
// TestOpenAPIYAMLInSync (openapi_test.go) fails when the committed
// docs/openapi.yaml drifts from a live regeneration, when the YAML
// stops parsing, or when its path count stops matching the live
// distinct-path count.
package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// openAPIInfo is the spec's info block.
type openAPIInfo struct {
	Title   string `json:"title"`
	Version string `json:"version"`
}

// openAPIOperation is one method on one path.
type openAPIOperation struct {
	Summary         string `json:"summary"`
	LoopbackOnly    *bool  `json:"x-loopback-only,omitempty"`
	AlwaysProtected *bool  `json:"x-always-protected,omitempty"`
	SpawnCapable    *bool  `json:"x-spawn-capable,omitempty"`
}

// openAPISpec is the whole document.
type openAPISpec struct {
	OpenAPI string                                 `json:"openapi"`
	Info    openAPIInfo                            `json:"info"`
	Servers []openAPIServer                        `json:"servers,omitempty"`
	Paths   map[string]map[string]openAPIOperation `json:"paths"`
}

type openAPIServer struct {
	URL string `json:"url"`
}

func boolPtr(b bool) *bool { return &b }

// handleOpenAPI serves GET /openapi.json: the machine-readable
// spec generated live from the guard route table. It is Tier 3
// with AuthExempt (like the other dashboard feeds): the spec
// describes the public surface and carries no secrets — route
// paths, tiers, and one-line descriptions only.
func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	version := s.version
	if version == "" {
		version = "0.1.0"
	}
	spec := openAPISpec{
		OpenAPI: "3.0.3",
		Info: openAPIInfo{
			Title:   "Codvian Router API",
			Version: version,
		},
		Paths: map[string]map[string]openAPIOperation{},
	}
	if addr := s.listenAddr; addr != "" {
		host := addr
		if strings.HasPrefix(host, ":") {
			host = "127.0.0.1" + host
		}
		spec.Servers = []openAPIServer{{URL: "http://" + host}}
	}
	for _, route := range RouteTable() {
		methods, ok := spec.Paths[route.Path]
		if !ok {
			methods = map[string]openAPIOperation{}
			spec.Paths[route.Path] = methods
		}
		op := openAPIOperation{Summary: route.Description}
		switch route.Tier {
		case TierLocalOnly:
			op.LoopbackOnly = boolPtr(true)
		case TierAlwaysProtected:
			op.AlwaysProtected = boolPtr(true)
		}
		if route.SpawnCapable {
			op.SpawnCapable = boolPtr(true)
		}
		methods[strings.ToLower(route.Method)] = op
	}
	writeJSON(w, http.StatusOK, spec)
}

// --- Generated YAML document (docs/openapi.yaml) ---

const (
	// openAPIDocVersion is the info.version of the generated YAML
	// document: the same fallback the /openapi.json endpoint uses when
	// no build version is wired. The committed document must stay
	// build-independent so regeneration is byte-identical everywhere.
	openAPIDocVersion = "0.1.0"

	// openAPIDocServer is the local-first default address the router
	// serves on (cmd/codvian-router: a bare HOST uses the standard
	// port 20128); --listen overrides it at runtime.
	openAPIDocServer = "http://127.0.0.1:20128"
)

// openAPITag is one tier tag in the generated document's tags section.
type openAPITag struct {
	name        string
	description string
}

// openAPITierTags lists the guard tiers as document tags. The
// descriptions restate the tier contract from guard.go's own table
// comment; nothing here can disagree with the table it tags.
func openAPITierTags() []openAPITag {
	return []openAPITag{
		{name: string(TierAlwaysProtected), description: "Tier 2 — destructive routes; gateway-key auth always required, even if auth were ever relaxed for Tier 3."},
		{name: string(TierLocalOnly), description: "Tier 1 — loopback-only, checked before auth."},
		{name: string(TierManagement), description: "Tier 3 — default: auth required unless explicitly off."},
	}
}

// WriteOpenAPIYAML regenerates the complete OpenAPI 3.x YAML document
// from the live guard route table and writes it to path (docs/openapi.yaml
// in the repository). The document carries one operation per route with
// the tier as a tag, the tier/spawn/auth extensions, path parameters
// taken from the route template, and request/response shapes derived
// mechanically from the method and tier. Nothing is hand-written: add a
// route to guardRouteTable and the next regeneration documents it.
//
// The output is deterministic — paths, methods, parameters and
// responses are sorted — so regenerating on any machine yields the
// same bytes. The documented command (repository root):
//
//	go run scripts/gen-openapi-yaml.go
//
// TestOpenAPIYAMLInSync fails when the committed document drifts from
// a live regeneration.
func WriteOpenAPIYAML(path string) error {
	data, err := openAPIYAMLDocument()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// openAPIPathParam is one {name} placeholder in a route template.
// wildcard marks a Go ServeMux trailing-segment wildcard ({name...}),
// which matches the remaining path segments; the emitted path keeps
// the template verbatim and the parameter describes it.
type openAPIPathParam struct {
	name     string
	wildcard bool
}

// openAPIPathParamRe matches a {name} or {name...} placeholder in a
// route template.
var openAPIPathParamRe = regexp.MustCompile(`\{([A-Za-z0-9_]+)(\.\.\.)?\}`)

// openAPIYAMLDocument builds the whole document. It fails only when a
// route template carries braces the parameter pattern cannot express
// (an OpenAPI path parameter must be a bare {word}); everything else
// is mechanical.
func openAPIYAMLDocument() ([]byte, error) {
	table := RouteTable()

	// Group the table by path; every route keeps its own method entry.
	byPath := map[string]map[string]GuardRoute{}
	for _, route := range table {
		methods, ok := byPath[route.Path]
		if !ok {
			methods = map[string]GuardRoute{}
			byPath[route.Path] = methods
		}
		methods[strings.ToLower(route.Method)] = route
	}
	pathNames := make([]string, 0, len(byPath))
	for path := range byPath {
		pathNames = append(pathNames, path)
	}
	sort.Strings(pathNames)

	// Validate every template's braces before emitting anything.
	paramsFor := make(map[string][]openAPIPathParam, len(pathNames))
	for _, path := range pathNames {
		matches := openAPIPathParamRe.FindAllStringSubmatch(path, -1)
		params := make([]openAPIPathParam, 0, len(matches))
		for _, m := range matches {
			params = append(params, openAPIPathParam{name: m[1], wildcard: m[2] != ""})
		}
		if strings.Count(path, "{") != len(params) || strings.Count(path, "}") != len(params) {
			return nil, fmt.Errorf("route template %q has braces that are not a bare {word} OpenAPI path parameter", path)
		}
		paramsFor[path] = params
	}

	var b strings.Builder
	w := yamlWriter{b: &b}
	w.line(0, "openapi: "+yamlScalar("3.0.3"))
	w.line(0, "info:")
	w.line(1, "title: "+yamlScalar("Codvian Router API"))
	w.line(1, "version: "+yamlScalar(openAPIDocVersion))
	w.line(1, "description: "+yamlScalar("The complete HTTP surface of Codvian Router, generated from the guard route table (internal/server/guard.go) — the same single source of truth the route guard enforces. Regenerate with: go run scripts/gen-openapi-yaml.go"))
	w.line(0, "servers:")
	w.line(1, "- url: "+yamlScalar(openAPIDocServer))
	w.line(2, "description: "+yamlScalar("Local gateway default; override with --listen."))
	w.line(0, "tags:")
	for _, tag := range openAPITierTags() {
		w.line(1, "- name: "+yamlScalar(tag.name))
		w.line(2, "description: "+yamlScalar(tag.description))
	}
	w.line(0, "paths:")
	for _, path := range pathNames {
		// OpenAPI 3.0 doesn't support {name...} trailing wildcards; normalize
		// to {name} in the emitted path. The wildcard semantics are described
		// in the parameter description.
		emitPath := strings.ReplaceAll(path, "...}", "}")
		w.line(1, yamlScalar(emitPath)+":")
		methods := make([]string, 0, len(byPath[path]))
		for method := range byPath[path] {
			methods = append(methods, method)
		}
		sort.Strings(methods)
		for _, method := range methods {
			w.emitOperation(method, byPath[path][method], paramsFor[path])
		}
	}
	w.emitErrorSchema()
	return []byte(b.String()), nil
}

// emitOperation writes one operation: summary, tier tag and extensions,
// path parameters, a generic JSON request body for the methods that
// carry one, and the responses the guard and handlers actually answer
// with (200; 401 where auth is enforced; 403 where a scope, the
// loopback tier or the bootstrap token can refuse an otherwise valid
// caller). All of it is derived from the GuardRoute — no per-route
// prose is invented here.
func (w *yamlWriter) emitOperation(method string, route GuardRoute, params []openAPIPathParam) {
	w.line(2, method+":")
	w.line(3, "summary: "+yamlScalar(route.Description))
	w.line(3, "tags:")
	w.line(4, "- "+yamlScalar(string(route.Tier)))
	switch route.Tier {
	case TierLocalOnly:
		w.line(3, "x-loopback-only: true")
	case TierAlwaysProtected:
		w.line(3, "x-always-protected: true")
	}
	if route.SpawnCapable {
		w.line(3, "x-spawn-capable: true")
	}
	if route.AuthExempt {
		w.line(3, "x-auth-exempt: true")
	}
	if route.Bootstrap {
		w.line(3, "x-bootstrap: true")
	}
	if len(params) > 0 {
		w.line(3, "parameters:")
		for _, param := range params {
			w.line(4, "- name: "+yamlScalar(param.name))
			w.line(5, "in: path")
			w.line(5, "required: true")
			if param.wildcard {
				w.line(5, "description: "+yamlScalar("Trailing-segment wildcard — matches the remaining path segments (registered as {"+param.name+"...})."))
			} else {
				w.line(5, "description: "+yamlScalar("Path parameter from the route template."))
			}
			w.line(5, "schema:")
			w.line(6, "type: string")
		}
	}
	switch method {
	case "post", "put", "patch":
		w.line(3, "requestBody:")
		w.line(4, "required: false")
		w.line(4, "description: "+yamlScalar("JSON request body; the route summary and docs/API_REFERENCE.md carry the shape."))
		w.line(4, "content:")
		w.line(5, "application/json:")
		w.line(6, "schema:")
		w.line(7, "type: object")
	}
	w.line(3, "responses:")
	w.emitJSONResponse("200", "Successful response.", false)
	if !route.AuthExempt {
		w.emitJSONResponse("401", "Missing or invalid gateway key.", true)
	}
	if reason, refused := openAPIRefusalReason(route); refused {
		w.emitJSONResponse("403", reason, true)
	}
	// Standard error responses that any route can return.
	w.emitJSONResponse("400", "Malformed request (invalid JSON, missing required fields, etc.).", true)
	w.emitJSONResponse("422", "Unprocessable entity (validation failed).", true)
	w.emitJSONResponse("429", "Rate limited (upstream or per-key quota exceeded).", true)
	w.emitJSONResponse("500", "Internal server error.", true)
	w.emitJSONResponse("502", "Bad gateway (upstream error).", true)
	w.emitJSONResponse("503", "Service unavailable (server overloaded or starting).", true)
}

// emitJSONResponse writes one response entry. status is always quoted:
// an unquoted 200 would parse as an integer, and OpenAPI requires
// status codes to be strings.
func (w *yamlWriter) emitJSONResponse(status, description string, refError bool) {
	w.line(4, `"`+status+`":`)
	w.line(5, "description: "+yamlScalar(description))
	w.line(5, "content:")
	w.line(6, "application/json:")
	w.line(7, "schema:")
	if refError {
		w.line(8, "$ref: "+yamlScalar("#/components/schemas/Error"))
		return
	}
	w.line(8, "type: object")
}

// openAPIRefusalReason returns the 403 description for a route that can
// refuse an authenticated, otherwise-valid caller: a scope requirement
// (403 from register()'s scope wrap), the loopback tier (403 from the
// guard's LOCAL_ONLY check), or the bootstrap token (403 from the
// bootstrap check). Priority order keeps one 403 entry per operation.
func openAPIRefusalReason(route GuardRoute) (string, bool) {
	switch {
	case len(route.Scopes) > 0:
		return "Gateway key authenticated but lacks a required scope (" + strings.Join(route.Scopes, ", ") + ").", true
	case route.Tier == TierLocalOnly:
		return "Request did not originate from loopback: LOCAL_ONLY routes are reachable only from the local machine.", true
	case route.Bootstrap:
		return "Single-use bootstrap token required (fresh-install setup or provider-login callback).", true
	}
	return "", false
}

// emitErrorSchema writes components.schemas.Error — the gateway error
// envelope the writeError/writeServerError/writeUpstreamError helpers
// emit on every refusal and failure.
func (w *yamlWriter) emitErrorSchema() {
	w.line(0, "components:")
	w.line(1, "schemas:")
	w.line(2, "Error:")
	w.line(3, "type: object")
	w.line(3, "description: "+yamlScalar("The error envelope every refusal and failure uses."))
	w.line(3, "properties:")
	w.line(4, "error:")
	w.line(5, "type: object")
	w.line(5, "properties:")
	w.line(6, "message:")
	w.line(7, "type: string")
	w.line(6, "type:")
	w.line(7, "type: string")
	w.line(6, "code:")
	w.line(7, "type: integer")
	w.line(7, "description: "+yamlScalar("JSON-RPC-style code, present only where the contract defines one."))
	w.line(6, "reason:")
	w.line(7, "type: string")
	w.line(7, "description: "+yamlScalar("Machine-readable refusal reason (e.g., pii, secret, injection). Present only on policy refusals."))
	w.line(6, "deployment:")
	w.line(7, "type: string")
	w.line(7, "description: "+yamlScalar("Provider deployment name. Present only on stream error alerts."))
}

// yamlWriter writes indented YAML lines (two-space steps).
type yamlWriter struct {
	b *strings.Builder
}

func (w *yamlWriter) line(indent int, text string) {
	for i := 0; i < indent; i++ {
		w.b.WriteString("  ")
	}
	w.b.WriteString(text)
	w.b.WriteByte('\n')
}

// yamlScalar renders s as a YAML scalar. Plain scalars are emitted
// bare; anything that could parse as another YAML construct is emitted
// as a JSON-style double-quoted string (a JSON string is a valid YAML
// double-quoted scalar), so the emitter never needs YAML-specific
// escaping and the output stays deterministic.
func yamlScalar(s string) string {
	if yamlSafePlain(s) {
		return s
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		// json.Marshal of a string value cannot fail; stay defensive.
		return `""`
	}
	return string(encoded)
}

// yamlSafePlain reports whether s can be emitted unquoted as a YAML
// plain scalar in block context.
func yamlSafePlain(s string) bool {
	if s == "" {
		return false
	}
	switch s[0] {
	case '-', '?', ':', ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`', ' ', '\t':
		return false
	}
	if last := s[len(s)-1]; last == ' ' || last == '\t' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return false
		}
		if c == ':' && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t') {
			return false
		}
		if c == ' ' && i+1 < len(s) && s[i+1] == '#' {
			return false
		}
	}
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no", "on", "off", "null", "~", "nan", "inf", "-inf", "+inf":
		return false
	}
	// Numbers (and anything strconv would parse as one) must be quoted
	// or a version like "0.1.0" could change type across YAML tools.
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return false
	}
	if _, err := strconv.ParseInt(s, 0, 64); err == nil {
		return false
	}
	return true
}

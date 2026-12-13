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
// The JSON endpoint serves the same generated document the repo commits
// at docs/openapi.yaml — one generator, two serialisations, never
// divergent. Regenerate the committed YAML with one documented command:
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

	yaml "go.yaml.in/yaml/v3"
)

// handleOpenAPI serves GET /openapi.json: the machine-readable
// spec generated live from the guard route table. It is Tier 3
// with AuthExempt (like the other dashboard feeds): the spec
// describes the public surface and carries no secrets — route
// paths, tiers, and one-line descriptions only.
//
// The JSON document is converted from the SAME generated document as
// docs/openapi.yaml (openAPIYAMLDocument): one generator, two serialisations.
// That guarantees the two never diverge — the standalone hand-built JSON
// spec this endpoint used to serve omitted path parameters, responses and
// the wildcard normalisation, which made the live document invalid
// OpenAPI (schemathesis: "Path parameter 'id' is not defined") even while
// the YAML was correct. The wired release version and the actual listen
// address are stamped over the document's defaults after conversion.
func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	version := s.version
	if version == "" {
		version = "0.1.0"
	}
	spec, err := openAPISpecMap(version, s.listenAddr)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, spec)
}

// openAPISpecMap converts the generated OpenAPI document (the exact bytes
// WriteOpenAPIYAML persists) into the in-memory form GET /openapi.json
// serves, stamping the wired release version and listen address over the
// document defaults.
func openAPISpecMap(version, listenAddr string) (map[string]any, error) {
	doc, err := openAPIYAMLDocument()
	if err != nil {
		return nil, fmt.Errorf("generating the OpenAPI document: %w", err)
	}
	var spec map[string]any
	if err := yaml.Unmarshal(doc, &spec); err != nil {
		return nil, fmt.Errorf("parsing the generated OpenAPI document: %w", err)
	}
	if info, ok := spec["info"].(map[string]any); ok {
		info["version"] = version
	}
	if addr := listenAddr; addr != "" {
		host := addr
		if strings.HasPrefix(host, ":") {
			host = "127.0.0.1" + host
		}
		spec["servers"] = []map[string]any{{
			"url":         "http://" + host,
			"description": "Local gateway; override with --listen.",
		}}
	}
	return spec, nil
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

func boolPtr(b bool) *bool { return &b }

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
	// Mirror bare paths (openAPIMirrorPaths): Go's ServeMux redirects a
	// bare-path request onto the trailing-wildcard route (the wildcard
	// matches the empty remainder), so the bare path genuinely serves
	// the same operations — merge the wildcard route's methods into the
	// bare path entry, without path parameters. Methods the bare path
	// already registers are kept as-is.
	for _, wildcard := range openAPIMirrorPaths {
		wild, ok := byPath[wildcard[:len(wildcard)-1]+"...}"]
		if !ok {
			continue
		}
		bare := wildcard[:strings.LastIndex(wildcard, "/")]
		if byPath[bare] == nil {
			byPath[bare] = map[string]GuardRoute{}
		}
		for m, route := range wild {
			if _, dup := byPath[bare][m]; !dup {
				byPath[bare][m] = route
			}
		}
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
			w.emitOperation(method, byPath[path][method], paramsFor[path], emitPath)
		}
	}
	w.emitErrorSchema()
	w.emitOAuthErrorSchema()
	return []byte(b.String()), nil
}

// openAPIOverrides: mechanical per-route annotations for behaviour the
// guard table's generic derivation cannot express. Each entry cites the
// handler behaviour it documents; a test in openapi_test.go proves every
// one against the live handler, so an override whose behaviour drifts
// fails the build rather than lying in the document.

// openAPIHTMLResponses lists operations whose responses are HTML pages
// served to a browser, not JSON: the dashboard shell and the provider
// login callback result page (see loginCallbackPage / handleDashboard).
var openAPIHTMLResponses = map[string]bool{
	"GET /dashboard":                          true,
	"GET /admin/provider/login/callback":      true,
	"GET /dashboard/settings/modality-bridge": true, // serves the dashboard SPA (handleDashboard)
	"GET /dashboard/quota/{provider}":         true, // self-contained server-rendered operator page: every answer is HTML
}

// openAPIFormRoutes lists the OAuth2 token operations. RFC 6749 defines
// their request bodies as application/x-www-form-urlencoded and their
// error responses as {"error", "error_description"} strings — a different
// shape from the gateway's JSON-RPC-style error object (the handlers
// answer exactly that shape; see handleOAuthToken / handleOAuthRevoke).
// openAPIFormFields lists the form fields each OAuth2 token operation
// carries (the handlers answer 400 without the required ones), each
// with its description.
var openAPIFormFields = map[string][][2]string{
	"POST /oauth/token":  {{"grant_type", "OAuth2 grant type (authorization_code, refresh_token)."}},
	"POST /oauth/revoke": {{"token", "The token to revoke (RFC 7009)."}},
}

var openAPIFormRoutes = map[string]bool{
	"POST /oauth/token":  true,
	"POST /oauth/revoke": true,
}

// openAPIExtraResponses lists (status, description) pairs an operation
// can additionally answer with, proven from the handler:
//   - POST /admin/bootstrap: 409 when the gateway key already exists.
//   - POST /dashboard/auth/setup: 409 when the operator password is set.
//   - POST /api/telegram/update: 404 when the inbound Telegram bot is
//     disabled in config (the handler answers 404 feature_unavailable).
//   - GET /v1/modality/video/handles/{id}/frames/{n}: 404 for an unknown
//     or expired video handle.
var openAPIExtraResponses = map[string][][2]string{
	"GET /api/providers/{id}/capabilities":           {{"404", "Unknown provider id."}},
	"GET /dashboard/quota/{provider}":                {{"404", "Unknown provider."}},
	"POST /admin/bootstrap":                          {{"409", "Bootstrap already complete: a gateway key already exists."}},
	"POST /dashboard/auth/setup":                     {{"409", "The operator password is already set: use POST /dashboard/auth/change to change it."}},
	"POST /api/telegram/update":                      {{"404", "The inbound Telegram chat bot is disabled (telegram_bot.enabled is false in the config)."}},
	"GET /v1/modality/video/handles/{id}/frames/{n}": {{"404", "Video handle unknown or expired."}},
}

// openAPIParamSchema lists per-parameter schema overrides where the
// handler constrains a path parameter beyond "any string":
//   - {n} on the video-frame route is a numeric frame index (the handler
//     parses it as an integer and answers 400 for anything else).
var openAPIParamSchema = map[string]map[string]string{
	"GET /v1/modality/video/handles/{id}/frames/{n}": {"n": "integer"},
}

// openAPIOverrideKey normalises the per-route override key: the
// generator lowercases route methods before emitting, so every override
// table is keyed the same way.
func openAPIOverrideKey(method, emitPath string) string {
	return strings.ToUpper(method) + " " + emitPath
}

// openAPIMirrorPaths lists trailing-wildcard routes whose bare path is
// also served (Go's ServeMux redirects the bare path onto the wildcard
// route, which matches the empty remainder — verified by the mirror
// test in openapi_test.go). Each bare path is emitted with the same
// operations and no path parameters.
var openAPIMirrorPaths = []string{"/v1beta/models/{rest}", "/api/resilience/cooldowns/{model}"}

// emitOperation writes one operation: summary, tier tag and extensions,
// path parameters, a generic JSON request body for the methods that
// carry one, and the responses the guard and handlers actually answer
// with (200; 401 where auth is enforced; 403 where a scope, the
// loopback tier or the bootstrap token can refuse an otherwise valid
// caller). All of it is derived from the GuardRoute — no per-route
// prose is invented here.
func (w *yamlWriter) emitOperation(method string, route GuardRoute, params []openAPIPathParam, emitPath string) {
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
			// A handler may constrain a path parameter beyond "any
			// string" (openAPIParamSchema — each proven by a test).
			if ptype, ok := openAPIParamSchema[openAPIOverrideKey(method, emitPath)][param.name]; ok {
				w.line(6, "type: "+ptype)
				if ptype == "integer" {
					// The handler parses the value as a non-negative
					// int64; state the real bounds so the document
					// matches what the endpoint actually accepts.
					w.line(6, "maximum: 9223372036854775807")
					w.line(6, "minimum: 0")
				}
			} else {
				w.line(6, "type: string")
			}
		}
	}
	switch method {
	case "post", "put", "patch":
		if openAPIFormRoutes[openAPIOverrideKey(method, emitPath)] && emitPath != "/oauth/token" {
			// RFC 7009: the revocation endpoint takes the same
			// form-encoded body shape (a single token field), and the
			// handler refuses a request without one (400 invalid_request).
			w.line(3, "requestBody:")
			w.line(4, "required: true")
			w.line(4, "description: "+yamlScalar("Form-encoded request body per RFC 7009; the handler refuses a request without a token."))
			w.line(4, "content:")
			w.line(5, "application/x-www-form-urlencoded:")
			w.line(6, "schema:")
			w.line(7, "type: object")
			fields := openAPIFormFields[openAPIOverrideKey(method, emitPath)]
			w.line(7, "properties:")
			for _, f := range fields {
				w.line(8, f[0]+":")
				w.line(9, "type: string")
				w.line(9, "description: "+yamlScalar(f[1]))
				w.line(9, "minLength: 1")
			}
			w.line(7, "required:")
			for _, f := range fields {
				w.line(8, "- "+yamlScalar(f[0]))
			}
		} else if openAPIFormRoutes[openAPIOverrideKey(method, emitPath)] {
			// RFC 6749: the token endpoint takes
			// application/x-www-form-urlencoded bodies, and both
			// handlers refuse a request without one (400 invalid_request).
			// The schema is a oneOf over the SUPPORTED GRANTS
			// (oauthGrants — the same source the handler walks), each
			// branch naming that grant's required fields and its
			// grant_type enum value, so a schema-valid request always
			// carries a grant the handler actually implements.
			w.line(3, "requestBody:")
			w.line(4, "required: true")
			w.line(4, "description: "+yamlScalar("Form-encoded request body per RFC 6749 section 4.3: one branch per supported grant, each naming its required fields."))
			w.line(4, "content:")
			w.line(5, "application/x-www-form-urlencoded:")
			w.line(6, "schema:")
			w.line(7, "oneOf:")
			grants := make([]string, 0, len(oauthGrants))
			for g := range oauthGrants {
				grants = append(grants, g)
			}
			sort.Strings(grants)
			for _, grant := range grants {
				w.line(8, "- type: object")
				w.line(9, "properties:")
				w.line(10, "grant_type:")
				w.line(11, "type: string")
				w.line(11, "enum:")
				w.line(12, "- "+yamlScalar(grant))
				w.line(11, "description: "+yamlScalar("OAuth2 grant type; this document lists exactly the grants the handler implements."))
				for _, field := range oauthGrants[grant] {
					if field == "grant_type" {
						continue
					}
					w.line(10, field+":")
					w.line(11, "type: string")
					w.line(11, "description: "+yamlScalar("Required for the "+grant+" grant (RFC 6749); the handler refuses an empty value."))
					w.line(11, "minLength: 1")
				}
				w.line(9, "required:")
				for _, field := range oauthGrants[grant] {
					w.line(10, "- "+yamlScalar(field))
				}
				w.line(9, "additionalProperties: false")
			}
		} else {
			w.line(3, "requestBody:")
			w.line(4, "required: false")
			w.line(4, "description: "+yamlScalar("JSON request body; the route summary and docs/API_REFERENCE.md carry the shape."))
			w.line(4, "content:")
			w.line(5, "application/json:")
			w.line(6, "schema:")
			w.line(7, "type: object")
		}
	}
	html := openAPIHTMLResponses[openAPIOverrideKey(method, emitPath)]
	form := openAPIFormRoutes[openAPIOverrideKey(method, emitPath)]
	w.line(3, "responses:")
	w.emitContentResponse("200", "Successful response.", false, html, false)
	switch {
	case form && method == "post" && emitPath == "/oauth/token":
		// RFC 6749 section 5.2: client-authentication failures at the
		// token endpoint answer invalid_client with HTTP 401 (the
		// handler maps unknown client_id and bad client secret there).
		w.emitContentResponse("401", "Client authentication failed: unknown client_id or bad client secret (RFC 6749 invalid_client).", true, html, true)
	case !route.AuthExempt:
		w.emitContentResponse("401", "Missing or invalid gateway key.", true, html, form)
	case isSessionGatedFeed(emitPath):
		// These dashboard pages answer HTML on success; the 401 is the
		// dashboard JSON error envelope, so document JSON here.
		w.emitContentResponse("401", "Dashboard login required: POST /dashboard/auth/login with the operator password, or send an admin gateway key (the dashboard session gate answers this once an operator password is set).", false, false, false)
	}
	if reason, refused := openAPIRefusalReason(route); refused {
		w.emitContentResponse("403", reason, true, html, form)
	}
	// Standard error responses that any route can return.
	w.emitContentResponse("400", "Malformed request (invalid JSON, missing required fields, etc.).", true, html, form)
	w.emitContentResponse("422", "Unprocessable entity (validation failed).", true, html, form)
	w.emitContentResponse("429", "Rate limited (upstream or per-key quota exceeded).", true, html, form)
	w.emitContentResponse("500", "Internal server error.", true, html, form)
	w.emitContentResponse("502", "Bad gateway (upstream error).", true, html, form)
	w.emitContentResponse("503", "Service unavailable (server overloaded or starting).", true, html, form)
	// Additional statuses proven from the handler (openAPIExtraResponses).
	for _, extra := range openAPIExtraResponses[openAPIOverrideKey(method, emitPath)] {
		w.emitContentResponse(extra[0], extra[1], true, html, form)
	}
}

// emitJSONResponse writes one response entry. status is always quoted:
// an unquoted 200 would parse as an integer, and OpenAPI requires
// status codes to be strings.
// emitContentResponse writes one response entry. status is always
// quoted: an unquoted 200 would parse as an integer, and OpenAPI
// requires status codes to be strings. html switches the response
// content to text/html (the browser-facing pages), oauthError switches
// the error body to the RFC 6749 string-shaped error object.
func (w *yamlWriter) emitContentResponse(status, description string, refError, html, oauthError bool) {
	w.line(4, `"`+status+`":`)
	w.line(5, "description: "+yamlScalar(description))
	w.line(5, "content:")
	switch {
	case html:
		w.line(6, "text/html:")
		w.line(7, "schema:")
		w.line(8, "type: string")
	case oauthError && refError:
		w.line(6, "application/json:")
		w.line(7, "schema:")
		w.line(8, "$ref: "+yamlScalar("#/components/schemas/OAuthError"))
	default:
		w.line(6, "application/json:")
		w.line(7, "schema:")
		if refError {
			w.line(8, "$ref: "+yamlScalar("#/components/schemas/Error"))
			return
		}
		w.line(8, "type: object")
	}
}

// emitJSONResponse is emitContentResponse with the default JSON content.
func (w *yamlWriter) emitJSONResponse(status, description string, refError bool) {
	w.emitContentResponse(status, description, refError, false, false)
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
// emitOAuthErrorSchema writes components.schemas.OAuthError — the
// RFC 6749 section 5.2 error shape the OAuth2 token operations answer
// with (string "error" code, not the gateway's object envelope).
func (w *yamlWriter) emitOAuthErrorSchema() {
	w.line(2, "OAuthError:")
	w.line(3, "type: object")
	w.line(3, "properties:")
	w.line(4, "error:")
	w.line(5, "type: string")
	w.line(5, "description: "+yamlScalar("OAuth2 error code (invalid_request, invalid_client, invalid_grant, ...)."))
	w.line(4, "error_description:")
	w.line(5, "type: string")
	w.line(5, "description: "+yamlScalar("Human-readable explanation of the error."))
}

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

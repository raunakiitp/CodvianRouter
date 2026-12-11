// Tests for the checked-in CLI wrapper generator. The generator turns
// the single route table into one Go wrapper method per endpoint, so
// its naming rules are a public surface: a name collision or a
// mishandled path parameter would silently merge two endpoints into
// one wrapper or send a placeholder upstream.
package main

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/server"
)

// TestWrapperNameTable pins the naming rule: path segments become
// CamelCase words, {param} segments become By<Param>, and the HTTP
// method is the trailing suffix.
func TestWrapperNameTable(t *testing.T) {
	cases := []struct {
		method, path, want string
	}{
		{"GET", "/healthz", "ApiHealthzGet"},
		{"POST", "/v1/chat/completions", "ApiV1ChatCompletionsPost"},
		{"DELETE", "/keys/{id}", "ApiKeysByIdDelete"},
		{"GET", "/v1/files/{id}/content", "ApiV1FilesByIdContentGet"},
		{"POST", "/v1/web/fetch", "ApiV1WebFetchPost"},
		{"GET", "/v1/some/{path...}", "ApiV1SomeByPathGet"},
		{"PATCH", "/a/b-c_d/e", "ApiABCDEPatch"},
		{"PUT", "/keys/{id}/budget", "ApiKeysByIdBudgetPut"},
	}
	for _, tc := range cases {
		if got := wrapperName(tc.method, tc.path); got != tc.want {
			t.Errorf("wrapperName(%q, %q) = %q; want %q", tc.method, tc.path, got, tc.want)
		}
	}
}

// TestCamelTable: one path segment becomes an exported CamelCase word,
// splitting on anything that is not a letter or digit; an empty
// segment falls back to "X" so a name is never blank.
func TestCamelTable(t *testing.T) {
	cases := map[string]string{
		"v1":               "V1",
		"chat-completions": "ChatCompletions",
		"a_b":              "AB",
		"API":              "Api",
		"":                 "X",
	}
	if got := camel("12x"); got != "12x" {
		t.Errorf("camel(12x) = %q, want %q (digits keep their position inside a word)", got, "12x")
	}
	for in, want := range cases {
		if got := camel(in); got != want {
			t.Errorf("camel(%q) = %q; want %q", in, got, want)
		}
	}
}

// TestSanitizeParamTable: a route parameter becomes a valid Go
// identifier — the wildcard suffix and any non-alphanumeric run
// become underscores; an emptied name falls back to "param".
func TestSanitizeParamTable(t *testing.T) {
	cases := map[string]string{
		"id":       "id",
		"path...":  "path",
		"a-b":      "a_b",
		"...":      "param",
		"":         "param",
		"model_id": "model_id",
	}
	for in, want := range cases {
		if got := sanitizeParam(in); got != want {
			t.Errorf("sanitizeParam(%q) = %q; want %q", in, got, want)
		}
	}
}

// TestPathParamsTable: placeholders are extracted in order; plain
// segments are skipped.
func TestPathParamsTable(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{"/keys/{id}/rotate/{sub}", []string{"id", "sub"}},
		{"/healthz", nil},
		{"/v1/models/{id}", []string{"id"}},
		{"/keys/{id}/{id}", []string{"id", "id"}},
	}
	for _, tc := range cases {
		got := pathParams(tc.path)
		if len(got) != len(tc.want) {
			t.Errorf("pathParams(%q) = %v; want %v", tc.path, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("pathParams(%q)[%d] = %q; want %q", tc.path, i, got[i], tc.want[i])
			}
		}
	}
}

// TestSplitKeyAndBodyArg: the route key split and the body-argument
// suffix follow the generator's conventions.
func TestSplitKeyAndBodyArg(t *testing.T) {
	m, p := splitKey("POST /v1/chat/completions")
	if m != "POST" || p != "/v1/chat/completions" {
		t.Errorf("splitKey = (%q, %q); want (POST, /v1/chat/completions)", m, p)
	}
	if got := bodyArg(true); got != ", body" {
		t.Errorf("bodyArg(true) = %q; want %q", got, ", body")
	}
	if got := bodyArg(false); got != ", nil" {
		t.Errorf("bodyArg(false) = %q; want %q", got, ", nil")
	}
}

// TestWrapperNamesUniqueOverLiveRouteTable mirrors main()'s collision
// check against the REAL route table: every live route must map to a
// distinct wrapper name, or the generated client would silently merge
// two endpoints into one method.
func TestWrapperNamesUniqueOverLiveRouteTable(t *testing.T) {
	routes := server.RouteTable()
	if len(routes) < 10 {
		t.Fatalf("server.RouteTable() returned %d routes — not the live table", len(routes))
	}
	seen := map[string]string{}
	for _, r := range routes {
		name := wrapperName(r.Method, r.Path)
		if prev, dup := seen[name]; dup {
			t.Errorf("wrapper name %q collides between %q and %q", name, prev, r.Method+" "+r.Path)
			continue
		}
		seen[name] = r.Method + " " + r.Path
	}
	if len(seen) != len(routes) {
		t.Errorf("%d unique names for %d routes", len(seen), len(routes))
	}
}

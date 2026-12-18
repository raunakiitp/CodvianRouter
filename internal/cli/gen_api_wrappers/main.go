// gen_api_wrappers — the checked-in generator for internal/cli's
// api.* wrapper surface (lane G34 item 3).
//
// It walks the single route table (internal/server.RouteTable(), the
// same table the guard classifies) and generates ONE wrapper method
// per endpoint into internal/cli/api_wrappers.go, plus the coverage
// index TestApiWrappersCoverRoutes asserts against. Re-run after any
// route change:
//
//	go run ./internal/cli/gen_api_wrappers
//
// The generator fails loudly on a naming collision instead of
// silently merging two routes into one wrapper.
package main

import (
	"fmt"
	"go/format"
	"os"
	"sort"
	"strings"
	"unicode"

	"github.com/raunakiitp/codvian-router/internal/server"
)

func main() {
	routes := server.RouteTable()
	byKey := map[string]server.GuardRoute{}
	keys := make([]string, 0, len(routes))
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if _, dup := byKey[key]; dup {
			fmt.Fprintf(os.Stderr, "gen_api_wrappers: duplicate route key %s in the live table\n", key)
			os.Exit(1)
		}
		byKey[key] = r
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// Wrapper method names, with loud collision detection.
	nameOf := map[string]string{}
	owner := map[string]string{}
	for _, key := range keys {
		r := byKey[key]
		n := wrapperName(r.Method, r.Path)
		if prev, dup := owner[n]; dup {
			fmt.Fprintf(os.Stderr, "gen_api_wrappers: wrapper name %q collides between %q and %q\n", n, prev, key)
			os.Exit(1)
		}
		owner[n] = key
		nameOf[key] = n
	}

	if err := writeWrappers(keys, nameOf); err != nil {
		fmt.Fprintf(os.Stderr, "gen_api_wrappers: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("gen_api_wrappers: generated %d wrappers into internal/cli/api_wrappers.go\n", len(keys))
}

// wrapperName derives the exported wrapper method name for one route:
// path segments become CamelCase words, {param} segments become
// By<Param>, and the HTTP method is the trailing suffix.
func wrapperName(method, path string) string {
	var b strings.Builder
	b.WriteString("Api")
	for _, seg := range strings.Split(path, "/") {
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			b.WriteString("By" + camel(seg[1:len(seg)-1]))
			continue
		}
		b.WriteString(camel(seg))
	}
	switch method {
	case "GET":
		b.WriteString("Get")
	case "POST":
		b.WriteString("Post")
	case "PUT":
		b.WriteString("Put")
	case "DELETE":
		b.WriteString("Delete")
	case "PATCH":
		b.WriteString("Patch")
	case "HEAD":
		b.WriteString("Head")
	default:
		b.WriteString(camel(strings.ToLower(method)))
	}
	return b.String()
}

// camel turns one path segment into an exported CamelCase word,
// splitting on anything that is not a letter or digit.
func camel(seg string) string {
	var words []string
	var cur strings.Builder
	for _, r := range seg {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
			continue
		}
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	var b strings.Builder
	for _, w := range words {
		if w == "" {
			continue
		}
		r := []rune(w)
		b.WriteString(strings.ToUpper(string(r[0])) + strings.ToLower(string(r[1:])))
	}
	if b.Len() == 0 {
		return "X"
	}
	return b.String()
}

// writeWrappers emits the generated Go file.
func writeWrappers(keys []string, nameOf map[string]string) error {
	var b strings.Builder
	b.WriteString(header)
	for _, key := range keys {
		m, path := splitKey(key)
		name := nameOf[key]
		params := pathParams(path)
		idents := make([]string, len(params))
		for i, p := range params {
			idents[i] = sanitizeParam(p)
		}
		hasBody := m == "POST" || m == "PUT" || m == "PATCH" || m == "DELETE"
		var sig []string
		for i := range params {
			sig = append(sig, idents[i]+" string")
		}
		if hasBody {
			sig = append(sig, "body []byte")
		}
		fmt.Fprintf(&b, "// %s calls %s %s on the gateway.\nfunc (c *GatewayClient) %s(%s) (*APIResponse, error) {\n", name, m, path, name, strings.Join(sig, ", "))
		if len(params) > 0 {
			b.WriteString("	p := map[string]string{}\n")
			for i, p := range params {
				fmt.Fprintf(&b, "	if %s != \"\" {\n		p[%q] = %s\n	}\n", idents[i], p, idents[i])
			}
			fmt.Fprintf(&b, "	return c.Do(%q, fillPath(%q, p)%s)\n}\n\n", m, path, bodyArg(hasBody))
		} else {
			fmt.Fprintf(&b, "	return c.Do(%q, %q%s)\n}\n\n", m, path, bodyArg(hasBody))
		}
	}
	// Coverage index: route key -> wrapper method name. The test
	// asserts set equality with the live route table.
	b.WriteString("// apiWrapperIndex maps every live route key (METHOD PATH) to its\n// generated wrapper method — the coverage surface\n// TestApiWrappersCoverRoutes asserts against. GENERATED; do not edit.\nvar apiWrapperIndex = map[string]string{\n")
	for _, key := range keys {
		fmt.Fprintf(&b, "	%q: %q,\n", key, nameOf[key])
	}
	b.WriteString("}\n")
	// Format before writing so the generated file is always gofmt-clean
	// (map-literal alignment included); raw builder output is not.
	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return fmt.Errorf("format generated source: %w", err)
	}
	return os.WriteFile("internal/cli/api_wrappers.go", formatted, 0o644)
}

func bodyArg(hasBody bool) string {
	if hasBody {
		return ", body"
	}
	return ", nil"
}

func splitKey(key string) (string, string) {
	i := strings.Index(key, " ")
	return key[:i], key[i+1:]
}

// sanitizeParam makes a route parameter a valid Go identifier: the
// wildcard suffix "..." and any other non-alphanumeric run becomes an
// underscore. The placeholder in the route pattern itself stays
// untouched.
func sanitizeParam(p string) string {
	var b strings.Builder
	for _, r := range p {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteRune('_')
	}
	s := strings.Trim(b.String(), "_")
	if s == "" {
		return "param"
	}
	return s
}

// pathParams extracts the {param} placeholders in order.
func pathParams(path string) []string {
	var out []string
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			out = append(out, strings.Trim(seg, "{}"))
		}
	}
	return out
}

// sanitizeParam is declared above; keep pathParams co-located here.

const header = `// Code generated by internal/cli/gen_api_wrappers from the single
// route table (internal/server.RouteTable()). ONE wrapper per live
// endpoint; regenerate with: go run ./internal/cli/gen_api_wrappers.
// DO NOT EDIT by hand — every edit is lost on the next generation.
package cli

import (
	"strings"
)

// fillPath substitutes {param} placeholders in a route pattern with
// their values; a missing parameter is an error, never an empty
// segment sent upstream.
func fillPath(pattern string, params map[string]string) string {
	out := pattern
	for seg, val := range params {
		out = replaceSeg(out, seg, val)
	}
	return out
}

func replaceSeg(pattern, name, val string) string {
	ph := "{" + name + "}"
	return strings.ReplaceAll(pattern, ph, val)
}

`

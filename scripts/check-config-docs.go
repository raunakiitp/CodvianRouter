//go:build ignore

// Command check-config-docs verifies the generated config reference
// (docs/config) against the code that is its source of truth:
//
//  1. Regeneration: build scripts/gen-config-docs.go, run it into a temp
//     directory and require it to be byte-identical to the committed pages.
//     Any config, default or generator change that isn't regenerated fails
//     here — this is the bite that makes changing DefaultDeadlineBudgetMs
//     exit 1.
//  2. Census: every real JSON field (exported struct field with a json tag
//     other than "-") of every type the reference must document — derived
//     from the code (config.Config-reachable types plus the record types
//     of extension-backed top-level keys such as key_groups), never from
//     the pages that happen to exist — has exactly one row; there are no
//     phantom rows and no undocumented fields. A type with no page fails
//     here instead of being invisible to both sides of the census. A
//     json:"-" field (e.g. Config.Extensions) produces no page and no row.
//  3. Field pages: one page per top-level Config field, no extras.
//  4. Links: every relative markdown link in the generated tree resolves.
//  5. Defaults: every documented Default cell equals the runtime
//     DefaultConfig/PoolConfig.Resolved() value (nested structs included).
//
// Usage:
//
//	go run scripts/check-config-docs.go           # verify docs/config
//	go run scripts/check-config-docs.go -verbose   # list every check
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

const (
	docsDir = "docs/config"
	genGo   = "scripts/gen-config-docs.go"
)

var (
	verbose  bool
	failures []string
)

type codeField struct {
	goName  string
	json    string
	typeStr string
}

type codeType struct {
	name    string
	pkg     string
	aliasOf string // non-empty for `type X = pkg.Y`
	fields  []codeField
}

type codeRegistry map[string]*codeType

// Extension-backed top-level keys discovered by loadCode from the config
// package (typed accessors indexing Config.Extensions): the record types
// the census must require pages for, and their JSON keys.
var (
	extensionTypeKeys []string // "config.KeyGroup"
	extensionJSONKeys []string // "key_groups"
)

type realField struct {
	typ  string
	json string
}

func main() {
	flagVerbose()

	tmp, err := os.MkdirTemp("", "configdocs-check")
	if err != nil {
		fail("temp dir: %v", err)
		printResult()
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)

	// 1. Regeneration: run the generator into a temp dir. The output root
	// travels in GEN_CONFIG_DOCS_OUT because `go run` consumes -o itself.
	outDir := filepath.Join(tmp, "out")
	run := exec.Command("go", "run", genGo)
	run.Env = append(os.Environ(), "GEN_CONFIG_DOCS_OUT="+outDir, "GOFLAGS=-buildvcs=false")
	runOut, runErr := run.CombinedOutput()
	if runErr != nil {
		fail("run generator: %v\n%s", runErr, runOut)
	} else if verbose {
		fmt.Printf("  OK  generator: %s", runOut)
	}
	if changed := diffTrees(docsDir, outDir); len(changed) > 0 {
		for _, c := range changed {
			fail("regenerated output differs from %s: %s", docsDir, c)
		}
	} else {
		ok("regeneration: committed pages match a fresh generation")
	}

	// 2. Census over the documented type set.
	code, err := loadCode()
	if err != nil {
		fail("parse code: %v", err)
	} else {
		real := censusReal(code, outDir)
		rows := censusRows(outDir)
		phantom, undocumented := diffSets(real, rows)
		fmt.Printf("census: real_json_fields=%d doc_rows=%d phantom=%d undocumented=%d\n",
			len(real), len(rows), len(phantom), len(undocumented))
		for _, p := range phantom {
			fail("phantom row (not a real JSON field): %s.%s", p.typ, p.json)
		}
		for _, u := range undocumented {
			fail("undocumented real JSON field: %s.%s", u.typ, u.json)
		}
	}

	// 3. Field pages: one per top-level Config field, no extras.
	checkFieldPages(outDir)

	// 4. Links.
	checkLinks(docsDir)

	// 5. Defaults, including nested structs.
	checkDefaults(outDir, code)

	printResult()
}

func flagVerbose() {
	for _, a := range os.Args[1:] {
		if a == "-verbose" || a == "-v" {
			verbose = true
		}
	}
}

func ok(format string, args ...any) {
	fmt.Printf("  OK  "+format+"\n", args...)
}

func fail(format string, args ...any) {
	failures = append(failures, fmt.Sprintf(format, args...))
}

func printResult() {
	if len(failures) > 0 {
		fmt.Printf("\nRESULT: FAIL (%d problem(s))\n", len(failures))
		for _, f := range failures {
			fmt.Printf("  - %s\n", f)
		}
		os.Exit(1)
	}
	fmt.Println("\nRESULT: PASS — census, field pages, links, defaults and regeneration are in sync")
}

// diffTrees returns relative paths that exist in only one tree or differ
// in content, restricted to the generated surface (index.md, fields/, types/).
func diffTrees(a, b string) []string {
	var out []string
	seen := map[string]bool{}
	walk := func(root string, fn func(rel, abs string) error) error {
		return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !generatedFile(rel) {
				return nil
			}
			seen[rel] = true
			return fn(rel, path)
		})
	}
	_ = walk(b, func(rel, abs string) error {
		other := filepath.Join(a, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			out = append(out, rel+" (missing in "+a+")")
			return nil
		}
		otherData, err := os.ReadFile(other)
		if err != nil {
			out = append(out, rel+" (missing in "+a+")")
			return nil
		}
		if string(data) != string(otherData) {
			out = append(out, rel+" (content differs)")
		}
		return nil
	})
	_ = walk(a, func(rel, abs string) error {
		if !seen[rel] {
			out = append(out, rel+" (only in committed docs)")
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func generatedFile(rel string) bool {
	if rel == "index.md" {
		return true
	}
	return strings.HasPrefix(rel, "fields/") || strings.HasPrefix(rel, "types/")
}

// loadCode parses the config, provider and strategytree packages into a
// map keyed "pkg.Name", including aliases (aliasOf) and each field's Go
// name, JSON name and type expression.
func loadCode() (codeRegistry, error) {
	reg := codeRegistry{}
	addDir := func(dir, pkg string) error {
		fset := token.NewFileSet()
		pkgs, err := parser.ParseDir(fset, dir, func(info os.FileInfo) bool {
			return !strings.HasSuffix(info.Name(), "_test.go") && strings.HasSuffix(info.Name(), ".go")
		}, parser.ParseComments)
		if err != nil {
			return err
		}
		for _, pkgObj := range pkgs {
			for _, file := range pkgObj.Files {
				ast.Inspect(file, func(n ast.Node) bool {
					ts, ok := n.(*ast.TypeSpec)
					if !ok {
						return true
					}
					t := &codeType{name: ts.Name.Name, pkg: pkg}
					switch st := ts.Type.(type) {
					case *ast.StructType:
						for _, fld := range st.Fields.List {
							if len(fld.Names) == 0 || fld.Tag == nil {
								continue
							}
							tag := reflect.StructTag(strings.Trim(fld.Tag.Value, "`"))
							jsonName := tag.Get("json")
							if i := strings.Index(jsonName, ","); i >= 0 {
								jsonName = jsonName[:i]
							}
							// json:"-" is not a config key; skip it (and
							// untagged/unexported fields, which are not
							// serialized either).
							if jsonName == "" || jsonName == "-" {
								continue
							}
							if fld.Names[0].Name[0] < 'A' || fld.Names[0].Name[0] > 'Z' {
								continue
							}
							t.fields = append(t.fields, codeField{
								goName:  fld.Names[0].Name,
								json:    jsonName,
								typeStr: exprString(fld.Type),
							})
						}
					case *ast.Ident, *ast.SelectorExpr:
						t.aliasOf = exprString(ts.Type)
					default:
						// Non-struct, non-alias declaration: not a
						// documented config type.
						return true
					}
					reg[pkg+"."+ts.Name.Name] = t
					return true
				})
			}
		}
		return nil
	}
	for _, d := range []struct{ dir, pkg string }{{"internal/config", "config"}, {"internal/provider", "provider"}, {"internal/strategytree", "strategytree"}, {"internal/mcptools", "mcptools"}} {
		if err := addDir(d.dir, d.pkg); err != nil {
			return nil, err
		}
	}
	if err := discoverExtensions(reg); err != nil {
		return nil, err
	}
	return reg, nil
}

// discoverExtensions finds the extension-backed top-level config keys:
// Config methods that index Config.Extensions (with an *ExtensionKey
// const or a string literal). The record type is named by the accessor
// signature. This mirrors the generator's discovery independently, so
// the census requires pages for these types even if the generator
// regresses and stops emitting them.
func discoverExtensions(reg codeRegistry) error {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, "internal/config", func(info os.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go") && strings.HasSuffix(info.Name(), ".go")
	}, parser.ParseComments)
	if err != nil {
		return err
	}
	consts := map[string]string{}
	type accessor struct {
		indexName string
		indexLit  string
		typeExprs []string
	}
	var accessors []accessor
	for _, pkgObj := range pkgs {
		for _, file := range pkgObj.Files {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					if d.Tok != token.CONST {
						continue
					}
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for i, name := range vs.Names {
							if !strings.HasSuffix(name.Name, "ExtensionKey") || i >= len(vs.Values) {
								continue
							}
							if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
								if v, err := strconv.Unquote(lit.Value); err == nil {
									consts[name.Name] = v
								}
							}
						}
					}
				case *ast.FuncDecl:
					if d.Recv == nil || len(d.Recv.List) == 0 || d.Body == nil {
						continue
					}
					recv := d.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					if id, ok := recv.(*ast.Ident); !ok || id.Name != "Config" {
						continue
					}
					var exprs []string
					for _, fl := range []*ast.FieldList{d.Type.Params, d.Type.Results} {
						if fl == nil {
							continue
						}
						for _, f := range fl.List {
							exprs = append(exprs, exprString(f.Type))
						}
					}
					ast.Inspect(d.Body, func(n ast.Node) bool {
						ix, ok := n.(*ast.IndexExpr)
						if !ok {
							return true
						}
						sel, ok := ix.X.(*ast.SelectorExpr)
						if !ok || sel.Sel.Name != "Extensions" {
							return true
						}
						rec := accessor{typeExprs: exprs}
						switch idx := ix.Index.(type) {
						case *ast.Ident:
							rec.indexName = idx.Name
						case *ast.BasicLit:
							if v, err := strconv.Unquote(idx.Value); err == nil {
								rec.indexLit = v
							}
						}
						if rec.indexName != "" || rec.indexLit != "" {
							accessors = append(accessors, rec)
						}
						return true
					})
				}
			}
		}
	}
	seenType := map[string]bool{}
	seenKey := map[string]bool{}
	for _, acc := range accessors {
		key := acc.indexLit
		if acc.indexName != "" {
			key = consts[acc.indexName]
		}
		if key == "" {
			continue
		}
		for _, expr := range acc.typeExprs {
			t, ok := reg.resolve(expr, "config")
			if !ok || t.aliasOf != "" {
				continue
			}
			id := t.pkg + "." + t.name
			if !seenType[id] {
				seenType[id] = true
				extensionTypeKeys = append(extensionTypeKeys, id)
			}
			if !seenKey[key] {
				seenKey[key] = true
				extensionJSONKeys = append(extensionJSONKeys, key)
			}
		}
	}
	sort.Strings(extensionTypeKeys)
	sort.Strings(extensionJSONKeys)
	return nil
}

// resolveType resolves a type expression to its struct/alias target,
// following pointers, containers and aliases across packages.
func (reg codeRegistry) resolve(typeStr, fromPkg string) (*codeType, bool) {
	base := strings.TrimSpace(typeStr)
	for {
		trimmed := false
		for _, prefix := range []string{"*", "[]"} {
			if strings.HasPrefix(base, prefix) {
				base = strings.TrimPrefix(base, prefix)
				trimmed = true
				break
			}
		}
		if trimmed {
			continue
		}
		if strings.HasPrefix(base, "map[") || strings.HasPrefix(base, "[") {
			end := strings.Index(base, "]")
			if end < 0 {
				return nil, false
			}
			base = strings.TrimSpace(base[end+1:])
			continue
		}
		break
	}
	if base == "" {
		return nil, false
	}
	if i := strings.Index(base, "."); i >= 0 {
		return reg.follow(base)
	}
	for _, pkg := range []string{fromPkg, "config", "provider", "strategytree", "mcptools"} {
		if t, ok := reg.follow(pkg + "." + base); ok {
			return t, true
		}
	}
	return nil, false
}

// follow resolves an alias chain to the underlying struct.
func (reg codeRegistry) follow(key string) (*codeType, bool) {
	t, ok := reg[key]
	if !ok {
		return nil, false
	}
	if t.aliasOf == "" {
		return t, true
	}
	target := t.aliasOf
	if !strings.Contains(target, ".") {
		target = t.pkg + "." + target
	}
	return reg.follow(target)
}

func isContainer(typeStr string) bool {
	t := strings.TrimSpace(typeStr)
	for strings.HasPrefix(t, "*") {
		t = strings.TrimPrefix(t, "*")
	}
	return strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") || strings.HasPrefix(t, "[")
}

// censusReal returns the real JSON fields of every type the reference
// must document, derived from the code alone: the types reachable from
// config.Config's fields, plus the record types of extension-backed
// top-level keys (and everything reachable from them). Deriving the set
// from the generated pages instead would make a missing page invisible
// to both sides of the census — the exact blind spot that let KeyGroup
// and GroupModelRule go undocumented.
func censusReal(reg codeRegistry, outDir string) map[string]bool {
	real := map[string]bool{}
	seen := map[string]bool{}
	var walk func(t *codeType)
	walk = func(t *codeType) {
		key := t.pkg + "." + t.name
		if seen[key] {
			return
		}
		seen[key] = true
		for _, f := range t.fields {
			real[t.name+"\x00"+f.json] = true
		}
		for _, f := range t.fields {
			if target, ok := reg.resolve(f.typeStr, t.pkg); ok {
				walk(target)
			}
		}
	}
	if root, ok := reg["config.Config"]; ok {
		walk(root)
	} else {
		fail("census: config.Config not found in the parsed code")
	}
	for _, key := range extensionTypeKeys {
		if t, ok := reg[key]; ok {
			walk(t)
		}
	}
	// Every required type must have a page; name the missing ones
	// directly (their fields also fail as undocumented below).
	for key := range seen {
		name := key[strings.Index(key, ".")+1:]
		if _, err := os.Stat(filepath.Join(outDir, "types", name+".md")); err != nil {
			fail("census: required type %s has no generated page types/%s.md", key, name)
		}
	}
	// Every extension-backed key must be named in the index.
	if len(extensionJSONKeys) > 0 {
		index, err := os.ReadFile(filepath.Join(outDir, "index.md"))
		if err != nil {
			fail("read index.md: %v", err)
		} else {
			for _, k := range extensionJSONKeys {
				if !strings.Contains(string(index), "`"+k+"`") {
					fail("census: extension-backed key %q is not named in index.md", k)
				}
			}
		}
	}
	return real
}

// censusRows parses the Field/JSON rows of the index and every page.
func censusRows(root string) map[string]bool {
	rows := map[string]bool{}
	addFile := func(rel, typ string) {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			fail("read %s: %v", rel, err)
			return
		}
		for _, row := range markdownFieldRows(string(data)) {
			rows[typ+"\x00"+row] = true
		}
	}
	addFile("index.md", "Config")
	entries, err := os.ReadDir(filepath.Join(root, "types"))
	if err != nil {
		fail("read types dir: %v", err)
		return rows
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		addFile("types/"+e.Name(), strings.TrimSuffix(e.Name(), ".md"))
	}
	return rows
}

// markdownFieldRows returns the JSON names of the data rows in every
// table that has a "Field" and a "JSON" header, in order.
func markdownFieldRows(src string) []string {
	var rows []string
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			continue
		}
		start := i
		for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			i++
		}
		table := lines[start:i]
		if len(table) < 2 {
			continue
		}
		header := splitRow(table[0])
		fieldCol, jsonCol := -1, -1
		for j, h := range header {
			switch strings.TrimSpace(strings.Trim(h, "` ")) {
			case "Field":
				if fieldCol < 0 {
					fieldCol = j
				}
			case "JSON":
				jsonCol = j
			}
		}
		if fieldCol < 0 || jsonCol < 0 || jsonCol == fieldCol {
			continue
		}
		for _, r := range table[2:] {
			cells := splitRow(r)
			if jsonCol >= len(cells) {
				continue
			}
			name := strings.TrimSpace(cells[jsonCol])
			name = strings.Trim(name, "`")
			if name == "" {
				continue
			}
			rows = append(rows, name)
		}
	}
	return rows
}

func splitRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// diffSets returns keys in b\a (phantom) and a\b (undocumented).
func diffSets(a, b map[string]bool) (phantom, undocumented []realField) {
	for k := range b {
		if !a[k] {
			typ, json, _ := strings.Cut(k, "\x00")
			phantom = append(phantom, realField{typ: typ, json: json})
		}
	}
	for k := range a {
		if !b[k] {
			typ, json, _ := strings.Cut(k, "\x00")
			undocumented = append(undocumented, realField{typ: typ, json: json})
		}
	}
	sort.Slice(phantom, func(i, j int) bool {
		if phantom[i].typ != phantom[j].typ {
			return phantom[i].typ < phantom[j].typ
		}
		return phantom[i].json < phantom[j].json
	})
	sort.Slice(undocumented, func(i, j int) bool {
		if undocumented[i].typ != undocumented[j].typ {
			return undocumented[i].typ < undocumented[j].typ
		}
		return undocumented[i].json < undocumented[j].json
	})
	return phantom, undocumented
}

// checkFieldPages requires one page per top-level Config field and no
// other pages in fields/ (a json:"-" field such as Extensions must not
// produce a page).
func checkFieldPages(root string) {
	reg, err := loadCode()
	if err != nil {
		fail("parse internal/config: %v", err)
		return
	}
	cfg, found := reg["config.Config"]
	if !found {
		fail("config.Config not found")
		return
	}
	want := map[string]bool{}
	for _, f := range cfg.fields {
		want[f.goName] = true
	}
	present := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(root, "fields"))
	if err != nil {
		fail("read fields dir: %v", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			present[strings.TrimSuffix(e.Name(), ".md")] = true
		}
	}
	for f := range want {
		if !present[f] {
			fail("missing field page for Config.%s (fields/%s.md)", f, f)
		}
		delete(present, f)
	}
	for extra := range present {
		fail("phantom field page (not a top-level Config JSON field): fields/%s.md", extra)
	}
	ok("field pages: %d Config fields, %d pages, no extras", len(want), len(want))
}

// checkLinks verifies every relative markdown link resolves inside the
// generated tree.
func checkLinks(root string) {
	broken := 0
	files := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		files++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		for _, target := range markdownLinks(string(data)) {
			if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			if strings.HasPrefix(target, "#") {
				continue
			}
			if !strings.HasPrefix(target, "/") {
				target = filepath.Join(dir, filepath.FromSlash(target))
			}
			if _, err := os.Stat(filepath.Clean(target)); err != nil {
				fmt.Printf("  BROKEN %s -> %s\n", filepath.ToSlash(path), target)
				broken++
			}
		}
		return nil
	})
	if err != nil {
		fail("walk docs: %v", err)
		return
	}
	if broken > 0 {
		fail("%d broken link(s) in %d markdown files", broken, files)
		return
	}
	ok("links: %d markdown files, 0 broken relative links", files)
}

func markdownLinks(src string) []string {
	var out []string
	for i := 0; i < len(src); i++ {
		if src[i] != ']' {
			continue
		}
		if i+1 >= len(src) || src[i+1] != '(' {
			continue
		}
		depth := 1
		j := i + 2
		start := j
		for j < len(src) && depth > 0 {
			switch src[j] {
			case '(':
				depth++
			case ')':
				depth--
			}
			j++
		}
		if depth != 0 {
			continue
		}
		target := strings.TrimSpace(src[start : j-1])
		if k := strings.Index(target, " "); k >= 0 {
			target = strings.TrimSpace(target[:k])
		}
		out = append(out, target)
		i = j - 1
	}
	return out
}

// checkDefaults verifies every documented Default cell against the runtime
// values (DefaultConfig plus PoolConfig.Resolved() for the pools block).
func checkDefaults(root string, reg codeRegistry) {
	runtime, err := defaultsRoot()
	if err != nil {
		fail("runtime defaults: %v", err)
		return
	}
	want := expectedDefaults(reg, reg["config.Config"], runtime)

	// Walk every page and the index, comparing the Default column.
	checkFile := func(rel, typ string) {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			fail("read %s: %v", rel, err)
			return
		}
		for _, row := range markdownDefaultRows(string(data)) {
			if row.defaultVal == "" {
				continue
			}
			key := typ + "." + row.field
			got, ok := want[key]
			if !ok {
				// A documented type that the Config walk cannot reach
				// (a slice/map element type, e.g. GatewayKey or Model, or
				// an external type) has no materialised default in the
				// runtime JSON: its documented default is the zero value.
				if row.defaultVal != "zero value (omitted from the default JSON)" {
					fail("%s: %s.%s default = %q, want the zero value (type is not in the runtime default JSON)",
						rel, typ, row.field, row.defaultVal)
				}
				continue
			}
			if row.defaultVal != got {
				fail("%s: %s.%s default = %q, want %q (runtime DefaultConfig/PoolConfig.Resolved())",
					rel, typ, row.field, row.defaultVal, got)
			}
		}
	}
	checkFile("index.md", "Config")
	entries, err := os.ReadDir(filepath.Join(root, "types"))
	if err != nil {
		fail("read types dir: %v", err)
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		checkFile("types/"+e.Name(), strings.TrimSuffix(e.Name(), ".md"))
	}
	ok("defaults: every documented Default cell matches the runtime values (nested structs included)")
}

type defaultRow struct {
	field      string
	defaultVal string
}

// markdownDefaultRows returns the Field/Default cells of every table with
// both headers.
func markdownDefaultRows(src string) []defaultRow {
	var out []defaultRow
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			continue
		}
		start := i
		for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			i++
		}
		table := lines[start:i]
		if len(table) < 2 {
			continue
		}
		header := splitRow(table[0])
		fieldCol, defaultCol := -1, -1
		for j, h := range header {
			switch strings.TrimSpace(strings.Trim(h, "` ")) {
			case "Field":
				if fieldCol < 0 {
					fieldCol = j
				}
			case "Default":
				if defaultCol < 0 {
					defaultCol = j
				}
			}
		}
		if fieldCol < 0 || defaultCol < 0 || defaultCol == fieldCol {
			continue
		}
		for _, r := range table[2:] {
			cells := splitRow(r)
			if fieldCol >= len(cells) || defaultCol >= len(cells) {
				continue
			}
			out = append(out, defaultRow{field: fieldName(cells[fieldCol]), defaultVal: strings.TrimSpace(cells[defaultCol])})
		}
	}
	return out
}

// fieldName extracts the Go field name from a Field cell, which may be a
// plain `Name` or a markdown link `[`Name`](fields/Name.md)`.
func fieldName(cell string) string {
	cell = strings.TrimSpace(cell)
	if i := strings.Index(cell, "]("); i >= 0 {
		if j := strings.LastIndex(cell[:i], "["); j >= 0 {
			cell = cell[j+1 : i]
		}
	}
	return strings.Trim(strings.TrimSpace(cell), "`* ")
}

// defaultsRoot returns the runtime default JSON: DefaultConfig plus the
// resolved pool defaults (Load leaves the pools block nil until the pool
// constructor applies PoolConfig.Resolved()).
func defaultsRoot() (map[string]any, error) {
	c := config.DefaultConfig("")
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	root := map[string]any{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	pools, err := json.Marshal(provider.PoolConfig{}.Resolved())
	if err != nil {
		return nil, err
	}
	var poolsMap map[string]any
	if err := json.Unmarshal(pools, &poolsMap); err != nil {
		return nil, err
	}
	root["pools"] = poolsMap
	return root, nil
}

// expectedDefaults walks Config and records the documented default for
// every "Type.Field" from the runtime JSON, mirroring the generator's
// walk (containers are not recursed into; DataDir is machine-specific).
func expectedDefaults(reg codeRegistry, root *codeType, runtime map[string]any) map[string]string {
	out := map[string]string{}
	var walk func(t *codeType, prefix []string)
	walk = func(t *codeType, prefix []string) {
		for _, f := range t.fields {
			key := t.name + "." + f.goName
			if t.name == "Config" && f.goName == "DataDir" {
				out[key] = "platform default (see DefaultDataDir)"
				continue
			}
			out[key] = formatDefault(lookupPath(runtime, append(append([]string{}, prefix...), f.json)))
			if isContainer(f.typeStr) {
				continue
			}
			if target, ok := reg.resolve(f.typeStr, t.pkg); ok {
				walk(target, append(append([]string{}, prefix...), f.json))
			}
		}
	}
	walk(root, nil)
	return out
}

func lookupPath(root map[string]any, path []string) any {
	var cur any = root
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[key]
		if !ok {
			return nil
		}
	}
	return cur
}

func formatDefault(v any) string {
	if v == nil {
		return "zero value (omitted from the default JSON)"
	}
	switch t := v.(type) {
	case string:
		return strconv.Quote(t)
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case []any:
		if len(t) == 0 {
			return "nil (zero value)"
		}
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, formatDefault(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		if len(t) == 0 {
			return "nil (zero value)"
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, strconv.Quote(k)+": "+formatDefault(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return fmt.Sprintf("%v", v)
	}
}

// exprString renders a type expression as written (used for the census's
// container detection only; the docs carry the rendered strings).
func exprString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprString(e.X) + "." + e.Sel.Name
	case *ast.StarExpr:
		return "*" + exprString(e.X)
	case *ast.ArrayType:
		if e.Len == nil {
			return "[]" + exprString(e.Elt)
		}
		return "[" + exprString(e.Len) + "]" + exprString(e.Elt)
	case *ast.MapType:
		return "map[" + exprString(e.Key) + "]" + exprString(e.Value)
	case *ast.Ellipsis:
		return "..." + exprString(e.Elt)
	case *ast.InterfaceType:
		if e.Methods == nil || len(e.Methods.List) == 0 {
			return "any"
		}
		return "interface{}"
	case *ast.ChanType:
		return "chan " + exprString(e.Value)
	case *ast.FuncType:
		return "func"
	case *ast.StructType:
		return "struct{}"
	case *ast.ParenExpr:
		return "(" + exprString(e.X) + ")"
	case *ast.IndexExpr:
		return exprString(e.X) + "[" + exprString(e.Index) + "]"
	case *ast.IndexListExpr:
		parts := make([]string, 0, len(e.Indices))
		for _, idx := range e.Indices {
			parts = append(parts, exprString(idx))
		}
		return exprString(e.X) + "[" + strings.Join(parts, ", ") + "]"
	default:
		return fmt.Sprintf("%T", e)
	}
}

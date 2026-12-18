//go:build ignore

// Command gen-config-docs regenerates docs/config/* from the live
// configuration code:
//
//	docs/config/index.md            index of every config section and type
//	docs/config/fields/<Field>.md   one page per top-level Config field
//	docs/config/types/<Type>.md     one page per config struct type, including
//	                               the aliased/external types the config
//	                               references (provider.ProviderConfig,
//	                               provider.Model, provider.PoolConfig,
//	                               provider.ProviderKey, strategytree.Node,
//	                               provider.ModelFixedParams)
//
// The code is the source of truth: field names, JSON tags, types, defaults
// and doc comments are parsed from the source with go/ast, and defaults are
// read from the runtime DefaultConfig/Load values (plus PoolConfig.Resolved()
// for the pools block, which Load leaves nil until the pool constructor
// runs). Aliases such as `type ProviderConfig = provider.ProviderConfig`
// are resolved across internal/provider and internal/strategytree, so a
// page is never a dead end. fields/ and types/ contain only generated
// output; the generator rewrites them in full on every run. A json:"-"
// field is not a config key and gets no page or row.
//
// Regenerate after any config change:
//
//	go run scripts/gen-config-docs.go
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

const (
	configDir   = "internal/config"
	providerDir = "internal/provider"
	strategyDir = "internal/strategytree"
	mcptoolsDir = "internal/mcptools"

	configPkg      = "config"
	providerPkg    = "provider"
	strategyPkg    = "strategytree"
	mcptoolsPkg    = "mcptools"
	configTypeName = "Config"
)

// outRoot is the generated docs root; -o redirects it (the drift checker
// regenerates into a temp directory and diffs against the committed pages).
var outRoot = "docs/config"

// field describes one struct field as parsed from the source.
type field struct {
	name  string // Go field name
	typeS string // type expression as written in source
	json  string // JSON name from the struct tag (without options)
	doc   string // doc comment above the field
	file  string // file the field is declared in
	line  int    // declaration line
}

// typeInfo describes one struct type (or type alias) as parsed from source.
type typeInfo struct {
	name    string
	pkg     string // package base name: config, provider, strategytree
	file    string
	line    int
	doc     string
	fields  []field
	aliasOf string // for `type X = pkg.Y`: the target type expression
	isAlias bool
}

// registry holds every struct type and type alias in the parsed packages,
// keyed by "pkg.Name".
type registry struct {
	byKey map[string]*typeInfo
	// extensions are the extension-backed top-level config keys: real
	// config-file JSON keys that round-trip through Config.Extensions
	// instead of a first-class Config field, discovered from the typed
	// accessors that index Extensions (e.g. key_groups -> []KeyGroup).
	extensions []extensionRef
}

// extensionRef is one extension-backed top-level config key and the
// struct type its records decode into.
type extensionRef struct {
	key       string   // top-level JSON key, e.g. "key_groups"
	constName string   // the *ExtensionKey const declaring it
	typeExpr  string   // accessor type expression, e.g. "[]KeyGroup"
	typeName  string   // resolved struct type name
	typePkg   string   // resolved struct type package
	accessors []string // Config methods indexing Extensions for this key
	file      string   // file declaring the const
	line      int      // line declaring the const
}

// userRef is one reference to a type from another type's field.
type userRef struct {
	ownerType string // owner type name (e.g. "Config" or "ProviderConfig")
	ownerPkg  string
	field     string
	// targetType/targetPkg are the type this field points at; the
	// target's page lists the owner under "Used by".
	targetType string
	targetPkg  string
	// page is the markdown file, relative to docs/config/types/, that
	// documents the owner field: a field page for a top-level Config
	// field, otherwise the owner type page.
	page string
}

func main() {
	flag.StringVar(&outRoot, "o", "docs/config", "output root for the generated docs")
	flag.Parse()
	// GEN_CONFIG_DOCS_OUT lets the drift checker redirect the output
	// without fighting `go run`'s own -o build flag.
	if v := os.Getenv("GEN_CONFIG_DOCS_OUT"); v != "" {
		outRoot = v
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gen-config-docs:", err)
		os.Exit(1)
	}
}

func run() error {
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	configType, ok := reg.byKey[configPkg+"."+configTypeName]
	if !ok {
		return fmt.Errorf("config.Config struct not found in %s", configDir)
	}

	// Reachability from Config: the types this reference must document.
	reachable := map[string]*typeInfo{}
	users := make([]userRef, 0)
	order := make([]*typeInfo, 0, 8)
	seen := map[string]bool{}
	var walk func(t *typeInfo)
	walk = func(t *typeInfo) {
		key := t.pkg + "." + t.name
		if seen[key] {
			return
		}
		seen[key] = true
		reachable[key] = t
		order = append(order, t)
		for _, f := range t.fields {
			target, ok := reg.resolve(f.typeS, t.pkg)
			if !ok {
				continue
			}
			// Record the reverse edge for the target's page. Page links are
			// relative to docs/config/types/: a top-level Config field
			// lives in ../fields/<name>.md, any other owner in its own
			// type page next door.
			ownerPage := t.name + ".md"
			if t.name == configTypeName {
				ownerPage = "../fields/" + f.name + ".md"
			}
			users = append(users, userRef{ownerType: t.name, ownerPkg: t.pkg, field: f.name, targetType: target.name, targetPkg: target.pkg, page: ownerPage})
			walk(target)
		}
	}
	walk(configType)
	// Extension-backed top-level keys (Config.Extensions round-trip,
	// typed accessors) are real config-file keys: their record types
	// are documented exactly like field-reachable types.
	for _, ext := range reg.extensions {
		if target, ok := reg.byKey[ext.typePkg+"."+ext.typeName]; ok {
			walk(target)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].name == configTypeName {
			return true
		}
		if order[j].name == configTypeName {
			return false
		}
		if order[i].pkg != order[j].pkg {
			return order[i].pkg < order[j].pkg
		}
		return order[i].name < order[j].name
	})

	// Defaults from the runtime values, keyed "Type.Field".
	defaults, err := buildFieldDefaults(reg, configType)
	if err != nil {
		return err
	}

	// Prepare output directories: they contain only generated output.
	fieldsDir := filepath.Join(outRoot, "fields")
	typesDir := filepath.Join(outRoot, "types")
	for _, d := range []string{outRoot, fieldsDir, typesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	// Remove stale pages first so a deleted config key/type cannot leave
	// a phantom page behind.
	plannedTypes := make(map[string]bool, len(order))
	for _, t := range order {
		plannedTypes[t.name] = true
	}
	plannedFields := make(map[string]bool, len(configType.fields))
	for _, f := range configType.fields {
		plannedFields[f.name] = true
	}
	if err := cleanGeneratedDir(fieldsDir, plannedFields); err != nil {
		return err
	}
	if err := cleanGeneratedDir(typesDir, plannedTypes); err != nil {
		return err
	}
	for _, d := range []string{fieldsDir, typesDir} {
		entries, err := os.ReadDir(d)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
				if err := os.Remove(filepath.Join(d, e.Name())); err != nil {
					return err
				}
			}
		}
	}

	// Type pages (including the aliased/external types).
	for _, t := range order {
		path := filepath.Join(typesDir, t.name+".md")
		doc := renderTypePage(t, reg, defaults, users)
		if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
			return err
		}
	}

	// Field pages, in Config declaration order (top-level only).
	for _, f := range configType.fields {
		path := filepath.Join(fieldsDir, f.name+".md")
		doc := renderFieldPage(f, configType, reg, defaults)
		if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
			return err
		}
	}

	// Index (last, so it can summarise the pages just written).
	if err := os.WriteFile(filepath.Join(outRoot, "index.md"), []byte(renderIndex(configType, reg, reachable, defaults)), 0o644); err != nil {
		return err
	}

	fmt.Printf("gen-config-docs: wrote index + %d field pages + %d type pages (config + aliased/external) to %s\n",
		len(configType.fields), len(order), outRoot)
	return nil
}

// loadRegistry parses the config, provider and strategytree packages and
// resolves aliases (e.g. config.ProviderConfig = provider.ProviderConfig).
// It also records which types have a Validate() method.
func loadRegistry() (*registry, error) {
	fset := token.NewFileSet()
	reg := &registry{byKey: map[string]*typeInfo{}}
	validators := map[string]bool{}
	// Extension-key discovery (config package only): *ExtensionKey
	// string consts plus the Config methods that index Extensions with
	// them. Resolved after every file is parsed, so a const and its
	// accessor may live in different files.
	type constDecl struct {
		value string
		file  string
		line  int
	}
	extConsts := map[string]constDecl{}
	type accessorDecl struct {
		method    string
		indexName string // const ident used as the Extensions index
		indexLit  string // string literal used as the Extensions index
		typeExprs []string
	}
	var accessors []accessorDecl
	addFile := func(pkg string, files []*ast.File) {
		for _, file := range files {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					if d.Tok == token.CONST && pkg == configPkg {
						for _, spec := range d.Specs {
							vs, ok := spec.(*ast.ValueSpec)
							if !ok {
								continue
							}
							for i, name := range vs.Names {
								if !strings.HasSuffix(name.Name, "ExtensionKey") || i >= len(vs.Values) {
									continue
								}
								lit, ok := vs.Values[i].(*ast.BasicLit)
								if !ok || lit.Kind != token.STRING {
									continue
								}
								if v, err := strconv.Unquote(lit.Value); err == nil {
									extConsts[name.Name] = constDecl{value: v, file: fset.Position(file.Pos()).Filename, line: fset.Position(name.Pos()).Line}
								}
							}
						}
						continue
					}
					if d.Tok != token.TYPE {
						continue
					}
					for _, spec := range d.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok {
							continue
						}
						ti := &typeInfo{
							name: ts.Name.Name,
							pkg:  pkg,
							file: fset.Position(file.Pos()).Filename,
							line: fset.Position(ts.Pos()).Line,
						}
						if ts.Doc != nil {
							ti.doc = commentText(ts.Doc)
						} else if d.Doc != nil {
							ti.doc = commentText(d.Doc)
						}
						switch t := ts.Type.(type) {
						case *ast.StructType:
							ti.fields = parseFields(fset, file, t)
						case *ast.Ident, *ast.SelectorExpr:
							// Type alias: `type X = pkg.Y` (or a local alias).
							ti.aliasOf = exprString(ts.Type)
							ti.isAlias = true
						default:
							// Non-struct, non-alias declaration: not a documented type.
							continue
						}
						reg.byKey[pkg+"."+ti.name] = ti
					}
				case *ast.FuncDecl:
					if d.Recv == nil || len(d.Recv.List) == 0 {
						continue
					}
					recv := d.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					id, ok := recv.(*ast.Ident)
					if !ok {
						continue
					}
					if d.Name.Name == "Validate" {
						validators[pkg+"."+id.Name] = true
					}
					// A Config method indexing Extensions is a typed
					// accessor for an extension-backed top-level key.
					if pkg != configPkg || id.Name != configTypeName || d.Body == nil {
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
						rec := accessorDecl{method: d.Name.Name, typeExprs: exprs}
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
	for _, dir := range []string{configDir, providerDir, strategyDir, mcptoolsDir} {
		pkgs, err := parser.ParseDir(fset, dir, func(info os.FileInfo) bool {
			return !strings.HasSuffix(info.Name(), "_test.go") && strings.HasSuffix(info.Name(), ".go")
		}, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", dir, err)
		}
		for pkgName, pkg := range pkgs {
			var files []*ast.File
			for _, f := range pkg.Files {
				files = append(files, f)
			}
			base := ""
			switch pkgName {
			case "config":
				base = configPkg
			case "provider":
				base = providerPkg
			case "strategytree":
				base = strategyPkg
			case "mcptools":
				base = mcptoolsPkg
			}
			if base == "" {
				continue
			}
			addFile(base, files)
		}
	}
	// Resolve the extension-backed keys: each accessor's signature
	// names the record type the key decodes into.
	byKey := map[string]*extensionRef{}
	for _, acc := range accessors {
		key, constName := acc.indexLit, ""
		var decl constDecl
		if acc.indexName != "" {
			c, ok := extConsts[acc.indexName]
			if !ok {
				continue
			}
			key, constName, decl = c.value, acc.indexName, c
		}
		if key == "" {
			continue
		}
		for _, expr := range acc.typeExprs {
			target, ok := reg.resolve(expr, configPkg)
			if !ok || target.isAlias {
				continue
			}
			id := key + "\x00" + target.pkg + "." + target.name
			ref, seen := byKey[id]
			if !seen {
				ref = &extensionRef{key: key, constName: constName, typeExpr: expr, typeName: target.name, typePkg: target.pkg, file: decl.file, line: decl.line}
				byKey[id] = ref
			}
			found := false
			for _, m := range ref.accessors {
				if m == acc.method {
					found = true
				}
			}
			if !found {
				ref.accessors = append(ref.accessors, acc.method)
			}
		}
	}
	for _, ref := range byKey {
		reg.extensions = append(reg.extensions, *ref)
	}
	sort.Slice(reg.extensions, func(i, j int) bool {
		if reg.extensions[i].key != reg.extensions[j].key {
			return reg.extensions[i].key < reg.extensions[j].key
		}
		return reg.extensions[i].typeName < reg.extensions[j].typeName
	})
	for i := range reg.extensions {
		sort.Strings(reg.extensions[i].accessors)
	}
	validatorTypes = validators
	return reg, nil
}

// resolve resolves a type expression to the struct/alias it denotes,
// following pointers, arrays, slices and maps to their element type and
// following type aliases across packages.
func (r *registry) resolve(typeS, fromPkg string) (*typeInfo, bool) {
	base := strings.TrimSpace(typeS)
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
			// map[K]V or [N]T / [...]T: take the type after the first ']'.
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
		t, ok := r.byKey[base]
		return t, ok
	}
	// Unqualified: prefer the declaring package, then the others.
	candidates := []string{fromPkg, configPkg, providerPkg, strategyPkg, mcptoolsPkg}
	for _, pkg := range candidates {
		t, ok := r.byKey[pkg+"."+base]
		if !ok {
			continue
		}
		if t.isAlias {
			if target, ok := r.lookupAlias(t); ok {
				return target, true
			}
			return nil, false
		}
		return t, true
	}
	return nil, false
}

// lookupAlias follows an alias to its target (qualified or same-package).
func (r *registry) lookupAlias(t *typeInfo) (*typeInfo, bool) {
	target := strings.TrimSpace(t.aliasOf)
	if target == "" {
		return nil, false
	}
	if strings.Contains(target, ".") {
		got, ok := r.byKey[target]
		return got, ok
	}
	for _, pkg := range []string{t.pkg, configPkg, providerPkg, strategyPkg, mcptoolsPkg} {
		if got, ok := r.byKey[pkg+"."+target]; ok {
			return got, true
		}
	}
	return nil, false
}

// parseFields extracts the real JSON fields of a struct: exported fields
// with a json tag other than "-". Unexported fields and json:"-" are
// implementation detail, not config keys.
func parseFields(fset *token.FileSet, file *ast.File, st *ast.StructType) []field {
	out := make([]field, 0, len(st.Fields.List))
	for _, fld := range st.Fields.List {
		if len(fld.Names) == 0 {
			// Embedded field: not a named config key in the generated
			// reference (no embedded structs in the config types).
			continue
		}
		if fld.Tag == nil {
			// No struct tag: not part of the JSON config surface.
			continue
		}
		tag := reflect.StructTag(strings.Trim(fld.Tag.Value, "`"))
		jsonName := tag.Get("json")
		// json:"-" is not a config key: it is implementation detail
		// (Config.Extensions holds unknown fields that MarshalJSON
		// re-emits as top-level keys). A page for it would be a
		// phantom row — every documented row must be a real JSON field.
		if jsonName == "" || jsonName == "-" {
			continue
		}
		if fld.Names[0].Name[0] < 'A' || fld.Names[0].Name[0] > 'Z' {
			// Unexported field: internal sync state, not a config key.
			continue
		}
		typeS := exprString(fld.Type)
		jsonNameOnly := jsonName
		if i := strings.Index(jsonNameOnly, ","); i >= 0 {
			jsonNameOnly = jsonNameOnly[:i]
		}
		for _, name := range fld.Names {
			pos := fset.Position(name.Pos())
			out = append(out, field{
				name:  name.Name,
				typeS: typeS,
				json:  jsonNameOnly,
				doc:   commentText(fld.Doc),
				file:  pos.Filename,
				line:  pos.Line,
			})
		}
	}
	return out
}

// exprString renders a type expression as written, including maps
// (map[string]string, map[string]map[string]float64) and interfaces, so
// docs never contain go/ast type names such as *ast.MapType.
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
	case *ast.Ellipsis:
		return "..." + exprString(e.Elt)
	case *ast.MapType:
		return "map[" + exprString(e.Key) + "]" + exprString(e.Value)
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

// commentText joins a doc comment into one paragraph.
func commentText(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	var lines []string
	for _, c := range cg.List {
		t := c.Text
		t = strings.TrimPrefix(t, "//")
		t = strings.TrimPrefix(t, "/")
		t = strings.TrimRight(t, "\n")
		lines = append(lines, strings.TrimSpace(t))
	}
	return strings.Join(lines, " ")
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

// buildFieldDefaults walks Config and records the documented default for
// every reachable "Type.Field", looking the value up in the runtime JSON.
// Slice/map element defaults are not materialised (they are empty/nil by
// default); nested structs are.
func buildFieldDefaults(reg *registry, root *typeInfo) (map[string]string, error) {
	jsonRoot, err := defaultsRoot()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var walk func(t *typeInfo, prefix []string)
	walk = func(t *typeInfo, prefix []string) {
		for _, f := range t.fields {
			path := append(append([]string{}, prefix...), f.json)
			key := t.name + "." + f.name
			if _, exists := out[key]; exists {
				// Already recorded from an earlier (non-nil) use.
			} else if t.name == configTypeName && f.name == "DataDir" {
				// Machine-specific: document the platform rule, not the
				// absolute path of the machine generating the docs.
				out[key] = "platform default (see DefaultDataDir)"
			} else {
				out[key] = formatDefault(lookupPath(jsonRoot, path))
			}
			// Recurse into structs, but not into slice/map elements
			// (an empty default slice/map has no element defaults).
			if strings.HasPrefix(f.typeS, "[]") || strings.HasPrefix(f.typeS, "map[") || strings.HasPrefix(f.typeS, "[") {
				continue
			}
			if target, ok := reg.resolve(f.typeS, t.pkg); ok {
				walk(target, path)
			}
		}
	}
	walk(root, nil)
	return out, nil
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

// renderTypePage renders one type page, including aliased/external types.
func renderTypePage(t *typeInfo, reg *registry, defaults map[string]string, users []userRef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Type `%s`\n\n", t.name)
	fmt.Fprintf(&b, "Source: `%s` — generated by `scripts/gen-config-docs.go` from the config\n", relativeFile(t.file))
	b.WriteString("source; regenerate after any config change, do not hand-edit:\n\n")
	b.WriteString("```sh\ngo run scripts/gen-config-docs.go\n```\n\n")
	if t.isAlias {
		fmt.Fprintf(&b, "This is a type alias: `%s` is declared as `%s` in %s.\n\n",
			t.pkg+"."+t.name, t.aliasOf, relativeFile(t.file))
	}
	// Note when a config alias points at this type.
	for _, other := range reg.byKey {
		if other.isAlias && other.aliasOf == t.pkg+"."+t.name && other.pkg == configPkg {
			fmt.Fprintf(&b, "`config.%s` is an alias for this type (see %s line %d).\n\n",
				other.name, relativeFile(other.file), other.line)
		}
	}
	if t.doc != "" {
		b.WriteString("## Description\n\n")
		b.WriteString(paragraphs(t.doc))
		b.WriteString("\n\n")
	}
	b.WriteString("## Defined in\n\n")
	fmt.Fprintf(&b, "%s line %d\n\n", relativeFile(t.file), t.line)

	if len(t.fields) == 0 {
		b.WriteString("This struct has no fields.\n\n")
	} else {
		b.WriteString("## Fields\n\n")
		b.WriteString("| Field | Type | JSON | Default | Description |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, f := range t.fields {
			typeCell := "`" + escapeTableCell(f.typeS) + "`"
			if target, ok := reg.resolve(f.typeS, t.pkg); ok && isStructType(f.typeS) {
				typeCell = "[`" + escapeTableCell(f.typeS) + "`](" + target.name + ".md)"
			}
			def := defaults[t.name+"."+f.name]
			if def == "" {
				def = "zero value (omitted from the default JSON)"
			}
			fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s | %s |\n",
				escapeTableCell(f.name), typeCell, escapeTableCell(f.json), def, escapeTableCell(shortDoc(f.doc)))
		}
		b.WriteString("\n")
	}

	// Users of this type (who references it in a field).
	var mine []userRef
	for _, u := range users {
		if u.targetType == t.name && u.targetPkg == t.pkg {
			mine = append(mine, u)
		}
	}
	// Dedupe while preserving order.
	seen := map[string]bool{}
	dedup := mine[:0]
	for _, u := range mine {
		k := u.ownerType + "." + u.field
		if seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, u)
	}
	mine = dedup
	if len(mine) > 0 {
		b.WriteString("## Used by\n\n")
		b.WriteString("Referenced as a field type by:\n\n")
		for _, u := range mine {
			b.WriteString(fmt.Sprintf("- [`%s.%s`](%s) — field `%s`\n", u.ownerType, u.field, u.page, u.field))
		}
		b.WriteString("\n")
	}

	// Storage, when this type backs an extension-backed top-level key.
	for _, ext := range reg.extensions {
		if ext.typeName != t.name || ext.typePkg != t.pkg {
			continue
		}
		b.WriteString("## Storage\n\n")
		fmt.Fprintf(&b, "Stored under the top-level `%s` JSON key in the config file. The\n", ext.key)
		b.WriteString("key round-trips through `Config.Extensions` (there is no first-class\n")
		b.WriteString("`config.Config` field for it yet); read and write it through the\n")
		accs := make([]string, 0, len(ext.accessors))
		for _, m := range ext.accessors {
			accs = append(accs, "`Config."+m+"()`")
		}
		fmt.Fprintf(&b, "typed accessors %s. The key is declared by `%s`\n", strings.Join(accs, " / "), ext.constName)
		fmt.Fprintf(&b, "(%s line %d).\n\n", relativeFile(ext.file), ext.line)
	}

	// Validation link, when the type has a Validate method.
	if hasValidate(t) {
		b.WriteString("## Validation\n\n")
		b.WriteString("Validated by `Validate()` — see [VALIDATION.md](../VALIDATION.md) for the rules.\n\n")
	}

	b.WriteString("---\n*Generated page. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*\n")
	return b.String()
}

// hasValidate reports whether the type has a Validate method in the parsed
// packages (checked by a separate scan cached in the registry via the
// package-level validator set).
func hasValidate(t *typeInfo) bool {
	return validatorTypes[t.pkg+"."+t.name]
}

// validatorTypes is filled by loadRegistry; it maps "pkg.Name" to true when
// that type has a Validate() method.
var validatorTypes = map[string]bool{}

// renderFieldPage renders one top-level Config field page.
func renderFieldPage(f field, owner *typeInfo, reg *registry, defaults map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Config field: `%s`\n\n", f.name)
	b.WriteString("Parent: [`config.Config`](../index.md) — source `")
	b.WriteString(relativeFile(f.file))
	b.WriteString("` — generated by `scripts/gen-config-docs.go` from the config\n")
	b.WriteString("source; regenerate after any config change, do not hand-edit:\n\n")
	b.WriteString("```sh\ngo run scripts/gen-config-docs.go\n```\n\n")
	b.WriteString("## JSON\n\n")
	fmt.Fprintf(&b, "`%s`\n\n", f.json)
	b.WriteString("## Type\n\n")
	typeCell := "`" + escapeTableCell(f.typeS) + "`"
	if target, ok := reg.resolve(f.typeS, owner.pkg); ok && isStructType(f.typeS) {
		typeCell = "[`" + escapeTableCell(f.typeS) + "](../types/" + target.name + ".md)"
	}
	b.WriteString(typeCell)
	b.WriteString("\n\n")
	b.WriteString("## Default\n\n")
	if def := defaults["Config."+f.name]; def != "" {
		b.WriteString(def)
	} else {
		b.WriteString("zero value (omitted from the default JSON)")
	}
	b.WriteString("\n\n")
	b.WriteString("## Description\n\n")
	if f.doc != "" {
		b.WriteString(paragraphs(f.doc))
	} else {
		b.WriteString("_(no doc comment)_")
	}
	b.WriteString("\n\n")
	if target, ok := reg.resolve(f.typeS, owner.pkg); ok && isStructType(f.typeS) {
		b.WriteString("## Type page\n\n")
		fmt.Fprintf(&b, "See [`%s`](../types/%s.md) for the fields of this type.\n\n", target.name, target.name)
	}
	b.WriteString("## Declared in\n\n")
	fmt.Fprintf(&b, "%s line %d\n\n", relativeFile(f.file), f.line)
	b.WriteString("---\n*Generated page. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*\n")
	return b.String()
}

// isStructType reports whether a type expression denotes a struct (not a
// slice, map, array or pointer-to-scalar). Pointers to structs count.
func isStructType(typeS string) bool {
	t := strings.TrimSpace(typeS)
	for strings.HasPrefix(t, "*") {
		t = strings.TrimPrefix(t, "*")
	}
	if strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") || strings.HasPrefix(t, "[") {
		return false
	}
	// A named non-struct type (e.g. a string alias) is not a struct page;
	// the caller resolves it, so this is only about containers.
	return true
}

func renderIndex(configType *typeInfo, reg *registry, reachable map[string]*typeInfo, defaults map[string]string) string {
	var b strings.Builder
	b.WriteString("# Codvian Router — configuration reference\n\n")
	b.WriteString("Generated from `internal/config` (and the aliased/external types it\n")
	b.WriteString("references) by `scripts/gen-config-docs.go` — do not hand-edit;\n")
	b.WriteString("regenerate after any config change:\n\n")
	b.WriteString("```sh\ngo run scripts/gen-config-docs.go\n```\n\n")
	b.WriteString("The router's configuration is a single `config.Config` value loaded from the\n")
	b.WriteString("JSON config file (`internal/config/config.go`, `Load`/`Validate`). Every page\n")
	b.WriteString("below is derived straight from the code — field names, JSON tags, types,\n")
	b.WriteString("defaults and doc comments are parsed from the source, and the default\n")
	b.WriteString("column comes from the runtime `DefaultConfig` values, so the reference\n")
	b.WriteString("cannot drift from the implementation.\n\n")
	b.WriteString("`json:\"-\"` fields are implementation detail and are intentionally not\n")
	b.WriteString("pages or rows: every row here is a real JSON field. Top-level keys that\n")
	b.WriteString("round-trip through `Config.Extensions` behind typed accessors are real\n")
	b.WriteString("config-file keys and are documented under \"Extension-backed top-level\n")
	b.WriteString("keys\" below; only wholly unknown keys pass through undocumented.\n\n")
	b.WriteString("## Top-level fields of `config.Config`\n\n")
	b.WriteString("| Field | JSON | Type | Default | Declared in |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, f := range configType.fields {
		typeCell := "`" + escapeTableCell(f.typeS) + "`"
		if target, ok := reg.resolve(f.typeS, configPkg); ok && isStructType(f.typeS) {
			typeCell = "[`" + escapeTableCell(f.typeS) + "](types/" + target.name + ".md)"
		}
		def := defaults["Config."+f.name]
		if def == "" {
			def = "zero value (omitted from the default JSON)"
		}
		fmt.Fprintf(&b, "| [`%s`](fields/%s.md) | `%s` | %s | %s | %s:%d |\n",
			f.name, f.name, f.json, typeCell, def, relativeFile(f.file), f.line)
	}
	if len(reg.extensions) > 0 {
		b.WriteString("\n## Extension-backed top-level keys\n\n")
		b.WriteString("Some top-level JSON keys are not `config.Config` fields: they round-trip\n")
		b.WriteString("through `Config.Extensions` and are read through typed accessors. They\n")
		b.WriteString("are real config-file keys and are documented here like any other.\n\n")
		b.WriteString("| JSON key | Type | Typed accessors | Declared in |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, ext := range reg.extensions {
			accs := make([]string, 0, len(ext.accessors))
			for _, m := range ext.accessors {
				accs = append(accs, "`Config."+m+"()`")
			}
			fmt.Fprintf(&b, "| `%s` | [`%s`](types/%s.md) | %s | %s:%d |\n",
				ext.key, escapeTableCell(ext.typeExpr), ext.typeName, strings.Join(accs, ", "), relativeFile(ext.file), ext.line)
		}
	}
	b.WriteString("\n## Config types\n\n")
	b.WriteString("| Type | Fields | Kind | Declared in |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	names := make([]string, 0, len(reachable))
	for name := range reachable {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if reachable[names[i]].name == configTypeName {
			return true
		}
		if reachable[names[j]].name == configTypeName {
			return false
		}
		if reachable[names[i]].pkg != reachable[names[j]].pkg {
			return reachable[names[i]].pkg < reachable[names[j]].pkg
		}
		return reachable[names[i]].name < reachable[names[j]].name
	})
	for _, name := range names {
		t := reachable[name]
		kind := "config struct"
		if t.pkg != configPkg {
			kind = t.pkg + " type"
		}
		if t.isAlias {
			kind = "alias"
		}
		fmt.Fprintf(&b, "| [`%s`](types/%s.md) | %d | %s | %s:%d |\n",
			t.name, t.name, len(t.fields), kind, relativeFile(t.file), t.line)
	}
	b.WriteString("\n## Validation rules\n\n")
	b.WriteString("`Config.Validate` and the `Validate()` methods of the config types enforce\n")
	b.WriteString("the constraints documented in [VALIDATION.md](VALIDATION.md). A config that\n")
	b.WriteString("violates them fails at `Load` with the field named.\n\n")
	b.WriteString("## Regeneration and drift\n\n")
	b.WriteString("`go run scripts/gen-config-docs.go` rewrites `fields/` and `types/` in full.\n")
	b.WriteString("`bash scripts/check-docs-sync.sh` regenerates every generated doc and fails on\n")
	b.WriteString("drift; `go run scripts/check-config-docs.go` additionally checks the census\n")
	b.WriteString("(every real JSON field has exactly one row, no phantom rows), the defaults\n")
	b.WriteString("against the runtime values, and every relative link.\n\n")
	b.WriteString("---\n*All pages generated. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*\n")
	return b.String()
}

func paragraphs(doc string) string { return doc }

func shortDoc(doc string) string {
	line := strings.Split(doc, "\n")[0]
	if len(line) > 90 {
		line = line[:87] + "..."
	}
	return line
}

func escapeTableCell(s string) string {
	return strings.ReplaceAll(s, "|", "\\|")
}

// cleanGeneratedDir removes .md files in dir whose stem is not in planned,
// so the generated tree contains exactly the current pages.
func cleanGeneratedDir(dir string, planned map[string]bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		if planned[strings.TrimSuffix(e.Name(), ".md")] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func relativeFile(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	if strings.HasPrefix(path, "internal/") {
		return path
	}
	return path
}

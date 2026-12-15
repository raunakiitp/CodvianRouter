//go:build ignore

// Command gen-config-docs regenerates docs/config/* from the live
// configuration code (internal/config package):
//
//	docs/config/index.md            index of every config section
//	docs/config/fields/<Field>.md   one page per top-level Config field
//	docs/config/types/<Type>.md     one page per config struct type
//
// The code is the source of truth: field names, JSON tags, types,
// defaults and doc comments are parsed from the source with go/ast —
// nothing here is hand-written, so the pages cannot drift from the
// implementation. fields/ and types/ contain only generated output;
// the generator rewrites them in full on every run.
//
// Regenerate after any config change:
//
//	go run scripts/gen-config-docs.go
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

const configPkg = "internal/config"
const outRoot = "docs/config"

// field describes one struct field as parsed from the source.
type field struct {
	name  string // Go field name
	typeS string // type expression as written in source
	json  string // JSON name from the struct tag (without options)
	tag   string // full json struct tag value
	doc   string // doc comment above the field
	file  string // file the field is declared in
	line  int    // declaration line
}

// structType describes one struct type as parsed from the source.
type structType struct {
	name   string
	doc    string
	file   string
	line   int
	fields []field
}

// defaultValue holds a package-level Default* constant or variable.
type defaultValue struct {
	name string
	val  string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gen-config-docs:", err)
		os.Exit(1)
	}
}

func run() error {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, configPkg, func(info os.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go") && strings.HasSuffix(info.Name(), ".go")
	}, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("parse %s: %w", configPkg, err)
	}
	// ParseDir returns one package per directory; internal/config is one
	// package (all files declare `package config`).
	var pkg *ast.Package
	for _, p := range pkgs {
		pkg = p
		break
	}
	if pkg == nil {
		return fmt.Errorf("no package found in %s", configPkg)
	}

	var configStruct *structType
	types := make(map[string]*structType)
	defaults := make(map[string]string)

	for _, file := range pkg.Files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			switch gen.Tok {
			case token.TYPE:
				for _, spec := range gen.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue // only struct types get pages
					}
					s := &structType{
						name: ts.Name.Name,
						doc:  commentText(gen.Doc),
						file: fset.Position(ts.Pos()).Filename,
						line: fset.Position(ts.Pos()).Line,
					}
					if ts.Doc != nil {
						s.doc = commentText(ts.Doc)
					}
					for _, fld := range st.Fields.List {
						s.fields = append(s.fields, parseField(fset, file, fld)...)
					}
					types[s.name] = s
					if s.name == "Config" {
						configStruct = s
					}
				}
			case token.CONST, token.VAR:
				// defaults are collected in the second pass below
			}
		}
	}

	// Second pass over const/var blocks for defaults (kept separate so
	// we can associate each Default* name with its value).
	for _, file := range pkg.Files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if !strings.HasPrefix(name.Name, "Default") {
						continue
					}
					val := "<default>"
					if i < len(vs.Values) {
						val = litString(vs.Values[i])
					}
					defaults[name.Name] = val
				}
			}
		}
	}

	if configStruct == nil {
		return fmt.Errorf("config.Config struct not found in %s", configPkg)
	}

	// Prepare output directories: they contain only generated output.
	fieldsDir := filepath.Join(outRoot, "fields")
	typesDir := filepath.Join(outRoot, "types")
	for _, d := range []string{outRoot, fieldsDir, typesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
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

	// Type pages (sorted for deterministic output).
	typeNames := make([]string, 0, len(types))
	for name := range types {
		typeNames = append(typeNames, name)
	}
	sort.Strings(typeNames)
	for _, name := range typeNames {
		path := filepath.Join(typesDir, name+".md")
		if err := os.WriteFile(path, []byte(renderTypePage(name, types[name], configPkg, defaults, types)), 0o644); err != nil {
			return err
		}
	}

	// Field pages, in Config declaration order.
	for _, f := range configStruct.fields {
		path := filepath.Join(fieldsDir, f.name+".md")
		if err := os.WriteFile(path, []byte(renderFieldPage(f, configPkg, defaults, types)), 0o644); err != nil {
			return err
		}
	}

	// Index.
	if err := os.WriteFile(filepath.Join(outRoot, "index.md"), []byte(renderIndex(configStruct, types)), 0o644); err != nil {
		return err
	}

	fmt.Printf("gen-config-docs: wrote index + %d field pages + %d type pages to %s\n",
		len(configStruct.fields), len(typeNames), outRoot)
	return nil
}

func parseField(fset *token.FileSet, file *ast.File, fld *ast.Field) []field {
	out := make([]field, 0, len(fld.Names))
	jsonTag := ""
	doc := commentText(fld.Doc)
	if fld.Tag == nil {
		// No struct tag: not part of the config surface.
		return nil
	}
	tag := reflect.StructTag(strings.Trim(fld.Tag.Value, "`"))
	jsonTag = tag.Get("json")
	if fld.Names[0].Name[0] < 'A' || fld.Names[0].Name[0] > 'Z' {
		// Unexported field (e.g. pricesMu, routingMu): internal sync
		// state, not a config key — skip everywhere.
		return nil
	}
	jsonName := jsonTag
	if i := strings.Index(jsonName, ","); i >= 0 {
		jsonName = jsonName[:i]
	}
	typeS := exprString(fld.Type)
	for _, name := range fld.Names {
		pos := fset.Position(name.Pos())
		out = append(out, field{
			name:  name.Name,
			typeS: typeS,
			json:  jsonName,
			tag:   jsonTag,
			doc:   doc,
			file:  pos.Filename,
			line:  pos.Line,
		})
	}
	return out
}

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

func litString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Value
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprString(e)
	default:
		return fmt.Sprintf("%T", e)
	}
}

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
	case *ast.ParenExpr:
		return "(" + exprString(e.X) + ")"
	default:
		return fmt.Sprintf("%T", e)
	}
}

// baseTypeName returns the bare type name for a type expression:
// *RoutingConfig -> RoutingConfig, []GatewayKey -> GatewayKey, etc.
func baseTypeName(typeS string) string {
	for _, ch := range []string{"*", "[]", "map["} {
		typeS = strings.TrimPrefix(typeS, ch)
	}
	typeS = strings.TrimSuffix(typeS, "]")
	for i := 0; i < len(typeS); i++ {
		if typeS[i] == '.' || typeS[i] == '[' || typeS[i] == '*' {
			typeS = typeS[i+1:]
			i = -1
		}
	}
	return typeS
}

func renderTypePage(name string, s *structType, configPkg string, defaults map[string]string, types map[string]*structType) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Type `%s`\n\n", name))
	b.WriteString("Source: `")
	b.WriteString(relativeFile(s.file))
	b.WriteString("` — generated by `scripts/gen-config-docs.go` from the config\n")
	b.WriteString("source; regenerate after any config change, do not hand-edit:\n\n")
	b.WriteString("```sh\ngo run scripts/gen-config-docs.go\n```\n\n")
	if s.doc != "" {
		b.WriteString("## Description\n\n")
		b.WriteString(paragraphs(s.doc))
		b.WriteString("\n\n")
	}
	b.WriteString("## Defined in\n\n")
	b.WriteString(fmt.Sprintf("%s line %d\n\n", relativeFile(s.file), s.line))
	if len(s.fields) == 0 {
		b.WriteString("This struct has no fields.\n\n")
	} else {
		b.WriteString("## Fields\n\n")
		b.WriteString("| Field | Type | JSON | Description |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, f := range s.fields {
			b.WriteString(fmt.Sprintf("| `%s` | `%s` | `%s` | %s |\n",
				escapeTableCell(f.name), escapeTableCell(f.typeS),
				escapeTableCell(f.json), escapeTableCell(shortDoc(f.doc))))
		}
		b.WriteString("\n")
	}
	usedBy := usedByTypes(name, types)
	if len(usedBy) > 0 {
		b.WriteString("## Used by\n\n")
		b.WriteString("Referenced as a field type by:\n\n")
		for _, u := range usedBy {
			b.WriteString(fmt.Sprintf("- [`%s.%s`](%s) — field `%s`\n",
				u.owner, u.field, fieldPageAnchor(u.owner, u.field), u.field))
		}
		b.WriteString("\n")
	}
	b.WriteString("---\n*Generated page. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*\n")
	return b.String()
}

func renderFieldPage(f field, configPkg string, defaults map[string]string, types map[string]*structType) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Config field: `%s`\n\n", f.name))
	b.WriteString("Parent: [`config.Config`](index.md) — source `")
	b.WriteString(relativeFile(f.file))
	b.WriteString("` — generated by `scripts/gen-config-docs.go` from the config\n")
	b.WriteString("source; regenerate after any config change, do not hand-edit:\n\n")
	b.WriteString("```sh\ngo run scripts/gen-config-docs.go\n```\n\n")
	b.WriteString("## JSON\n\n")
	b.WriteString(fmt.Sprintf("`\"%s\"`\n\n", f.json))
	b.WriteString("## Type\n\n")
	b.WriteString(fmt.Sprintf("`%s`\n\n", f.typeS))
	b.WriteString("## Default\n\n")
	def := defaultText(f, defaults)
	b.WriteString(def)
	b.WriteString("\n\n")
	b.WriteString("## Description\n\n")
	if f.doc != "" {
		b.WriteString(paragraphs(f.doc))
	} else {
		b.WriteString("_(no doc comment)_")
	}
	b.WriteString("\n\n")
	base := baseTypeName(f.typeS)
	if _, ok := types[base]; ok {
		b.WriteString("## Type page\n\n")
		b.WriteString(fmt.Sprintf("See [`%s`](%s) for the fields of this type.\n\n", base, typePageAnchor(base)))
	}
	b.WriteString("## Declared in\n\n")
	b.WriteString(fmt.Sprintf("%s line %d\n\n", relativeFile(f.file), f.line))
	b.WriteString("---\n*Generated page. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*\n")
	return b.String()
}

func defaultText(f field, defaults map[string]string) string {
	base := baseTypeName(f.typeS)
	if def, ok := defaults["Default"+f.name]; ok {
		return fmt.Sprintf("`%s` (constant `Default%s` in the package)", def, f.name)
	}
	if def, ok := defaults[base]; ok {
		return fmt.Sprintf("zero value; `Default%s` = `%s` in the package", base, def)
	}
	switch {
	case strings.HasPrefix(f.typeS, "*"):
		return "nil (no `Default` constant declares a non-zero default)"
	case strings.HasPrefix(f.typeS, "[]"):
		return "nil (no `Default` constant declares a non-zero default)"
	case strings.HasPrefix(f.typeS, "map["):
		return "nil (no `Default` constant declares a non-zero default)"
	default:
		return "the Go zero value for `" + f.typeS + "`"
	}
}

func renderIndex(configStruct *structType, types map[string]*structType) string {
	var b strings.Builder
	b.WriteString("# Codvian Router — configuration reference\n\n")
	b.WriteString("Generated from `internal/config` by `scripts/gen-config-docs.go` — do not\n")
	b.WriteString("hand-edit; regenerate after any config change:\n\n")
	b.WriteString("```sh\ngo run scripts/gen-config-docs.go\n```\n\n")
	b.WriteString("The router's configuration is a single `config.Config` value loaded from the\n")
	b.WriteString("JSON config file (`internal/config/config.go`, `Load`/`Validate`). Every page\n")
	b.WriteString("below is derived straight from the code — field names, JSON tags, types,\n")
	b.WriteString("defaults and doc comments are parsed from the source, so the reference\n")
	b.WriteString("cannot drift from the implementation.\n\n")
	b.WriteString("## Top-level fields of `config.Config`\n\n")
	b.WriteString("| Field | JSON | Type | Declared in |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, f := range configStruct.fields {
		b.WriteString(fmt.Sprintf("| [`%s`](fields/%s.md) | `\"%s\"` | `%s` | %s:%d |\n",
			f.name, f.name, f.json, f.typeS, relativeFile(f.file), f.line))
	}
	b.WriteString("\n")
	b.WriteString("## Config types\n\n")
	b.WriteString("| Type | Fields | Declared in |\n")
	b.WriteString("| --- | --- | --- |\n")
	typeNames := make([]string, 0, len(types))
	for name := range types {
		typeNames = append(typeNames, name)
	}
	sort.Strings(typeNames)
	for _, name := range typeNames {
		s := types[name]
		b.WriteString(fmt.Sprintf("| [`%s`](types/%s.md) | %d | %s:%d |\n",
			name, name, len(s.fields), relativeFile(s.file), s.line))
	}
	b.WriteString("\n---\n*All pages generated. Regenerate with `go run scripts/gen-config-docs.go`. Not hand-edited.*\n")
	return b.String()
}

// usedByTypes returns (owner struct, field name) pairs whose field type
// resolves to the given type name.
func usedByTypes(name string, types map[string]*structType) []struct {
	owner, field string
} {
	var out []struct {
		owner, field string
	}
	for owner, s := range types {
		for _, f := range s.fields {
			if baseTypeName(f.typeS) == name {
				out = append(out, struct{ owner, field string }{owner, f.name})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].owner != out[j].owner {
			return out[i].owner < out[j].owner
		}
		return out[i].field < out[j].field
	})
	return out
}

func fieldPageAnchor(owner, field string) string {
	if owner == "Config" {
		return "../index.md"
	}
	return "../types/" + owner + ".md"
}

func typePageAnchor(name string) string {
	return "types/" + name + ".md"
}

func relativeFile(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	if strings.HasPrefix(path, configPkg+"/") {
		return path
	}
	return path
}

func paragraphs(doc string) string {
	out := strings.ReplaceAll(doc, "\n\n", "\n\n")
	return out
}

func shortDoc(doc string) string {
	// First sentence/line, truncated for the table.
	line := strings.Split(doc, "\n")[0]
	if len(line) > 90 {
		line = line[:87] + "..."
	}
	return line
}

func escapeTableCell(s string) string {
	return strings.ReplaceAll(s, "|", "\\|")
}

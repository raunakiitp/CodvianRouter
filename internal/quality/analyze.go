// Package quality holds the measurement primitives behind the G43
// quality-gate system: cyclomatic complexity, line-based duplication and
// the baseline comparison logic. Every number a gate reports comes from
// one of these functions so the methodology is stated in code, not in a
// report.
package quality

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ComplexityRule documents the exact formula the complexity gate uses.
const ComplexityRule = "cyclomatic complexity = 1 + one per if, for, range, each non-default case clause, each non-default select comm clause, and each && / || operand; function literals are counted inside their enclosing function. Only production .go files (_test.go excluded) are measured."

// FuncComplexity is the complexity of one function declaration.
type FuncComplexity struct {
	File       string `json:"file"`
	Func       string `json:"func"`
	Line       int    `json:"line"`
	Complexity int    `json:"complexity"`
}

// ComplexityResult is the whole-tree complexity measurement.
type ComplexityResult struct {
	Rule         string           `json:"rule"`
	FilesScanned int              `json:"files_scanned"`
	Functions    int              `json:"functions"`
	Max          int              `json:"max_complexity"`
	Worst        FuncComplexity   `json:"worst"`
	Top          []FuncComplexity `json:"top"`
}

// DuplicationMethod documents how the duplication metric is computed.
const DuplicationMethod = "line-based clone detection (PMD-CPD / jscpd shape): each non-empty line is whitespace-normalized with identifiers and literals preserved (a clone must be near-identical text); a clone is a run of at least 8 consecutive normalized lines occurring at least twice in the tree; duplication percent is the share of normalized lines sitting inside such a clone. Windows never span files."

// defaultDupWindowLines is the minimum clone length in normalized lines.
const defaultDupWindowLines = 8

// DuplicationResult is the whole-tree duplication measurement.
type DuplicationResult struct {
	Method             string  `json:"method"`
	WindowLines        int     `json:"window_lines"`
	FilesScanned       int     `json:"files_scanned"`
	Lines              int     `json:"lines"`
	DuplicatedLines    int     `json:"duplicated_lines"`
	DuplicationPercent float64 `json:"duplication_percent"`
	DuplicatedWindows  int     `json:"duplicated_windows"`
}

// skipDir reports whether a directory is out of scope for static analysis.
func skipDir(name string) bool {
	switch name {
	case ".git", "vendor", "node_modules", "testdata", "docs", "web", ".github":
		return true
	}
	return strings.HasPrefix(name, ".")
}

// GoFiles returns the production Go source files reachable from roots,
// skipping _test.go files, generated directory noise and hidden dirs.
func GoFiles(roots []string) ([]string, error) {
	var files []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path == root {
					return nil
				}
				if skipDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files = append(files, filepath.ToSlash(path))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}

// funcLabel renders a function/method name for reports.
func funcLabel(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	recv := fd.Recv.List[0].Type
	var buf strings.Builder
	buf.WriteString("(")
	writeType(&buf, recv)
	buf.WriteString(").")
	buf.WriteString(fd.Name.Name)
	return buf.String()
}

// writeType renders a receiver type expression as a compact string.
func writeType(buf *strings.Builder, expr ast.Expr) {
	switch t := expr.(type) {
	case *ast.StarExpr:
		buf.WriteString("*")
		writeType(buf, t.X)
	case *ast.Ident:
		buf.WriteString(t.Name)
	case *ast.IndexExpr:
		writeType(buf, t.X)
		buf.WriteString("[")
		writeType(buf, t.Index)
		buf.WriteString("]")
	case *ast.SelectorExpr:
		writeType(buf, t.X)
		buf.WriteString(".")
		buf.WriteString(t.Sel.Name)
	default:
		buf.WriteString("?")
	}
}

// cyclomatic computes the complexity of one function declaration.
func cyclomatic(fd *ast.FuncDecl) int {
	c := 1
	if fd.Body == nil {
		return c
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.IfStmt:
			c++
		case *ast.ForStmt:
			c++
		case *ast.RangeStmt:
			c++
		case *ast.CaseClause:
			if t.List != nil {
				c++
			}
		case *ast.CommClause:
			if t.Comm != nil {
				c++
			}
		case *ast.BinaryExpr:
			if t.Op == token.LAND || t.Op == token.LOR {
				c++
			}
		}
		return true
	})
	return c
}

// Complexity measures max cyclomatic complexity per function over roots.
func Complexity(roots []string) (ComplexityResult, error) {
	files, err := GoFiles(roots)
	if err != nil {
		return ComplexityResult{}, err
	}
	fset := token.NewFileSet()
	var all []FuncComplexity
	for _, f := range files {
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			return ComplexityResult{}, fmt.Errorf("parse %s: %w", f, err)
		}
		for _, decl := range af.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			all = append(all, FuncComplexity{
				File:       f,
				Func:       funcLabel(fd),
				Line:       fset.Position(fd.Pos()).Line,
				Complexity: cyclomatic(fd),
			})
		}
	}
	res := ComplexityResult{Rule: ComplexityRule, FilesScanned: len(files), Functions: len(all)}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Complexity != all[j].Complexity {
			return all[i].Complexity > all[j].Complexity
		}
		if all[i].File != all[j].File {
			return all[i].File < all[j].File
		}
		return all[i].Func < all[j].Func
	})
	if len(all) > 0 {
		res.Max = all[0].Complexity
		res.Worst = all[0]
	}
	limit := len(all)
	if limit > 10 {
		limit = 10
	}
	res.Top = append(res.Top, all[:limit]...)
	return res, nil
}

// normalizeLines reads a file and returns its whitespace-normalized
// non-empty lines (identifiers and literals preserved).
func normalizeLines(path string) ([]string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(src), "\n") {
		n := strings.Join(strings.Fields(line), " ")
		if n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// hashLines hashes a line window with FNV-1a.
func hashLines(lines []string) uint64 {
	h := fnv.New64a()
	for _, l := range lines {
		_, _ = h.Write([]byte(l))
		_, _ = h.Write([]byte{'\n'})
	}
	return h.Sum64()
}

// Duplication measures line-based clone coverage over roots, per
// DuplicationMethod.
func Duplication(roots []string) (DuplicationResult, error) {
	files, err := GoFiles(roots)
	if err != nil {
		return DuplicationResult{}, err
	}
	type stream struct {
		file  string
		lines []string
	}
	var streams []stream
	for _, f := range files {
		lines, err := normalizeLines(f)
		if err != nil {
			return DuplicationResult{}, fmt.Errorf("read %s: %w", f, err)
		}
		if len(lines) > 0 {
			streams = append(streams, stream{file: f, lines: lines})
		}
	}
	type window struct {
		stream int
		start  int
	}
	seen := map[uint64][]window{}
	total := 0
	for si, st := range streams {
		total += len(st.lines)
		for i := 0; i+defaultDupWindowLines <= len(st.lines); i++ {
			h := hashLines(st.lines[i : i+defaultDupWindowLines])
			seen[h] = append(seen[h], window{stream: si, start: i})
		}
	}
	covered := make([][]bool, len(streams))
	for i := range covered {
		covered[i] = make([]bool, len(streams[i].lines))
	}
	dupWindows := 0
	for _, ws := range seen {
		if len(ws) < 2 {
			continue
		}
		dupWindows++
		for _, w := range ws {
			for k := 0; k < defaultDupWindowLines; k++ {
				covered[w.stream][w.start+k] = true
			}
		}
	}
	dup := 0
	for i := range covered {
		for _, b := range covered[i] {
			if b {
				dup++
			}
		}
	}
	res := DuplicationResult{
		Method:            DuplicationMethod,
		WindowLines:       defaultDupWindowLines,
		FilesScanned:      len(files),
		Lines:             total,
		DuplicatedLines:   dup,
		DuplicatedWindows: dupWindows,
	}
	if total > 0 {
		res.DuplicationPercent = float64(dup) / float64(total) * 100.0
	}
	return res, nil
}

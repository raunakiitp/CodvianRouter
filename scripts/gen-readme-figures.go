//go:build ignore

// Command gen-readme-figures regenerates the live-derived figures that
// README.md hard-codes: the provider catalog table, the architecture
// diagram's catalog-entry count, the metadata-only prose counts, the
// testing/package counts, and the route tally.
//
// It is the generator behind scripts/check-readme-figures.sh. check mode
// recomputes every figure from the live tree and fails (exit 1) when
// README.md disagrees, naming the guard that bit. write mode rewrites
// only the generated spans in README.md (or the file given as argv[2]).
//
// Usage, from the repository root:
//
//	go run scripts/gen-readme-figures.go check
//	go run scripts/gen-readme-figures.go write [README.md]
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/server"
)

var categoryOrder = []string{
	"api-key", "oauth", "web-cookie", "search", "local",
	"audio", "no-auth", "cloud-agent", "upstream-proxy",
}

var methodOrder = []string{"GET", "POST", "DELETE", "PATCH", "PUT"}

var tierOrder = []string{"LOCAL_ONLY", "ALWAYS_PROTECTED", "MANAGEMENT"}

// Test declarations are counted from the parsed AST, never by text
// search: a comment, a string literal, or a block comment that merely
// contains a test-function signature is not a declaration and must not
// move the count. (The previous unanchored text search counted three
// such phantoms in cmd/codvian-router/a10_l6c_cli_docs_test.go and
// wrote 6,413 where the tree has 6,410 standard tests.)
var stdTestNameRE = regexp.MustCompile(`^Test[A-Za-z0-9_]*$`)

// countTestFuncsInSource parses one Go source file and counts its real
// test declarations: standard tests are receiver-less functions named
// Test* taking exactly one *testing.T parameter; TestMain drivers are
// receiver-less TestMain functions taking exactly one *testing.M.
func countTestFuncsInSource(filename string, src []byte) (standard, testMain int, err error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, 0, err
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Type.Params == nil {
			continue
		}
		if len(fn.Type.Params.List) != 1 {
			continue
		}
		param := fn.Type.Params.List[0]
		if len(param.Names) > 1 {
			continue
		}
		star, ok := param.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "testing" {
			continue
		}
		switch {
		case sel.Sel.Name == "T" && stdTestNameRE.MatchString(fn.Name.Name):
			standard++
		case sel.Sel.Name == "M" && fn.Name.Name == "TestMain":
			testMain++
		}
	}
	return standard, testMain, nil
}

type figures struct {
	Active       int
	WithBaseURL  int
	Routable     int
	TemplateOnly int
	MetadataOnly int
	DocsVerified int
	Categories   map[string]int
	// DiagramEntries is the count in the architecture diagram's P3 node.
	DiagramEntries int
	// Testing figures: packages with at least one standard-signature test,
	// all packages, standard-signature test functions, and TestMain drivers.
	PkgsWithTests int
	PkgsTotal     int
	StandardTests int
	TestMain      int
	// Route tally from internal/server.RouteTable().
	RouteTotal int
	Methods    map[string]int
	Tiers      map[string]int
}

func liveFigures() (figures, error) {
	f := figures{
		Categories: map[string]int{},
		Methods:    map[string]int{},
		Tiers:      map[string]int{},
	}
	all := catalog.All()
	cov := catalog.BaseURLCoverageOf(all)
	f.Active = len(all)
	f.WithBaseURL = cov.WithBaseURL
	f.Routable = cov.Routable
	f.TemplateOnly = cov.TemplateOnly
	f.MetadataOnly = cov.Total - cov.WithBaseURL
	f.DocsVerified = catalog.CountByVerification()[catalog.VerificationDocs]
	f.DiagramEntries = len(all)
	for _, p := range all {
		f.Categories[string(p.Category)]++
	}

	routes := server.RouteTable()
	f.RouteTotal = len(routes)
	for _, r := range routes {
		f.Methods[r.Method]++
		f.Tiers[string(r.Tier)]++
	}

	pkgsWithTests, pkgsTotal, standard, testMain, err := testFigures()
	if err != nil {
		return f, err
	}
	f.PkgsWithTests = pkgsWithTests
	f.PkgsTotal = pkgsTotal
	f.StandardTests = standard
	f.TestMain = testMain
	return f, nil
}

// testFigures counts packages with at least one standard-signature test
// and all standard-signature test functions / TestMain drivers in the
// packages `go list ./...` reports. It uses the same package set as
// `go test ./...`, so a test file behind a build tag is not counted as
// a running test.
func testFigures() (pkgsWithTests, pkgsTotal, standard, testMain int, err error) {
	out, err := exec.Command("go", "list", "-f", "{{.Dir}}", "./...").Output()
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("go list ./...: %w", err)
	}
	dirs := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return 0, 0, 0, 0, fmt.Errorf("read %s: %w", dir, err)
		}
		hasStdTest := false
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				return 0, 0, 0, 0, fmt.Errorf("read %s: %w", e.Name(), err)
			}
			n, m, err := countTestFuncsInSource(e.Name(), raw)
			if err != nil {
				return 0, 0, 0, 0, fmt.Errorf("parse %s: %w", e.Name(), err)
			}
			standard += n
			if n > 0 {
				hasStdTest = true
			}
			testMain += m
		}
		if hasStdTest {
			pkgsWithTests++
		}
	}
	return pkgsWithTests, len(dirs), standard, testMain, nil
}

// parseReadme extracts every figure the generator owns. It returns the
// figures plus a list of structural problems (a missing or malformed
// span); check mode reports those and exits 1.
func parseReadme(text string) (figures, []string) {
	f := figures{
		Categories: map[string]int{},
		Methods:    map[string]int{},
		Tiers:      map[string]int{},
	}
	var errs []string

	getInt := func(name, pattern string) int {
		re := regexp.MustCompile(pattern)
		m := re.FindStringSubmatch(text)
		if m == nil {
			errs = append(errs, name+": span not found")
			return 0
		}
		n, err := atoi(m[1])
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: unparseable count %q", name, m[1]))
			return 0
		}
		return n
	}

	f.Active = getInt("active catalog entries", `(?m)^\| Active catalog entries \| \*\*(\d[\d,]*)\*\*`)
	f.MetadataOnly = getInt("metadata-only row", `(?m)^\| Metadata-only \(no base URL\) \| \*\*(\d[\d,]*)\*\*`)
	f.DocsVerified = getInt("docs-verified row", `(?m)^\| Docs-verified \| \*\*(\d[\d,]*)\*\*`)

	// With a base URL row carries the split in its parenthetical; parse
	// all three numbers together so the split guard sees both halves.
	re := regexp.MustCompile(`(?m)^\| With a base URL the router can call \| \*\*(\d[\d,]*)\*\* \((\d[\d,]*) routable \+ (\d[\d,]*) template-only\)`)
	if m := re.FindStringSubmatch(text); m != nil {
		f.WithBaseURL, _ = atoi(m[1])
		f.Routable, _ = atoi(m[2])
		f.TemplateOnly, _ = atoi(m[3])
	} else {
		errs = append(errs, "with-base-URL/split row: span not found")
	}

	// By category row, in README order.
	re = regexp.MustCompile(`(?m)^\| By category \| (.*) \|$`)
	if m := re.FindStringSubmatch(text); m != nil {
		for _, part := range strings.Split(m[1], "·") {
			part = strings.TrimSpace(part)
			fields := strings.Fields(part)
			if len(fields) != 2 {
				errs = append(errs, "by-category cell: unparseable "+part)
				continue
			}
			n, err := atoi(fields[1])
			if err != nil {
				errs = append(errs, "by-category cell: unparseable "+part)
				continue
			}
			f.Categories[fields[0]] = n
		}
	} else {
		errs = append(errs, "by-category row: span not found")
	}

	// Architecture diagram: the P3 node's catalog-entry count.
	re = regexp.MustCompile(`(?m)^\s*R --> P3\[Provider C / (\d[\d,]*) catalog entries\]`)
	if m := re.FindStringSubmatch(text); m != nil {
		f.DiagramEntries, _ = atoi(m[1])
	} else {
		errs = append(errs, "architecture diagram count: span not found")
	}

	// Testing bullet: packages with tests, total packages, and the
	// standard-signature count (the bold number and the parenthetical
	// must agree; TestMain is counted separately).
	re = regexp.MustCompile(`(?m)^- \*\*(\d[\d,]*) packages with tests\*\* \(of \*\*(\d[\d,]*)\*\* packages\), \*\*(\d[\d,]*) test functions\*\* \((\d[\d,]*) standard-signature`)
	if m := re.FindStringSubmatch(text); m != nil {
		f.PkgsWithTests, _ = atoi(m[1])
		f.PkgsTotal, _ = atoi(m[2])
		f.StandardTests, _ = atoi(m[3])
		parenthetical, _ := atoi(m[4])
		if parenthetical != f.StandardTests {
			errs = append(errs, fmt.Sprintf("testing bullet: bold %d != parenthetical %d standard tests", f.StandardTests, parenthetical))
		}
	} else {
		errs = append(errs, "testing bullet: span not found")
	}
	re = regexp.MustCompile("\\+ ([0-9]+) `TestMain` test driver")
	if m := re.FindStringSubmatch(text); m != nil {
		f.TestMain, _ = atoi(m[1])
	} else {
		errs = append(errs, "testing bullet TestMain count: span not found")
	}

	// Route tally: the two-line paragraph under "API compatibility".
	re = regexp.MustCompile("(?m)^\\*\\*([\\d,\\d]*) registered routes\\*\\* \\(([0-9]+) GET · ([0-9]+) POST · ([0-9]+) DELETE · ([0-9]+) PATCH ·\\s*\\n\\s*([0-9]+) PUT\\), tiered as ([0-9]+) local-only, ([0-9]+) always-protected and ([0-9]+) management\\.")
	if m := re.FindStringSubmatch(text); m != nil {
		f.RouteTotal, _ = atoi(m[1])
		f.Methods["GET"], _ = atoi(m[2])
		f.Methods["POST"], _ = atoi(m[3])
		f.Methods["DELETE"], _ = atoi(m[4])
		f.Methods["PATCH"], _ = atoi(m[5])
		f.Methods["PUT"], _ = atoi(m[6])
		f.Tiers["LOCAL_ONLY"], _ = atoi(m[7])
		f.Tiers["ALWAYS_PROTECTED"], _ = atoi(m[8])
		f.Tiers["MANAGEMENT"], _ = atoi(m[9])
	} else {
		errs = append(errs, "routes paragraph: span not found")
	}

	// The two prose mentions of the metadata-only count must agree with
	// the table, so a stale "120" cannot survive a table-only edit.
	for _, pattern := range []string{
		`\| Metadata only \| (\d[\d,]*) catalog entries without a base URL`,
		`- (\d[\d,]*) catalog entries are metadata only`,
	} {
		re := regexp.MustCompile(pattern)
		m := re.FindStringSubmatch(text)
		if m == nil {
			errs = append(errs, "metadata-only prose: span not found ("+pattern+")")
			continue
		}
		n, err := atoi(m[1])
		if err != nil {
			errs = append(errs, "metadata-only prose: unparseable "+m[1])
			continue
		}
		if n != f.MetadataOnly {
			errs = append(errs, fmt.Sprintf("metadata-only prose: README says %d catalog entries, table says %d", n, f.MetadataOnly))
		}
	}

	return f, errs
}

// checkReadme compares every parsed README figure with the live tree and
// returns one message per failing guard. An empty slice means the README
// is in sync.
func checkReadme(got figures, live figures) []string {
	var bad []string
	if got.Active != live.Active {
		bad = append(bad, fmt.Sprintf("catalog guard: README says %d active entries, live catalog has %d", got.Active, live.Active))
	}
	if got.WithBaseURL != live.WithBaseURL {
		bad = append(bad, fmt.Sprintf("catalog guard: README says %d entries with a base URL, live catalog has %d", got.WithBaseURL, live.WithBaseURL))
	}
	if got.Routable != live.Routable || got.TemplateOnly != live.TemplateOnly {
		bad = append(bad, fmt.Sprintf("split guard: README says %d routable + %d template-only, live catalog has %d + %d", got.Routable, got.TemplateOnly, live.Routable, live.TemplateOnly))
	}
	if got.MetadataOnly != live.MetadataOnly {
		bad = append(bad, fmt.Sprintf("catalog guard: README says %d metadata-only entries, live catalog has %d", got.MetadataOnly, live.MetadataOnly))
	}
	if got.DocsVerified != live.DocsVerified {
		bad = append(bad, fmt.Sprintf("catalog guard: README says %d docs-verified entries, live catalog has %d", got.DocsVerified, live.DocsVerified))
	}
	for _, cat := range categoryOrder {
		if got.Categories[cat] != live.Categories[cat] {
			bad = append(bad, fmt.Sprintf("catalog guard: README category %s is %d, live catalog has %d", cat, got.Categories[cat], live.Categories[cat]))
		}
	}
	if got.DiagramEntries != live.DiagramEntries {
		bad = append(bad, fmt.Sprintf("diagram guard: README shows %d catalog entries in the architecture diagram, live catalog has %d", got.DiagramEntries, live.DiagramEntries))
	}
	if got.PkgsWithTests != live.PkgsWithTests || got.PkgsTotal != live.PkgsTotal {
		bad = append(bad, fmt.Sprintf("testing guard: README says %d packages with tests of %d, live tree has %d of %d", got.PkgsWithTests, got.PkgsTotal, live.PkgsWithTests, live.PkgsTotal))
	}
	if got.StandardTests != live.StandardTests || got.TestMain != live.TestMain {
		bad = append(bad, fmt.Sprintf("testing guard: README says %d standard tests + %d TestMain, live tree has %d + %d", got.StandardTests, got.TestMain, live.StandardTests, live.TestMain))
	}
	if got.RouteTotal != live.RouteTotal {
		bad = append(bad, fmt.Sprintf("routes guard: README says %d registered routes, live route table has %d", got.RouteTotal, live.RouteTotal))
	}
	for _, m := range methodOrder {
		if got.Methods[m] != live.Methods[m] {
			bad = append(bad, fmt.Sprintf("routes guard: README says %d %s routes, live route table has %d", got.Methods[m], m, live.Methods[m]))
		}
	}
	for _, t := range tierOrder {
		if got.Tiers[t] != live.Tiers[t] {
			bad = append(bad, fmt.Sprintf("routes guard: README says %d %s routes, live route table has %d", got.Tiers[t], t, live.Tiers[t]))
		}
	}
	return bad
}

func digits(n int) string { return strconv.Itoa(n) }

func atoi(s string) (int, error) { return strconv.Atoi(strings.ReplaceAll(s, ",", "")) }

// comma formats a count with thousands separators, as the testing bullet
// does for six-digit numbers ("6,413").
func comma(n int) string {
	s := strconv.Itoa(n)
	if n < 1000 {
		return s
	}
	first := len(s) % 3
	if first == 0 {
		first = 3
	}
	var b strings.Builder
	b.WriteString(s[:first])
	for i := first; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// replaceGroups replaces the single match of re with fn(match). It errors
// when the span is missing or matches more than once, so a generator
// never silently skips a figure.
func replaceGroups(re *regexp.Regexp, text string, fn func([]string) string, what string) (string, error) {
	match := re.FindStringSubmatch(text)
	if match == nil {
		return text, fmt.Errorf("%s: span not found", what)
	}
	loc := re.FindStringSubmatchIndex(text)
	if re.FindStringSubmatch(text[loc[1]:]) != nil {
		return text, fmt.Errorf("%s: span matches more than once", what)
	}
	return text[:loc[0]] + fn(match) + text[loc[1]:], nil
}

func categoryRow(c map[string]int) string {
	parts := make([]string, len(categoryOrder))
	for i, cat := range categoryOrder {
		parts[i] = fmt.Sprintf("%s %d", cat, c[cat])
	}
	return strings.Join(parts, " · ")
}

func writeReadme(path string, live figures) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := string(raw)

	type replacement struct {
		re   *regexp.Regexp
		fn   func([]string) string
		what string
	}
	repls := []replacement{
		{
			re:   regexp.MustCompile(`(?m)^(\| Active catalog entries \| \*\*)(\d[\d,]*)(\*\*.*)$`),
			fn:   func(m []string) string { return m[1] + digits(live.Active) + m[3] },
			what: "active catalog row",
		},
		{
			re: regexp.MustCompile(`(?m)^(\| With a base URL the router can call \| \*\*)(\d[\d,]*)(\*\*) \((\d[\d,]*) routable \+ (\d[\d,]*) template-only\)`),
			fn: func(m []string) string {
				return m[1] + digits(live.WithBaseURL) + m[3] + " (" + digits(live.Routable) + " routable + " + digits(live.TemplateOnly) + " template-only)"
			},
			what: "with-base-URL/split row",
		},
		{
			re:   regexp.MustCompile(`(?m)^(\| Metadata-only \(no base URL\) \| \*\*)(\d[\d,]*)(\*\*)`),
			fn:   func(m []string) string { return m[1] + digits(live.MetadataOnly) + m[3] },
			what: "metadata-only row",
		},
		{
			re:   regexp.MustCompile(`(?m)^(\| Docs-verified \| \*\*)(\d[\d,]*)(\*\*)`),
			fn:   func(m []string) string { return m[1] + digits(live.DocsVerified) + m[3] },
			what: "docs-verified row",
		},
		{
			re: regexp.MustCompile(`(?m)^(\| By category \| )api-key (\d[\d,]*) · oauth (\d[\d,]*) · web-cookie (\d[\d,]*) · search (\d[\d,]*) · local (\d[\d,]*) · audio (\d[\d,]*) · no-auth (\d[\d,]*) · cloud-agent (\d[\d,]*) · upstream-proxy (\d[\d,]*) \|$`),
			fn: func(m []string) string {
				// m[1] is the prefix; the old counts are discarded in
				// favour of the live ones.
				_ = m
				return m[1] + categoryRow(live.Categories) + " |"
			},
			what: "by-category row",
		},
		{
			re:   regexp.MustCompile(`(?m)^(\s*R --> P3\[Provider C / )(\d[\d,]*)( catalog entries\])$`),
			fn:   func(m []string) string { return m[1] + digits(live.DiagramEntries) + m[3] },
			what: "architecture diagram count",
		},
		{
			re: regexp.MustCompile(`(?m)^- \*\*(\d[\d,]*) packages with tests\*\* \(of \*\*(\d[\d,]*)\*\* packages\), \*\*(\d[\d,]*) test functions\*\* \((\d[\d,]*) standard-signature`),
			fn: func(m []string) string {
				return "- **" + digits(live.PkgsWithTests) + " packages with tests** (of **" + digits(live.PkgsTotal) + "** packages), **" + comma(live.StandardTests) + " test functions** (" + digits(live.StandardTests) + " standard-signature"
			},
			what: "testing bullet",
		},
		{
			re:   regexp.MustCompile("\\+ ([0-9]+) `TestMain` test driver"),
			fn:   func(m []string) string { return "+ " + digits(live.TestMain) + " `TestMain` test driver" },
			what: "testing bullet TestMain count",
		},
		{
			re: regexp.MustCompile("(?m)^\\*\\*([\\d,\\d]*) registered routes\\*\\* \\(([0-9]+) GET · ([0-9]+) POST · ([0-9]+) DELETE · ([0-9]+) PATCH ·\\s*\\n\\s*([0-9]+) PUT\\), tiered as ([0-9]+) local-only, ([0-9]+) always-protected and ([0-9]+) management\\."),
			fn: func(m []string) string {
				return "**" + digits(live.RouteTotal) + " registered routes** (" + digits(live.Methods["GET"]) + " GET · " + digits(live.Methods["POST"]) + " POST · " + digits(live.Methods["DELETE"]) + " DELETE · " + digits(live.Methods["PATCH"]) + " PATCH ·\n" + digits(live.Methods["PUT"]) + " PUT), tiered as " + digits(live.Tiers["LOCAL_ONLY"]) + " local-only, " + digits(live.Tiers["ALWAYS_PROTECTED"]) + " always-protected and " + digits(live.Tiers["MANAGEMENT"]) + " management."
			},
			what: "routes paragraph",
		},
		{
			re:   regexp.MustCompile(`(?m)^(\| Metadata only \| )(\d[\d,]*)( catalog entries without a base URL)`),
			fn:   func(m []string) string { return m[1] + digits(live.MetadataOnly) + m[3] },
			what: "metadata-only prose row",
		},
		{
			re:   regexp.MustCompile(`(?m)^(- )(\d[\d,]*)( catalog entries are metadata only)`),
			fn:   func(m []string) string { return m[1] + digits(live.MetadataOnly) + m[3] },
			what: "metadata-only prose bullet",
		},
	}

	for _, r := range repls {
		var err error
		text, err = replaceGroups(r.re, text, r.fn, r.what)
		if err != nil {
			return "", err
		}
	}
	return text, nil
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: gen-readme-figures check | write [README.md] | count <file.go>")
		os.Exit(2)
	}
	// count mode reports the declaration counts of one source file; it
	// exists so the phantom-signature regression test can drive the
	// exact production counting path on a fixture.
	if os.Args[1] == "count" {
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: gen-readme-figures count <file.go>")
			os.Exit(2)
		}
		raw, err := os.ReadFile(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: read "+os.Args[2]+":", err)
			os.Exit(1)
		}
		standard, testMain, err := countTestFuncsInSource(os.Args[2], raw)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: parse "+os.Args[2]+":", err)
			os.Exit(1)
		}
		fmt.Printf("standard=%d testmain=%d\n", standard, testMain)
		return
	}
	live, err := liveFigures()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen-readme-figures: live figures:", err)
		os.Exit(1)
	}

	switch os.Args[1] {
	case "check":
		readme := "README.md"
		if len(os.Args) > 2 {
			readme = os.Args[2]
		}
		raw, err := os.ReadFile(readme)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: read "+readme+":", err)
			os.Exit(1)
		}
		got, errs := parseReadme(string(raw))
		if len(errs) > 0 {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: FAIL — malformed README spans:")
			for _, e := range errs {
				fmt.Fprintln(os.Stderr, "  -", e)
			}
			os.Exit(1)
		}
		if bad := checkReadme(got, live); len(bad) > 0 {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: FAIL — README.md is stale:")
			for _, b := range bad {
				fmt.Fprintln(os.Stderr, "  -", b)
			}
			os.Exit(1)
		}
		fmt.Printf("gen-readme-figures: OK — catalog %d active / %d with base URL (%d routable + %d template-only) / %d metadata-only / %d docs-verified; diagram %d; testing %d/%d packages, %d standard + %d TestMain; routes %d (%d/%d/%d/%d/%d methods; %d/%d/%d tiers)\n",
			live.Active, live.WithBaseURL, live.Routable, live.TemplateOnly, live.MetadataOnly, live.DocsVerified,
			live.DiagramEntries, live.PkgsWithTests, live.PkgsTotal, live.StandardTests, live.TestMain,
			live.RouteTotal,
			live.Methods["GET"], live.Methods["POST"], live.Methods["DELETE"], live.Methods["PATCH"], live.Methods["PUT"],
			live.Tiers["LOCAL_ONLY"], live.Tiers["ALWAYS_PROTECTED"], live.Tiers["MANAGEMENT"])
	case "write":
		path := "README.md"
		if len(os.Args) > 2 {
			path = os.Args[2]
		}
		out, err := writeReadme(path, live)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: write failed:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "gen-readme-figures: write "+path+":", err)
			os.Exit(1)
		}
		fmt.Printf("gen-readme-figures: wrote %s from the live tree\n", path)
	default:
		fmt.Fprintf(os.Stderr, "gen-readme-figures: unknown mode %q (want check or write)\n", os.Args[1])
		os.Exit(2)
	}
}

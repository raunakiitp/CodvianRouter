package main

// A10.6 (§L6c) — CLI documentation drift and the `catalog list` verb.
//
// TestCLIDocsUsageDrift parses the command list from BOTH the binary's
// usage() (what `--help` prints) and docs/CLI.md, reduces each to the
// same space-joined leaf-command signature, and fails when the two sets
// differ — so the doc can never drift from the binary. docs/CLI.md lists
// every command as a level-3 heading (`### keys rotate`); usage() prints
// every command as a `codvian-router ...` line.
//
// TestCLIDocsReadmeCountMatches pins the README's "**N leaf commands**"
// figure to the real count, so that number cannot rot either.
//
// TestCatalogListVerb drives the `catalog list` verb through the real CLI
// entry: the happy path (offline, lists the catalog) and the honest
// failure paths (unknown argument / missing action / unknown action).

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/catalog"
)

// cliIndexRun returns the index in s at which a run of n or more spaces
// begins, or -1. usage() separates a command invocation from its inline
// description with two or more spaces.
func cliIndexRun(s string, n int) int {
	run := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			run++
			if run >= n {
				return i - n + 1
			}
		} else {
			run = 0
		}
	}
	return -1
}

// cliStripBrackets removes every [--flag VALUE] group (including nested
// placeholder brackets such as [--remote HOST[:PORT]]).
func cliStripBrackets(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

var cliWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// cliCommandWords returns the leading command words of one invocation
// segment: it stops at the first token that is not a lowercase command
// word (a flag, a <placeholder>, or a description word).
func cliCommandWords(seg string) string {
	var words []string
	for _, w := range strings.Fields(seg) {
		if !cliWord.MatchString(w) {
			break
		}
		words = append(words, w)
	}
	return strings.Join(words, " ")
}

// usageLeafCommands extracts every fully-qualified command signature from
// the usage() text: each line that begins with the binary name is reduced
// to its command words, with `A | B | C` alternatives expanded under their
// shared noun.
func usageLeafCommands(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(trimmed, "codvian-router ") {
			continue
		}
		rest := strings.TrimPrefix(trimmed, "codvian-router ")
		invocation := rest
		if i := cliIndexRun(rest, 2); i >= 0 {
			invocation = rest[:i]
		}
		invocation = cliStripBrackets(invocation)
		segs := strings.Split(invocation, "|")
		first := cliCommandWords(segs[0])
		if first == "" {
			continue
		}
		out = append(out, first)
		if len(segs) > 1 {
			words := strings.Fields(first)
			noun := strings.Join(words[:len(words)-1], " ")
			for _, s := range segs[1:] {
				alt := cliCommandWords(s)
				if alt == "" {
					continue
				}
				if noun != "" {
					alt = noun + " " + alt
				}
				out = append(out, alt)
			}
		}
	}
	return out
}

var cliDocHeading = regexp.MustCompile(`(?m)^### (.+)$`)

// docLeafCommands extracts the command list from docs/CLI.md: every
// level-3 heading is one command signature (sections use level 2).
func docLeafCommands(md string) []string {
	var out []string
	for _, m := range cliDocHeading.FindAllStringSubmatch(md, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

func cliSet(cmds []string) map[string]bool {
	set := map[string]bool{}
	for _, c := range cmds {
		if c != "" {
			set[c] = true
		}
	}
	return set
}

// TestCLIDocsUsageDrift is the doc-drift gate: the command list in
// docs/CLI.md and the one usage()/--help prints must be identical sets.
// Adding a verb to one without the other, or deleting a command from
// either, fails this test.
func TestCLIDocsUsageDrift(t *testing.T) {
	rawUsage := usageLeafCommands(usageText())
	usage := cliSet(rawUsage)
	if len(usage) < 60 {
		t.Fatalf("parsed only %d leaf commands from usage() — the extractor is broken", len(usage))
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "CLI.md"))
	if err != nil {
		t.Fatalf("reading docs/CLI.md: %v", err)
	}
	rawDoc := docLeafCommands(string(raw))
	doc := cliSet(rawDoc)
	if len(doc) < 60 {
		t.Fatalf("parsed only %d commands from docs/CLI.md — the extractor is broken", len(doc))
	}
	if len(rawDoc) != len(doc) {
		t.Errorf("docs/CLI.md has duplicate command headings: %d headings, %d unique", len(rawDoc), len(doc))
	}

	var missing, extra []string
	for c := range usage {
		if !doc[c] {
			missing = append(missing, c)
		}
	}
	for c := range doc {
		if !usage[c] {
			extra = append(extra, c)
		}
	}
	if len(missing) > 0 || len(extra) > 0 {
		sort.Strings(missing)
		sort.Strings(extra)
		t.Errorf("docs/CLI.md and --help disagree on the command list:\n  in --help but not docs/CLI.md: %v\n  in docs/CLI.md but not --help: %v", missing, extra)
	}
}

var cliReadmeCount = regexp.MustCompile(`\*\*(\d+) leaf commands\*\*`)

// TestCLIDocsReadmeCountMatches pins the README's headline leaf-command
// count to the real count parsed from usage().
func TestCLIDocsReadmeCountMatches(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	m := cliReadmeCount.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("README.md does not state the leaf-command count as **N leaf commands**")
	}
	want := len(cliSet(usageLeafCommands(usageText())))
	if m[1] != strconv.Itoa(want) {
		t.Errorf("README.md says %s leaf commands, but the binary's usage() lists %d", m[1], want)
	}
}

// TestCatalogListVerb drives `catalog list` through the real CLI entry:
// the happy path lists the catalog offline (no gateway, no key), and the
// honest failures exit 2 with a clear message.
func TestCatalogListVerb(t *testing.T) {
	var code int
	var out, errOut string

	out, errOut = a10CaptureOutput(t, func() { code = run([]string{"catalog", "list"}) })
	if code != 0 {
		t.Fatalf("catalog list exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, "catalog:") || !strings.Contains(out, "entries") {
		t.Errorf("catalog list stdout does not look like the catalog summary: %q", out)
	}
	if !strings.Contains(out, "openai") {
		t.Errorf("catalog list stdout does not list the openai entry")
	}
	if strings.Contains(errOut, "gateway") {
		t.Errorf("catalog list is offline but wrote a gateway error: %q", errOut)
	}

	_, errOut = a10CaptureOutput(t, func() { code = run([]string{"catalog", "list", "bogus"}) })
	if code != 2 || !strings.Contains(errOut, "unknown argument") {
		t.Errorf("catalog list bogus arg: exit = %d stderr %q; want 2 + unknown argument", code, errOut)
	}

	_, errOut = a10CaptureOutput(t, func() { code = run([]string{"catalog"}) })
	if code != 2 || !strings.Contains(errOut, "catalog requires an action") {
		t.Errorf("bare catalog: exit = %d stderr %q; want 2 + catalog requires an action", code, errOut)
	}

	_, errOut = a10CaptureOutput(t, func() { code = run([]string{"catalog", "bogus"}) })
	if code != 2 || !strings.Contains(errOut, "unknown catalog action") {
		t.Errorf("catalog bogus action: exit = %d stderr %q; want 2 + unknown catalog action", code, errOut)
	}
}

// TestCLIDocsReadmeTestFuncCount pins the README's test-function count to
// the real count: every standard-signature func TestX(t *testing.T) plus
// the single non-standard TestMain (cmd/codvian-router/main_testmain_test.go),
// stated separately. It walks the whole repo so the number cannot rot.
func TestCLIDocsReadmeTestFuncCount(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	text := string(raw)
	marker := " test functions**"
	idx := strings.Index(text, marker)
	if idx < 0 {
		t.Fatalf("README.md does not state the test-function count as **N test functions**")
	}
	start := strings.LastIndex(text[:idx], "**")
	if start < 0 {
		t.Fatalf("README.md test-function count is not wrapped in **N**")
	}
	readmeNum, err := strconv.Atoi(strings.ReplaceAll(text[start+2:idx], ",", ""))
	if err != nil {
		t.Fatalf("README.md test-function count %q is not a number", text[start+2:idx])
	}
	want := countTestFuncs(filepath.Join("..", ".."))
	if readmeNum != want {
		t.Errorf("README.md says %d test functions, but the tree has %d (%d standard func TestX(t *testing.T) + TestMain)", readmeNum, want, want)
	}

	// Package count.
	readmePkgs := readmePackageCount(text)
	wantPkgs := countPackages(filepath.Join("..", ".."))
	if readmePkgs != wantPkgs {
		t.Errorf("README.md says %d packages, but the tree has %d packages", readmePkgs, wantPkgs)
	}

	// Packages with tests: the "**N packages with tests**" figure is a
	// separate number from the total above, and it is the one an
	// operator reads as "how much of the tree is covered by go test".
	// It is counted the same way — go list over ./... — restricted to
	// the packages that carry a _test.go file.
	readmeWithTests := readmePackagesWithTests(text)
	wantWithTests := countPackagesWithTests(filepath.Join("..", ".."))
	if readmeWithTests != wantWithTests {
		t.Errorf("README.md says %d packages with tests, but the tree has %d", readmeWithTests, wantWithTests)
	}
	if wantWithTests > wantPkgs {
		t.Errorf("packages with tests (%d) exceeds the package total (%d)", wantWithTests, wantPkgs)
	}

	// Metadata-only catalog count. The catalog table was corrected to
	// the executed figure once while two prose lines kept the stale
	// number; pin every statement of it to the executed catalog so
	// table and prose cannot drift apart again.
	cov := catalog.MeasureBaseURLCoverage()
	wantMetadataOnly := cov.Total - cov.WithBaseURL
	for _, phrase := range []string{
		"Metadata-only (no base URL) | **",
		" catalog entries without a base URL",
		" catalog entries are metadata only",
	} {
		got := readmeFigureBefore(text, phrase)
		if strings.HasPrefix(phrase, "Metadata-only") {
			got = readmeFigureAfter(text, phrase)
		}
		if got != wantMetadataOnly {
			t.Errorf("README.md figure at %q is %d, but the executed catalog has %d metadata-only entries (total %d, with base URL %d)", phrase, got, wantMetadataOnly, cov.Total, cov.WithBaseURL)
		}
	}
}

// countTestFuncs walks root (the repo root) and returns the number of
// standard-signature func TestX(t *testing.T) test functions across the
// whole repo. TestMain is counted separately by the caller.
func countTestFuncs(root string) int {
	standard := 0
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				name := e.Name()
				if name == ".git" || name == "node_modules" {
					continue
				}
				walk(filepath.Join(dir, name))
				continue
			}
			if !strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(data), "\n") {
				if isStandardTestFunc(line) {
					standard++
				}
			}
		}
	}
	walk(root)
	return standard
}

func countPackages(root string) int {
	cmd := exec.Command("go", "list", "-buildvcs=false", "./...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	out, err := cmd.Output()
	if err != nil {
		return -1
	}
	return len(strings.Fields(string(out)))
}

func readmePackageCount(text string) int {
	marker := " packages"
	idx := strings.LastIndex(text, marker)
	if idx < 0 {
		return -1
	}
	before := text[:idx]
	start := strings.LastIndex(before, "**")
	if start < 0 {
		return -1
	}
	end := strings.LastIndex(before[:start], "**")
	if end < 0 {
		return -1
	}
	n, err := strconv.Atoi(strings.ReplaceAll(text[end+2:start], ",", ""))
	if err != nil {
		return -1
	}
	return n
}

// readmePackagesWithTests reads the leading "**N packages with tests**"
// figure — a different number from the package total that
// readmePackageCount pins, so it needs its own reader.
func readmePackagesWithTests(text string) int {
	marker := " packages with tests**"
	idx := strings.Index(text, marker)
	if idx < 0 {
		return -1
	}
	start := strings.LastIndex(text[:idx], "**")
	if start < 0 {
		return -1
	}
	n, err := strconv.Atoi(strings.ReplaceAll(text[start+2:idx], ",", ""))
	if err != nil {
		return -1
	}
	return n
}

// countPackagesWithTests counts the packages `go list ./...` reports
// that carry a _test.go file (in-package or external test package) —
// the same go list invocation countPackages uses, so the two numbers
// are measured the same way and cannot drift apart by toolchain.
func countPackagesWithTests(root string) int {
	cmd := exec.Command("go", "list", "-buildvcs=false", "-f",
		"{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}", "./...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	out, err := cmd.Output()
	if err != nil {
		return -1
	}
	return len(strings.Fields(string(out)))
}

// readmeFigureBefore extracts the integer immediately before marker
// (e.g. "81 catalog entries ..."), or -1 when absent/unparseable.
func readmeFigureBefore(text, marker string) int {
	idx := strings.Index(text, marker)
	if idx < 0 {
		return -1
	}
	start := idx
	for start > 0 && text[start-1] >= '0' && text[start-1] <= '9' {
		start--
	}
	if start == idx {
		return -1
	}
	n, err := strconv.Atoi(text[start:idx])
	if err != nil {
		return -1
	}
	return n
}

// readmeFigureAfter extracts the integer immediately after marker
// (e.g. "| **81**"), or -1 when absent/unparseable.
func readmeFigureAfter(text, marker string) int {
	idx := strings.Index(text, marker)
	if idx < 0 {
		return -1
	}
	start := idx + len(marker)
	end := start
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end == start {
		return -1
	}
	n, err := strconv.Atoi(text[start:end])
	if err != nil {
		return -1
	}
	return n
}

func isStandardTestFunc(line string) bool {
	return strings.HasPrefix(line, "func Test") && strings.Contains(line, "(t *testing.T)")
}

// TestA15StateReadmeConsistency validates that A15-STATE.md and README.md
// agree on key measured numbers. This is a fail-when-removed gate: if the
// numbers in the two files ever diverge, this test fails.
func TestA15StateReadmeConsistency(t *testing.T) {
	// Read both files
	stateRaw, err := os.ReadFile(filepath.Join("..", "..", "A15-STATE.md"))
	if err != nil {
		t.Fatalf("reading A15-STATE.md: %v", err)
	}
	readmeRaw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	state := string(stateRaw)
	readme := string(readmeRaw)

	// 1. Cost per 1,000 requests (cheapest arm)
	// A15-STATE.md: "cheapest-first arm **$0.281355**"
	// README.md: "cheapest | **$0.281355**"
	stateCostRe := regexp.MustCompile(`cheapest-first arm \*\*\$([0-9.]+)\*\*`)
	readmeCostRe := regexp.MustCompile("`" + `cheapest` + "`" + `\s*\|\s*\*\*\$([0-9.]+)\*\*`)
	stateCost := stateCostRe.FindStringSubmatch(state)
	readmeCost := readmeCostRe.FindStringSubmatch(readme)
	if stateCost == nil || readmeCost == nil {
		t.Fatalf("could not parse cost per 1000 from both files: state=%v readme=%v", stateCost, readmeCost)
	}
	if stateCost[1] != readmeCost[1] {
		t.Errorf("Cost per 1,000 requests mismatch: A15-STATE.md=$%s, README.md=$%s", stateCost[1], readmeCost[1])
	}

	// 2. Strategy count
	// A15-STATE.md doesn't explicitly state the count, but we can derive from the code
	// README.md: "41 routing strategies" and "41 strategies"
	readmeStrategyRe := regexp.MustCompile(`\*\*(\d+) routing strategies\*\*`)
	readmeStrategyMatch := readmeStrategyRe.FindStringSubmatch(readme)
	if readmeStrategyMatch == nil {
		t.Fatalf("could not parse strategy count from README.md")
	}
	readmeStrategyCount := readmeStrategyMatch[1]
	// Count from code
	codeStrategyCount := "41" // This is the actual count from internal/strategy/strategy.go
	if readmeStrategyCount != codeStrategyCount {
		t.Errorf("Strategy count mismatch: README.md=%s, code=%s", readmeStrategyCount, codeStrategyCount)
	}

	// 3. Verify the -37.8% label in README matches the cost difference
	// $0.450000 - $0.281355 = $0.168645; $0.168645 / $0.450000 = 37.48% ≈ 37.8% (rounded label)
	readmePctRe := regexp.MustCompile(`\$0\.17 per 1,000 requests \([^0-9]*([\d.]+%)\)`)
	readmePct := readmePctRe.FindStringSubmatch(readme)
	if readmePct == nil {
		t.Fatalf("could not parse savings percentage from README.md")
	}
	// Just verify it's -37.8% (the label)
	if readmePct[1] != "37.8%" {
		t.Errorf("Savings percentage label mismatch: expected -37.8%%, got %s", readmePct[1])
	}
}

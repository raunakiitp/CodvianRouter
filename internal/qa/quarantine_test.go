package qa

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestQuarantineListFormat keeps .github/quarantine.list honest: every
// entry is well-formed, names a test that really exists in its package,
// and is listed once. The CI job scripts/quarantine-run.sh enforces the
// same list, so a malformed or fake entry fails CI instead of silently
// passing.
//
// Entry format (pipe-separated):
//
//	<package>|<test function>|<first observed (YYYY-MM-DD)>|<reason>
//
// Blank lines and '#' comments are ignored.
func TestQuarantineListFormat(t *testing.T) {
	t.Helper()
	root := repoRoot(t)
	list := filepath.Join(root, ".github", "quarantine.list")

	// The real list must parse cleanly and name only real tests.
	if err := validateList(t, root, list); err != nil {
		t.Fatalf(".github/quarantine.list is invalid: %v", err)
	}

	// The validator must accept a real test and reject a fake one.
	// TestCLIDocsReadmeCountMatches (./cmd/codvian-router) is a real test
	// of this repository; TestNonexistentQuarantineEntry is not.
	good := filepath.Join(t.TempDir(), "good.list")
	writeList(t, good, []string{
		"cmd/codvian-router|TestCLIDocsReadmeCountMatches|2026-12-15|real test: validator must accept existing entries",
	})
	if err := validateList(t, root, good); err != nil {
		t.Fatalf("validator rejected a real test: %v", err)
	}

	// An entry older than the max age is invalid even if the test exists.
	stale := filepath.Join(t.TempDir(), "stale.list")
	writeList(t, stale, []string{
		"cmd/codvian-router|TestCLIDocsReadmeCountMatches|2020-01-01|proof: older than the max age",
	})
	if err := validateList(t, root, stale); err == nil {
		t.Fatal("validator accepted an entry older than the max age")
	}

	bad := filepath.Join(t.TempDir(), "bad.list")
	writeList(t, bad, []string{
		"cmd/codvian-router|TestNonexistentQuarantineEntry|2026-12-15|this test does not exist",
	})
	if err := validateList(t, root, bad); err == nil {
		t.Fatal("validator accepted a nonexistent test")
	}
}

// quarantineMaxAgeDays is how long a quarantined test may stay on the
// list without removal or re-investigation. The shell runner
// (scripts/quarantine-run.sh) enforces the same limit.
const quarantineMaxAgeDays = 180

// validateList applies the same rules the CI quarantine job enforces.
func validateList(t *testing.T, root string, path string) error {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	ln := 0
	for _, raw := range strings.Split(string(data), "\n") {
		ln++
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "|", 4)
		if len(parts) != 4 {
			return fmt.Errorf("line %d: want package|test|since|reason, got %d fields", ln, len(parts))
		}
		pkg := strings.TrimSpace(parts[0])
		test := strings.TrimSpace(parts[1])
		since := strings.TrimSpace(parts[2])
		reason := strings.TrimSpace(parts[3])
		if pkg == "" || test == "" || since == "" || reason == "" {
			return fmt.Errorf("line %d: empty field", ln)
		}
		if !regexp.MustCompile(`^Test[A-Za-z0-9_]+$`).MatchString(test) {
			return fmt.Errorf("line %d: test name must be a Go test function: %q", ln, test)
		}
		sinceTime, err := time.Parse("2006-01-02", since)
		if err != nil {
			return fmt.Errorf("line %d: since must be YYYY-MM-DD: %q", ln, since)
		}
		if age := int(time.Since(sinceTime).Hours() / 24); age > quarantineMaxAgeDays {
			return fmt.Errorf("line %d: %s is %d days old (since %s), older than the %d-day max age", ln, test, age, since, quarantineMaxAgeDays)
		}
		key := pkg + "/" + test
		if seen[key] {
			return fmt.Errorf("line %d: duplicate entry %s", ln, key)
		}
		seen[key] = true
		if !testExists(root, pkg, test) {
			return fmt.Errorf("line %d: %s does not exist in ./%s", ln, test, pkg)
		}
	}
	return nil
}

// testExists reports whether func test exists in a *_test.go of ./pkg.
func testExists(root, pkg, test string) bool {
	matches, err := filepath.Glob(filepath.Join(root, pkg, "*_test.go"))
	if err != nil {
		return false
	}
	re := regexp.MustCompile("^func[ \t]+" + regexp.QuoteMeta(test) + "[ \t]*\\(")
	for _, m := range matches {
		data, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if re.MatchString(line) {
				return true
			}
		}
	}
	return false
}

func writeList(t *testing.T, path string, entries []string) {
	t.Helper()
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintln(&b, e)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("writing temp list: %v", err)
	}
}

// repoRoot returns the module root (this package lives at <root>/internal/qa).
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	abs, err := filepath.Abs(filepath.Join(dir, "..", ".."))
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	return abs
}

// TestQuarantineIsolationCoversAllCIPaths pins quarantine isolation:
// every test-executing line in the workflows and the gate scripts must
// splice in scripts/quarantine-skip.sh, so a listed test runs only in
// the flaky-quarantine job. Exempt, because they execute no tests:
// compile-only `go test -c`, fuzz/benchmark `-run '^$'` lines, comment
// lines, and run_step labels (the command they label is checked on its
// own line). scripts/pkgtest.sh is a manual targeted runner and
// scripts/quarantine-run.sh is the quarantine job itself; both are
// explicit invocations, not CI paths, and are out of scope here.
func TestQuarantineIsolationCoversAllCIPaths(t *testing.T) {
	root := repoRoot(t)
	var files []string
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatalf("glob workflows: %v", err)
	}
	files = append(files, workflows...)
	for _, s := range []string{"ci.sh", "check-coverage.sh", "check-route-guard.sh", "gate.sh"} {
		files = append(files, filepath.Join(root, "scripts", s))
	}
	checked := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		rel, _ := filepath.Rel(root, f)
		for i, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, "go test") {
				continue
			}
			trimmed := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(trimmed, "#"):
				continue // comment
			case strings.Contains(line, "go test -c "):
				continue // compile only, executes no tests
			case strings.Contains(line, "-run=^$"), strings.Contains(line, "-run '^$'"), strings.Contains(line, "-run='^$'"):
				continue // fuzz/benchmark: no test functions run
			case strings.Contains(line, `run_step "go test`):
				continue // step label; the command line is checked separately
			}
			checked++
			if !strings.Contains(line, "scripts/quarantine-skip.sh") {
				t.Errorf("%s:%d: test-executing line does not splice scripts/quarantine-skip.sh, a quarantined test would run here: %s", rel, i+1, trimmed)
			}
		}
	}
	if checked < 20 {
		t.Fatalf("only %d test-executing lines checked; the isolation scan is not covering the CI paths it claims to", checked)
	}
}

// TestCIBreadthGuardsWired pins the Semgrep firing guard and the
// Scorecard event guard: the rules
// must stay satisfiable (pattern-either alternatives, including the
// 0o777 spelling and both weak-cipher imports) and the semgrep CI job
// must plant a violating fixture and require the scan to fail on it
// before scanning the real tree. A ruleset that cannot fire would
// otherwise keep the blocking job green with 0 findings forever.
func TestCIBreadthGuardsWired(t *testing.T) {
	root := repoRoot(t)
	rules, err := os.ReadFile(filepath.Join(root, "semgrep", "ci.yaml"))
	if err != nil {
		t.Fatalf("read semgrep rules: %v", err)
	}
	for _, want := range []string{
		"pattern-either:",
		"os.WriteFile($PATH, $DATA, 0777)",
		"os.WriteFile($PATH, $DATA, 511)",
		"os.WriteFile($PATH, $DATA, 0o777)",
		`import "crypto/des"`,
		`import "crypto/rc4"`,
	} {
		if !strings.Contains(string(rules), want) {
			t.Errorf("semgrep/ci.yaml is missing firing alternative %q", want)
		}
	}
	if n := strings.Count(string(rules), "pattern-either:"); n < 2 {
		t.Errorf("semgrep/ci.yaml has %d pattern-either blocks, want one per rule (an ANDed patterns: list makes a rule unsatisfiable)", n)
	}
	ci, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	for _, want := range []string{
		"semgrep-firing-fixture/fixture.go",
		`_ "crypto/des"`,
		`_ "crypto/rc4"`,
		"os.WriteFile(\"x\", nil, 0o777)",
		"semgrep --config semgrep/ci.yaml --error semgrep-firing-fixture",
		"GO.WORLD_WRITABLE_FILE_MODE",
		"GO.DEPRECATED_WEAK_CIPHER",
		"semgrep --config semgrep/ci.yaml --error .",
		"rm -rf semgrep-firing-fixture",
	} {
		if !strings.Contains(string(ci), want) {
			t.Errorf("ci.yml semgrep firing guard is missing %q", want)
		}
	}
	// Scorecard: scorecard-action only supports the default branch on
	// push events, so the job must stay scoped to pull requests and
	// main pushes (a feature-branch push run failed with "Only the
	// default branch main is supported").
	if !strings.Contains(string(ci), "if: github.event_name == 'pull_request' || github.ref == 'refs/heads/main'") {
		t.Errorf("ci.yml scorecard job is missing its pull_request/main event guard")
	}
	// upload-artifact truth: if-no-files-found: error only fails when
	// NO listed file exists, so the explicit both-reports check (not
	// the upload) is what fails the job on one missing report, and
	// the comment must keep saying so.
	for _, want := range []string{
		"Require both scorecard reports (upload-artifact alone would pass with one)",
		"for f in scorecard.sarif scorecard.json; do",
		`echo "FAIL: $f was not produced" >&2; exit 1`,
		"fails when NO listed file exists",
	} {
		if !strings.Contains(string(ci), want) {
			t.Errorf("ci.yml scorecard both-reports guard/comment is missing %q", want)
		}
	}
	dast, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "nightly-dast.yml"))
	if err != nil {
		t.Fatalf("read nightly-dast.yml: %v", err)
	}
	for _, want := range []string{
		"The upload step is NOT a second guard",
		"zap-output.txt is created by the redirect above even when ZAP",
		"if [ ! -f zap-report.json ] && [ ! -f zap-report.html ]; then",
	} {
		if !strings.Contains(string(dast), want) {
			t.Errorf("nightly-dast.yml upload-artifact comment/guard is missing %q", want)
		}
	}
	// The fixture scan must come before the real scan, and the assert
	// between them: fixture -> expected failure -> assert+remove -> scan.
	fixture := strings.Index(string(ci), "Semgrep must fire on the fixture")
	assert := strings.Index(string(ci), "PASS: Semgrep fired on the planted fixture")
	real := strings.LastIndex(string(ci), "Semgrep SAST scan of the full tree")
	if fixture < 0 || assert < fixture || real < assert {
		t.Errorf("ci.yml semgrep steps out of order: fixture=%d assert=%d real=%d", fixture, assert, real)
	}
}

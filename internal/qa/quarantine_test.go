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

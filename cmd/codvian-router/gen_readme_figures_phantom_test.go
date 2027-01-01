package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenReadmeFiguresIgnoresPhantomSignatures is the regression guard
// for the README test-count phantom bug: the figures generator once
// counted test functions with an unanchored text search, so a comment,
// a string literal, or a block comment merely containing a
// test-function signature inflated the count (it wrote 6,413 where the
// tree has 6,410 standard tests, failing
// TestCLIDocsReadmeTestFuncCount at its own head). The generator now
// counts parsed declarations only; this test drives its production
// counting path (count mode) on a fixture full of phantoms and proves
// only real declarations move the count.
func TestGenReadmeFiguresIgnoresPhantomSignatures(t *testing.T) {
	sig := "func Test" + "Phantom(t *testing.T) {}"
	mainSig := "func Test" + "Main(m *testing.M) {}"
	lines := []string{
		"package fixture",
		"",
		`import "testing"`,
		"",
		"// a line comment carrying a signature: " + sig,
		"/*",
		sig,
		mainSig,
		"*/",
		`var inString = "` + sig + `"`,
		"var inRawString = `" + sig + "`",
		"",
		"func Test" + "RealOne(t *testing.T) {}",
		"func Test" + "RealTwo(t *testing.T) {}",
		"func Test" + "HelperNotATest(x int) {}",
		"func Test" + "Main(m *testing.M) {}",
		"type suite struct{}",
		"func (s suite) Test" + "MethodNotCounted(t *testing.T) {}",
	}
	fixture := filepath.Join(t.TempDir(), "fixture_test.go")
	if err := os.WriteFile(fixture, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	generator := filepath.Join("..", "..", "scripts", "gen-readme-figures.go")
	out, err := exec.Command("go", "run", generator, "count", fixture).CombinedOutput()
	if err != nil {
		t.Fatalf("generator count mode failed: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := "standard=2 testmain=1"
	if got != want {
		t.Errorf("phantom signatures moved the count: got %q, want %q (only the 2 real standard tests and 1 real TestMain may count)", got, want)
	}
}

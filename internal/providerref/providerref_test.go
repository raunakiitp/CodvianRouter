package providerref

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/catalog"
)

// repoRoot is the repository root relative to this package directory
// (go test runs with the CWD set to the package source dir).
var repoRoot = filepath.Join("..", "..")

// TestProviderReferenceInSync keeps the committed docs/PROVIDERS.md in
// lock-step with the live catalog registry: it renders the reference
// from catalog.All(), compares it byte-for-byte with the committed
// file, regenerates the file through the real writer into a temp path
// and fails on any diff, and pins the release-checklist row count
// (`grep -c '^| '` must equal the live provider count).
func TestProviderReferenceInSync(t *testing.T) {
	all := catalog.All()
	if len(all) == 0 {
		t.Fatal("live catalog is empty; the provider reference cannot be generated")
	}

	onDisk, err := os.ReadFile(filepath.Join(repoRoot, "docs", "PROVIDERS.md"))
	if err != nil {
		t.Fatalf("reading committed %s: %v (regenerate with `go run scripts/gen-provider-reference.go`)", DefaultPath, err)
	}

	rendered, err := Render(all)
	if err != nil {
		t.Fatalf("rendering provider reference from the live catalog: %v", err)
	}
	// Line endings are normalised before the byte comparison: git
	// checkouts can carry CRLF without any content drift (the same
	// normLF pattern the OpenAPI sync test uses).
	if !bytes.Equal(normLF([]byte(rendered)), normLF(onDisk)) {
		t.Fatalf("%s is out of sync with the live catalog (%d providers): regenerate with `go run scripts/gen-provider-reference.go` — %s",
			DefaultPath, len(all), firstDiff(string(normLF(onDisk)), string(normLF([]byte(rendered)))))
	}

	// Regenerate to a temp file through the real writer path and fail
	// on any diff against the committed bytes.
	regenPath := filepath.Join(t.TempDir(), "PROVIDERS.md")
	rows, err := Write(regenPath, all)
	if err != nil {
		t.Fatalf("regenerating to temp file %s: %v", regenPath, err)
	}
	regen, err := os.ReadFile(regenPath)
	if err != nil {
		t.Fatalf("re-reading regenerated temp file: %v", err)
	}
	if !bytes.Equal(normLF(regen), normLF(onDisk)) {
		t.Fatalf("regenerated %s differs from the committed file: %s",
			regenPath, firstDiff(string(onDisk), string(regen)))
	}
	if rows != len(all) {
		t.Fatalf("writer reported %d rows but the live catalog has %d providers", rows, len(all))
	}

	// Pin the release-checklist acceptance count: lines starting with
	// the data-row prefix must equal the live provider count exactly —
	// the header and separator must never carry the prefix.
	if got := countRows(string(onDisk)); got != len(all) {
		t.Fatalf("%s has %d `^| ` rows but the live catalog has %d providers — the generated reference disagrees with the catalog", DefaultPath, got, len(all))
	}
}

// TestProviderReferenceDeterministic proves the generation is
// deterministic: two renders of the same catalog are byte-identical and
// two temp-file writes through the real writer are byte-identical, so
// the committed reference cannot churn between runs.
func TestProviderReferenceDeterministic(t *testing.T) {
	all := catalog.All()
	a, err := Render(all)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	b, err := Render(all)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if a != b {
		t.Fatalf("two renders of the same catalog differ — generation is not deterministic")
	}

	dir := t.TempDir()
	p1 := filepath.Join(dir, "a.md")
	p2 := filepath.Join(dir, "b.md")
	if _, err := Write(p1, all); err != nil {
		t.Fatalf("write %s: %v", p1, err)
	}
	if _, err := Write(p2, all); err != nil {
		t.Fatalf("write %s: %v", p2, err)
	}
	raw1, err := os.ReadFile(p1)
	if err != nil {
		t.Fatalf("read %s: %v", p1, err)
	}
	raw2, err := os.ReadFile(p2)
	if err != nil {
		t.Fatalf("read %s: %v", p2, err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("two temp-file writes of the same catalog differ — generation is not deterministic")
	}
}

// normLF normalises CRLF line endings to LF so the committed file and
// a fresh regeneration compare equal regardless of checkout settings
// (the same pattern the OpenAPI sync test uses).
func normLF(b []byte) []byte {
	return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
}

// firstDiff returns a compact description of the first line that
// differs between two rendered documents, for the failure message.
func firstDiff(want, got string) string {
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")
	for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
		var w, g string
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if w != g {
			return fmt.Sprintf("line %d differs (committed %d lines vs regenerated %d lines): committed %q vs regenerated %q",
				i+1, len(wantLines), len(gotLines), truncate(w), truncate(g))
		}
	}
	return "documents have equal lines but differ in trailing bytes"
}

// truncate shortens a line for the failure message.
func truncate(s string) string {
	if len(s) > 120 {
		return s[:117] + "..."
	}
	return s
}

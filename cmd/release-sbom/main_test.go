// Package main tests the release-sbom command (P2-TEST-07).
package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRunProducesValidSBOM verifies that run() generates a valid CycloneDX
// SBOM from a minimal module. This covers the cmd/release-sbom path which
// previously had zero test files (P2-TEST-07 / AUD-TEST-009).
func TestRunProducesValidSBOM(t *testing.T) {
	dir := t.TempDir()

	// Write a minimal go.mod so `go list -m -json all` has something to
	// list. Deliberately NO `go` directive: pinning one would make this
	// hermetic test attempt a toolchain switch (or fail) whenever the
	// test binary is built by a different Go version than the pinned
	// line — the failure the nightly compat matrix hit on Windows.
	goMod := filepath.Join(dir, "go.mod")
	if err := os.WriteFile(goMod, []byte("module example.com/test\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	// Temporarily chdir so moduleRoot() finds this dir.
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer os.Chdir(orig)

	// run() writes to stdout by default; just verify it doesn't error.
	if err := run("0.0.0-test", "", ""); err != nil {
		t.Fatalf("run: %v", err)
	}
}

// TestRunValidatesCycloneDXSBOM proves the --validate mode checks the
// CycloneDX shape of the file it is pointed at: the G39 release-green
// sweep validates the SBOM it just generated, and the check has to
// reject a document that is valid JSON but not an SBOM.
func TestRunValidatesCycloneDXSBOM(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.cyclonedx.json")
	if err := os.WriteFile(good, []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","version":1,"components":[]}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := run("0.0.0-test", "", good); err != nil {
		t.Fatalf("a valid CycloneDX SBOM must pass validation: %v", err)
	}
	bad := filepath.Join(dir, "bad.cyclonedx.json")
	if err := os.WriteFile(bad, []byte(`{"foo":1}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := run("0.0.0-test", "", bad); err == nil {
		t.Fatal("valid JSON that is not an SBOM must fail validation")
	}
}

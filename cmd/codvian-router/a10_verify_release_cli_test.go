package main

// A10.1 item 9 - verify-release [DIR], through the REAL CLI entry
// (run()): passes on a good directory (every file matches
// checksums.txt), fails on a tampered one (one flipped byte) naming
// the tampered file, and fails when the manifest is missing.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// a10ReleaseDir builds a release directory with the given files and
// a matching checksums.txt manifest.
func a10ReleaseDir(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	var manifest strings.Builder
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
		sum := sha256.Sum256(data)
		manifest.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(manifest.String()), 0o644); err != nil {
		t.Fatalf("WriteFile checksums.txt: %v", err)
	}
	return dir
}

func TestRunVerifyReleaseGoodDirPasses(t *testing.T) {
	dir := a10ReleaseDir(t, map[string][]byte{
		"codvian-router-linux-amd64.tar.gz": []byte("fake archive bytes v1"),
		"codvian-router-windows-amd64.zip":  []byte("fake zip bytes v1"),
	})
	var code int
	out, errOut := a10CaptureOutput(t, func() {
		code = run([]string{"verify-release", dir})
	})
	if code != 0 {
		t.Fatalf("verify-release good dir exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(out, "verified: 2 file(s)") || !strings.Contains(out, dir) {
		t.Errorf("verify-release stdout %q does not name the dir and the file count", out)
	}
}

func TestRunVerifyReleaseTamperedByteFails(t *testing.T) {
	dir := a10ReleaseDir(t, map[string][]byte{
		"codvian-router-linux-amd64.tar.gz": []byte("fake archive bytes v1"),
	})
	// Flip one byte inside the listed archive.
	archive := filepath.Join(dir, "codvian-router-linux-amd64.tar.gz")
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatalf("ReadFile archive: %v", err)
	}
	data[5] ^= 0x01
	if err := os.WriteFile(archive, data, 0o644); err != nil {
		t.Fatalf("WriteFile tampered archive: %v", err)
	}

	var code int
	out, errOut := a10CaptureOutput(t, func() {
		code = run([]string{"verify-release", dir})
	})
	if code == 0 {
		t.Fatalf("verify-release tampered dir exit = 0, want non-zero (stdout %q)", out)
	}
	if !strings.Contains(errOut, "MISMATCH") || !strings.Contains(errOut, "codvian-router-linux-amd64.tar.gz") {
		t.Errorf("verify-release tampered dir stderr %q does not name the tampered file", errOut)
	}
}

func TestRunVerifyReleaseMissingManifestFails(t *testing.T) {
	dir := t.TempDir()
	var code int
	_, errOut := a10CaptureOutput(t, func() {
		code = run([]string{"verify-release", dir})
	})
	if code == 0 {
		t.Fatalf("verify-release without checksums.txt exit = 0, want non-zero")
	}
	if !strings.Contains(errOut, "checksums") {
		t.Errorf("verify-release missing manifest stderr %q does not name the manifest", errOut)
	}
}

func TestRunVerifyReleaseMissingFileFails(t *testing.T) {
	dir := a10ReleaseDir(t, map[string][]byte{
		"codvian-router-linux-amd64.tar.gz": []byte("fake archive bytes v1"),
	})
	// Remove a listed file: the manifest references something absent.
	if err := os.Remove(filepath.Join(dir, "codvian-router-linux-amd64.tar.gz")); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	var code int
	_, errOut := a10CaptureOutput(t, func() {
		code = run([]string{"verify-release", dir})
	})
	if code == 0 {
		t.Fatalf("verify-release with a missing listed file exit = 0, want non-zero")
	}
	if !strings.Contains(errOut, "codvian-router-linux-amd64.tar.gz") {
		t.Errorf("verify-release missing file stderr %q does not name the missing file", errOut)
	}
}

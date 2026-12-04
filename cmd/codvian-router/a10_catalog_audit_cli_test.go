package main

// A10.1 item 8 - catalog audit, through the REAL CLI entry (run()):
// a full audit run (models.dev served from a LOCAL mock, reachability
// skipped) writes the dated JSON + Markdown report and the dashboard
// JSON, and NEVER edits the catalog. The default out-dir is an
// ABSOLUTE path derived from the config/binary location (DEFECT fix):
// the audit below runs from an unrelated working directory and its
// reports still land inside the config area, not in the cwd.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// a10RepoRoot locates the checkout this test file lives in
// (<repo>/cmd/codvian-router/<file>).
func a10RepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// a10HashTree hashes every file under dir into one digest, so a test
// can prove a directory was not touched.
func a10HashTree(t *testing.T, dir string) string {
	t.Helper()
	files := a10WalkFiles(t, dir)
	h := sha256.New()
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			t.Fatalf("ReadFile %s: %v", rel, err)
		}
		sum := sha256.Sum256(data)
		h.Write([]byte(rel + ":" + hex.EncodeToString(sum[:]) + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestRunCatalogAuditWritesReportsAndNeverEditsCatalog(t *testing.T) {
	isolateUserDirs(t)
	// models.dev stands in as a local mock returning an empty catalog.
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer remote.Close()

	// Config lives in its own directory; the default output paths are
	// derived from it (the binary here is the test binary in a temp
	// dir with no go.mod above it).
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.json")
	cfg := config.DefaultConfig(filepath.Join(cfgDir, "data"))
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("Save config: %v", err)
	}

	// Run from an unrelated working directory: nothing may be written
	// there (the old relative "docs" default would land here).
	cwd := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	defer func() { _ = os.Chdir(oldWD) }()

	catalogDir := filepath.Join(a10RepoRoot(t), "internal", "catalog")
	before := a10HashTree(t, catalogDir)

	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "catalog", "audit",
			"--models-dev-url", remote.URL, "--skip-reachability"})
	})
	if code != 0 {
		t.Fatalf("catalog audit exit = %d, want 0 (stdout %q, stderr %q)", code, out, errOut)
	}

	stamp := time.Now().Format("2006-01-02")
	jsonPath := filepath.Join(cfgDir, "docs", "catalog-audit-"+stamp+".json")
	mdPath := filepath.Join(cfgDir, "docs", "catalog-audit-"+stamp+".md")
	webPath := filepath.Join(cfgDir, "web", "catalog-audit.json")
	for _, p := range []string{jsonPath, mdPath, webPath} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("expected report %s was not written: %v (stdout %q)", p, err, out)
		}
	}
	// The default paths are absolute and under the config dir, and the
	// run says so.
	if !strings.Contains(out, jsonPath) || !strings.Contains(out, webPath) {
		t.Errorf("audit stdout %q does not name the absolute report paths %s / %s", out, jsonPath, webPath)
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("ReadFile report: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("report %s is not JSON: %v", jsonPath, err)
	}
	if len(parsed) == 0 {
		t.Errorf("report %s is an empty JSON object", jsonPath)
	}
	// Nothing landed in the working directory.
	for _, stray := range []string{"docs", "web"} {
		if _, err := os.Stat(filepath.Join(cwd, stray)); !os.IsNotExist(err) {
			t.Errorf("audit wrote %s/ into the process cwd (err %v) — the default out-dir must be absolute", stray, err)
		}
	}
	// The catalog source was never edited.
	after := a10HashTree(t, catalogDir)
	if before != after {
		t.Errorf("catalog audit edited the catalog: hash %s -> %s", before, after)
	}
}

// TestCatalogAuditBaseDirPrefersCheckout: the base dir is the repo
// checkout when the running binary lives in one (nearest ancestor go.mod),
// else the config file's directory, else ".".
func TestCatalogAuditBaseDirPrefersCheckout(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	// The test binary lives in a temp dir with no go.mod ancestor, so
	// the config file's directory is the base.
	if got := catalogAuditBaseDir(options{configPath: cfgPath}); got != dir {
		t.Errorf("catalogAuditBaseDir(config %s) = %q, want %q", cfgPath, got, dir)
	}
}

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/quality"
)

// writeRaw writes body to dir/name without any JSON encoding, so a test can
// hand compareFiles input that is malformed or wrongly shaped.
func writeRaw(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// validBaselineFile writes a minimal, valid baseline document.
func validBaselineFile(t *testing.T, dir string) string {
	t.Helper()
	return writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"coverage_percent": {Value: f64(80.0), Direction: quality.HigherIsBetter, Measured: true},
		},
	})
}

// TestCompareFilesErrorPaths drives every error branch of compareFiles: an
// unreadable baseline, a malformed or wrongly-shaped baseline, a baseline that
// fails validation, and an unreadable, malformed or wrongly-shaped measured
// document. Each case must surface an error and never a violation list, so a
// gate reading a bad file fails instead of silently passing.
func TestCompareFilesErrorPaths(t *testing.T) {
	validMeasured := func(t *testing.T, dir string) string {
		t.Helper()
		return writeJSON(t, dir, "measured.json", quality.Measured{
			Metrics: map[string]float64{"coverage_percent": 81.0},
		})
	}

	cases := []struct {
		name         string
		wantErr      string // substring of the error, empty when err is a bare read error
		wantNotExist bool   // the returned error must be os.ErrNotExist
		baseline     func(t *testing.T, dir string) string
		measured     func(t *testing.T, dir string) string
	}{
		{
			name:         "baseline missing",
			wantNotExist: true,
			baseline:     func(t *testing.T, dir string) string { return filepath.Join(dir, "absent-baseline.json") },
			measured:     validMeasured,
		},
		{
			name:     "baseline malformed",
			wantErr:  "parse baseline",
			baseline: func(t *testing.T, dir string) string { return writeRaw(t, dir, "baseline.json", "{not json") },
			measured: validMeasured,
		},
		{
			name:     "baseline wrong shape",
			wantErr:  "parse baseline",
			baseline: func(t *testing.T, dir string) string { return writeRaw(t, dir, "baseline.json", "[1,2,3]") },
			measured: validMeasured,
		},
		{
			name:    "baseline measured without value",
			wantErr: "marked measured but has no value",
			baseline: func(t *testing.T, dir string) string {
				return writeJSON(t, dir, "baseline.json", quality.Baseline{
					Schema: 1,
					Metrics: map[string]quality.Metric{
						"coverage_percent": {Direction: quality.HigherIsBetter, Measured: true},
					},
				})
			},
			measured: validMeasured,
		},
		{
			name:    "baseline invalid direction",
			wantErr: `invalid direction`,
			baseline: func(t *testing.T, dir string) string {
				return writeJSON(t, dir, "baseline.json", quality.Baseline{
					Schema: 1,
					Metrics: map[string]quality.Metric{
						"coverage_percent": {Value: f64(80.0), Direction: "sideways", Measured: true},
					},
				})
			},
			measured: validMeasured,
		},
		{
			name:         "measured missing",
			wantNotExist: true,
			baseline:     validBaselineFile,
			measured:     func(t *testing.T, dir string) string { return filepath.Join(dir, "absent-measured.json") },
		},
		{
			name:     "measured malformed",
			wantErr:  "parse measured",
			baseline: validBaselineFile,
			measured: func(t *testing.T, dir string) string { return writeRaw(t, dir, "measured.json", "{oops") },
		},
		{
			name:     "measured wrong shape",
			wantErr:  "parse measured",
			baseline: validBaselineFile,
			measured: func(t *testing.T, dir string) string { return writeRaw(t, dir, "measured.json", "[1,2,3]") },
		},
		{
			name:     "measured value not a number",
			wantErr:  "parse measured",
			baseline: validBaselineFile,
			measured: func(t *testing.T, dir string) string {
				return writeRaw(t, dir, "measured.json", `{"metrics":{"coverage_percent":"high"}}`)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			baseline := tc.baseline(t, dir)
			measured := tc.measured(t, dir)
			violations, err := compareFiles(baseline, measured, nil)
			if err == nil {
				t.Fatalf("compareFiles(%q, %q) = %+v, want an error", baseline, measured, violations)
			}
			if violations != nil {
				t.Fatalf("a failed load must return no violations, got %+v", violations)
			}
			if tc.wantNotExist && !os.IsNotExist(err) {
				t.Fatalf("want an os.ErrNotExist read error, got %v", err)
			}
			if tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not name the failing branch (%q)", err, tc.wantErr)
			}
		})
	}
}

// TestCLICompareMissingFileExitsOne proves the error branch reaches the CLI:
// compare with an unreadable input exits 1 (must(err)), never 0.
func TestCLICompareMissingFileExitsOne(t *testing.T) {
	bin := buildBin(t)
	dir := t.TempDir()
	measured := writeJSON(t, dir, "measured.json", quality.Measured{
		Metrics: map[string]float64{"coverage_percent": 81.0},
	})
	_, stderr, err := runBin(t, bin, "compare", filepath.Join(dir, "absent-baseline.json"), measured)
	var exitCode int
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		}
	}
	if exitCode != 1 {
		t.Fatalf("compare with a missing baseline should exit 1, got %v (%d)\n%s", err, exitCode, stderr.String())
	}
	if !strings.Contains(stderr.String(), "qualitymetrics:") {
		t.Fatalf("missing-baseline error should be reported on stderr, got %q", stderr.String())
	}
}

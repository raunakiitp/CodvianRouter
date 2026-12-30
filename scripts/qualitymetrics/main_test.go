package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/quality"
)

// pkgDir returns the directory holding this test file (the qualitymetrics
// package directory) so builds run against the right module root.
func pkgDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(file)
}

// f64 boxes a float64 as a *float64 for baseline metrics.
func f64(v float64) *float64 { return &v }

// writeJSON marshals v with indentation and writes it to dir/name, returning
// the written path.
func writeJSON(t *testing.T, dir, name string, v any) string {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultRootsUsesArgsAndDefaults(t *testing.T) {
	got := defaultRoots([]string{"foo", "bar"})
	if len(got) != 2 || got[0] != "foo" || got[1] != "bar" {
		t.Fatalf("defaultRoots with args = %v, want [foo bar]", got)
	}
	for _, args := range [][]string{nil, {}} {
		got = defaultRoots(args)
		if len(got) != 2 || got[0] != "cmd" || got[1] != "internal" {
			t.Fatalf("defaultRoots(%v) = %v, want [cmd internal]", args, got)
		}
	}
}

func TestCompareFilesPassesWhenAtOrBetter(t *testing.T) {
	dir := t.TempDir()
	baseline := writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"max_function_complexity": {Value: f64(25), Direction: quality.LowerIsBetter, Measured: true},
			"coverage_percent":        {Value: f64(80.0), Direction: quality.HigherIsBetter, Measured: true},
		},
	})
	measured := writeJSON(t, dir, "measured.json", quality.Measured{
		Metrics: map[string]float64{
			"max_function_complexity": 20,   // better
			"coverage_percent":        80.0, // equal
		},
	})
	got, err := compareFiles(baseline, measured, nil)
	if err != nil {
		t.Fatalf("compareFiles: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("at-or-better must pass, got violations: %+v", got)
	}
}

func TestCompareFilesFailsWhenWorse(t *testing.T) {
	dir := t.TempDir()
	baseline := writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"max_function_complexity": {Value: f64(25), Direction: quality.LowerIsBetter, Measured: true},
			"coverage_percent":        {Value: f64(80.0), Direction: quality.HigherIsBetter, Measured: true},
		},
	})
	measured := writeJSON(t, dir, "measured.json", quality.Measured{
		Metrics: map[string]float64{
			"max_function_complexity": 30,   // worse: above a lower-is-better baseline
			"coverage_percent":        79.4, // worse: below a higher-is-better baseline
		},
	})
	got, err := compareFiles(baseline, measured, nil)
	if err != nil {
		t.Fatalf("compareFiles: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 violations, got %d: %+v", len(got), got)
	}
	kinds := map[string]string{}
	for _, v := range got {
		kinds[v.Metric] = v.Kind
	}
	if kinds["max_function_complexity"] != "worse" || kinds["coverage_percent"] != "worse" {
		t.Fatalf("expected both metrics reported as worse, got %+v", got)
	}
}

func TestCompareFilesSkipsUnmeasuredEntries(t *testing.T) {
	dir := t.TempDir()
	baseline := writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"coverage_percent":        {Value: f64(80.0), Direction: quality.HigherIsBetter, Measured: true},
			"mutation_killed_percent": {Direction: quality.HigherIsBetter, Measured: false, Reason: "not measured this cycle"},
		},
	})
	measured := writeJSON(t, dir, "measured.json", quality.Measured{
		Metrics: map[string]float64{"coverage_percent": 80.0},
	})
	if got, err := compareFiles(baseline, measured, nil); err != nil {
		t.Fatalf("compareFiles: %v", err)
	} else if len(got) != 0 {
		t.Fatalf("unmeasured baseline entries must never fail, got: %+v", got)
	}
}

func TestCompareFilesMissingMeasurementIsViolation(t *testing.T) {
	dir := t.TempDir()
	baseline := writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"coverage_percent": {Value: f64(80.0), Direction: quality.HigherIsBetter, Measured: true},
		},
	})
	measured := writeJSON(t, dir, "measured.json", quality.Measured{Metrics: map[string]float64{}})
	got, err := compareFiles(baseline, measured, nil)
	if err != nil {
		t.Fatalf("compareFiles: %v", err)
	}
	if len(got) != 1 || got[0].Kind != "missing" || got[0].Metric != "coverage_percent" {
		t.Fatalf("want one missing violation, got %+v", got)
	}
}

func TestCompareFilesOnlyFiltersNamedMetrics(t *testing.T) {
	dir := t.TempDir()
	baseline := writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"max_function_complexity": {Value: f64(25), Direction: quality.LowerIsBetter, Measured: true},
			"coverage_percent":        {Value: f64(80.0), Direction: quality.HigherIsBetter, Measured: true},
		},
	})
	measured := writeJSON(t, dir, "measured.json", quality.Measured{
		Metrics: map[string]float64{
			"max_function_complexity": 30,   // worse, but not in `only`
			"coverage_percent":        79.4, // worse and in `only`
		},
	})
	got, err := compareFiles(baseline, measured, []string{"coverage_percent"})
	if err != nil {
		t.Fatalf("compareFiles: %v", err)
	}
	if len(got) != 1 || got[0].Metric != "coverage_percent" {
		t.Fatalf("want only coverage_percent violation, got %+v", got)
	}
}

// buildBin compiles the qualitymetrics command into a temp binary and returns
// its path, exercising the real command end to end.
func buildBin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "qualitymetrics")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = pkgDir(t)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out.String())
	}
	return bin
}

func runBin(t *testing.T, bin string, args ...string) (stdout, stderr bytes.Buffer, err error) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Dir = t.TempDir()
	err = cmd.Run()
	return stdout, stderr, err
}

func TestCLIComplexityReportsSample(t *testing.T) {
	bin := buildBin(t)
	src := t.TempDir()
	sample := filepath.Join(src, "sample.go")
	if err := os.WriteFile(sample, []byte(`package sample

func f(x int) int {
	for i := 0; i < x; i++ {
		if i%2 == 0 && i > 2 {
			x++
		}
	}
	return x
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := runBin(t, bin, "complexity", src)
	if err != nil {
		t.Fatalf("qualitymetrics complexity failed: %v\n%s", err, stderr.String())
	}
	var res quality.ComplexityResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("parse output: %v\n%s", err, stdout.String())
	}
	if res.Functions != 1 {
		t.Fatalf("want 1 function, got %d", res.Functions)
	}
	if res.Max != 4 {
		t.Fatalf("want max complexity 4 (1 base + for + if + &&), got %d", res.Max)
	}
}

func TestCLIDuplicationDetectsClones(t *testing.T) {
	bin := buildBin(t)
	body := `package sample

func process(x int) int {
	total := 0
	for i := 0; i < x; i++ {
		total += i * 2
		if total > 100 {
			total = total - x
		}
	}
	return total + x
}
`
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.go"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "b.go"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := runBin(t, bin, "duplication", src)
	if err != nil {
		t.Fatalf("qualitymetrics duplication failed: %v\n%s", err, stderr.String())
	}
	var res quality.DuplicationResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("parse output: %v\n%s", err, stdout.String())
	}
	if res.DuplicationPercent <= 0 {
		t.Fatalf("identical functions must register as duplicated, got %+v", res)
	}
}

func TestCLICompareExitCodes(t *testing.T) {
	bin := buildBin(t)
	dir := t.TempDir()
	baseline := writeJSON(t, dir, "baseline.json", quality.Baseline{
		Schema: 1,
		Metrics: map[string]quality.Metric{
			"max_function_complexity": {Value: f64(25), Direction: quality.LowerIsBetter, Measured: true},
		},
	})

	// Measured better than baseline: exit 0.
	measuredOK := writeJSON(t, dir, "measured_ok.json", quality.Measured{
		Metrics: map[string]float64{"max_function_complexity": 20},
	})
	if _, _, err := runBin(t, bin, "compare", baseline, measuredOK); err != nil {
		t.Fatalf("compare at-or-better should exit 0: %v", err)
	}

	// Measured worse than baseline: exit 1.
	measuredBad := writeJSON(t, dir, "measured_bad.json", quality.Measured{
		Metrics: map[string]float64{"max_function_complexity": 30},
	})
	_, _, err := runBin(t, bin, "compare", baseline, measuredBad)
	var exitCode int
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		}
	}
	if exitCode != 1 {
		t.Fatalf("compare worse should exit 1, got %v (%d)", err, exitCode)
	}
}

func TestCLIUsageNoArgsExitsTwo(t *testing.T) {
	bin := buildBin(t)
	_, _, err := runBin(t, bin)
	var exitCode int
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		}
	}
	if exitCode != 2 {
		t.Fatalf("no args should exit 2, got %v (%d)", err, exitCode)
	}
}

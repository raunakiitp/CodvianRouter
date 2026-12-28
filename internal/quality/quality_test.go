package quality

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func f64(v float64) *float64 { return &v }

func baselineWith(metrics map[string]Metric) Baseline {
	return Baseline{Schema: 1, Metrics: metrics}
}

func TestCompareBaselineFailsWhenWorse(t *testing.T) {
	base := baselineWith(map[string]Metric{
		"total_statement_coverage_percent": {Value: f64(80.0), Direction: HigherIsBetter, Measured: true},
		"max_function_complexity":          {Value: f64(25), Direction: LowerIsBetter, Measured: true},
	})
	measured := Measured{Metrics: map[string]float64{
		"total_statement_coverage_percent": 79.4, // worse: below a higher-is-better baseline
		"max_function_complexity":          30,   // worse: above a lower-is-better baseline
	}}
	v := Compare(base, measured)
	if len(v) != 2 {
		t.Fatalf("want 2 violations, got %d: %+v", len(v), v)
	}
	kinds := map[string]string{}
	for _, x := range v {
		kinds[x.Metric] = x.Kind
	}
	if kinds["total_statement_coverage_percent"] != "worse" || kinds["max_function_complexity"] != "worse" {
		t.Fatalf("expected both metrics reported as worse, got %+v", v)
	}
}

func TestCompareBaselinePassesWhenEqualOrBetter(t *testing.T) {
	base := baselineWith(map[string]Metric{
		"total_statement_coverage_percent": {Value: f64(80.0), Direction: HigherIsBetter, Measured: true},
		"max_function_complexity":          {Value: f64(25), Direction: LowerIsBetter, Measured: true},
		"duplication_percent":              {Value: f64(3.0), Direction: LowerIsBetter, Measured: true},
	})
	measured := Measured{Metrics: map[string]float64{
		"total_statement_coverage_percent": 80.0, // equal
		"max_function_complexity":          20,   // better
		"duplication_percent":              3.0,  // equal
	}}
	if v := Compare(base, measured); len(v) != 0 {
		t.Fatalf("equal-or-better must pass, got violations: %+v", v)
	}
	better := Measured{Metrics: map[string]float64{
		"total_statement_coverage_percent": 91.5,
		"max_function_complexity":          18,
		"duplication_percent":              1.2,
	}}
	if v := Compare(base, better); len(v) != 0 {
		t.Fatalf("better metrics must pass, got violations: %+v", v)
	}
}

func TestCompareSkipsUnmeasuredEntries(t *testing.T) {
	base := baselineWith(map[string]Metric{
		"total_statement_coverage_percent": {Value: f64(80.0), Direction: HigherIsBetter, Measured: true},
		"mutation_killed_rate_percent":     {Measured: false, Direction: HigherIsBetter, Reason: "gremlins unavailable at measurement time"},
	})
	measured := Measured{Metrics: map[string]float64{
		"total_statement_coverage_percent": 80.0,
	}}
	if v := Compare(base, measured); len(v) != 0 {
		t.Fatalf("unmeasured baseline entries must never fail a comparison, got: %+v", v)
	}
}

func TestCompareMissingMeasurementIsViolation(t *testing.T) {
	base := baselineWith(map[string]Metric{
		"total_statement_coverage_percent": {Value: f64(80.0), Direction: HigherIsBetter, Measured: true},
	})
	// A recorded metric with no fresh measurement means the gate stopped
	// measuring it: that must fail, not silently pass.
	if v := Compare(base, Measured{Metrics: map[string]float64{}}); len(v) != 1 || v[0].Kind != "missing" {
		t.Fatalf("want one missing-violation, got %+v", v)
	}
}

func writeSample(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestComplexityMeasuresSyntheticSource(t *testing.T) {
	dir := t.TempDir()
	writeSample(t, dir, "sample.go", `package sample

func f(x int) int {
	for i := 0; i < x; i++ {
		if i%2 == 0 && i > 2 {
			x++
		}
	}
	return x
}
`)
	// 1 (base) + for + if + && = 4
	res, err := Complexity([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.Functions != 1 || res.Max != 4 {
		t.Fatalf("want 1 function of complexity 4, got functions=%d max=%d (%+v)", res.Functions, res.Max, res.Worst)
	}
}

func TestDuplicationDetectsClonedFunctions(t *testing.T) {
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
	dir := t.TempDir()
	writeSample(t, dir, "a.go", body)
	writeSample(t, dir, "b.go", body) // byte-identical clone
	res, err := Duplication([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.DuplicationPercent <= 0 {
		t.Fatalf("identical functions must register as duplicated, got %+v", res)
	}

	// Pin the arithmetic: the percentage is the duplicated share of lines
	// scaled by 100, so it agrees with the reported line counts. Dropping
	// the *100 factor would report a 0..1 ratio and fail here.
	if res.Lines == 0 || res.DuplicatedLines == 0 {
		t.Fatalf("clone fixture must report line counts, got %+v", res)
	}
	wantPct := 100 * float64(res.DuplicatedLines) / float64(res.Lines)
	if math.Abs(res.DuplicationPercent-wantPct) > 1e-9 {
		t.Fatalf("duplication percent = %v, want 100*%d/%d = %v", res.DuplicationPercent, res.DuplicatedLines, res.Lines, wantPct)
	}
	if res.DuplicationPercent <= 0 || res.DuplicationPercent > 100 {
		t.Fatalf("duplication percent must be in (0, 100], got %v", res.DuplicationPercent)
	}

	distinct := t.TempDir()
	writeSample(t, distinct, "a.go", body)
	writeSample(t, distinct, "b.go", `package sample

func other(values []int) (int, error) {
	best := 0
	for _, v := range values {
		switch {
		case v > best:
			best = v
		case v < 0:
			return 0, errNegative
		}
	}
	return best, nil
}
`)
	res2, err := Duplication([]string{distinct})
	if err != nil {
		t.Fatal(err)
	}
	if res2.DuplicationPercent != 0 {
		t.Fatalf("distinct functions must not register as duplicated, got %+v", res2)
	}
}

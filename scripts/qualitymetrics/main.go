// Command qualitymetrics exposes the G43 measurement primitives to the
// gate shell scripts.
//
// Usage:
//
//	qualitymetrics complexity  [roots...]      # JSON: max cyclomatic complexity
//	qualitymetrics duplication [roots...]      # JSON: token-window duplication %
//	qualitymetrics compare <baseline.json> <measured.json>
//	                                           # exit 1 when any metric is worse
//
// roots default to ./cmd and ./internal when omitted. The tool writes
// machine-readable JSON to stdout so a gate can pipe it into the
// comparison step; `compare` prints the violations and exits 1 if there
// are any.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/raunakiitp/codvian-router/internal/quality"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "complexity":
		roots := defaultRoots(os.Args[2:])
		res, err := quality.Complexity(roots)
		must(err)
		emit(res)
	case "duplication":
		roots := defaultRoots(os.Args[2:])
		res, err := quality.Duplication(roots)
		must(err)
		emit(res)
	case "compare":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: qualitymetrics compare <baseline.json> <measured.json> [metric...]")
			os.Exit(2)
		}
		violations, err := compareFiles(os.Args[2], os.Args[3], os.Args[4:])
		must(err)
		if len(violations) == 0 {
			fmt.Println("compare: PASS — every measured metric is at or better than the baseline")
			return
		}
		fmt.Fprintf(os.Stderr, "compare: FAIL — %d metric(s) worse than the baseline:\n", len(violations))
		for _, v := range violations {
			if v.Kind == "missing" {
				fmt.Fprintf(os.Stderr, "  %s: no measurement supplied (baseline %.4f, direction %s)\n", v.Metric, v.Baseline, v.Direction)
				continue
			}
			fmt.Fprintf(os.Stderr, "  %s: measured %.4f vs baseline %.4f (direction %s)\n", v.Metric, v.Measured, v.Baseline, v.Direction)
		}
		os.Exit(1)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: qualitymetrics <complexity|duplication|compare> [args]")
}

func defaultRoots(args []string) []string {
	if len(args) > 0 {
		return args
	}
	return []string{"cmd", "internal"}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "qualitymetrics:", err)
		os.Exit(1)
	}
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	must(enc.Encode(v))
}

func compareFiles(baselinePath, measuredPath string, only []string) ([]quality.Violation, error) {
	baseline, err := quality.LoadBaseline(baselinePath)
	if err != nil {
		return nil, err
	}
	measured, err := quality.LoadMeasured(measuredPath)
	if err != nil {
		return nil, err
	}
	return quality.Compare(baseline, measured, only...), nil
}

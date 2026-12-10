package main

// G41 — recorded-traffic router-eval tooling on the real CLI:
//
//   codvian-router eval replay  --suite SUITE [--out PATH] [--eval-store PATH]
//       replays a named eval suite over the RECORDED run history (the same
//       store the per-model Scorecard reads), prints one row per recorded
//       run, and — with --out — writes a scorecard artifact in the same
//       JSON shape as the nightly eval scorecard. A replay that does not
//       reproduce a run's recorded score exactly names the run and exits 1.
//
//   codvian-router eval compare --a CONFIG_A --b CONFIG_B --suite SUITE
//       [--eval-store PATH]
//       builds the A/B delta table for one suite over the recorded runs
//       tagged with two named configurations (Run.Config; a schedule tags
//       its runs via Schedule.Config): per-suite, per-model and per-case
//       pass rates for A, for B, and the A-minus-B delta. Not measured is
//       printed as "no data", never as 0%.
//
// Both commands are read-only over the eval store and never dial a
// provider: a replay re-derives scores from recorded per-case verdicts,
// and the compare reuses the same scorecard derivation per side.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/eval"
)

// openEvalStoreForCLI resolves the eval store the replay/compare commands
// read: --eval-store overrides, otherwise <data-dir>/eval-schedules.json —
// the same store file the gateway's per-model scorecard reads.
func openEvalStoreForCLI(opts options) (*eval.Store, string, error) {
	path := opts.evalStorePath
	if path == "" {
		cfgPath, err := resolveConfigPath(opts.configPath)
		if err != nil {
			return nil, "", err
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			return nil, "", fmt.Errorf("cannot load config %s (run `init` first): %w", cfgPath, err)
		}
		path = filepath.Join(cfg.DataDir, "eval-schedules.json")
	}
	st, err := eval.Open(path)
	if err != nil {
		return nil, path, err
	}
	return st, path, nil
}

// evalRateLabel renders a measured pass rate; nil (not measured) is
// printed as "no data", never as 0%.
func evalRateLabel(p *float64) string {
	if p == nil {
		return "no data"
	}
	return fmt.Sprintf("%.1f%%", *p*100)
}

// evalDeltaLabel renders an A-minus-B delta; nil (either side not
// measured) is printed as "unknown", never as a zero delta.
func evalDeltaLabel(p *float64) string {
	if p == nil {
		return "unknown"
	}
	return fmt.Sprintf("%+.1f%%", *p*100)
}

// runEvalReplay is the `eval replay` verb: replay a named suite over the
// recorded run history and optionally write the scorecard artifact.
func runEvalReplay(opts options, args []string) int {
	for _, a := range args {
		fmt.Fprintf(os.Stderr, "codvian-router: eval replay: unknown argument %q\n", a)
		return 2
	}
	if opts.evalSuite == "" {
		fmt.Fprintln(os.Stderr, "codvian-router: eval replay requires --suite SUITE (e.g. --suite coding)")
		return 2
	}
	st, path, err := openEvalStoreForCLI(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %v\n", err)
		return 1
	}
	art, err := st.ReplaySuite(opts.evalSuite)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: eval replay: %v\n", err)
		return 1
	}
	fmt.Printf("eval replay: suite %s over %d recorded run(s) (store %s)\n", opts.evalSuite, art.Runs, path)
	if art.Runs == 0 {
		fmt.Println("verdict: no recorded runs for this suite — nothing to replay (serve with an eval schedule, or run one now, first)")
		return 0
	}
	mismatches := 0
	for _, row := range art.Suites {
		verdict := "matches recorded score"
		if !row.Matches {
			verdict = "MISMATCH vs recorded score"
			mismatches++
		}
		model := row.Model
		if model == "" {
			model = "(no model)"
		}
		fmt.Printf("  run %s · model %s · %s · %d/%d passed (%s) — %s\n",
			row.RunID, model, row.Status, row.Passed, row.Total, evalRateLabel(&row.PassRate), verdict)
		for _, c := range row.Cases {
			status := "PASS"
			if !c.OK {
				status = "FAIL"
			}
			line := fmt.Sprintf("      case %-38s %s", c.ID, status)
			if c.Error != "" {
				line += " — " + c.Error
			} else if len(c.Missing) > 0 {
				line += " — missing " + strings.Join(c.Missing, ", ")
			}
			fmt.Println(line)
		}
	}
	if mismatches > 0 {
		fmt.Printf("verdict: %d of %d replayed run(s) disagree with the recorded scores — investigate before trusting the artifact\n", mismatches, art.Runs)
		return 1
	}
	fmt.Println("verdict: every replayed run reproduces its recorded score exactly")
	if out := opts.exportOut; out != "" {
		b, err := json.MarshalIndent(art, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "codvian-router: eval replay: %v\n", err)
			return 1
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "codvian-router: eval replay: cannot write artifact %s: %v\n", out, err)
			return 1
		}
		fmt.Printf("scorecard artifact written to %s (%d bytes; same JSON shape as the nightly eval scorecard, plus per-run provenance)\n", out, len(b))
	} else {
		fmt.Println("artifact: not written (pass --out PATH to write the scorecard artifact)")
	}
	return 0
}

// runEvalCompare is the `eval compare` verb: the A/B delta table for one
// suite over the recorded runs of two named configurations.
func runEvalCompare(opts options, args []string) int {
	for _, a := range args {
		fmt.Fprintf(os.Stderr, "codvian-router: eval compare: unknown argument %q\n", a)
		return 2
	}
	if opts.evalSuite == "" {
		fmt.Fprintln(os.Stderr, "codvian-router: eval compare requires --suite SUITE")
		return 2
	}
	if opts.evalConfigA == "" || opts.evalConfigB == "" {
		fmt.Fprintln(os.Stderr, "codvian-router: eval compare requires --a CONFIG_A and --b CONFIG_B (the configuration labels recorded runs are tagged with)")
		return 2
	}
	if opts.evalConfigA == opts.evalConfigB {
		fmt.Fprintln(os.Stderr, "codvian-router: eval compare: --a and --b must be two different configurations")
		return 2
	}
	st, path, err := openEvalStoreForCLI(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %v\n", err)
		return 1
	}
	res, err := st.CompareConfigurations(opts.evalSuite, opts.evalConfigA, opts.evalConfigB)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: eval compare: %v\n", err)
		return 1
	}
	fmt.Printf("eval compare: suite %s over the recorded runs in %s\n", res.Suite, path)
	fmt.Printf("  config A %q: %d recorded run(s) · config B %q: %d recorded run(s)\n",
		res.ConfigA, res.RunsA, res.ConfigB, res.RunsB)
	fmt.Printf("  suite pass rate       A %-9s B %-9s delta (A-B) %s\n",
		evalRateLabel(res.SuiteRow.A), evalRateLabel(res.SuiteRow.B), evalDeltaLabel(res.SuiteRow.Delta))
	fmt.Println("  per-model pass rate:")
	for _, m := range res.Models {
		fmt.Printf("    %-30s A %-9s B %-9s delta %s\n",
			m.Model, evalRateLabel(m.A), evalRateLabel(m.B), evalDeltaLabel(m.Delta))
	}
	fmt.Println("  per-case pass rate:")
	for _, c := range res.Cases {
		fmt.Printf("    %-36s A %-9s B %-9s delta %s\n",
			c.CaseID, evalRateLabel(c.A), evalRateLabel(c.B), evalDeltaLabel(c.Delta))
	}
	if res.RunsA == 0 || res.RunsB == 0 {
		fmt.Println("verdict: no-evidence — one configuration has no recorded runs for this suite; tag the schedules (Schedule.Config) and record runs first")
		return 0
	}
	fmt.Println("limit: the delta is re-derived from the recorded per-case verdicts of these runs only — a measurement over recorded traffic, not a live benchmark.")
	return 0
}

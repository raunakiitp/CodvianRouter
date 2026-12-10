// GAP-eval-CI: the eval jobs' entry points. The permanent regression
// suite runs on every PR against the MOCK engine only — localMockEngine
// never spends provider credits — so a wiring regression (broken Engine
// contract, empty case set, run not persisted) fails in CI before any
// release. The nightly job additionally runs every built-in suite on the
// mock and publishes a JSON scorecard as a workflow artifact.
package eval

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEvalMockPermanentSuite is the PR CI entry point: it runs the
// permanent regression suite through the scheduler's real mock path and
// asserts a completed run is recorded. The engine is localMockEngine, so
// no provider is ever dialled and no credits are spent.
func TestEvalMockPermanentSuite(t *testing.T) {
	store, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := store.Upsert(&Schedule{ID: "ci-perm", Enabled: true, Every: time.Hour}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	sched := &Scheduler{Store: store, NewEngine: func() Engine { return localMockEngine{} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go sched.Run(ctx, 5*time.Millisecond)

	want := len(PermanentRegressionCases())
	if want == 0 {
		t.Fatal("permanent regression case set is empty")
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		hist := store.History("ci-perm", 0)
		if len(hist) == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		r := hist[0]
		if r.ID == "" {
			t.Fatal("run was recorded without an id")
		}
		if r.Status != "completed" {
			t.Fatalf("run status = %q, want completed", r.Status)
		}
		if r.Total != want {
			t.Fatalf("run total = %d, want %d (every permanent case must be exercised)", r.Total, want)
		}
		return
	}
	t.Fatal("permanent suite never completed against the mock engine")
}

// scorecardSuite is one built-in suite's results in the published
// scorecard. A case row carries the honest per-case outcome: OK and, on a
// failure, the reason (Error) or the missing substrings — never a claimed
// pass.
type scorecardSuite struct {
	Suite    string          `json:"suite"`
	Total    int             `json:"total"`
	Passed   int             `json:"passed"`
	PassRate float64         `json:"pass_rate"`
	Cases    []scorecardCase `json:"cases"`
}

type scorecardCase struct {
	ID      string   `json:"id"`
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

type scorecard struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Engine      string           `json:"engine"`
	Suites      []scorecardSuite `json:"suites"`
}

// builtInSuites is the set of suites the nightly job runs: the permanent
// regression set (the harness wiring check) plus ALL SEVEN shipped
// suites (G41) — the scorecard therefore exercises the full built-in
// breadth, one artifact. CasesForSuite resolves each; an unknown suite is
// never invented, it is a failure.
func builtInSuites() []string {
	out := []string{PermanentSuiteID}
	for _, su := range BuiltinSuites() {
		out = append(out, su.ID)
	}
	return out
}

// TestEvalMockScorecardArtifact is the nightly CI entry point: it runs
// every built-in suite on the mock engine and, when
// CODVIAN_EVAL_SCORECARD names a path, writes the scorecard JSON there.
// Without that env var it skips (so a normal `go test ./...` run stays
// unaffected); the nightly workflow always sets it.
func TestEvalMockScorecardArtifact(t *testing.T) {
	path := os.Getenv("CODVIAN_EVAL_SCORECARD")
	if path == "" {
		t.Skip("CODVIAN_EVAL_SCORECARD not set; the scorecard artifact job runs in CI")
	}
	// go test runs the test binary with CWD = the package directory
	// (internal/eval), not the workspace root where the artifact step looks,
	// so resolve a relative path against the repository root (the dir holding
	// go.mod). An absolute path is used as-is.
	if !filepath.IsAbs(path) {
		path = filepath.Join(repoRoot(), path)
	}
	h := &Harness{Engine: localMockEngine{}, Timeout: 30 * time.Second}
	sc := scorecard{GeneratedAt: time.Now().UTC(), Engine: "mock (never spends provider credits)"}
	for _, name := range builtInSuites() {
		cases := CasesForSuite(name)
		if len(cases) == 0 {
			t.Fatalf("built-in suite %q resolved to no cases; the scorecard must not be fabricated", name)
		}
		rep := h.Run(context.Background(), cases)
		row := scorecardSuite{Suite: name, Total: rep.Total, Passed: rep.Passed, PassRate: rep.PassRate}
		for _, r := range rep.Results {
			row.Cases = append(row.Cases, scorecardCase{ID: r.CaseID, OK: r.OK, Error: r.Error, Missing: r.Missing})
		}
		sc.Suites = append(sc.Suites, row)
	}
	b, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		t.Fatalf("marshal scorecard: %v", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("write scorecard: %v", err)
	}
	t.Logf("scorecard written to %s (%d bytes)", path, len(b))
}

// repoRoot walks up from the current working directory to the directory that
// contains go.mod (the repository root), falling back to the CWD if none is
// found.
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return dir
}

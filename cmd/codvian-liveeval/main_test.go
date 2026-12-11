// Tests for the codvian-liveeval command's input loading and run-ledger
// helpers. The command spends real provider credits when the operator
// gate is open, so every input-file parser here is a spend-safety
// surface: a price file that fails to parse, a case with no
// expectation, or a misformatted runs-ledger row must be refused
// loudly, never silently ignored.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/evalharness"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	return path
}

// TestLoadPricesValid: a well-formed prices file yields per-token rates
// (USD per 1M divided by 1e6) keyed by (provider, model).
func TestLoadPricesValid(t *testing.T) {
	path := writeTemp(t, "prices.json", `[
		{"provider":"prov-a","model":"m1","prompt_usd_per_1m":0.14,"completion_usd_per_1m":0.28},
		{"provider":"","model":"m2","prompt_usd_per_1m":1.5,"completion_usd_per_1m":3.0}
	]`)
	prices, err := loadPrices(path)
	if err != nil {
		t.Fatalf("loadPrices: %v", err)
	}
	key := ledger.PriceKey{Provider: "prov-a", Model: "m1"}
	got, ok := prices[key]
	if !ok {
		t.Fatalf("prices missing entry for %+v (have %d)", key, len(prices))
	}
	if want := 0.14 / 1e6; got.PromptPerToken != want {
		t.Errorf("PromptPerToken = %v, want %v", got.PromptPerToken, want)
	}
	if want := 0.28 / 1e6; got.CompletionPerToken != want {
		t.Errorf("CompletionPerToken = %v, want %v", got.CompletionPerToken, want)
	}
	emptyProvider := ledger.PriceKey{Model: "m2"}
	if _, ok := prices[emptyProvider]; !ok {
		t.Error("entry with an empty provider must still be keyed by its model")
	}
}

// TestLoadPricesRefusals: every malformed prices file is an error —
// spend the cap cannot price must never load.
func TestLoadPricesRefusals(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"missing file", "", "prices file"},
		{"bad json", "{not json", "prices file"},
		{"entry names no model", `[{"provider":"p","prompt_usd_per_1m":1,"completion_usd_per_1m":1}]`, "names no model"},
		{"negative prompt rate", `[{"provider":"p","model":"m","prompt_usd_per_1m":-0.1,"completion_usd_per_1m":1}]`, "negative rate"},
		{"negative completion rate", `[{"provider":"p","model":"m","prompt_usd_per_1m":1,"completion_usd_per_1m":-0.1}]`, "negative rate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			if tc.content != "" {
				path = writeTemp(t, "prices.json", tc.content)
			} else {
				path = filepath.Join(t.TempDir(), "does-not-exist.json")
			}
			_, err := loadPrices(path)
			if err == nil {
				t.Fatalf("loadPrices(%s) succeeded; want error containing %q", path, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q; want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

// TestLoadCasesValid: a well-formed cases file loads with its fields
// intact.
func TestLoadCasesValid(t *testing.T) {
	path := writeTemp(t, "cases.json", `[
		{"id":"c1","prompt":"say hi","strategy":"cheapest","expect_contains":["hi"]},
		{"id":"c2","prompt":"2+2","strategy":"fastest","expect_contains":["4"]}
	]`)
	cases, err := loadCases(path)
	if err != nil {
		t.Fatalf("loadCases: %v", err)
	}
	if len(cases) != 2 {
		t.Fatalf("len(cases) = %d, want 2", len(cases))
	}
	if cases[0].ID != "c1" || cases[1].ID != "c2" {
		t.Errorf("case ids = %q, %q; want c1, c2", cases[0].ID, cases[1].ID)
	}
}

// TestLoadCasesRefusals: a live run refuses expectation-less spend —
// strategy "none" (any spelling) is an error, an empty case list is an
// error, and unparseable input is an error.
func TestLoadCasesRefusals(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"missing file", "", "cases file"},
		{"bad json", "[not json", "cases file"},
		{"no cases", `[]`, "no cases"},
		{"strategy none", `[{"id":"c1","prompt":"x","strategy":"none","expect_contains":["x"]}]`, "refuses expectation-less spend"},
		{"strategy None mixed case", `[{"id":"c1","prompt":"x","strategy":"None","expect_contains":["x"]}]`, "refuses expectation-less spend"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			if tc.content != "" {
				path = writeTemp(t, "cases.json", tc.content)
			} else {
				path = filepath.Join(t.TempDir(), "does-not-exist.json")
			}
			_, err := loadCases(path)
			if err == nil {
				t.Fatalf("loadCases(%s) succeeded; want error containing %q", path, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q; want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

// TestAppendRunsLineAppendsOneRowPerCall: each run appends exactly one
// tabular row carrying the date, run id, case count, spend and pass
// rate — and the file is created when it does not exist yet.
func TestAppendRunsLineAppendsOneRowPerCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.md")
	startedAt, err := time.Parse(time.RFC3339, "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatalf("parse startedAt: %v", err)
	}
	sum := evalharness.RunSummary{
		RunID:     "live-20260102T030405Z",
		CasesRun:  12,
		SpendUSD:  0.25,
		PassRate:  0.75,
		StartedAt: startedAt,
	}
	if err := appendRunsLine(path, sum); err != nil {
		t.Fatalf("first appendRunsLine: %v", err)
	}
	if err := appendRunsLine(path, sum); err != nil {
		t.Fatalf("second appendRunsLine: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read runs file: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("runs file has %d lines, want 2 (one per run):\n%s", len(lines), raw)
	}
	for i, line := range lines {
		for _, want := range []string{"2026-01-02", sum.RunID, "12", "$0.2500", "75.0%"} {
			if !strings.Contains(line, want) {
				t.Errorf("line %d = %q; want it to contain %q", i+1, line, want)
			}
		}
	}
}

// TestGateClosedIsCleanNoOp: without LIVE_EVAL_ENABLED=true AND an API
// key, the command is a successful no-op that prints the gate-closed
// message and makes no provider call.
func TestGateClosedIsCleanNoOp(t *testing.T) {
	t.Setenv("LIVE_EVAL_ENABLED", "")
	t.Setenv("LIVE_EVAL_API_KEY", "")

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	runErr := run()
	os.Stdout = old
	_ = w.Close()

	if runErr != nil {
		t.Fatalf("run() = %v; want nil (the gate closes cleanly)", runErr)
	}
	buf := make([]byte, 4096)
	n, _ := r.Read(buf)
	out := strings.TrimSpace(string(buf[:n]))
	if out != gateClosedMessage {
		t.Errorf("stdout = %q; want exactly %q", out, gateClosedMessage)
	}
}

// A12-S3: scoring strategies (exact / regex / contains) and the strategy
// named in the run record.
package eval

import (
	"context"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// strategyEngine answers from a prompt->content map so each strategy can
// be driven with a precise response body.
type strategyEngine map[string]string

func (e strategyEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	body := ""
	if len(req.Messages) > 0 {
		body = e[req.Messages[0].Content]
	}
	return &provider.ChatResponse{Content: body, Model: req.Model}, nil
}

func TestStrategyExactRequiresTheExactAnswer(t *testing.T) {
	h := &Harness{Engine: strategyEngine{"q": "hello"}, Timeout: 5 * time.Second}
	ok := h.Run(context.Background(), []Case{{
		ID: "exact-ok", Prompt: "q", ExpectExact: "hello", Strategy: "exact",
	}})
	if ok.Passed != 1 || ok.Results[0].Strategy != "exact" {
		t.Fatalf("exact match should pass and name exact: %+v", ok.Results[0])
	}
	// Surrounding whitespace is trimmed, case is NOT folded: a different
	// case is a different answer.
	for _, body := range []string{"Hello", "hello!", "hello there"} {
		h := &Harness{Engine: strategyEngine{"q": body}, Timeout: 5 * time.Second}
		rep := h.Run(context.Background(), []Case{{
			ID: "exact-bad", Prompt: "q", ExpectExact: "hello", Strategy: "exact",
		}})
		if rep.Passed != 0 {
			t.Fatalf("body %q must fail an exact expectation of hello", body)
		}
		if len(rep.Results[0].Missing) != 1 || rep.Results[0].Missing[0] != "hello" {
			t.Fatalf("body %q: Missing = %v, want [hello]", body, rep.Results[0].Missing)
		}
		if rep.Results[0].Error != "" {
			t.Fatalf("a strategy mismatch is not a case error, got %q", rep.Results[0].Error)
		}
	}
}

func TestStrategyRegexMatchesAndRejects(t *testing.T) {
	pat := `^\s*\{\s*"status"\s*:\s*"ok"\s*\}\s*$`
	h := &Harness{Engine: strategyEngine{"q": `{"status":"ok"}`}, Timeout: 5 * time.Second}
	rep := h.Run(context.Background(), []Case{{ID: "re-ok", Prompt: "q", ExpectRegex: pat, Strategy: "regex"}})
	if rep.Passed != 1 || rep.Results[0].Strategy != "regex" {
		t.Fatalf("regex match should pass and name regex: %+v", rep.Results[0])
	}
	h = &Harness{Engine: strategyEngine{"q": `{"status":"no"}`}, Timeout: 5 * time.Second}
	rep = h.Run(context.Background(), []Case{{ID: "re-bad", Prompt: "q", ExpectRegex: pat, Strategy: "regex"}})
	if rep.Passed != 0 || len(rep.Results[0].Missing) != 1 || rep.Results[0].Missing[0] != pat {
		t.Fatalf("regex mismatch = %+v, want failure naming the pattern", rep.Results[0])
	}
}

// TestStrategyInvalidRegexIsACaseErrorNotAPass: an unparseable pattern can
// never be a silent pass.
func TestStrategyInvalidRegexIsACaseErrorNotAPass(t *testing.T) {
	h := &Harness{Engine: canned("anything"), Timeout: 5 * time.Second}
	rep := h.Run(context.Background(), []Case{{ID: "re-broken", Prompt: "q", ExpectRegex: "a(", Strategy: "regex"}})
	if rep.Passed != 0 {
		t.Fatal("an invalid regex must not pass")
	}
	if rep.Results[0].Error == "" {
		t.Fatal("an invalid regex should record a case error")
	}
}

// TestStrategyContainsIsTheDefault: an unnamed strategy still means the
// historical case-insensitive substring check (the permanent set depends
// on it).
func TestStrategyContainsIsTheDefault(t *testing.T) {
	h := &Harness{Engine: canned("Hello! Paris is the capital of France."), Timeout: 5 * time.Second}
	rep := h.Run(context.Background(), []Case{
		{ID: "c", Prompt: "q", ExpectContains: []string{"PARIS"}},
	})
	if rep.Passed != 1 || rep.Results[0].Strategy != "contains" {
		t.Fatalf("default strategy = %+v, want contains + pass", rep.Results[0])
	}
}

// TestStrategyIsRecordedInTheRunRecord: Run.CaseResults carries the
// strategy that scored each case, so history says HOW a pass was earned.
func TestStrategyIsRecordedInTheRunRecord(t *testing.T) {
	eng := strategyEngine{"one": "42", "two": "the answer is alpha", "three": "RED"}
	eng["one"] = "42"
	cases := []Case{
		{ID: "c-exact", Prompt: "one", Model: "m", ExpectExact: "42", Strategy: "exact"},
		{ID: "c-contains", Prompt: "two", Model: "m", ExpectContains: []string{"alpha"}, Strategy: "contains"},
		{ID: "c-regex", Prompt: "three", Model: "m", ExpectRegex: `(?i)^red$`, Strategy: "regex"},
	}
	run := buildRun(context.Background(), eng, cases, true, runSpec{ScheduleID: "s", Suite: "coding", Model: "m"})
	if run.Status != "completed" || run.Passed != 3 {
		t.Fatalf("run = %+v, want 3/3 completed", run)
	}
	want := map[string]string{"c-exact": "exact", "c-contains": "contains", "c-regex": "regex"}
	if len(run.CaseResults) != 3 {
		t.Fatalf("case_results = %d, want 3", len(run.CaseResults))
	}
	for _, cr := range run.CaseResults {
		if cr.Strategy != want[cr.CaseID] {
			t.Fatalf("case %s strategy = %q, want %q", cr.CaseID, cr.Strategy, want[cr.CaseID])
		}
	}
}

// TestCaseValidateRefusesAnUnscoreableCase: a case that names a strategy
// with no expectation, or an unknown strategy, cannot be stored.
func TestCaseValidateRefusesAnUnscoreableCase(t *testing.T) {
	bad := []Case{
		{ID: "no-id"},
		{ID: "exact-no-expectation", Strategy: "exact"},
		{ID: "regex-no-pattern", Strategy: "regex"},
		{ID: "regex-broken", Strategy: "regex", ExpectRegex: "a("},
		{ID: "contains-empty", Strategy: "contains"},
		{ID: "unknown-strategy", Strategy: "vibes", ExpectContains: []string{"x"}},
	}
	for _, c := range bad {
		cc := c
		if err := cc.Validate(); err == nil {
			t.Errorf("case %q should not validate", c.ID)
		}
	}
	good := Case{ID: "ok", Strategy: "exact", ExpectExact: "42"}
	if err := good.Validate(); err != nil {
		t.Errorf("valid exact case rejected: %v", err)
	}
}

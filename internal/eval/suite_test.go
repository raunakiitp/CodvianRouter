// A12-S3: named suites — persistence, CRUD, built-ins, and the property
// that every shipped case is genuinely passable and genuinely failable.
package eval

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// perPromptEngine answers per fixed prompt, so a suite's cases can be
// driven one at a time and a case proven to fail when the answer is wrong.
type perPromptEngine struct {
	answers map[string]string
	// fallback answers any prompt not in the map.
	fallback string
}

func (e perPromptEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	p := ""
	if len(req.Messages) > 0 {
		p = req.Messages[0].Content
	}
	if a, ok := e.answers[p]; ok {
		return &provider.ChatResponse{Content: a, Model: req.Model}, nil
	}
	return &provider.ChatResponse{Content: e.fallback, Model: req.Model}, nil
}

// correctAnswer is a plausible model answer for each built-in case, keyed
// by case id. It is the "a competent model passes" direction.
func correctAnswer(caseID string) string {
	switch caseID {
	case "general/greeting-exact":
		return "hello"
	case "general/capital-france":
		return "The capital of France is Paris."
	case "general/arithmetic-product":
		return "51"
	case "general/json-status-ok":
		return `{"status":"ok"}`
	case "general/one-word-colour":
		return "red"
	case "general/list-three-planets":
		return "Mars, Venus, Jupiter"
	case "coding/fizzbuzz-python":
		return "def fizzbuzz(n):\n    if n % 3 == 0 and n % 5 == 0:\n        return 'FizzBuzz'\n    if n % 3 == 0:\n        return 'Fizz'\n    if n % 5 == 0:\n        return 'Buzz'\n    return str(n)"
	case "coding/sql-select":
		return "SELECT * FROM users WHERE age > 18"
	case "coding/off-by-one-diagnosis":
		return "The loop runs one index past the end; the condition should be i < len(items)."
	case "coding/complexity-linear":
		return "O(n)"
	case "coding/go-main-print":
		return "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"ready\")\n}"
	case "coding/boolean-answer":
		return "False"
	}
	return ""
}

// wrongAnswer is an answer that is plausible-looking but does NOT satisfy
// the case: the "a model can genuinely fail" direction.
func wrongAnswer(caseID string) string {
	switch caseID {
	case "general/greeting-exact":
		return "Hello there, how can I help?"
	case "general/capital-france":
		return "The capital of France is Lyon."
	case "general/arithmetic-product":
		return "48"
	case "general/json-status-ok":
		return `{"status": "not ok"}`
	case "general/one-word-colour":
		return "purple"
	case "general/list-three-planets":
		return "Mars and Jupiter"
	case "coding/fizzbuzz-python":
		return "def f(n):\n    return str(n)"
	case "coding/sql-select":
		return "SELECT id FROM users WHERE age >= 21"
	case "coding/off-by-one-diagnosis":
		return "The slice is nil."
	case "coding/complexity-linear":
		return "O(n^2)"
	case "coding/go-main-print":
		return "fmt.Println(\"ready\")"
	case "coding/boolean-answer":
		return "True"
	}
	return ""
}

// engineForAnswers builds an engine that answers each prompt with the
// supplied per-case answer.
func engineForAnswers(suites []Suite, answer func(string) string) Engine {
	m := map[string]string{}
	for _, su := range suites {
		for _, c := range su.Cases {
			if a := answer(c.ID); a != "" {
				m[c.Prompt] = a
			}
		}
	}
	return perPromptEngine{answers: m, fallback: "I cannot help with that."}
}

// TestBuiltinSuitesShipTwoRealSuites: the permanent set plus at least two
// named suites, each with real cases.
func TestBuiltinSuitesShipTwoRealSuites(t *testing.T) {
	builtins := BuiltinSuites()
	if len(builtins) < 2 {
		t.Fatalf("want at least two built-in suites beyond permanent, got %d", len(builtins))
	}
	ids := map[string]bool{}
	for _, su := range builtins {
		if ids[su.ID] {
			t.Fatalf("duplicate built-in suite id %q", su.ID)
		}
		ids[su.ID] = true
		if su.ID == PermanentSuiteID {
			t.Fatal("a built-in suite may not reuse the permanent id")
		}
		if !su.Builtin {
			t.Fatalf("suite %q must be marked builtin", su.ID)
		}
		if err := su.Validate(); err != nil {
			t.Fatalf("built-in suite %q does not validate: %v", su.ID, err)
		}
		if len(su.Cases) < 4 {
			t.Fatalf("suite %q has %d cases, want a real set (>= 4)", su.ID, len(su.Cases))
		}
		for _, c := range su.Cases {
			if c.Prompt == "" {
				t.Fatalf("suite %q case %q has no prompt", su.ID, c.ID)
			}
			if c.MaxLatencyMs <= 0 {
				t.Fatalf("suite %q case %q has no latency budget", su.ID, c.ID)
			}
			if c.Strategy == "" || c.Strategy == string(StrategyNone) {
				t.Fatalf("suite %q case %q must name a real scoring strategy, got %q", su.ID, c.ID, c.Strategy)
			}
		}
	}
	for _, want := range []string{"general-quality", "coding"} {
		if !ids[want] {
			t.Fatalf("missing built-in suite %q", want)
		}
	}
}

// TestEveryBuiltinCaseCanGenuinelyPassAndFail is the honesty proof for
// GAP 1: no case passes by construction. Every shipped case is run twice
// — once against a competent answer (must pass) and once against a wrong
// answer (must fail) — so a case whose expectation is empty, or whose
// check is vacuous, is caught.
func TestEveryBuiltinCaseCanGenuinelyPassAndFail(t *testing.T) {
	suites := BuiltinSuites()
	pass := &Harness{Engine: engineForAnswers(suites, correctAnswer), Timeout: 5 * time.Second}
	fail := &Harness{Engine: engineForAnswers(suites, wrongAnswer), Timeout: 5 * time.Second}
	for _, su := range suites {
		okRep := pass.Run(context.Background(), su.Cases)
		badRep := fail.Run(context.Background(), su.Cases)
		if okRep.Passed != len(su.Cases) {
			for i, r := range okRep.Results {
				if !r.OK {
					t.Errorf("suite %q case %q should pass a competent answer: %+v", su.ID, su.Cases[i].ID, r)
				}
			}
		}
		if badRep.Passed != 0 {
			for i, r := range badRep.Results {
				if r.OK {
					t.Errorf("suite %q case %q passes a WRONG answer — it passes by construction: %+v", su.ID, su.Cases[i].ID, r)
				}
			}
		}
	}
}

// TestBuiltinSuiteHasAVarietyOfStrategies: the suite layer must exercise
// more than one strategy, or the strategy gap was not really closed.
func TestBuiltinSuiteHasAVarietyOfStrategies(t *testing.T) {
	seen := map[string]int{}
	for _, su := range BuiltinSuites() {
		for _, c := range su.Cases {
			strat, ok := NormalizeStrategy(c.Strategy)
			if !ok {
				t.Fatalf("case %q names unknown strategy %q", c.ID, c.Strategy)
			}
			seen[string(strat)]++
		}
	}
	for _, want := range []string{"contains", "exact", "regex"} {
		if seen[want] == 0 {
			t.Errorf("no built-in case uses the %q strategy; strategies seen: %v", want, seen)
		}
	}
}

// TestSuiteCRUDPersists: create, edit, list and delete an operator suite
// survive a restart; a schedule can name it and get its cases.
func TestSuiteCRUDPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eval.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	su := &Suite{
		ID:   "ops-suite",
		Name: "Ops suite",
		Cases: []Case{{
			ID: "ops/only", Prompt: "Say OK", ExpectExact: "ok", Strategy: "exact", MaxLatencyMs: 5000,
		}},
	}
	if err := st.UpsertSuite(su); err != nil {
		t.Fatalf("UpsertSuite: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.SuiteDefinition("ops-suite")
	if !ok || got.Name != "Ops suite" || len(got.Cases) != 1 {
		t.Fatalf("suite did not survive reopen: %+v (ok=%v)", got, ok)
	}
	if got.Cases[0].Strategy != "exact" {
		t.Fatalf("case strategy did not survive: %q", got.Cases[0].Strategy)
	}
	cases, known := reopened.SuiteCases("ops-suite")
	if !known || len(cases) != 1 || cases[0].ID != "ops/only" {
		t.Fatalf("SuiteCases = %v (known=%v), want the stored case", cases, known)
	}
	// Edit.
	got.Name = "Ops suite v2"
	got.Cases[0].ExpectExact = "okay"
	if err := reopened.UpsertSuite(got); err != nil {
		t.Fatalf("edit: %v", err)
	}
	if again, _ := reopened.SuiteDefinition("ops-suite"); again.Name != "Ops suite v2" || again.Cases[0].ExpectExact != "okay" {
		t.Fatalf("edit did not persist: %+v", again)
	}
	if err := reopened.DeleteSuite("ops-suite"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := reopened.SuiteDefinition("ops-suite"); ok {
		t.Fatal("suite still present after delete")
	}
}

// TestSuiteCRUDRefusals: a built-in suite is immutable, a schedule
// reference blocks a delete, and an empty/invalid suite cannot be stored.
func TestSuiteCRUDRefusals(t *testing.T) {
	st, _ := Open("")
	if err := st.UpsertSuite(&Suite{ID: "coding", Name: "x", Cases: BuiltinSuites()[1].Cases}); !errors.Is(err, ErrBuiltinSuite) {
		t.Fatalf("editing a built-in suite = %v, want ErrBuiltinSuite", err)
	}
	if err := st.DeleteSuite("general-quality"); !errors.Is(err, ErrBuiltinSuite) {
		t.Fatalf("deleting a built-in suite = %v, want ErrBuiltinSuite", err)
	}
	su := &Suite{ID: "mine", Name: "Mine", Cases: []Case{{ID: "c", Prompt: "p", ExpectContains: []string{"x"}, Strategy: "contains"}}}
	if err := st.UpsertSuite(su); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(&Schedule{ID: "sched", Suite: "mine", Every: time.Minute, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSuite("mine"); !errors.Is(err, ErrSuiteInUse) {
		t.Fatalf("deleting a referenced suite = %v, want ErrSuiteInUse", err)
	}
	if usage := st.SuiteUsage("mine"); len(usage) != 1 || usage[0] != "sched" {
		t.Fatalf("SuiteUsage = %v, want [sched]", usage)
	}
	if err := st.DeleteSuite("ghost"); err == nil {
		t.Fatal("deleting an unknown suite should error")
	}
	for name, bad := range map[string]*Suite{
		"no id":       {Name: "x", Cases: su.Cases},
		"no name":     {ID: "a", Cases: su.Cases},
		"no cases":    {ID: "b", Name: "B"},
		"bad id":      {ID: "has space", Name: "B", Cases: su.Cases},
		"none strat":  {ID: "c", Name: "C", Cases: []Case{{ID: "n", Prompt: "p", Strategy: "none"}}},
		"dup case id": {ID: "d", Name: "D", Cases: []Case{su.Cases[0], su.Cases[0]}},
	} {
		if err := st.UpsertSuite(bad); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
}

// TestBuiltinSuiteCasesAreNotThePermanentSet: the shipped suites must be
// genuinely different case sets, not the permanent regression set renamed.
func TestBuiltinSuiteCasesAreNotThePermanentSet(t *testing.T) {
	perm := map[string]bool{}
	for _, c := range PermanentRegressionCases() {
		perm[c.ID] = true
	}
	seen := map[string]bool{}
	for _, su := range BuiltinSuites() {
		for _, c := range su.Cases {
			if perm[c.ID] {
				t.Errorf("built-in suite %q reuses the permanent case %q", su.ID, c.ID)
			}
			if seen[c.ID] {
				t.Errorf("case id %q appears in more than one built-in suite", c.ID)
			}
			seen[c.ID] = true
		}
	}
}

// TestUnknownSuiteIsAFailedRunNeverAnEmptyPass: a schedule naming a suite
// that does not resolve records a failed run with a named error.
func TestUnknownSuiteIsAFailedRunNeverAnEmptyPass(t *testing.T) {
	st, _ := Open("")
	if err := st.Upsert(&Schedule{ID: "typo", Suite: "does-not-exist", Every: time.Minute, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	sched := &Scheduler{Store: st, NewEngine: func() Engine { return canned("anything") }}
	sch, _ := st.Get("typo")
	sched.RunSchedule(context.Background(), sch)
	runs := st.History("typo", 5)
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	if runs[0].Status != "failed" || !strings.Contains(runs[0].Error, "unknown suite") {
		t.Fatalf("unknown suite run = %+v, want failed with an unknown-suite error", runs[0])
	}
	if runs[0].Total != 0 || runs[0].PassRate != 0 {
		t.Fatalf("unknown suite must not report cases: total=%d pass=%v", runs[0].Total, runs[0].PassRate)
	}
}

// TestScheduleRunsTheNamedSuite: the suite a schedule names is the suite
// that runs, and its per-case results land in the run record.
func TestScheduleRunsTheNamedSuite(t *testing.T) {
	st, _ := Open("")
	// UseRealEngine opts in so the injected answer engine is the one that
	// runs; a default schedule is mock-backed (a12 §3).
	if err := st.Upsert(&Schedule{ID: "coded", Suite: "coding", Every: time.Minute, Enabled: true, UseRealEngine: true}); err != nil {
		t.Fatal(err)
	}
	eng := engineForAnswers(BuiltinSuites(), correctAnswer)
	sched := &Scheduler{Store: st, NewEngine: func() Engine { return eng }}
	sch, _ := st.Get("coded")
	sched.RunSchedule(context.Background(), sch)
	runs := st.History("coded", 1)
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	run := runs[0]
	if run.Suite != "coding" || run.Status != "completed" {
		t.Fatalf("run = %+v, want a completed coding run", run)
	}
	if run.Total != 6 || run.Passed != 6 {
		t.Fatalf("coding suite total/passed = %d/%d, want 6/6", run.Total, run.Passed)
	}
	if len(run.CaseResults) != 6 {
		t.Fatalf("case results = %d, want one per case", len(run.CaseResults))
	}
	for _, cr := range run.CaseResults {
		if cr.Strategy == "" {
			t.Fatalf("case %q result has no strategy", cr.CaseID)
		}
	}
}

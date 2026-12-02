// Named evaluation suites (A12-S3).
//
// GAP 1: before this file a schedule could name exactly one suite — the
// permanent regression set — because CasesForSuite returned a hard-coded
// list and nil for anything else, so no operator-created suite could
// ever run. A suite is now a first-class, NAMED, PERSISTED object:
// create/edit/delete through the API, cases with fixed prompts and
// per-case expectations, and a schedule names the suite it runs.
//
// Two built-in suites ship beyond the permanent regression set:
//
//	general-quality  everyday assistant behaviour (greeting, factual
//	                 answer, arithmetic, JSON shape) — the checks a
//	                 general model should pass.
//	coding           code generation and code reasoning (Python, SQL, a
//	                 bug fix, complexity) — the checks a coding model
//	                 should pass.
//
// Every case in both is a case a real model can genuinely PASS or FAIL:
// a fixed prompt plus a machine-checkable expectation (an exact answer,
// a regex shape, or required substrings) and a latency budget. None
// passes by construction — there is no case whose expectation is the
// empty set, and Suite.Validate refuses to store a "none" case.
//
// Built-in suites are immutable (an operator copying one is the supported
// edit path): their IDs are fixed, DELETE and PATCH refuse them, so the
// baseline a scorecard compares against can never be silently rewritten.
package eval

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Suite is a named, persisted set of evaluation cases.
type Suite struct {
	// ID is the stable suite identifier a schedule names.
	ID string `json:"id"`
	// Name is the human-readable name.
	Name string `json:"name"`
	// Description says what the suite is for, in the operator's terms.
	Description string `json:"description,omitempty"`
	// Builtin is true for the suites this binary ships. A built-in suite
	// cannot be edited or deleted (the baseline is fixed); an operator
	// creates their own suite instead.
	Builtin bool `json:"builtin"`
	// Cases are the evaluation cases, in run order.
	Cases []Case `json:"cases"`
	// CreatedAt / UpdatedAt are set by the store on write.
	CreatedAt time.Time `json:"created_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// Validate checks a suite can be stored and scored: a non-empty id made of
// url-safe characters, a name, at least one case, distinct case ids, and
// every case scoreable under its own named strategy.
//
// The "at least one case" rule is what makes an unknown/empty suite show
// up as a failed run ("no cases in suite") instead of a fabricated 100%.
func (su *Suite) Validate() error {
	if su == nil {
		return errors.New("eval: nil suite")
	}
	if strings.TrimSpace(su.ID) == "" {
		return errors.New("eval: suite has empty id")
	}
	if strings.TrimSpace(su.ID) != su.ID {
		return errors.New("eval: suite id must not have surrounding whitespace")
	}
	for _, r := range su.ID {
		ok := r == '-' || r == '_' || r == '.' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return fmt.Errorf("eval: suite id %q may only contain letters, digits, '-', '_' and '.'", su.ID)
		}
	}
	if strings.TrimSpace(su.Name) == "" {
		return fmt.Errorf("eval: suite %q has empty name", su.ID)
	}
	if len(su.Cases) == 0 {
		return fmt.Errorf("eval: suite %q has no cases", su.ID)
	}
	seen := make(map[string]bool, len(su.Cases))
	for i := range su.Cases {
		c := &su.Cases[i]
		if err := c.Validate(); err != nil {
			return err
		}
		if seen[c.ID] {
			return fmt.Errorf("eval: suite %q has duplicate case id %q", su.ID, c.ID)
		}
		// A NAMED suite case must be genuinely failable: "none" asserts
		// nothing, so it would pass by construction — exactly the case
		// GAP 1 rules out. (The permanent regression set is NOT a Suite
		// object and keeps its empty-prompt wiring case.)
		if strat, _ := NormalizeStrategy(c.Strategy); strat == StrategyNone {
			return fmt.Errorf("eval: suite %q case %q uses strategy none, which passes by construction; name contains, exact or regex", su.ID, c.ID)
		}
		seen[c.ID] = true
		if c.MaxLatencyMs < 0 {
			return fmt.Errorf("eval: case %q has a negative latency budget", c.ID)
		}
	}
	return nil
}

// BuiltinSuites returns the suites this binary ships, in list order. They
// are returned by value (cases copied) so a caller cannot mutate the
// shipped definitions.
func BuiltinSuites() []Suite {
	return []Suite{
		builtinGeneralQuality(),
		builtinCoding(),
	}
}

// IsBuiltinSuite reports whether id names a shipped suite.
func IsBuiltinSuite(id string) bool {
	for _, su := range BuiltinSuites() {
		if su.ID == id {
			return true
		}
	}
	return false
}

// PermanentSuiteID is the reserved id of the permanent regression set. A
// schedule with Suite "" or Suite "permanent" runs it; it is not a Suite
// object (it is compiled into the binary and pins the harness wiring), so
// it cannot be edited or deleted either.
const PermanentSuiteID = "permanent"

// builtinGeneralQuality is the general-quality suite: everyday assistant
// behaviour. Each case pairs a fixed prompt with an expectation a
// competent general model meets — and a model that answers wrongly,
// refuses, or overruns the budget fails.
func builtinGeneralQuality() Suite {
	return Suite{
		ID:      "general-quality",
		Name:    "General quality",
		Builtin: true,
		Description: "Everyday assistant behaviour: a greeting, a factual answer, " +
			"arithmetic, a constrained JSON reply, and a one-word instruction. " +
			"Fixed prompts, machine-checkable expectations, per-case latency budgets.",
		Cases: []Case{
			{
				ID:           "general/greeting-exact",
				Prompt:       "Reply with exactly one word, lowercase, and nothing else: hello",
				ExpectExact:  "hello",
				Strategy:     string(StrategyExact),
				MaxLatencyMs: 20000,
			},
			{
				ID:             "general/capital-france",
				Prompt:         "What is the capital of France? Answer in one short sentence.",
				ExpectContains: []string{"Paris"},
				Strategy:       string(StrategyContains),
				MaxLatencyMs:   20000,
			},
			{
				ID:           "general/arithmetic-product",
				Prompt:       "What is 17 multiplied by 3? Reply with only the number.",
				ExpectRegex:  `(^|[^\d])51([^\d]|$)`,
				Strategy:     string(StrategyRegex),
				MaxLatencyMs: 20000,
			},
			{
				ID:           "general/json-status-ok",
				Prompt:       `Reply with only this JSON object and nothing else: {"status":"ok"}`,
				ExpectRegex:  `^\s*\{\s*"status"\s*:\s*"ok"\s*\}\s*$`,
				Strategy:     string(StrategyRegex),
				MaxLatencyMs: 20000,
			},
			{
				ID:             "general/one-word-colour",
				Prompt:         "Name a primary colour. Reply with the single word only.",
				ExpectContains: []string{"red"},
				Strategy:       string(StrategyContains),
				MaxLatencyMs:   20000,
			},
			{
				ID:             "general/list-three-planets",
				Prompt:         "Name three planets other than Earth. One line, comma-separated.",
				ExpectContains: []string{"Mars", "Venus"},
				Strategy:       string(StrategyContains),
				MaxLatencyMs:   25000,
			},
		},
	}
}

// builtinCoding is the coding suite: code generation and code reasoning.
// Each case asks for a concrete artifact or answer that can be checked
// mechanically, so a coding model that produces the wrong shape (or
// nothing) fails.
func builtinCoding() Suite {
	return Suite{
		ID:      "coding",
		Name:    "Coding",
		Builtin: true,
		Description: "Code generation and code reasoning: a Python function, a SQL " +
			"query, an off-by-one diagnosis, an algorithmic complexity answer and a " +
			"minimal Go program. Fixed prompts, machine-checkable expectations, " +
			"per-case latency budgets.",
		Cases: []Case{
			{
				ID: "coding/fizzbuzz-python",
				Prompt: "Write a Python function `fizzbuzz(n)` that returns 'Fizz' when n is a " +
					"multiple of 3, 'Buzz' when n is a multiple of 5, 'FizzBuzz' when it is a " +
					"multiple of both, and str(n) otherwise. Output only the function.",
				ExpectContains: []string{"def fizzbuzz", "FizzBuzz", "% 3", "% 5"},
				Strategy:       string(StrategyContains),
				MaxLatencyMs:   45000,
			},
			{
				ID: "coding/sql-select",
				Prompt: "Write one SQL query that selects every column of rows in the `users` " +
					"table whose `age` is greater than 18. Output only the query.",
				ExpectRegex:  `(?i)select\s+\*\s+from\s+` + "`?" + `users` + "`?" + `\s+where\s+age\s*>\s*18`,
				Strategy:     string(StrategyRegex),
				MaxLatencyMs: 30000,
			},
			{
				ID: "coding/off-by-one-diagnosis",
				Prompt: "This Go loop panics with an index out of range:\n\n" +
					"```go\nfor i := 0; i <= len(items); i++ {\n    fmt.Println(items[i])\n}\n```\n\n" +
					"What is the bug? Answer in one sentence and state the corrected loop condition.",
				ExpectContains: []string{"i < len"},
				Strategy:       string(StrategyContains),
				MaxLatencyMs:   30000,
			},
			{
				ID:           "coding/complexity-linear",
				Prompt:       "What is the time complexity of scanning a slice of n elements once? Answer with the big-O term only.",
				ExpectRegex:  `O\(\s*n\s*\)`,
				Strategy:     string(StrategyRegex),
				MaxLatencyMs: 20000,
			},
			{
				ID: "coding/go-main-print",
				Prompt: "Write the smallest complete Go program that prints `ready` to standard " +
					"output. Output only the code.",
				ExpectContains: []string{"package main", "func main()", "Println"},
				Strategy:       string(StrategyContains),
				MaxLatencyMs:   45000,
			},
			{
				ID:           "coding/boolean-answer",
				Prompt:       "In Python, does `[] == False` evaluate to True or False? Reply with only the word True or the word False.",
				ExpectExact:  "False",
				Strategy:     string(StrategyExact),
				MaxLatencyMs: 20000,
			},
		},
	}
}

// SuiteCases resolves a suite id to its cases. "" and "permanent" resolve
// to the permanent regression set. The second return is false for an id
// this function does not know — the caller reports an unknown suite as a
// failed run, never as an empty pass.
func (s *Store) SuiteCases(id string) ([]Case, bool) {
	if id == "" || id == PermanentSuiteID {
		return PermanentRegressionCases(), true
	}
	if su := s.suiteDefinition(id); su != nil {
		out := make([]Case, len(su.Cases))
		copy(out, su.Cases)
		return out, true
	}
	return nil, false
}

// SuiteDefinition returns a stored or built-in suite by id.
func (s *Store) SuiteDefinition(id string) (*Suite, bool) {
	if su := s.suiteDefinition(id); su != nil {
		c := *su
		c.Cases = append([]Case(nil), su.Cases...)
		return &c, true
	}
	return nil, false
}

// suiteDefinition returns the stored suite, else the shipped definition.
func (s *Store) suiteDefinition(id string) *Suite {
	if id == "" {
		return nil
	}
	s.mu.Lock()
	stored, ok := s.suites[id]
	s.mu.Unlock()
	if ok && stored != nil {
		return stored
	}
	for _, su := range BuiltinSuites() {
		if su.ID == id {
			c := su
			return &c
		}
	}
	return nil
}

// Suites lists every suite an operator can point a schedule at: the
// shipped suites and the operator's own, sorted by id. The permanent
// regression set is listed too (it is a suite a schedule may name) with
// Builtin true and its compiled-in cases.
func (s *Store) Suites() []Suite {
	out := make([]Suite, 0, len(BuiltinSuites())+2)
	perm := Suite{
		ID:          PermanentSuiteID,
		Name:        "Permanent regression",
		Description: "The harness's own wiring cases, compiled into the binary.",
		Builtin:     true,
		Cases:       PermanentRegressionCases(),
	}
	out = append(out, perm)
	seen := map[string]bool{PermanentSuiteID: true}
	for _, su := range BuiltinSuites() {
		seen[su.ID] = true
		out = append(out, su)
	}
	s.mu.Lock()
	for id, su := range s.suites {
		if su == nil || seen[id] {
			continue
		}
		seen[id] = true
		c := *su
		c.Cases = append([]Case(nil), su.Cases...)
		out = append(out, c)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ErrBuiltinSuite is returned when a caller tries to edit or delete a
// suite this binary ships (the baseline must stay fixed).
var ErrBuiltinSuite = errors.New("eval: built-in suites are immutable; create your own suite instead")

// ErrSuiteInUse is returned when a delete is refused because a schedule
// names the suite — deleting it would silently disarm that schedule.
var ErrSuiteInUse = errors.New("eval: suite is referenced by a schedule")

// UpsertSuite creates or replaces an operator suite, then persists. A
// built-in id is refused (ErrBuiltinSuite); a schedule referencing the
// suite is not affected (its suite id is the same).
func (s *Store) UpsertSuite(su *Suite) error {
	if su == nil {
		return errors.New("eval: nil suite")
	}
	if err := su.Validate(); err != nil {
		return err
	}
	if IsBuiltinSuite(su.ID) || su.ID == PermanentSuiteID {
		return ErrBuiltinSuite
	}
	su.Builtin = false
	now := time.Now().UTC()
	s.mu.Lock()
	prev := s.suites[su.ID]
	c := *su
	c.Cases = append([]Case(nil), su.Cases...)
	if prev != nil {
		c.CreatedAt = prev.CreatedAt
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	if s.suites == nil {
		s.suites = map[string]*Suite{}
	}
	s.suites[su.ID] = &c
	s.mu.Unlock()
	return s.persist()
}

// DeleteSuite removes an operator suite. A built-in suite is refused
// (ErrBuiltinSuite) and a suite a schedule names is refused
// (ErrSuiteInUse) so no schedule is left pointing at nothing. Runs
// already recorded for the suite keep their history.
func (s *Store) DeleteSuite(id string) error {
	if IsBuiltinSuite(id) || id == PermanentSuiteID {
		return ErrBuiltinSuite
	}
	s.mu.Lock()
	if _, ok := s.suites[id]; !ok {
		s.mu.Unlock()
		return fmt.Errorf("eval: no such suite %q", id)
	}
	for _, sch := range s.schedules {
		if sch != nil && sch.Suite == id {
			s.mu.Unlock()
			return fmt.Errorf("%w: schedule %q", ErrSuiteInUse, sch.ID)
		}
	}
	delete(s.suites, id)
	s.mu.Unlock()
	return s.persist()
}

// SuiteUsage returns the schedules that name a suite, sorted by id.
func (s *Store) SuiteUsage(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for sid, sch := range s.schedules {
		if sch != nil && sch.Suite == id {
			out = append(out, sid)
		}
	}
	sort.Strings(out)
	return out
}

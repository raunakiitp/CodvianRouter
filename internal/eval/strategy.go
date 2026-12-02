// Scoring strategies for the eval harness (A12-S3).
//
// Before this file the harness had exactly one way to score a case: a
// case-insensitive substring check over Case.ExpectContains. A named
// suite case needs to be able to state a stronger expectation — a model
// that must answer "Paris" exactly, or a response that must match a
// shape such as `^\d+$` — so three named strategies exist and every case
// names the one that scores it:
//
//	contains  every string in ExpectContains appears in the response,
//	          case-insensitively. The original behaviour, unchanged.
//	exact     the response, with surrounding whitespace trimmed, equals
//	          ExpectExact exactly and case-sensitively.
//	regex     the response matches the RE2 pattern ExpectRegex
//	          (anywhere in the response, like Go's regexp.MatchString).
//	none      no expectation: any successful response passes. Legitimate
//	          only for harness-wiring/regression cases (the permanent
//	          set's empty-prompt case); a Suite refuses to store a case
//	          with Strategy "none".
//
// A strategy mismatch NEVER sets Result.Error: it fills Result.Missing so
// the run record carries what was expected and what was not found.
// Result.Error is reserved for cases that could not be scored (engine
// error, timeout, nil response, unparseable regex).
//
// Honesty note: "exact" and "regex" are still narrow machine checks, not
// quality judgements. A response can be wrong and still match a pattern;
// it can be right and fail an exact match over one character. A pass rate
// is the strategy's verdict on the fixed prompts, nothing more.
package eval

import (
	"fmt"
	"regexp"
	"strings"
)

// Strategy names a case's scoring strategy.
type Strategy string

const (
	// StrategyContains is the default: case-insensitive substring match
	// over every entry of Case.ExpectContains.
	StrategyContains Strategy = "contains"
	// StrategyExact is an exact (trimmed, case-sensitive) equality check
	// against Case.ExpectExact.
	StrategyExact Strategy = "exact"
	// StrategyRegex is an RE2 match against Case.ExpectRegex.
	StrategyRegex Strategy = "regex"
	// StrategyNone asserts nothing about the response body: any
	// successful response passes. Not allowed in a named suite.
	StrategyNone Strategy = "none"
)

// KnownStrategies lists every strategy this build scores, in the order an
// operator-facing list should show them.
func KnownStrategies() []Strategy {
	return []Strategy{StrategyContains, StrategyExact, StrategyRegex, StrategyNone}
}

// NormalizeStrategy returns the effective strategy for a case: an empty
// name means StrategyContains (the historical default, so every existing
// permanent case keeps its meaning). The returned bool is false for an
// unrecognized name, which the harness reports as a case error and
// Suite.Validate refuses to persist.
func NormalizeStrategy(name string) (Strategy, bool) {
	s := Strategy(strings.ToLower(strings.TrimSpace(name)))
	if s == "" {
		return StrategyContains, true
	}
	switch s {
	case StrategyContains, StrategyExact, StrategyRegex, StrategyNone:
		return s, true
	default:
		return s, false
	}
}

// Validate checks that the case names a known strategy and that the
// expectation that strategy needs is present and parseable. It is used by
// Suite.Validate, so an unscoreable case can never be persisted; the
// harness still fails such a case cleanly if one reaches it in memory.
func (c *Case) Validate() error {
	if c.ID == "" {
		return fmt.Errorf("eval: case has empty id")
	}
	strat, ok := NormalizeStrategy(c.Strategy)
	if !ok {
		return fmt.Errorf("eval: case %q names unknown strategy %q (want contains, exact, regex or none)", c.ID, c.Strategy)
	}
	switch strat {
	case StrategyContains:
		if len(nonEmpty(c.ExpectContains)) == 0 {
			return fmt.Errorf("eval: case %q uses strategy contains but has no ExpectContains", c.ID)
		}
	case StrategyExact:
		if c.ExpectExact == "" {
			return fmt.Errorf("eval: case %q uses strategy exact but has no ExpectExact", c.ID)
		}
	case StrategyRegex:
		if c.ExpectRegex == "" {
			return fmt.Errorf("eval: case %q uses strategy regex but has no ExpectRegex", c.ID)
		}
		if _, err := regexp.Compile(c.ExpectRegex); err != nil {
			return fmt.Errorf("eval: case %q has an invalid ExpectRegex: %w", c.ID, err)
		}
	case StrategyNone:
		// Nothing to validate: no expectation is the point.
	}
	return nil
}

// nonEmpty drops empty strings from a slice (an empty expected substring
// is a no-op in the contains check, so it cannot make a case scoreable).
func nonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// scoreCase applies the case's named strategy to a response body. It
// returns the effective strategy name, the expectations that were NOT
// met (empty on a pass), and a non-empty error only when the case could
// not be scored at all (unknown strategy, unparseable regex). A
// strategy mismatch is a Missing entry, never an error: a wrong answer
// is not a harness failure.
func scoreCase(c Case, body string) (strategy string, missing []string, errMsg string) {
	strat, ok := NormalizeStrategy(c.Strategy)
	if !ok {
		return string(strat), nil, fmt.Sprintf("eval: case %q names unknown strategy %q", c.ID, c.Strategy)
	}
	switch strat {
	case StrategyNone:
		return string(StrategyNone), nil, ""
	case StrategyContains:
		lower := strings.ToLower(body)
		for _, want := range c.ExpectContains {
			if want == "" {
				continue
			}
			if !strings.Contains(lower, strings.ToLower(want)) {
				missing = append(missing, want)
			}
		}
		return string(StrategyContains), missing, ""
	case StrategyExact:
		if strings.TrimSpace(body) != strings.TrimSpace(c.ExpectExact) {
			return string(StrategyExact), []string{c.ExpectExact}, ""
		}
		return string(StrategyExact), nil, ""
	case StrategyRegex:
		re, err := regexp.Compile(c.ExpectRegex)
		if err != nil {
			return string(StrategyRegex), nil, fmt.Sprintf("eval: case %q has an invalid regex: %v", c.ID, err)
		}
		if !re.MatchString(body) {
			return string(StrategyRegex), []string{c.ExpectRegex}, ""
		}
		return string(StrategyRegex), nil, ""
	}
	// Unreachable: NormalizeStrategy accepted the name above.
	return string(strat), nil, ""
}

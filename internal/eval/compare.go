// A/B configuration compare (G41).
//
// `eval compare` answers one question honestly: for ONE suite, recorded
// under TWO named configurations over the SAME recorded set, what is the
// pass-rate delta (A minus B) — per suite, per model, and per case?
//
// A named configuration is a label recorded runs carry (Run.Config; a
// schedule sets it via Schedule.Config). Both sides are built by the SAME
// scorecard derivation (scorecardFromRuns — the exact code
// Store.Scorecard runs), each over only the runs tagged with its
// configuration. Nothing is re-dialled and nothing is averaged across
// sides: a case or model measured under only one configuration shows that
// side's rate with the delta UNKNOWN (nil), never a fabricated 0.
package eval

import (
	"errors"
	"fmt"
)

// ABRate is one row of the delta table: the rate under configuration A,
// under configuration B, and the A-minus-B delta. A nil rate means "not
// measured" (no recorded runs), which is different from a measured zero;
// Delta is nil unless BOTH sides were measured.
type ABRate struct {
	A     *float64 `json:"a,omitempty"`
	B     *float64 `json:"b,omitempty"`
	Delta *float64 `json:"delta,omitempty"`
}

// ABModelRow is one model's pass-rate row.
type ABModelRow struct {
	Model string `json:"model"`
	ABRate
}

// ABCaseRow is one case's pass-rate row.
type ABCaseRow struct {
	CaseID string `json:"case_id"`
	ABRate
}

// ABCompare is the A/B delta table CompareConfigurations returns.
type ABCompare struct {
	Suite   string `json:"suite"`
	ConfigA string `json:"config_a"`
	ConfigB string `json:"config_b"`
	// RunsA / RunsB are how many recorded runs contributed per side.
	// 0 on a side means that side has no data: every rate row says so.
	RunsA int `json:"runs_a"`
	RunsB int `json:"runs_b"`
	// SuiteRow is the per-suite pass-rate row (aggregate over each
	// side's recorded runs of the suite).
	SuiteRow ABRate `json:"suite_rate"`
	// Models are the per-model pass-rate rows (models seen on either
	// side, A's order first).
	Models []ABModelRow `json:"models"`
	// Cases are the per-case pass-rate rows (case ids seen on either
	// side, in first-seen order).
	Cases []ABCaseRow `json:"cases"`
}

// attemptsRate is passes/attempts over scored attempts; nil when nothing
// was scored (no data, never a zero).
func attemptsRate(passes, attempts int) *float64 {
	if attempts == 0 {
		return nil
	}
	r := float64(passes) / float64(attempts)
	return &r
}

// cardSuiteRate is a scorecard's aggregate suite pass rate: total passes
// over total scored attempts across every model's case rows.
func cardSuiteRate(card Scorecard) *float64 {
	passes, attempts := 0, 0
	for _, t := range card.CaseTable {
		for _, c := range t.Cases {
			attempts += c.Passes + c.Failures
			passes += c.Passes
		}
	}
	return attemptsRate(passes, attempts)
}

// cardModelRows returns a scorecard's per-model rates and per-case rates
// (each case's rate aggregated across the card's models).
func cardModelRows(card Scorecard) (map[string]*float64, map[string]*float64) {
	modelRates := map[string]*float64{}
	caseAttempts := map[string][2]int{}
	for _, t := range card.CaseTable {
		passes, attempts := 0, 0
		for _, c := range t.Cases {
			attempts += c.Passes + c.Failures
			passes += c.Passes
			acc := caseAttempts[c.CaseID]
			acc[0] += c.Passes
			acc[1] += c.Passes + c.Failures
			caseAttempts[c.CaseID] = acc
		}
		modelRates[t.Model] = attemptsRate(passes, attempts)
	}
	caseRates := map[string]*float64{}
	for cid, acc := range caseAttempts {
		caseRates[cid] = attemptsRate(acc[0], acc[1])
	}
	return modelRates, caseRates
}

// deltaOf is A minus B, or nil unless both were measured (an unknown side
// is never reported as a 0 delta).
func deltaOf(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	d := *a - *b
	return &d
}

// CompareConfigurations builds the A/B delta table for one suite over the
// recorded runs tagged with two named configurations. Both sides read the
// same recorded set (the store's history for the suite); each side's
// scorecard is derived by the same code the per-model Scorecard uses.
// It refuses honestly: two configurations are required, they must differ,
// and an unknown suite cannot be compared.
func (s *Store) CompareConfigurations(suite, configA, configB string) (*ABCompare, error) {
	if configA == "" || configB == "" {
		return nil, errors.New("eval: compare needs two named configurations (--a and --b)")
	}
	if configA == configB {
		return nil, fmt.Errorf("eval: compare configurations must differ (both are %q)", configA)
	}
	if _, ok := s.SuiteCases(suite); !ok {
		return nil, fmt.Errorf("eval: unknown suite %q", suite)
	}
	runs := s.allRuns()
	runsA := make([]Run, 0, len(runs))
	runsB := make([]Run, 0, len(runs))
	for _, r := range runs {
		if r.Suite != suite {
			continue
		}
		switch r.Config {
		case configA:
			runsA = append(runsA, r)
		case configB:
			runsB = append(runsB, r)
		}
	}
	// The SAME scorecard derivation per side — never a second scoring path.
	cardA := scorecardFromRuns(suite, "", runsA)
	cardB := scorecardFromRuns(suite, "", runsB)

	out := &ABCompare{
		Suite:   suite,
		ConfigA: configA,
		ConfigB: configB,
		RunsA:   len(runsA),
		RunsB:   len(runsB),
	}
	out.SuiteRow.A = cardSuiteRate(cardA)
	out.SuiteRow.B = cardSuiteRate(cardB)
	out.SuiteRow.Delta = deltaOf(out.SuiteRow.A, out.SuiteRow.B)

	modelA, caseA := cardModelRows(cardA)
	modelB, caseB := cardModelRows(cardB)

	seenModel := map[string]bool{}
	for _, ms := range cardA.Models {
		seenModel[ms.Model] = true
		out.Models = append(out.Models, ABModelRow{
			Model:  ms.Model,
			ABRate: ABRate{A: modelA[ms.Model], B: modelB[ms.Model], Delta: deltaOf(modelA[ms.Model], modelB[ms.Model])},
		})
	}
	for _, ms := range cardB.Models {
		if seenModel[ms.Model] {
			continue
		}
		out.Models = append(out.Models, ABModelRow{
			Model:  ms.Model,
			ABRate: ABRate{A: modelA[ms.Model], B: modelB[ms.Model], Delta: deltaOf(modelA[ms.Model], modelB[ms.Model])},
		})
	}
	if len(out.Models) == 0 {
		out.Models = []ABModelRow{}
	}

	seenCase := map[string]bool{}
	addCase := func(card Scorecard, sideA, sideB map[string]*float64) {
		for _, cid := range card.Cases {
			if seenCase[cid] {
				continue
			}
			seenCase[cid] = true
			out.Cases = append(out.Cases, ABCaseRow{
				CaseID: cid,
				ABRate: ABRate{A: sideA[cid], B: sideB[cid], Delta: deltaOf(sideA[cid], sideB[cid])},
			})
		}
	}
	addCase(cardA, caseA, caseB)
	addCase(cardB, caseA, caseB)
	if len(out.Cases) == 0 {
		out.Cases = []ABCaseRow{}
	}
	return out, nil
}

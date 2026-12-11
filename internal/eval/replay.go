// Recorded-traffic replay (G41).
//
// `eval replay` rebuilds a named suite's scorecard from the RECORDED run
// history — the same recorded runs Store.Scorecard reads — without
// dialling any provider. Every recorded run carries its per-case verdicts
// (Run.CaseResults: case id, strategy, ok, missing, error), so a replay
// re-derives each run's suite row from those verdicts and can be held to
// a hard contract: the replayed row must reproduce the run's own recorded
// score EXACTLY (same total, same passed, same pass rate). A replay that
// disagrees with history is reported as a mismatch (Matches false), never
// silently rewritten to match.
//
// The artifact replay writes is the same JSON shape as the nightly eval
// scorecard (generated_at / engine / suites[] with per-case rows), plus
// the run provenance a replay row needs (run_id, model, status, matches)
// so a row can always be traced back to the recorded run it came from.
package eval

import (
	"fmt"
	"math"
	"time"
)

// ReplayCase is one case row of a replayed run — the same fields the
// nightly scorecard's case rows carry.
type ReplayCase struct {
	ID      string   `json:"id"`
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

// ReplaySuiteRow is one suite row of a replay — the nightly scorecard's
// suite row shape (suite/total/passed/pass_rate/cases) plus the recorded
// run it was rebuilt from and whether the replay reproduced that run's
// recorded score exactly.
type ReplaySuiteRow struct {
	Suite string `json:"suite"`
	// RunID / Model / Status identify the recorded run the row was
	// rebuilt from.
	RunID  string `json:"run_id,omitempty"`
	Model  string `json:"model,omitempty"`
	Status string `json:"status,omitempty"`
	Total  int    `json:"total"`
	Passed int    `json:"passed"`
	// PassRate is re-derived from the recorded per-case verdicts, never
	// copied from the run record.
	PassRate float64 `json:"pass_rate"`
	// Matches is the replay contract: true when Total, Passed and
	// PassRate reproduce the recorded run's own numbers exactly. false
	// means the replay disagrees with history — reported, never hidden.
	Matches bool         `json:"matches"`
	Cases   []ReplayCase `json:"cases"`
}

// ReplayArtifact is what `eval replay` writes: the same JSON shape as the
// nightly eval scorecard, with one suite row per recorded run of the
// replayed suite (oldest first).
type ReplayArtifact struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Engine      string           `json:"engine"`
	Source      string           `json:"source"`
	Suite       string           `json:"suite"`
	Runs        int              `json:"runs"`
	Suites      []ReplaySuiteRow `json:"suites"`
}

// replayRateEq reports whether two pass rates agree to full float
// precision (they are computed by the same float64 division, so an exact
// match is the normal case; the epsilon only guards a legacy value that
// was rounded on write).
func replayRateEq(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

// ReplaySuite replays the named suite over the recorded run history. It
// refuses an unknown suite (a replay of nothing must not look like an
// empty success) and returns one row per recorded run of that suite, in
// history order (oldest first). It never dials a provider and never
// mutates the store.
func (s *Store) ReplaySuite(suite string) (*ReplayArtifact, error) {
	if _, ok := s.SuiteCases(suite); !ok {
		return nil, fmt.Errorf("eval: unknown suite %q", suite)
	}
	art := &ReplayArtifact{
		GeneratedAt: time.Now().UTC(),
		Engine:      "replay of recorded history (no provider dialled)",
		Source:      "eval run history (the same recorded runs Store.Scorecard reads)",
		Suite:       suite,
		Suites:      []ReplaySuiteRow{},
	}
	for _, r := range s.allRuns() {
		if r.Suite != suite {
			continue
		}
		art.Runs++
		row := ReplaySuiteRow{
			Suite:  suite,
			RunID:  r.ID,
			Model:  r.Model,
			Status: r.Status,
			Cases:  make([]ReplayCase, 0, len(r.CaseResults)),
		}
		for _, cr := range r.CaseResults {
			row.Cases = append(row.Cases, ReplayCase{
				ID:      cr.CaseID,
				OK:      cr.OK,
				Error:   cr.Error,
				Missing: cr.Missing,
			})
			row.Total++
			if cr.OK {
				row.Passed++
			}
		}
		if row.Total > 0 {
			row.PassRate = float64(row.Passed) / float64(row.Total)
		}
		// The replay contract: the re-derived score must reproduce the
		// recorded one exactly. A run that could not score anything
		// (Total 0) reproduces honestly as 0/0.
		row.Matches = row.Total == r.Total && row.Passed == r.Passed &&
			replayRateEq(row.PassRate, r.PassRate)
		art.Suites = append(art.Suites, row)
	}
	return art, nil
}

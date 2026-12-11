// Scheduled evaluation engine (P3-B).
//
// A small, self-contained scheduler on top of the existing eval.Harness.
// It persists schedule definitions and run history, prevents duplicate
// concurrent executions, bounds concurrency, recovers after restart, and
// flags regressions against a previous valid baseline. It deliberately
// uses NO external scheduler (no Redis/Kafka): a single in-process loop
// is the simplest reliable architecture for this repository.
package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// evalGatewayKeyID is the sentinel gateway key eval spend is
// attributed to when the scheduler records it into the ledger. It is
// a reserved name that never collides with an operator-issued gateway
// key (config.IssueKey IDs are "key_…"), so eval rows land under
// their own key: visible in by-key and per-key views, and separable
// from every user traffic row. Combined with Kind = ledger.KindEval
// on each row, an operator can filter eval spend out of user totals
// at the SQL layer without guessing.
const evalGatewayKeyID = "eval"

// RunNow's honest refusals, so a caller is never left believing work
// was queued when it was not.
var (
	// ErrRunInFlight: the schedule already has its maximum number of
	// runs in flight; RunNow refuses instead of stacking another.
	ErrRunInFlight = errors.New("eval: a run for this schedule is already in flight")
	// ErrScheduleNotFound: RunNow was given an unknown schedule id.
	ErrScheduleNotFound = errors.New("eval: no such schedule")
)

// Schedule describes one recurring evaluation.
type Schedule struct {
	// ID is the stable schedule identifier.
	ID string `json:"id"`
	// Suite is the evaluation suite ID to run ("" = the harness's
	// permanent regression set). A schedule NAMES the suite it runs;
	// an id no suite resolves to is recorded as a failed run, never as
	// an empty pass.
	Suite string `json:"suite"`
	// Model is the optional model this schedule evaluates. When set,
	// every completed run of this schedule is attributed to that model
	// in the per-model quality signal (Store.ModelSignal) that the
	// router/scoring path reads. Empty means the run is recorded for
	// history and regression but produces NO per-model routing signal —
	// the model's quality is honestly "unknown" until a schedule names
	// it. A schedule that spans many models (e.g. the permanent
	// regression set) is deliberately left unattributed: an aggregate
	// pass rate across many models must never be claimed as one model's
	// quality.
	Model string `json:"model,omitempty"`
	// TeamID optionally binds this schedule to a team. When set, eval
	// spend from runs of this schedule is attributed to the team (and its
	// org) budget windows, and the team may set a min_eval_quality floor
	// that gates which models this schedule may evaluate. Unbound
	// schedules behave exactly as today: their spend counts nowhere.
	TeamID string `json:"team_id,omitempty"`
	// Config optionally tags every run of this schedule with a named
	// configuration label (e.g. "config-a"), so the same suite can be
	// recorded under two configurations and compared with
	// `eval compare --a config-a --b config-b --suite SUITE` over the
	// same recorded set. Empty (the default) leaves runs untagged.
	Config string `json:"config,omitempty"`
	// Every is the run interval.
	Every time.Duration `json:"every_ns"`
	// Enabled toggles the schedule (paused = not enabled).
	Enabled bool `json:"enabled"`
	// TimeZone is an IANA location name for the "next run" clock
	// ("" = UTC). Used only to align reporting, never to change the
	// interval math.
	TimeZone string `json:"time_zone,omitempty"`
	// MinRunsForBaseline is how many completed runs are required
	// before a regression can be flagged (avoids noisy small samples).
	MinRunsForBaseline int `json:"min_runs_for_baseline,omitempty"`
	// RegressionMaxPassRateDrop is the pass-rate drop (0..1) that
	// counts as a regression against the baseline. 0 disables the check.
	RegressionMaxPassRateDrop float64 `json:"regression_max_pass_rate_drop,omitempty"`
	// MaxConcurrent bounds how many concurrent evaluations this
	// schedule may start (0 = 1).
	MaxConcurrent int `json:"max_concurrent,omitempty"`
	// UseRealEngine is the explicit operator opt-in for provider-backed
	// evaluations. It is false by default: the schedule then runs the
	// local mock engine, which never spends provider credits — even when
	// a real routing engine is installed on the scheduler. Setting it
	// true runs the real routing engine and DOES spend real credits, so
	// opting in is a deliberate, per-schedule decision.
	UseRealEngine bool `json:"use_real_engine,omitempty"`
	// MultiEngine, when true, runs the suite ONCE PER connected provider
	// (a MultiEngineRun built from Scheduler.MultiEngineLegs) instead of
	// once against a single engine. Engine selection is unchanged: the
	// UseRealEngine opt-in still governs (false runs the local mock), so
	// a default per-provider pass — the nightly one — never spends
	// provider credits.
	MultiEngine bool `json:"multi_engine,omitempty"`
	// LastRun is when the schedule last started an evaluation.
	LastRun time.Time `json:"last_run,omitempty"`
}

// Validate checks schedule integrity without touching the network.
func (s *Schedule) Validate() error {
	if s.ID == "" {
		return errors.New("eval: schedule has empty id")
	}
	if s.Every <= 0 {
		return errors.New("eval: schedule interval must be > 0")
	}
	if s.RegressionMaxPassRateDrop < 0 || s.RegressionMaxPassRateDrop > 1 {
		return errors.New("eval: regression drop threshold must be in [0,1]")
	}
	if s.MinRunsForBaseline < 0 {
		return errors.New("eval: min_runs_for_baseline must be >= 0")
	}
	return nil
}

// Due reports whether an enabled schedule is due at now (never before
// the previous LastRun). A paused or never-run schedule is due.
func (s *Schedule) Due(now time.Time) bool {
	if !s.Enabled {
		return false
	}
	return s.LastRun.IsZero() || now.Sub(s.LastRun) >= s.Every
}

// CaseFailure records WHY one case failed, so run history carries the
// detail an operator needs to triage a regression without re-running
// it. Reason is the case's Result.Error when set, otherwise the missing
// substrings; Missing holds the expected substrings that were absent.
type CaseFailure struct {
	CaseID    string   `json:"case_id"`
	Reason    string   `json:"reason,omitempty"`
	Missing   []string `json:"missing,omitempty"`
	LatencyMs int64    `json:"latency_ms,omitempty"`
}

// CaseResult is one case's outcome inside a persisted run. Strategy names
// the scoring strategy that ACTUALLY scored the case, so a run record is
// never ambiguous about how a pass was earned.
type CaseResult struct {
	CaseID    string   `json:"case_id"`
	Strategy  string   `json:"strategy"`
	OK        bool     `json:"ok"`
	LatencyMs int64    `json:"latency_ms"`
	Missing   []string `json:"missing,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// costOf dereferences a run's priced cost for the trend series; nil
// (unknown) is reported as 0 in the point and the caller marks it via
// CostKnown (unknown is never presented as a measured $0).
func costOf(r Run) float64 {
	if r.CostUSD == nil {
		return 0
	}
	return *r.CostUSD
}

// Run is one persisted evaluation run.
type Run struct {
	ID         string `json:"id"`
	ScheduleID string `json:"schedule_id"`
	// ComparisonID is set when this run is one leg of a model
	// comparison; "" for ordinary scheduled runs.
	ComparisonID string `json:"comparison_id,omitempty"`
	// Config is the named configuration label (an A/B compare tag, e.g.
	// "config-a") the run was recorded under, so the same suite can be
	// replayed and compared across two configurations over the same
	// recorded set. Empty means the run is untagged: an ordinary
	// scheduled run, a comparison leg, or history recorded before the
	// tag existed. A compare across two named configurations reads ONLY
	// runs tagged with those names — untagged runs are never silently
	// folded into one side.
	Config string `json:"config,omitempty"`
	Suite  string `json:"suite"`
	// MultiEngineRunID is set when this run is one leg of a per-provider
	// multi-engine run (see MultiEngineRun); "" for ordinary runs.
	MultiEngineRunID string `json:"multi_engine_run_id,omitempty"`
	// Model is the model the schedule attributed this run to at
	// execute time (Schedule.Model). It is stamped onto the run so the
	// attribution survives a later schedule deletion: the per-model
	// signal (ModelSignal) reads run.Model directly and never depends on
	// the schedule still existing. Empty means the run produced no
	// per-model signal.
	Model string `json:"model,omitempty"`
	// Provider is the provider that served this run's engine, stamped by
	// a multi-engine leg (MultiEngineRun). Empty for ordinary runs,
	// which are identified by their model, not their provider.
	Provider     string        `json:"provider,omitempty"`
	StartedAt    time.Time     `json:"started_at"`
	FinishedAt   time.Time     `json:"finished_at"`
	Status       string        `json:"status"` // running|completed|failed
	PassRate     float64       `json:"pass_rate"`
	Total        int           `json:"total"`
	Passed       int           `json:"passed"`
	FailedCases  []string      `json:"failed_cases,omitempty"`
	Failures     []CaseFailure `json:"failures,omitempty"`
	LatencyMs    int64         `json:"latency_ms"`
	Error        string        `json:"error,omitempty"`
	IsRegression bool          `json:"is_regression"`
	// PromptTokens / CompletionTokens / TotalTokens are the run's
	// real token totals, summed from the cases' recorded usage. They
	// are what history, trends and the dashboard surface per run.
	// ModelUsage breaks the same counts down per model, so a
	// multi-model suite's cost can be priced model-by-model at the API
	// layer. These are raw counts, never a cost: the eval package has
	// no price book, so per-run cost is a function of these counts and
	// the operator's prices, computed at the API layer — never invented
	// here.
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	TotalTokens      int                    `json:"total_tokens"`
	ModelUsage       map[string]ModelTokens `json:"model_usage,omitempty"`
	CaseResults      []CaseResult           `json:"case_results,omitempty"`
	// Scored is true when at least one case received a strategy verdict
	// (pass or fail). It separates "the suite ran and every case failed"
	// (Scored, PassRate 0 - a real measurement) from "the run could not
	// score anything" (not Scored: engine errors, no cases, unknown
	// suite - never reported as a 0% quality score).
	Scored bool `json:"scored"`
	// CostUSD is the run's priced spend (sum of the recorded case
	// costs), or nil when any case's model was unpriced or no price
	// book was wired: unknown is nil, never a complete $0.
	CostUSD *float64 `json:"cost_usd,omitempty"`
	// CostKnown mirrors CostUSD != nil (the priced-total indicator the
	// spend view reads).
	CostKnown bool `json:"cost_known"`
	// QualityFloor is the recorded outcome of the team quality-floor
	// check applied before this run was dispatched. It is set whenever
	// a floor was actually in force — the schedule is bound to a team
	// whose MinEvalQuality is > 0 and the schedule names a model — and
	// nil when no floor applied, so a run the floor refused (status
	// "blocked") is distinguishable from a run that never started (no
	// run record at all) and from a run with no floor to enforce.
	QualityFloor *QualityFloorOutcome `json:"quality_floor,omitempty"`
}

// QualityFloorOutcome is the enforcement outcome of one team's minimum
// eval quality (org.Team.MinEvalQuality) against the model a team-bound
// schedule was about to evaluate. Floor is the team's floor value in
// force at dispatch time — the SAME value the interactive routing path
// enforces (evaluateTeamPolicy reads the same org field); Signal/Known
// carry the model's latest eval signal at dispatch (Known false = the
// model had no completed attributed run, which is allowed, mirroring the
// routing path's "absence of evidence is not failure" rule); Passed is
// the verdict (true = dispatched, false = blocked).
type QualityFloorOutcome struct {
	// TeamID is the org team whose floor was applied.
	TeamID string `json:"team_id"`
	// Floor is the team's minimum eval quality in force at dispatch.
	Floor float64 `json:"floor"`
	// Signal is the model's latest eval quality signal (mean pass rate
	// over its recent completed attributed scheduled runs) at dispatch.
	Signal float64 `json:"signal"`
	// Known is true when the model had a measured eval signal.
	Known bool `json:"known"`
	// Passed is the enforcement verdict: true when the run was allowed,
	// false when it was blocked below the floor.
	Passed bool `json:"passed"`
}

// ModelTokens is one model's engine-reported token usage within a run.
type ModelTokens struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

// TrendPoint is one run's pass rate in a trend series.
type TrendPoint struct {
	RunID        string    `json:"run_id"`
	StartedAt    time.Time `json:"started_at"`
	PassRate     float64   `json:"pass_rate"`
	Total        int       `json:"total"`
	Passed       int       `json:"passed"`
	Status       string    `json:"status"`
	IsRegression bool      `json:"is_regression"`
	// CostKnown / CostUSD: the run's priced spend and whether it is a
	// complete total (false = some models unpriced, a lower bound).
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CostKnown        bool    `json:"cost_known"`
}

// Trend is a schedule's pass-rate series plus a baseline comparison.
// BaselinePassRate is the mean pass rate of the completed runs BEFORE
// the latest completed one; Delta is latest - baseline. Direction is
// "unknown" until there are at least two completed runs (a single
// number is not a trend), and "flat" when Delta is zero. A failed or
// case-less latest run leaves LatestPassRate 0 but is reported with its
// own status, so a broken run is never read as a 0% quality score.
type Trend struct {
	ScheduleID       string       `json:"schedule_id"`
	Points           []TrendPoint `json:"points"`
	BaselinePassRate float64      `json:"baseline_pass_rate"`
	LatestPassRate   float64      `json:"latest_pass_rate"`
	Delta            float64      `json:"delta"`
	Direction        string       `json:"direction"`
	CompletedRuns    int          `json:"completed_runs"`
}

// PriceFn prices a model call in USD from its provider-reported token
// usage. It returns (cost, true) when the model is priced and
// (0, false) when it is not — an unpriced model is UNKNOWN, never 0, so a
// scorecard can say "cost unknown" instead of inventing a free run.
type PriceFn func(model string, promptTokens, completionTokens int) (float64, bool)

// Store persists schedules, suites, comparisons and run history. The
// zero value is usable in-memory only; Open adds JSON-file persistence.
type Store struct {
	mu              sync.Mutex
	schedules       map[string]*Schedule
	suites          map[string]*Suite
	comparisons     map[string]*Comparison
	multiEngines    map[string]*MultiEngineRun
	runs            []Run
	nextRun         uint64
	nextCompare     uint64
	nextMultiEngine uint64
	path            string
	// price, when set, prices a run's usage so history carries cost.
	// Nil means every run's cost is unknown (CostUSD nil), never 0.
	price PriceFn
}

// SetPriceFn installs the price function used to record per-run cost.
// A nil fn means cost is always unknown.
func (s *Store) SetPriceFn(fn PriceFn) {
	s.mu.Lock()
	s.price = fn
	s.mu.Unlock()
}

// priceRun returns the priced cost of a run from its recorded usage, or
// nil when no price is known. Cost is priced from REAL reported tokens
// only; a run with no token report is unpriced, never free.
func (s *Store) priceRun(model string, promptTokens, completionTokens int) *float64 {
	s.mu.Lock()
	fn := s.price
	s.mu.Unlock()
	if fn == nil || model == "" {
		return nil
	}
	if promptTokens == 0 && completionTokens == 0 {
		return nil
	}
	cost, ok := fn(model, promptTokens, completionTokens)
	if !ok {
		return nil
	}
	c := cost
	return &c
}

// Open returns a Store persisted at path ("" = memory only). It loads
// any existing schedules/runs so a restart resumes where it left off.
func Open(path string) (*Store, error) {
	s := &Store{
		schedules:    map[string]*Schedule{},
		suites:       map[string]*Suite{},
		comparisons:  map[string]*Comparison{},
		multiEngines: map[string]*MultiEngineRun{},
		path:         path,
	}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var snap struct {
		Schedules   map[string]*Schedule       `json:"schedules"`
		Suites      map[string]*Suite          `json:"suites"`
		Comparisons map[string]*Comparison     `json:"comparisons"`
		MultiEngine map[string]*MultiEngineRun `json:"multi_engine_runs"`
		Runs        []Run                      `json:"runs"`
	}
	if err := json.Unmarshal(b, &snap); err != nil {
		return nil, fmt.Errorf("eval: decode schedule store: %w", err)
	}
	if snap.Schedules != nil {
		s.schedules = snap.Schedules
	}
	if snap.Suites != nil {
		s.suites = snap.Suites
	}
	if snap.Comparisons != nil {
		s.comparisons = snap.Comparisons
	}
	if snap.MultiEngine != nil {
		s.multiEngines = snap.MultiEngine
	}
	if snap.Runs != nil {
		s.runs = snap.Runs
	}
	// Run ids are sequential; resume the counter past the highest
	// persisted id so a restart cannot mint a duplicate run id.
	for _, r := range s.runs {
		if n, ok := parseSeqID(r.ID, "run-"); ok && n > s.nextRun {
			s.nextRun = n
		}
	}
	for _, c := range s.comparisons {
		if c == nil {
			continue
		}
		if n, ok := parseSeqID(c.ID, "cmp-"); ok && n > s.nextCompare {
			s.nextCompare = n
		}
	}
	for _, mer := range s.multiEngines {
		if mer == nil {
			continue
		}
		if n, ok := parseSeqID(mer.ID, "mer-"); ok && n > s.nextMultiEngine {
			s.nextMultiEngine = n
		}
	}
	return s, nil
}

// parseSeqID parses the numeric suffix of "<prefix><n>", returning false
// for anything else.
func parseSeqID(id, prefix string) (uint64, bool) {
	if !strings.HasPrefix(id, prefix) {
		return 0, false
	}
	n, err := strconv.ParseUint(id[len(prefix):], 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// persist writes the store snapshot to its JSON path (no-op in-memory).
func (s *Store) persist() error {
	if s.path == "" {
		return nil
	}
	s.mu.Lock()
	snap := map[string]any{
		"schedules":         s.schedules,
		"suites":            s.suites,
		"comparisons":       s.comparisons,
		"multi_engine_runs": s.multiEngines,
		"runs":              s.runs,
	}
	s.mu.Unlock()
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return atomicWriteFile(s.path, b)
}

// atomicWriteFile writes data to path atomically: a temp file in the
// same directory, fsync'd, then renamed over path. A crash mid-write
// therefore leaves either the previous snapshot or the complete new
// one — never a torn file. A truncated schedule snapshot fails to
// decode on the next Open, which would silently disable every
// scheduled evaluation, so this is the durability the store needs.
// It mirrors internal/files/store.go's index write.
func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return fsyncDir(dir)
}

// fsyncDir flushes the directory entry to disk after the rename: the
// rename is the atomicity guarantee, the fsync is the durability one.
// Best effort — skipped on Windows, where Go cannot open a directory
// for syncing (see internal/files/store.go).
func fsyncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Upsert adds or replaces a schedule (by ID), then persists.
func (s *Store) Upsert(sch *Schedule) error {
	if err := sch.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	s.schedules[sch.ID] = sch
	s.mu.Unlock()
	return s.persist()
}

// Get returns a schedule by ID.
func (s *Store) Get(id string) (*Schedule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sch, ok := s.schedules[id]
	return sch, ok
}

// List returns all schedules sorted by ID.
func (s *Store) List() []*Schedule {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Schedule, 0, len(s.schedules))
	for _, sch := range s.schedules {
		c := *sch
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Delete removes a schedule (its history is preserved).
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	delete(s.schedules, id)
	s.mu.Unlock()
	return s.persist()
}

// AddRun appends a completed run and persists. It returns the run id.
// A run carrying an id already reserved via ReserveRunID (an on-demand
// RunNow that returned its id up front) keeps that id; a timer-triggered
// run with an empty id is allocated the next sequence number here.
func (s *Store) AddRun(run *Run) (string, error) {
	s.mu.Lock()
	if run.ID == "" {
		s.nextRun++
		run.ID = fmt.Sprintf("run-%d", s.nextRun)
	}
	s.runs = append(s.runs, *run)
	id := run.ID
	s.mu.Unlock()
	return id, s.persist()
}

// ReserveRunID allocates the next run id without recording a run, so an
// on-demand run can return its id to the caller immediately and still be
// persisted under that same id when it completes. Allocation happens under
// the store lock, so it can never collide with a timer-triggered run.
func (s *Store) ReserveRunID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextRun++
	return fmt.Sprintf("run-%d", s.nextRun)
}

// History returns runs for a schedule (newest first), bounded by limit.
func (s *Store) History(scheduleID string, limit int) []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Run{}
	for i := len(s.runs) - 1; i >= 0; i-- {
		r := s.runs[i]
		if scheduleID != "" && r.ScheduleID != scheduleID {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// DetectRegression compares a completed run against the most recent
// completed baseline for its schedule. It returns true only when the
// drop exceeds the schedule threshold AND the schedule has enough prior
// completed runs (MinRunsForBaseline) to be statistically meaningful.
func (s *Store) DetectRegression(scheduleID string, run *Run, sch *Schedule) bool {
	if sch == nil || sch.RegressionMaxPassRateDrop <= 0 {
		return false
	}
	hist := s.History(scheduleID, 0)
	// Find the most recent COMPLETED baseline before this run.
	var baseline *Run
	completed := 0
	for _, r := range hist {
		if r.ID == run.ID {
			continue
		}
		if r.Status != "completed" {
			continue
		}
		completed++
		if r.StartedAt.Before(run.StartedAt) && (baseline == nil || r.StartedAt.After(baseline.StartedAt)) {
			c := r
			baseline = &c
		}
	}
	if completed < sch.MinRunsForBaseline {
		return false
	}
	if baseline == nil || baseline.Total == 0 {
		return false
	}
	// Missing measurements are NOT treated as zero: if the new run had
	// no cases there is nothing to regress.
	if run.Total == 0 {
		return false
	}
	drop := baseline.PassRate - run.PassRate
	return drop > sch.RegressionMaxPassRateDrop
}

// PassRateTrend returns a schedule's pass-rate series (chronological,
// oldest first, bounded by limit when > 0) plus a baseline comparison.
// Direction is deliberately "unknown" with fewer than two completed
// runs: one number is a measurement, not a trend. Non-completed runs
// appear as points (so a broken run is visible) but never contribute to
// the baseline mean.
func (s *Store) PassRateTrend(scheduleID string, limit int) Trend {
	newestFirst := s.History(scheduleID, limit)
	points := make([]TrendPoint, 0, len(newestFirst))
	for i := len(newestFirst) - 1; i >= 0; i-- {
		r := newestFirst[i]
		points = append(points, TrendPoint{
			RunID:            r.ID,
			StartedAt:        r.StartedAt,
			PassRate:         r.PassRate,
			Total:            r.Total,
			Passed:           r.Passed,
			Status:           r.Status,
			IsRegression:     r.IsRegression,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			TotalTokens:      r.TotalTokens,
			CostUSD:          costOf(r),
			CostKnown:        r.CostKnown,
		})
	}
	tr := Trend{ScheduleID: scheduleID, Points: points, Direction: "unknown"}
	// Completed runs, newest first.
	completed := make([]Run, 0, len(newestFirst))
	for _, r := range newestFirst {
		if r.Status == "completed" {
			completed = append(completed, r)
		}
	}
	tr.CompletedRuns = len(completed)
	if len(completed) == 0 {
		return tr
	}
	tr.LatestPassRate = completed[0].PassRate
	if len(completed) < 2 {
		return tr
	}
	sum := 0.0
	for _, r := range completed[1:] {
		sum += r.PassRate
	}
	tr.BaselinePassRate = sum / float64(len(completed)-1)
	tr.Delta = tr.LatestPassRate - tr.BaselinePassRate
	switch {
	case tr.Delta > 0:
		tr.Direction = "up"
	case tr.Delta < 0:
		tr.Direction = "down"
	default:
		tr.Direction = "flat"
	}
	return tr
}

// ModelSignal is the per-model quality signal derived from scheduled
// evaluation results: the mean pass rate and mean latency over the most
// recent completed runs attributed to one model (Schedule.Model), with
// the run IDs behind it. It is what the router/scoring path reads so a
// completed eval run can change a routing decision honestly — and what
// reports "unknown" (Known false) when no completed run exists for the
// model, so a model is never presented a signal with no runs behind it.
type ModelSignal struct {
	Model     string   `json:"model"`
	PassRate  float64  `json:"pass_rate"`
	LatencyMs float64  `json:"latency_ms"`
	RunIDs    []string `json:"run_ids"`
	Runs      int      `json:"runs"`
	Known     bool     `json:"known"`
}

// ModelSignal aggregates the most recent completed runs attributed to a
// model into a single per-model quality signal. limit bounds how many
// completed runs are included (0 = DefaultModelSignalRuns). Only
// COMPLETED runs count: a failed run (no cases, or every case failed)
// or a run that never finished is recorded in history but never
// contributes — presenting a broken run as a measured pass rate would
// be a lie. Known is false until at least one completed run exists, so
// a caller can never mistake the zero value for a measured 0% pass
// rate.
//
// DefaultModelSignalRuns is how many recent completed runs one model's
// signal averages over. A single run is a measurement, not a trend; a
// bounded window keeps a months-old run from still steering routing.
const DefaultModelSignalRuns = 20

func (s *Store) ModelSignal(model string, limit int) ModelSignal {
	out := ModelSignal{Model: model}
	if limit <= 0 {
		limit = DefaultModelSignalRuns
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var sumRate, sumLat float64
	for i := len(s.runs) - 1; i >= 0; i-- {
		r := s.runs[i]
		if r.Model != model || r.Status != "completed" {
			continue
		}
		out.RunIDs = append(out.RunIDs, r.ID)
		sumRate += r.PassRate
		sumLat += float64(r.LatencyMs)
		out.Runs++
		if out.Runs >= limit {
			break
		}
	}
	if out.Runs == 0 {
		return out
	}
	out.PassRate = sumRate / float64(out.Runs)
	out.LatencyMs = sumLat / float64(out.Runs)
	out.Known = true
	return out
}

// Scheduler runs due schedules against a Harness engine in a bounded
// loop. It is safe to start in a goroutine; Run blocks until ctx is done.
type Scheduler struct {
	Store *Store
	// NewEngine returns the real routing engine. It is used ONLY by a
	// schedule whose UseRealEngine is true (the operator's explicit
	// opt-in); every other schedule runs the local mock engine, which
	// never spends provider credits. Called per run so an operator can
	// switch targets. nil is safe: an opt-in schedule with no engine
	// falls back to the mock rather than spending unexpectedly.
	NewEngine func() Engine
	// Notify is an optional callback for events (completed/failed/
	// regression). No-op when nil.
	Notify func(event string, scheduleID, runID string)
	// Logf, when set, receives background-failure diagnostics — in
	// particular a panic recovered from a scheduled run goroutine.
	// No-op when nil.
	Logf func(format string, args ...any)
	// RecordUsage, when non-nil, records one case's real usage into
	// the ledger as eval spend (Kind = ledger.KindEval), priced from
	// the ledger's price book by the caller (the server wires it to
	// s.ledger.RecordUsage with s.getLedgerPrices()). It is called
	// once per case. Nil means no recording — a mock engine never
	// spends credits, so nothing is lost. It returns the recorded USD
	// cost, which the run sums onto Run.CostUSD.
	RecordUsage func(ctx context.Context, u ledger.Usage) (float64, error)
	// EvalGatewayKeyID is the gateway key eval spend is attributed
	// to. "" defaults to evalGatewayKeyID ("eval"), a sentinel that
	// never collides with a user key, keeping eval rows separable
	// from user traffic in by-key and per-key views.
	EvalGatewayKeyID string
	// Prices is the ledger price book eval spend is priced from. It
	// is read to decide whether a case's model is priced (Run.CostKnown).
	Prices ledger.Prices
	// TeamEvalQualityFloor, when set, resolves a team's minimum eval
	// quality from the org model (org.Team.MinEvalQuality) — the SAME
	// floor the interactive routing path enforces. ok is false when the
	// org store is unavailable, the team does not exist, or the team has
	// no floor (0 = floor off). Before a team-bound run is dispatched,
	// the scheduler reads the floor and compares the model's latest eval
	// signal with the SAME comparison the routing path uses: a measured
	// signal below the floor blocks the run; a model with NO signal is
	// allowed. A blocked run is recorded in history with status
	// "blocked" and its QualityFloor outcome, so it is distinguishable
	// from a run that never started. Nil means no floor enforcement
	// (schedulers built without the org wiring behave exactly as before).
	TeamEvalQualityFloor func(teamID string) (floor float64, ok bool)
	// MultiEngineLegs returns the (provider, model) legs a multi-engine
	// schedule evaluates — every connected provider. It is wired by the
	// server to its live provider registry. nil or an empty result means
	// no provider is connected: the run is then recorded as FAILED with
	// a named error, never as an empty pass.
	MultiEngineLegs func() []MultiEngineLeg
	// runCtx is the context the loop was started with; RunNow launches
	// its goroutine under it so a shutdown cancels an on-demand run too.
	// nil before Run starts (RunNow falls back to context.Background).
	runCtx   context.Context
	mu       sync.Mutex
	inFlight map[string]int
	// wg tracks in-flight run goroutines so a shutdown can wait for a
	// running evaluation to finish persisting before the caller closes
	// the store (otherwise a background write races directory cleanup).
	wg sync.WaitGroup
}

// Run is the scheduler loop: every tick it starts any due schedule whose
// in-flight count is under its concurrency limit.
func (s *Scheduler) Run(ctx context.Context, tick time.Duration) {
	if s.Store == nil {
		return
	}
	s.mu.Lock()
	if s.inFlight == nil {
		s.inFlight = map[string]int{}
	}
	// Remember the loop context so an on-demand RunNow launch is
	// cancelled by the same shutdown that stops the loop.
	s.runCtx = ctx
	s.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(tick):
			s.tick(ctx)
		}
	}
}

// Tick runs one due-check pass (also useful for tests).
func (s *Scheduler) tick(ctx context.Context) {
	now := time.Now()
	for _, sch := range s.Store.List() {
		if !sch.Due(now) {
			continue
		}
		// Bump LastRun under the store lock so two scheduler
		// instances (or two ticks) cannot double-start it.
		cur, _ := s.Store.Get(sch.ID)
		if cur == nil || !cur.Due(now) {
			continue
		}
		cur.LastRun = now
		_ = s.Store.Upsert(cur)
		// Concurrency bound.
		s.mu.Lock()
		if s.inFlight == nil {
			s.inFlight = map[string]int{}
		}
		inflight := s.inFlight[sch.ID]
		max := sch.MaxConcurrent
		if max <= 0 {
			max = 1
		}
		if inflight >= max {
			s.mu.Unlock()
			continue
		}
		s.inFlight[sch.ID] = inflight + 1
		s.mu.Unlock()
		s.wg.Add(1)
		go func() { defer s.wg.Done(); s.runScheduled(ctx, sch, "") }() // timer run: id allocated when it finishes
	}
}

// runScheduled runs one scheduled evaluation in its own goroutine and
// recovers any panic, so a single bad run (a misbehaving engine, a
// nil dereference while recording history) cannot take the whole
// gateway process down. execute's own deferred in-flight decrement
// still runs during the unwind, so the concurrency slot is released.
// preallocID is the run id already reserved for an on-demand run ("" for
// a timer-triggered run, which allocates its id when it completes).
func (s *Scheduler) runScheduled(ctx context.Context, sch *Schedule, preallocID string) {
	defer func() {
		if r := recover(); r != nil {
			if s.Logf != nil {
				s.Logf("eval: scheduled run for %q panicked: %v", sch.ID, r)
			}
		}
	}()
	s.execute(ctx, sch, preallocID)
}

// RunNowSync executes one schedule once, immediately, recording a real
// run in its history exactly like the loop does, and returns the
// recorded run (the newest run for the schedule after execution). It is
// the synchronous twin of RunNow — the dashboard's run-now button uses
// the async HTTP contract (a12 §3) and polls history; RunNowSync is for
// callers that need the finished record in hand. A nil Store or an
// unknown id returns ok=false; the run's own evaluation outcome (a
// failed evaluation) is recorded, not reported as an error.
func (s *Scheduler) RunNowSync(ctx context.Context, id string) (*Run, bool) {
	if s.Store == nil {
		return nil, false
	}
	sch, ok := s.Store.Get(id)
	if !ok {
		return nil, false
	}
	// Copy so a concurrent edit cannot change the schedule mid-run;
	// execute reads fields only.
	cp := *sch
	runID := s.Store.ReserveRunID()
	s.execute(ctx, &cp, runID)
	runs := s.Store.History(id, 1)
	if len(runs) == 0 {
		return nil, false
	}
	r := runs[0]
	return &r, true
}

// RunSchedule runs one schedule once, right now, outside the due clock
// (the operator-initiated "run now" path). It records the same run
// history a scheduled execution would, and returns the recorded run.
// The run id is reserved up front (Store.ReserveRunID) so the caller can
// correlate it with RunNow's returned id.
func (s *Scheduler) RunSchedule(ctx context.Context, sch *Schedule) *Run {
	id := s.Store.ReserveRunID()
	s.execute(ctx, sch, id)
	for _, r := range s.Store.History(sch.ID, 5) {
		if r.ID == id {
			run := r
			return &run
		}
	}
	return nil
}

// execute runs one evaluation and records its history + regression.
func (s *Scheduler) execute(ctx context.Context, sch *Schedule, preallocID string) {
	released := false
	defer func() {
		s.mu.Lock()
		if !released && s.inFlight[sch.ID] > 0 {
			s.inFlight[sch.ID]--
			released = true
		}
		s.mu.Unlock()
	}()
	// A multi-engine schedule runs its suite once per connected provider
	// (a MultiEngineRun) instead of once against a single engine. The
	// in-flight slot is released by the defer above when this returns.
	if sch.MultiEngine {
		s.executeMultiEngine(ctx, sch)
		return
	}
	run := &Run{
		ID:         preallocID,
		ScheduleID: sch.ID,
		Suite:      sch.Suite,
		Config:     sch.Config,
		Model:      sch.Model,
		StartedAt:  time.Now(),
		Status:     "running",
	}
	// Team quality floor on the scheduler path. Before a team-bound run
	// is dispatched, the team's minimum eval quality is read from the
	// org model (via TeamEvalQualityFloor, wired to the same
	// org.Team.MinEvalQuality the interactive routing path enforces in
	// evaluateTeamPolicy) and compared with the SAME comparison the
	// routing path uses: a MEASURED signal below the floor blocks the
	// run; a model with NO eval signal is allowed (absence of evidence
	// is not failure). A blocked run is still recorded — status
	// "blocked", QualityFloor carrying the floor value applied, the
	// signal seen and the verdict, and the team id — so history
	// distinguishes a run the floor refused from a run that never
	// started, and no engine is constructed and no case is executed.
	if sch.TeamID != "" && sch.Model != "" && s.TeamEvalQualityFloor != nil {
		floor, hasFloor := s.TeamEvalQualityFloor(sch.TeamID)
		if hasFloor && floor > 0 {
			sig := s.Store.ModelSignal(sch.Model, 0)
			passed := !sig.Known || sig.PassRate >= floor
			run.QualityFloor = &QualityFloorOutcome{
				TeamID: sch.TeamID,
				Floor:  floor,
				Signal: sig.PassRate,
				Known:  sig.Known,
				Passed: passed,
			}
			if !passed {
				run.FinishedAt = time.Now()
				run.Status = "blocked"
				run.Error = fmt.Sprintf("eval: model %s eval quality %.3f below team %s floor %.3f", sch.Model, sig.PassRate, sch.TeamID, floor)
				s.recordBlockedRun(run, sch)
				return
			}
		}
	}
	// Engine selection is decided SOLELY by the schedule's explicit
	// UseRealEngine opt-in, never by whether NewEngine happens to be set.
	// A default schedule (UseRealEngine false) always runs the local mock
	// engine and never spends provider credits, even when a real routing
	// engine is installed; only an operator who set UseRealEngine true
	// opts in to the real, credit-spending engine.
	var eng Engine
	if sch.UseRealEngine && s.NewEngine != nil {
		eng = s.NewEngine()
	} else {
		// No opt-in, or an opt-in with no real engine available: use the
		// mock so a misconfigured schedule can never spend unexpectedly.
		eng = localMockEngine{}
	}
	h := &Harness{Engine: eng, Timeout: 60 * time.Second}
	// Named suites (a12 §5): a schedule names the suite it runs. The
	// store resolves operator-created suites and the built-ins alike; an
	// unknown suite is a failed run with a named error, never an empty
	// pass.
	cases, suiteKnown := s.Store.SuiteCases(sch.Suite)
	if !suiteKnown {
		run.Status = "failed"
		run.Error = "eval: unknown suite: " + sch.Suite
	}
	// A schedule that names a Model runs every case of the suite against
	// that model (a case's own model still wins when it sets one), so the
	// schedule-level attribution is also the engine-level target.
	for i := range cases {
		if cases[i].Model == "" {
			cases[i].Model = sch.Model
		}
	}
	rep := h.Run(ctx, cases)
	run.FinishedAt = time.Now()
	run.Total = rep.Total
	run.Passed = rep.Passed
	run.LatencyMs = run.FinishedAt.Sub(run.StartedAt).Milliseconds()
	// Record every case's real usage into the ledger as eval spend
	// and aggregate the run's token + cost totals. The recorder is
	// wired by the server; nil means no recording (a mock engine
	// never spends credits). Unpriced spend is reported as unknown
	// (CostKnown false), never as $0 — CostUSD is the priced total.
	costTotal := 0.0
	run.CostKnown = true
	for i, r := range rep.Results {
		run.PromptTokens += r.PromptTokens
		run.CompletionTokens += r.CompletionTokens
		run.TotalTokens += r.TotalTokens
		if !s.Prices.Known("", cases[i].Model) {
			run.CostKnown = false
		}
		if s.RecordUsage == nil {
			continue
		}
		keyID := s.EvalGatewayKeyID
		if keyID == "" {
			keyID = evalGatewayKeyID
		}
		u := ledger.Usage{
			GatewayKeyID:     keyID,
			Model:            cases[i].Model,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			TotalTokens:      r.TotalTokens,
			SplitKnown:       r.SplitKnown,
			OK:               r.OK,
			LatencyMS:        r.LatencyMs,
			Kind:             ledger.KindEval,
			TeamID:           sch.TeamID,
		}
		cost, err := s.RecordUsage(ctx, u)
		if err != nil {
			if s.Logf != nil {
				s.Logf("eval: could not record case spend for schedule %q: %v", sch.ID, err)
			}
			continue
		}
		costTotal += cost
	}
	for _, r := range rep.Results {
		if r.OK {
			continue
		}
		run.FailedCases = append(run.FailedCases, r.CaseID)
		// Carry WHY the case failed so history is triageable without a
		// re-run. Reason is the case error when set; a pure
		// missing-substring failure names the absent expectations.
		f := CaseFailure{CaseID: r.CaseID, Reason: r.Error, LatencyMs: r.LatencyMs}
		if len(r.Missing) > 0 {
			f.Missing = append([]string(nil), r.Missing...)
			if f.Reason == "" {
				f.Reason = "missing expected substrings: " + strings.Join(r.Missing, ", ")
			}
		}
		run.Failures = append(run.Failures, f)
	}
	// Sum engine-reported token usage across every case (pass or fail),
	// aggregate and per model: this is real usage, never a cost — see
	// Run's field doc. rep.Results preserves cases order, so case i
	// supplies the model for result i.
	for i, r := range rep.Results {
		run.PromptTokens += r.PromptTokens
		run.CompletionTokens += r.CompletionTokens
		if i < len(cases) {
			m := cases[i].Model
			mt := run.ModelUsage[m]
			mt.PromptTokens += r.PromptTokens
			mt.CompletionTokens += r.CompletionTokens
			if run.ModelUsage == nil {
				run.ModelUsage = map[string]ModelTokens{}
			}
			run.ModelUsage[m] = mt
		}
	}
	if !suiteKnown {
		// Already recorded as failed above; keep the named error.
	} else if rep.Total == 0 {
		run.Status = "failed"
		run.Error = "eval: no cases in suite"
	} else if rep.Passed == 0 {
		run.Status = "failed"
		run.Error = "eval: all cases failed"
	} else {
		run.Status = "completed"
		run.PassRate = rep.PassRate
	}
	// Per-case verdicts (a12 §5 scoring): every case carries the
	// strategy that scored it, and Scored separates "ran and failed"
	// from "could not score anything".
	for _, r := range rep.Results {
		run.CaseResults = append(run.CaseResults, CaseResult{
			CaseID:    r.CaseID,
			Strategy:  r.Strategy,
			OK:        r.OK,
			LatencyMs: r.LatencyMs,
			Missing:   r.Missing,
			Error:     r.Error,
		})
	}
	run.Scored = len(rep.Results) > 0
	run.IsRegression = s.Store.DetectRegression(sch.ID, run, sch)
	if run.CostKnown {
		c := costTotal
		run.CostUSD = &c
	}
	// Release the concurrency slot BEFORE Store.AddRun appends the run
	// to history (marking it completed/failed). The slow persist()
	// inside AddRun no longer holds the slot, so the moment a run is
	// visible as "completed" in history, the slot is already free — a
	// run-now issued after observing completion is never refused with
	// 409. A run genuinely still in flight (cases executing) still holds
	// the slot and is refused with 409.
	s.mu.Lock()
	if s.inFlight[sch.ID] > 0 {
		s.inFlight[sch.ID]--
		released = true
	}
	s.mu.Unlock()
	if _, err := s.Store.AddRun(run); err != nil && s.Logf != nil {
		// A store write failure is a persistence problem, not a run
		// outcome: it is logged, never reported as a failed eval run
		// (A4 item 2 — eval.run.failed must reflect the RUN, not the
		// store). The in-memory history still holds the run.
		s.Logf("eval: could not persist run for schedule %q: %v", sch.ID, err)
	}

	if s.Notify != nil {
		// The event reflects the RUN outcome, independent of whether
		// the run persisted:
		//   - a failed run (no cases, or every case failed) emits
		//     eval.run.failed, whether or not it also regressed;
		//   - otherwise a regression emits eval.regression;
		//   - otherwise a completed run emits eval.completed.
		switch {
		case run.Status == "failed":
			s.Notify(webhooks.EvalRunFailedEvent, sch.ID, run.ID)
		case run.IsRegression:
			s.Notify(webhooks.EvalRegressionEvent, sch.ID, run.ID)
		default:
			s.Notify(webhooks.EvalCompletedEvent, sch.ID, run.ID)
		}
	}
}

// recordBlockedRun persists a run the team quality floor refused and
// notifies the failure channel. The blocked run is a real history row —
// an operator reading history must see that a scheduled evaluation was
// due and was refused by the team floor, not silence — but it never ran
// a case: Total, Passed, tokens and Scored all stay at their zero
// values, and the outcome lives on Run.QualityFloor. A store write
// failure is logged, never invented into a run outcome (same discipline
// as the main path below).
func (s *Scheduler) recordBlockedRun(run *Run, sch *Schedule) {
	if _, err := s.Store.AddRun(run); err != nil && s.Logf != nil {
		s.Logf("eval: could not persist blocked run for schedule %q: %v", sch.ID, err)
	}
	if s.Notify != nil {
		// The run never scored anything because it was refused before
		// dispatch; the failed event is the honest signal that the
		// scheduled evaluation did not run.
		s.Notify(webhooks.EvalRunFailedEvent, sch.ID, run.ID)
	}
}

// executeMultiEngine runs one schedule as a per-provider multi-engine
// run: the suite once per leg returned by MultiEngineLegs (every
// connected provider). Engine selection mirrors execute(): only an
// explicit UseRealEngine opt-in uses the real routing engine; the default
// runs the local mock, so the nightly per-provider pass never spends
// provider credits. An unknown suite or an environment with no connected
// provider is recorded as a FAILED multi-engine run with a named error —
// never as an empty pass.
func (s *Scheduler) executeMultiEngine(ctx context.Context, sch *Schedule) {
	if _, known := s.Store.SuiteCases(sch.Suite); !known {
		s.recordFailedMultiEngine(sch.ID, sch.Suite, "eval: unknown suite: "+sch.Suite)
		return
	}
	var legs []MultiEngineLeg
	if s.MultiEngineLegs != nil {
		legs = s.MultiEngineLegs()
	}
	if len(legs) == 0 {
		s.recordFailedMultiEngine(sch.ID, sch.Suite, "eval: no connected provider to compare")
		return
	}
	mer, err := s.Store.createMultiEngineRun(sch.ID, sch.Suite, legs, true)
	if err != nil {
		if s.Logf != nil {
			s.Logf("eval: could not start multi-engine run for schedule %q: %v", sch.ID, err)
		}
		s.recordFailedMultiEngine(sch.ID, sch.Suite, "eval: "+err.Error())
		return
	}
	// Same opt-in rule as execute: the mock unless the operator opted in.
	engFor := func(MultiEngineLeg) Engine { return localMockEngine{} }
	if sch.UseRealEngine && s.NewEngine != nil {
		engFor = func(MultiEngineLeg) Engine { return s.NewEngine() }
	}
	done := s.RunMultiEngine(ctx, mer, engFor)
	if s.Notify != nil {
		switch {
		case done.Status == MultiEngineFailed:
			s.Notify(webhooks.EvalRunFailedEvent, sch.ID, done.ID)
		default:
			s.Notify(webhooks.EvalCompletedEvent, sch.ID, done.ID)
		}
	}
}

// recordFailedMultiEngine stores a failed multi-engine run for a schedule
// that could not run one (unknown suite, no connected provider, or a
// start error) and emits the same failure event a normal run would.
func (s *Scheduler) recordFailedMultiEngine(scheduleID, suite, msg string) {
	mer := s.Store.recordFailedMultiEngineRun(scheduleID, suite, msg)
	if s.Logf != nil {
		s.Logf("eval: multi-engine run for schedule %q did not run: %s", scheduleID, msg)
	}
	if s.Notify != nil {
		s.Notify(webhooks.EvalRunFailedEvent, scheduleID, mer.ID)
	}
}

// runSpec is what buildRun needs from the caller to stamp a run record.
type runSpec struct {
	ScheduleID   string
	ComparisonID string
	// Config tags the run with a named configuration (the A/B compare
	// label). Empty = untagged.
	Config string
	Suite  string
	Model  string
	// Provider is the multi-engine leg's provider (G45). Empty for
	// ordinary runs and model-comparison legs.
	Provider string
	// MultiEngineRunID is set when this run is one leg of a per-provider
	// multi-engine run (see MultiEngineRun); "" for ordinary runs.
	MultiEngineRunID string
}

// buildRun runs one suite against one engine and returns the run record.
// It is the SINGLE scoring path: a scheduled run and a model-comparison
// leg both go through it, so a scorecard can never be built by a
// different (or looser) scoring rule than a scheduled run.
//
// suiteKnown=false means the schedule named a suite that resolves to no
// cases; that is recorded as a FAILED run with a named error, never as an
// empty pass. A suite whose every case failed is likewise "failed": a
// pass rate of 0 from real cases is still a measurement (PassRate 0,
// Total > 0), but the run status says the suite did not pass.
func buildRun(ctx context.Context, eng Engine, cases []Case, suiteKnown bool, spec runSpec) *Run {
	run := &Run{
		ScheduleID:       spec.ScheduleID,
		ComparisonID:     spec.ComparisonID,
		Config:           spec.Config,
		MultiEngineRunID: spec.MultiEngineRunID,
		Suite:            spec.Suite,
		Model:            spec.Model,
		Provider:         spec.Provider,
		StartedAt:        time.Now(),
		Status:           "running",
	}
	if !suiteKnown {
		run.FinishedAt = time.Now()
		run.Status = "failed"
		run.Error = "eval: unknown suite " + strconv.Quote(spec.Suite)
		return run
	}
	// A run-level model overrides each case's own model, so the SAME
	// suite can be run against two different models and compared.
	runCases := cases
	if spec.Model != "" {
		runCases = make([]Case, len(cases))
		for i, c := range cases {
			c.Model = spec.Model
			runCases[i] = c
		}
	}
	h := &Harness{Engine: eng, Timeout: 60 * time.Second}
	rep := h.Run(ctx, runCases)
	run.FinishedAt = time.Now()
	run.Total = rep.Total
	run.Passed = rep.Passed
	run.LatencyMs = run.FinishedAt.Sub(run.StartedAt).Milliseconds()
	run.PromptTokens = rep.PromptTokens
	run.CompletionTokens = rep.CompletionTokens
	// Per-case results (with the strategy that scored each) so a run
	// record is a complete scorecard row set, not just pass counts.
	for _, r := range rep.Results {
		if r.Strategy != "" {
			run.Scored = true
		}
		run.CaseResults = append(run.CaseResults, CaseResult{
			CaseID:    r.CaseID,
			Strategy:  r.Strategy,
			OK:        r.OK,
			LatencyMs: r.LatencyMs,
			Missing:   r.Missing,
			Error:     r.Error,
		})
	}
	for _, r := range rep.Results {
		if r.OK {
			continue
		}
		run.FailedCases = append(run.FailedCases, r.CaseID)
		// Carry WHY the case failed so history is triageable without a
		// re-run. Reason is the case error when set; a pure expectation
		// mismatch names what was expected and not found.
		f := CaseFailure{CaseID: r.CaseID, Reason: r.Error, LatencyMs: r.LatencyMs}
		if len(r.Missing) > 0 {
			f.Missing = append([]string(nil), r.Missing...)
			if f.Reason == "" {
				f.Reason = "did not satisfy " + strategyLabel(r.Strategy) + " expectation: " + strings.Join(r.Missing, ", ")
			}
		}
		run.Failures = append(run.Failures, f)
	}
	if rep.Total == 0 {
		run.Status = "failed"
		run.Error = "eval: no cases in suite"
	} else if rep.Passed == 0 {
		run.Status = "failed"
		run.Error = "eval: all cases failed"
	} else {
		run.Status = "completed"
		run.PassRate = rep.PassRate
	}
	return run
}

// strategyLabel renders a scoring strategy for a human-readable failure
// reason; an empty strategy (failed before scoring) reads "scoring".
func strategyLabel(strategy string) string {
	if strategy == "" {
		return "scoring"
	}
	return strategy
}

// RunNow starts one evaluation for a schedule immediately, bypassing the
// timer, and returns the reserved run id as soon as the run is launched.
// It refuses honestly: an unknown id returns ErrScheduleNotFound, and a
// schedule already at its concurrency limit returns ErrRunInFlight (no run
// is queued and no slot is taken). RunNow works whether or not the schedule
// is Enabled — it is an explicit one-shot, not the timer.
func (s *Scheduler) RunNow(scheduleID string) (string, error) {
	sch, ok := s.Store.Get(scheduleID)
	if !ok {
		return "", ErrScheduleNotFound
	}
	s.mu.Lock()
	if s.inFlight == nil {
		s.inFlight = map[string]int{}
	}
	max := sch.MaxConcurrent
	if max <= 0 {
		max = 1
	}
	if s.inFlight[sch.ID] >= max {
		s.mu.Unlock()
		return "", ErrRunInFlight
	}
	id := s.Store.ReserveRunID()
	s.inFlight[sch.ID]++
	parent := s.runCtx
	s.mu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	s.wg.Add(1)
	go func() { defer s.wg.Done(); s.runScheduled(parent, sch, id) }()
	return id, nil
}

// Wait blocks until every in-flight run goroutine has finished, or the
// timeout elapses. A shutdown calls it after cancelling the loop so no
// run is still writing persisted state when the store is closed.
func (s *Scheduler) Wait(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// DefaultSchedule is the schedule seeded on a fresh install so the feature
// exists out of the box. It is DISABLED by default (Enabled false) and
// runs the deterministic permanent regression suite; because UseRealEngine
// is false it uses the local mock engine and never spends provider credits.
// An operator enables it (and optionally opts into the real engine) once
// they know what they want it to measure.
func DefaultSchedule() *Schedule {
	return &Schedule{
		ID:                        "default-regression",
		Suite:                     "permanent",
		Every:                     24 * time.Hour,
		Enabled:                   false,
		UseRealEngine:             false,
		MinRunsForBaseline:        5,
		RegressionMaxPassRateDrop: 0.2,
	}
}

// DefaultProviderComparisonSchedule is the per-provider comparison
// schedule seeded on a fresh install: it runs the general-quality suite
// across EVERY connected provider (a MultiEngineRun) once a day — the
// nightly per-provider pass. Like DefaultSchedule it is DISABLED by
// default so nothing runs unasked, and UseRealEngine is false so it runs
// the local mock and never spends provider credits; an operator enables
// it (and optionally opts into the real engine) once their providers are
// configured. Its legs come from Scheduler.MultiEngineLegs, so it follows
// the live provider set rather than a baked-in list.
func DefaultProviderComparisonSchedule() *Schedule {
	return &Schedule{
		ID:            "provider-comparison",
		Suite:         "general-quality",
		MultiEngine:   true,
		Every:         24 * time.Hour,
		Enabled:       false,
		UseRealEngine: false,
	}
}

// localMockEngine is a mock Engine that never spends provider credits.
// It returns a successful response for any request, allowing the
// scheduler to run without provider credentials.
type localMockEngine struct{}

func (localMockEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: "mock response", Model: req.Model}, nil
}

// CasesForSuite returns the cases for a named suite, resolving the
// permanent set, the shipped suites and any operator suite this process
// knows about through the package-level registry below.
//
// DEPRECATED for new code: suites are stored objects, so a caller that
// holds a *Store should use Store.SuiteCases (it sees operator suites).
// This function stays for callers that only name a built-in suite; it
// returns nil for an id it does not know, which the run path records as a
// failed run, never as an empty pass.
func CasesForSuite(suite string) []Case {
	if cases, ok := RegistrySuiteCases(suite); ok {
		return cases
	}
	return nil
}

// packageRegistry is the process-wide suite registry used by the
// deprecated CasesForSuite path. The Store is the real owner of operator
// suites; this mirrors what built-ins resolve to so a legacy caller still
// sees the shipped suites.
func RegistrySuiteCases(suite string) ([]Case, bool) {
	if suite == "" || suite == PermanentSuiteID {
		return PermanentRegressionCases(), true
	}
	for _, su := range BuiltinSuites() {
		if su.ID == suite {
			out := make([]Case, len(su.Cases))
			copy(out, su.Cases)
			return out, true
		}
	}
	return nil, false
}

// SuiteCaseIDs returns a suite's case ids in order, for a cheap contract
// check without copying case bodies.
func SuiteCaseIDs(suite string) []string {
	cases, ok := RegistrySuiteCases(suite)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(cases))
	for _, c := range cases {
		out = append(out, c.ID)
	}
	return out
}

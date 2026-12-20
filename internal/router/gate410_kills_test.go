package router

// Mutation-gate kill tests (PR #410): each test pins the exact
// boundary behaviour a surviving mutant flipped in deciding run
// 50366871742 (rate 73.07% vs baseline 74.73). Every test here
// fails against its mutant and passes against the real code —
// that is the point of the file.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/autorouter"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/routetrace"
)

// renameBreakerStoreFile must report a rename that never lands
// (missing tmp) as an error after its retries, and a landed
// rename as nil with the destination in place. Kills
// breaker_store.go:142 CONDITIONALS_NEGATION (err == nil flipped
// to err != nil returns nil on failure).
func TestRenameBreakerStoreFileReportsOutcome(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "store.json.tmp")
	dest := filepath.Join(dir, "store.json")
	if err := os.WriteFile(tmp, []byte(`{"v":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renameBreakerStoreFile(tmp, dest); err != nil {
		t.Fatalf("successful rename = %v, want nil", err)
	}
	raw, err := os.ReadFile(dest)
	if err != nil || string(raw) != `{"v":1}` {
		t.Fatalf("dest = %q, %v; want the tmp contents moved over", raw, err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("tmp still exists after rename (stat err = %v)", err)
	}
	missing := filepath.Join(dir, "never-written.tmp")
	if err := renameBreakerStoreFile(missing, dest); err == nil {
		t.Fatalf("rename of missing tmp = nil, want the rename error after retries")
	}
}

// A max_price ceiling of exactly 0 is a valid non-negative
// ceiling: it passes value validation and then excludes every
// priced provider as over (402), it is not a 400. Kills
// contract.go:117 CONDITIONALS_BOUNDARY (*v < 0 flipped to
// *v <= 0 rejects 0 as negative).
func TestContractMaxPriceZeroCeilingIsValid(t *testing.T) {
	clients, _ := contractClients(t, nil)
	e := NewEngine(clients, nil, Config{ContractPriceFunc: contractPrices(nil, nil)})
	_, _, err := e.ChatWithChain(context.Background(), contractChain(), contractReq(&provider.RequestRouting{
		MaxPrice: &provider.MaxPrice{Input: fptr(0)},
	}))
	var ce *ContractError
	if !errors.As(err, &ce) {
		t.Fatalf("zero ceiling error = %T %v, want *ContractError", err, err)
	}
	if ce.Status != 402 {
		t.Fatalf("zero ceiling status = %d (%q), want 402: 0 is non-negative and every known price is over it", ce.Status, ce.Msg)
	}
	_, _, err = e.ChatWithChain(context.Background(), contractChain(), contractReq(&provider.RequestRouting{
		MaxPrice: &provider.MaxPrice{Output: fptr(-0.01)},
	}))
	if !errors.As(err, &ce) || ce.Status != 400 || !strings.Contains(ce.Msg, "non-negative") {
		t.Fatalf("negative ceiling = %v, want 400 non-negative", err)
	}
}

// The 402 message counts its exclusions exactly: one over, two
// unknown (one unpriced, one half-known). Kills contract.go
// 291/294/300 INCREMENT_DECREMENT (unknown++/over++ flipped to
// -- reports -1/-2).
func TestContractMaxPrice402CountsExclusions(t *testing.T) {
	clients, _ := contractClients(t, nil)
	// cheap: known 1/2 (over a 0.5 input ceiling). mid: no price
	// at all (unknown). pricey: output leg only, so an input
	// ceiling cannot be verified (unknown).
	e := NewEngine(clients, nil, Config{ContractPriceFunc: contractPrices(
		map[string]bool{"mid": true}, map[string]bool{"pricey": true})})
	_, trace, err := e.ChatWithChain(context.Background(), contractChain(), contractReq(&provider.RequestRouting{
		MaxPrice: &provider.MaxPrice{Input: fptr(0.5)},
	}))
	var ce *ContractError
	if !errors.As(err, &ce) || ce.Status != 402 {
		t.Fatalf("error = %v, want 402 ContractError", err)
	}
	want := "; 1 excluded: price above ceiling, 2 excluded: price unknown"
	if !strings.Contains(ce.Msg, want) {
		t.Fatalf("402 message = %q, want it to contain %q", ce.Msg, want)
	}
	reasons := map[string]string{}
	for _, ex := range trace.Contract.Excluded {
		reasons[ex.Provider] = ex.Reason
	}
	if reasons["cheap"] != "over_max_price" || reasons["mid"] != "price_unknown" || reasons["pricey"] != "price_unknown" {
		t.Fatalf("exclusion reasons = %v, want cheap over, mid+pricey unknown", reasons)
	}
}

// priceVerdict is "at or under": a price exactly at the ceiling
// fits, a hair over is over, an unverifiable leg is unknown.
// Kills contract.go:360 CONDITIONALS_BOUNDARY (> flipped to >=
// rejects the at-ceiling price).
func TestPriceVerdictAtCeilingFits(t *testing.T) {
	mp := &provider.MaxPrice{Input: fptr(5), Output: fptr(10)}
	at := config.ModelPrice{InputUSDPer1M: fptr(5), OutputUSDPer1M: fptr(10)}
	if got := priceVerdict(mp, at); got != "fit" {
		t.Fatalf("price exactly at ceiling = %q, want fit", got)
	}
	overIn := config.ModelPrice{InputUSDPer1M: fptr(5.01), OutputUSDPer1M: fptr(10)}
	if got := priceVerdict(mp, overIn); got != "over" {
		t.Fatalf("input a hair over ceiling = %q, want over", got)
	}
	overOut := config.ModelPrice{InputUSDPer1M: fptr(5), OutputUSDPer1M: fptr(10.01)}
	if got := priceVerdict(mp, overOut); got != "over" {
		t.Fatalf("output a hair over ceiling = %q, want over", got)
	}
	half := config.ModelPrice{OutputUSDPer1M: fptr(10)}
	if got := priceVerdict(mp, half); got != "unknown" {
		t.Fatalf("missing input leg = %q, want unknown", got)
	}
	if got := priceVerdict(&provider.MaxPrice{}, config.ModelPrice{}); got != "fit" {
		t.Fatalf("no ceiling legs = %q, want fit", got)
	}
}

// maxPriceDesc names exactly the legs that are set. Kills
// contract.go:378 CONDITIONALS_NEGATION (mp.Input != nil
// flipped drops the input leg and dereferences nil).
func TestMaxPriceDescNamesSetLegs(t *testing.T) {
	if got := maxPriceDesc(&provider.MaxPrice{Input: fptr(5)}); got != "input ≤ $5/1M tokens" {
		t.Fatalf("input-only desc = %q", got)
	}
	if got := maxPriceDesc(&provider.MaxPrice{Output: fptr(2.5)}); got != "output ≤ $2.5/1M tokens" {
		t.Fatalf("output-only desc = %q", got)
	}
	if got := maxPriceDesc(&provider.MaxPrice{Input: fptr(5), Output: fptr(10)}); got != "input ≤ $5/1M tokens, output ≤ $10/1M tokens" {
		t.Fatalf("both-legs desc = %q", got)
	}
	if got := maxPriceDesc(&provider.MaxPrice{}); got != "" {
		t.Fatalf("empty desc = %q, want empty", got)
	}
}

// The watchdog rate is bytes per second: 90 bytes over a 30 s
// window is 3 B/s and stalls; 300 bytes is 10 B/s and restarts
// the window. Kills watchdog.go:122 ARITHMETIC_BASE (bytes /
// elapsed flipped to bytes * elapsed never stalls).
func TestWatchdogRateIsBytesPerSecond(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	w := newStreamWatchdog(start)
	if err := w.check(start.Add(watchdogWarmup)); err != nil {
		t.Fatalf("warmup-end check = %v, want nil", err)
	}
	w.noteBytes(90)
	err := w.check(start.Add(watchdogWarmup).Add(watchdogWindow))
	var stalled *throughputStalledError
	if !errors.As(err, &stalled) {
		t.Fatalf("90 bytes/30s check = %v, want throughputStalledError", err)
	}
	if stalled.rate != 3.0 || stalled.window != watchdogWindow {
		t.Fatalf("stalled = rate %v window %v, want exactly 3 B/s over %v", stalled.rate, stalled.window, watchdogWindow)
	}
	w2 := newStreamWatchdog(start)
	if err := w2.check(start.Add(watchdogWarmup)); err != nil {
		t.Fatalf("warmup-end check = %v, want nil", err)
	}
	w2.noteBytes(300)
	end := start.Add(watchdogWarmup).Add(watchdogWindow)
	if err := w2.check(end); err != nil {
		t.Fatalf("300 bytes/30s check = %v, want nil (10 B/s is alive)", err)
	}
	if w2.bytes != 0 || !w2.windowStart.Equal(end) {
		t.Fatalf("after healthy window: bytes=%d windowStart=%v, want 0 and %v", w2.bytes, w2.windowStart, end)
	}
}

// CooldownTargets returns soft and hard cooldowns sorted by
// provider then key, with exact modes/failures/demoted flags;
// expired and nil entries are absent. Kills the cooldown.go
// 329-331 sort mutants (BOUNDARY/NEGATION/INCREMENT/ARITHMETIC
// on the insertion-sort condition). Map iteration makes the
// pre-sort order random, so the exact-order assertion runs
// over many fresh engines: a correct sort always passes, the
// mutants produce unsorted output.
func TestCooldownTargetsSortedExact(t *testing.T) {
	for iter := 0; iter < 25; iter++ {
		e := NewEngine(map[string]provider.Client{}, nil, Config{})
		now := time.Now()
		e.softCooldowns = map[string]*softCooldownState{
			ClientKey("a", "k1"):        {until: now.Add(90 * time.Second), failures: 2},
			ClientKey("a", "k2"):        {until: now.Add(45 * time.Second), failures: 1},
			ClientKey("a", "k3"):        {until: now.Add(30 * time.Second), failures: 5},
			ClientKey("b", "k1"):        {until: now.Add(60 * time.Second), failures: 3},
			ClientKey("gone", "k1"):     {until: now.Add(-time.Second), failures: 9},
			ClientKey("nilstate", "k1"): nil,
		}
		e.cooldowns = map[string]time.Time{
			ClientKey("a", "k2"):    now.Add(25 * time.Second),
			ClientKey("a", "k4"):    now.Add(20 * time.Second),
			"c":                     now.Add(15 * time.Second),
			ClientKey("gone", "k2"): now.Add(-time.Second),
		}
		got := e.CooldownTargets()
		type want struct {
			provider, key string
			mode          string
			failures      int
			demoted       bool
		}
		// a/k2 cools soft AND hard: both entries appear, soft
		// first (the sort is stable for equal provider+key).
		wants := []want{
			{"a", "k1", CooldownSoftDemote, 2, true},
			{"a", "k2", CooldownSoftDemote, 1, true},
			{"a", "k2", CooldownHard, 0, false},
			{"a", "k3", CooldownSoftDemote, 5, true},
			{"a", "k4", CooldownHard, 0, false},
			{"b", "k1", CooldownSoftDemote, 3, true},
			{"c", "", CooldownHard, 0, false},
		}
		if len(got) != len(wants) {
			t.Fatalf("iter %d: targets = %+v, want %d entries (expired/nil absent)", iter, got, len(wants))
		}
		for i, w := range wants {
			g := got[i]
			if g.ProviderID != w.provider || g.KeyID != w.key || g.Mode != w.mode || g.Failures != w.failures || g.Demoted != w.demoted {
				t.Fatalf("iter %d target %d = %+v, want provider=%s key=%s mode=%s failures=%d demoted=%v (sorted by provider then key)", iter, i, g, w.provider, w.key, w.mode, w.failures, w.demoted)
			}
			if g.RemainingSeconds < 1 {
				t.Fatalf("iter %d target %d remaining = %d, want at least 1 while active", iter, i, g.RemainingSeconds)
			}
		}
	}
	e := NewEngine(map[string]provider.Client{}, nil, Config{})
	if got := e.CooldownTargets(); len(got) != 0 {
		t.Fatalf("fresh engine targets = %+v, want empty", got)
	}
}

// softCooldownDurationFor: exact ladder values at every
// boundary. Kills cooldown_auth.go:117 CONDITIONALS_BOUNDARY
// (failures <= 1 flipped to < 1 sends base 0 to the cap) and
// :128 CONDITIONALS_BOUNDARY (d <= 0 flipped to < 0 returns 0
// instead of the cap).
func TestSoftCooldownDurationForBoundaries(t *testing.T) {
	cases := []struct {
		name       string
		base       time.Duration
		retryAfter time.Duration
		present    bool
		failures   int
		want       time.Duration
	}{
		{"first failure is the base", 10 * time.Second, 0, false, 1, 10 * time.Second},
		{"zero failures is the base", 10 * time.Second, 0, false, 0, 10 * time.Second},
		{"zero base first failure stays zero", 0, 0, false, 1, 0},
		{"zero base ladder hits the cap", 0, 0, false, 3, softCooldownMax},
		{"second failure doubles", 10 * time.Second, 0, false, 2, 20 * time.Second},
		{"third failure quadruples", 10 * time.Second, 0, false, 3, 40 * time.Second},
		{"ladder caps at max", 200 * time.Second, 0, false, 3, softCooldownMax},
		{"base over max caps on first failure", 400 * time.Second, 0, false, 1, softCooldownMax},
		{"shift cap still caps", 10 * time.Second, 0, false, 20, softCooldownMax},
		{"retry-after hint is floored", 10 * time.Second, time.Second, true, 1, RetryAfterFloor},
		{"retry-after hint doubles", 10 * time.Second, 30 * time.Second, true, 2, 60 * time.Second},
		{"retry-after over max caps", 10 * time.Second, 400 * time.Second, true, 1, softCooldownMax},
	}
	for _, tc := range cases {
		if got := softCooldownDurationFor(tc.base, tc.retryAfter, tc.present, tc.failures); got != tc.want {
			t.Fatalf("%s: softCooldownDurationFor(%v, %v, %v, %d) = %v, want %v", tc.name, tc.base, tc.retryAfter, tc.present, tc.failures, got, tc.want)
		}
	}
}

// NewModelLockout fills defaults only for unset fields and
// keeps set values exact. Kills lockout.go 162/165/171
// CONDITIONALS_BOUNDARY (<= 0 flipped to < 0 leaves a zero
// unset) and 165/171 CONDITIONALS_NEGATION (a set value is
// overwritten with the default).
func TestNewModelLockoutDefaultsOnlyForUnset(t *testing.T) {
	m := NewModelLockout(LockoutConfig{})
	if m.cfg.BaseCooldown != DefaultModelLockoutBase || m.cfg.MaxCooldown != DefaultModelLockoutMax || m.cfg.MaxSteps != DefaultModelLockoutSteps {
		t.Fatalf("zero cfg = base %v max %v steps %d, want defaults %v/%v/%d", m.cfg.BaseCooldown, m.cfg.MaxCooldown, m.cfg.MaxSteps, DefaultModelLockoutBase, DefaultModelLockoutMax, DefaultModelLockoutSteps)
	}
	if !m.codes[429] || !m.codes[403] || m.codes[500] {
		t.Fatalf("default codes = %v, want 403/429 in and 500 out", m.codes)
	}
	m = NewModelLockout(LockoutConfig{BaseCooldown: 5 * time.Second, MaxCooldown: 42 * time.Second, MaxSteps: 7, ErrorCodes: []int{500}})
	if m.cfg.BaseCooldown != 5*time.Second || m.cfg.MaxCooldown != 42*time.Second || m.cfg.MaxSteps != 7 {
		t.Fatalf("set cfg = base %v max %v steps %d, want the set values kept exact", m.cfg.BaseCooldown, m.cfg.MaxCooldown, m.cfg.MaxSteps)
	}
	if !m.codes[500] || m.codes[429] {
		t.Fatalf("custom codes = %v, want only 500", m.codes)
	}
	m = NewModelLockout(LockoutConfig{BaseCooldown: 60 * time.Second, MaxCooldown: 10 * time.Second})
	if m.cfg.MaxCooldown != 60*time.Second {
		t.Fatalf("max below base = %v, want raised to the base 60s", m.cfg.MaxCooldown)
	}
}

// lockoutClear actually clears, and is a safe no-op on a nil
// engine or nil lockouts. Kills lockout.go:367
// CONDITIONALS_NEGATION (the nil guard flipped returns early
// exactly when there is something to clear, and dereferences
// nil when there is not).
func TestLockoutClearClearsAndNilSafe(t *testing.T) {
	e := &Engine{lockouts: NewModelLockout(LockoutConfig{Enabled: true})}
	att := Attempt{ProviderID: "p", KeyID: "k", Model: "m"}
	e.lockouts.Record("p", "k", "m", 429)
	if _, locked := e.lockouts.Locked("p", "k", "m"); !locked {
		t.Fatalf("triple not locked after Record(429)")
	}
	e.lockoutClear(att)
	if _, locked := e.lockouts.Locked("p", "k", "m"); locked {
		t.Fatalf("triple still locked after lockoutClear")
	}
	var nilEngine *Engine
	nilEngine.lockoutClear(att) // must not panic
	(&Engine{}).lockoutClear(att)
}

// regionStepForWinner: a winner that is the failed target
// itself names no step; a cross-region winner names the step.
// Kills failover_region.go:302 CONDITIONALS_NEGATION.
func TestRegionStepForWinnerSameTargetNoStep(t *testing.T) {
	regions := map[string]string{"a\x00m": "us-east-1", "c\x00m": "eu-west-1", "d\x00m2": "eu-west-1"}
	e := NewEngine(map[string]provider.Client{}, nil, regionTestConfig(t, regions, nil))
	trace := &routetrace.RouteTrace{Attempts: []routetrace.AttemptTrace{
		{Provider: "a", Model: "m", Outcome: "error"},
	}}
	if got := e.regionStepForWinner(trace, "a", "m"); got != "" {
		t.Fatalf("winner == failed target step = %q, want empty", got)
	}
	if got := e.regionStepForWinner(trace, "c", "m"); got != StepCrossRegion {
		t.Fatalf("cross-region winner step = %q, want %q", got, StepCrossRegion)
	}
	if got := e.regionStepForWinner(trace, "d", "m2"); got != StepEquivalentModel {
		t.Fatalf("equivalent-model winner step = %q, want %q", got, StepEquivalentModel)
	}
	// Same provider, different model is NOT the failed target:
	// the step is named. (Negating only the model comparison
	// would swallow this case into the no-step return.)
	if got := e.regionStepForWinner(trace, "a", "m2"); got != StepEquivalentModel {
		t.Fatalf("same-provider different-model winner step = %q, want %q", got, StepEquivalentModel)
	}
	clean := &routetrace.RouteTrace{Attempts: []routetrace.AttemptTrace{
		{Provider: "a", Model: "m", Outcome: "success"},
	}}
	if got := e.regionStepForWinner(clean, "a", "m"); got != "" {
		t.Fatalf("no-failure step = %q, want empty", got)
	}
	if got := e.regionStepForWinner(nil, "a", "m"); got != "" {
		t.Fatalf("nil trace step = %q, want empty", got)
	}
}

// noteRegionFailoverFromTrace: a same-target retry counts
// nothing and leaves lastCounted alone; a cross-region attempt
// counts once; the same failure is never counted twice.
// Kills failover_region.go:238 CONDITIONALS_NEGATION (the
// same-target skip) and :234 CONDITIONALS_BOUNDARY (i <=
// lastCounted flipped to < double-counts).
func TestNoteRegionFailoverFromTraceGuards(t *testing.T) {
	regions := map[string]string{"a\x00m": "us-east-1", "b\x00m": "us-east-1", "c\x00m": "eu-west-1"}
	e := NewEngine(map[string]provider.Client{}, nil, regionTestConfig(t, regions, nil))
	trace := &routetrace.RouteTrace{Attempts: []routetrace.AttemptTrace{
		{Provider: "a", Model: "m", Outcome: "error"},
	}}
	lastCounted := -1
	e.noteRegionFailoverFromTrace(trace, Attempt{ProviderID: "a", Model: "m"}, &lastCounted)
	if got := e.Failover257Stats(); got.CrossRegion != 0 || got.EquivalentModel != 0 {
		t.Fatalf("same-target retry counted a step: %+v", got)
	}
	if lastCounted != -1 {
		t.Fatalf("same-target retry moved lastCounted to %d, want -1 (a later attempt still counts against this failure)", lastCounted)
	}
	e.noteRegionFailoverFromTrace(trace, Attempt{ProviderID: "b", Model: "m"}, &lastCounted)
	if got := e.Failover257Stats(); got.CrossRegion != 0 {
		t.Fatalf("same-region hop counted a step: %+v", got)
	}
	if lastCounted != -1 {
		t.Fatalf("same-region hop moved lastCounted to %d, want -1", lastCounted)
	}
	e.noteRegionFailoverFromTrace(trace, Attempt{ProviderID: "c", Model: "m"}, &lastCounted)
	if got := e.Failover257Stats(); got.CrossRegion != 1 {
		t.Fatalf("cross-region attempt stats = %+v, want exactly 1 cross-region", got)
	}
	if lastCounted != 0 {
		t.Fatalf("lastCounted = %d, want 0 (the failure index counted from)", lastCounted)
	}
	e.noteRegionFailoverFromTrace(trace, Attempt{ProviderID: "c", Model: "m"}, &lastCounted)
	if got := e.Failover257Stats(); got.CrossRegion != 1 {
		t.Fatalf("same failure counted twice: %+v, want still 1", got)
	}
	e.noteRegionFailoverFromTrace(nil, Attempt{ProviderID: "c", Model: "m"}, &lastCounted)
	e.noteRegionFailoverFromTrace(trace, Attempt{ProviderID: "c", Model: "m"}, nil)

	// Same provider, different model is NOT a same-target
	// retry: the equivalent-model step counts. (Negating only
	// the model comparison would skip this case entirely.)
	e2 := NewEngine(map[string]provider.Client{}, nil, regionTestConfig(t, regions, nil))
	last2 := -1
	e2.noteRegionFailoverFromTrace(trace, Attempt{ProviderID: "a", Model: "m2"}, &last2)
	if got := e2.Failover257Stats(); got.EquivalentModel != 1 {
		t.Fatalf("same-provider different-model stats = %+v, want exactly 1 equivalent-model", got)
	}
	if last2 != 0 {
		t.Fatalf("lastCounted = %d, want 0 (the failure index counted from)", last2)
	}
}

// comboStrategyNames is exactly the combo vocabulary plus
// chaos-mode and quota-share (pins the behaviour after the
// capacity fudge removal at cascade.go:363).
func TestComboStrategyNamesVocabulary(t *testing.T) {
	for _, s := range autorouter.AllComboStrategies {
		if !comboStrategyNames[s] {
			t.Fatalf("comboStrategyNames missing combo strategy %q", s)
		}
	}
	for _, s := range []string{"chaos-mode", "quota-share"} {
		if !comboStrategyNames[s] {
			t.Fatalf("comboStrategyNames missing %q", s)
		}
	}
	if want := len(autorouter.AllComboStrategies) + 2; len(comboStrategyNames) != want {
		t.Fatalf("comboStrategyNames has %d entries, want %d (combo vocabulary + chaos-mode + quota-share)", len(comboStrategyNames), want)
	}
}

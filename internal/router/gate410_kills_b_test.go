package router

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/routetrace"
)

// Gate410 lane B: exact-value boundary tests for the stats/helper
// clusters of router.go / relay.go / requestbudget.go / transient.go /
// retryafter.go / response_validation.go / sessionlimit.go / ttft.go.
// Every assertion pins a value a boundary/negation/arithmetic mutant
// would change.

func gate410Stats(recent []bool) *providerStats {
	st := &providerStats{}
	copy(st.recent[:], recent)
	st.recentLen = len(recent)
	return st
}

func TestGate410BWithDefaultsZero(t *testing.T) {
	got := Config{}.withDefaults()
	if got.MaxAttempts != 5 {
		t.Fatalf("MaxAttempts = %d, want 5", got.MaxAttempts)
	}
	if got.MaxProvidersPerRequest != DefaultMaxProvidersPerRequest {
		t.Fatalf("MaxProvidersPerRequest = %d, want %d", got.MaxProvidersPerRequest, DefaultMaxProvidersPerRequest)
	}
	if got.DeadlineFailureMax != DefaultDeadlineFailureMax {
		t.Fatalf("DeadlineFailureMax = %d, want %d", got.DeadlineFailureMax, DefaultDeadlineFailureMax)
	}
	if got.HedgeDelay != 150*time.Millisecond {
		t.Fatalf("HedgeDelay = %v, want 150ms", got.HedgeDelay)
	}
	if got.BackoffBase != 200*time.Millisecond {
		t.Fatalf("BackoffBase = %v, want 200ms", got.BackoffBase)
	}
	if got.BackoffMax != 5*time.Second {
		t.Fatalf("BackoffMax = %v, want 5s", got.BackoffMax)
	}
	if got.RetryAfterCap != 30*time.Second {
		t.Fatalf("RetryAfterCap = %v, want 30s", got.RetryAfterCap)
	}
}

func TestGate410BWithDefaultsBoundaries(t *testing.T) {
	cases := []struct {
		name string
		in   Config
		want Config
	}{
		{"maxAttempts one kept", Config{MaxAttempts: 1}, Config{MaxAttempts: 1}},
		{"maxAttempts 100 kept", Config{MaxAttempts: 100}, Config{MaxAttempts: 100}},
		{"maxAttempts 200 kept", Config{MaxAttempts: 200}, Config{MaxAttempts: 200}},
		{"maxAttempts 201 clamped", Config{MaxAttempts: 201}, Config{MaxAttempts: 200}},
		{"maxAttempts 100000 clamped", Config{MaxAttempts: 100000}, Config{MaxAttempts: 200}},
		{"maxAttempts negative defaulted", Config{MaxAttempts: -3}, Config{MaxAttempts: 5}},
		{"maxProviders one kept", Config{MaxProvidersPerRequest: 1}, Config{MaxProvidersPerRequest: 1}},
		{"maxProviders negative defaulted", Config{MaxProvidersPerRequest: -2}, Config{MaxProvidersPerRequest: DefaultMaxProvidersPerRequest}},
		{"deadline five kept", Config{DeadlineFailureMax: 5}, Config{DeadlineFailureMax: 5}},
		{"deadline negative kept", Config{DeadlineFailureMax: -2}, Config{DeadlineFailureMax: -2}},
		{"hedge negative kept", Config{HedgeDelay: -time.Second}, Config{HedgeDelay: -time.Second}},
		{"hedge explicit kept", Config{HedgeDelay: 7 * time.Millisecond}, Config{HedgeDelay: 7 * time.Millisecond}},
		{"backoffBase 1ns kept", Config{BackoffBase: time.Nanosecond}, Config{BackoffBase: time.Nanosecond}},
		{"backoffBase negative defaulted", Config{BackoffBase: -time.Second}, Config{BackoffBase: 200 * time.Millisecond}},
		{"backoffMax 1ns kept", Config{BackoffMax: time.Nanosecond}, Config{BackoffMax: time.Nanosecond}},
		{"backoffMax negative defaulted", Config{BackoffMax: -time.Second}, Config{BackoffMax: 5 * time.Second}},
		{"retryCap 1ns kept", Config{RetryAfterCap: time.Nanosecond}, Config{RetryAfterCap: time.Nanosecond}},
		{"retryCap negative defaulted", Config{RetryAfterCap: -time.Second}, Config{RetryAfterCap: 30 * time.Second}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.withDefaults()
			if tc.want.MaxAttempts != 0 && got.MaxAttempts != tc.want.MaxAttempts {
				t.Fatalf("MaxAttempts = %d, want %d", got.MaxAttempts, tc.want.MaxAttempts)
			}
			if tc.want.MaxProvidersPerRequest != 0 && got.MaxProvidersPerRequest != tc.want.MaxProvidersPerRequest {
				t.Fatalf("MaxProvidersPerRequest = %d, want %d", got.MaxProvidersPerRequest, tc.want.MaxProvidersPerRequest)
			}
			if tc.want.DeadlineFailureMax != 0 && got.DeadlineFailureMax != tc.want.DeadlineFailureMax {
				t.Fatalf("DeadlineFailureMax = %d, want %d", got.DeadlineFailureMax, tc.want.DeadlineFailureMax)
			}
			if tc.want.HedgeDelay != 0 && got.HedgeDelay != tc.want.HedgeDelay {
				t.Fatalf("HedgeDelay = %v, want %v", got.HedgeDelay, tc.want.HedgeDelay)
			}
			if tc.want.BackoffBase != 0 && got.BackoffBase != tc.want.BackoffBase {
				t.Fatalf("BackoffBase = %v, want %v", got.BackoffBase, tc.want.BackoffBase)
			}
			if tc.want.BackoffMax != 0 && got.BackoffMax != tc.want.BackoffMax {
				t.Fatalf("BackoffMax = %v, want %v", got.BackoffMax, tc.want.BackoffMax)
			}
			if tc.want.RetryAfterCap != 0 && got.RetryAfterCap != tc.want.RetryAfterCap {
				t.Fatalf("RetryAfterCap = %v, want %v", got.RetryAfterCap, tc.want.RetryAfterCap)
			}
		})
	}
}

func TestGate410BLatencyBucket(t *testing.T) {
	cases := []struct {
		ms   int64
		want int
	}{
		{-5, -5}, {0, 0}, {1, 1}, {500, 500}, {999, 999}, {1000, 1000},
		{1001, 1001}, {1009, 1001}, {1010, 1001}, {1019, 1001}, {1020, 1002},
		{1029, 1002}, {1030, 1003}, {2000, 1100}, {5000, 1400}, {9999, 1899},
		{10000, 1900}, {10001, 1900}, {99999, 1900},
	}
	for _, tc := range cases {
		if got := latencyBucket(tc.ms); got != tc.want {
			t.Fatalf("latencyBucket(%d) = %d, want %d", tc.ms, got, tc.want)
		}
	}
}

func TestGate410BRecentSuccessRate(t *testing.T) {
	var nilSt *providerStats
	if got := nilSt.recentSuccessRate(); got != -1 {
		t.Fatalf("nil recentSuccessRate = %v, want -1", got)
	}
	if got := gate410Stats(nil).recentSuccessRate(); got != -1 {
		t.Fatalf("empty recentSuccessRate = %v, want -1", got)
	}
	// One below the minimum sample count: still unknown.
	if got := gate410Stats([]bool{true, true, true}).recentSuccessRate(); got != -1 {
		t.Fatalf("3-sample recentSuccessRate = %v, want -1", got)
	}
	// Exactly at the minimum: the rate is reported.
	if got := gate410Stats([]bool{true, true, true, true}).recentSuccessRate(); got != 1 {
		t.Fatalf("4/4 recentSuccessRate = %v, want 1", got)
	}
	if got := gate410Stats([]bool{true, true, false, true}).recentSuccessRate(); got != 0.75 {
		t.Fatalf("3/4 recentSuccessRate = %v, want 0.75", got)
	}
	if got := gate410Stats([]bool{false, false, false, false, false}).recentSuccessRate(); got != 0 {
		t.Fatalf("0/5 recentSuccessRate = %v, want 0", got)
	}
	if got := gate410Stats([]bool{true, false, false, false, false, false, false}).recentSuccessRate(); got != float64(1)/float64(7) {
		t.Fatalf("1/7 recentSuccessRate = %v, want %v", got, float64(1)/float64(7))
	}
	// Entries at or beyond recentLen are not part of the window.
	st := gate410Stats([]bool{false, false, false, false})
	st.recent[4] = true
	st.recent[5] = true
	if got := st.recentSuccessRate(); got != 0 {
		t.Fatalf("window-bounded recentSuccessRate = %v, want 0", got)
	}
}

func TestGate410BRecentSuccessRateOf(t *testing.T) {
	if got := recentSuccessRateOf(nil, "prov"); got != -1 {
		t.Fatalf("nil map = %v, want -1", got)
	}
	// Total below the minimum across all pairs: unknown.
	stats := map[string]*providerStats{
		"prov|m1": gate410Stats([]bool{true, true, true}),
	}
	if got := recentSuccessRateOf(stats, "prov"); got != -1 {
		t.Fatalf("3 total = %v, want -1", got)
	}
	// Exactly at the minimum, aggregated over two pairs: 3/4 + 1/4 = 4/8.
	stats = map[string]*providerStats{
		"prov|m1": gate410Stats([]bool{true, true, true, false}),
		"prov|m2": gate410Stats([]bool{true, false, false, false}),
	}
	if got := recentSuccessRateOf(stats, "prov"); got != 0.5 {
		t.Fatalf("4/8 aggregated = %v, want 0.5", got)
	}
	// A sibling provider sharing the prefix is not aggregated.
	stats["prov2|m1"] = gate410Stats([]bool{true, true, true, true})
	if got := recentSuccessRateOf(stats, "prov"); got != 0.5 {
		t.Fatalf("prefix sibling leaked: = %v, want 0.5", got)
	}
	if got := recentSuccessRateOf(stats, "prov2"); got != 1 {
		t.Fatalf("prov2 = %v, want 1", got)
	}
	// The bare "prov|" key (empty model) is not a pair of prov.
	stats = map[string]*providerStats{
		"prov|":   gate410Stats([]bool{true, true, true, true, true, true}),
		"prov|m1": gate410Stats([]bool{false, false, false, false}),
	}
	if got := recentSuccessRateOf(stats, "prov"); got != 0 {
		t.Fatalf("empty-model key leaked: = %v, want 0", got)
	}
	// Entries beyond recentLen do not count.
	st := gate410Stats([]bool{true, false, false, false})
	st.recent[4] = true
	stats = map[string]*providerStats{"prov|m1": st}
	if got := recentSuccessRateOf(stats, "prov"); got != 0.25 {
		t.Fatalf("window-bounded aggregated = %v, want 0.25", got)
	}
	// Empty provider ID matches only keys starting with "|".
	stats = map[string]*providerStats{
		"|m1":  gate410Stats([]bool{true, true, true, true}),
		"x|m1": gate410Stats([]bool{false, false, false, false}),
	}
	if got := recentSuccessRateOf(stats, ""); got != 1 {
		t.Fatalf("empty provider = %v, want 1", got)
	}
	// Unknown provider: unknown, never zero.
	if got := recentSuccessRateOf(stats, "nope"); got != -1 {
		t.Fatalf("unknown provider = %v, want -1", got)
	}
}

func gate410Hist(pairs map[int]int) [1901]int {
	var h [1901]int
	for b, c := range pairs {
		h[b] = c
	}
	return h
}

func TestGate410BP95LatencyMs(t *testing.T) {
	st := &providerStats{}
	if got := st.p95LatencyMs(); got != -1 {
		t.Fatalf("empty hist p95 = %v, want -1", got)
	}
	// 19 samples: one short of the minimum.
	st.latencyHist = gate410Hist(map[int]int{100: 19})
	if got := st.p95LatencyMs(); got != -1 {
		t.Fatalf("19-sample p95 = %v, want -1", got)
	}
	// 20 samples, target 19: the 19th sample sits in bucket 100.
	st.latencyHist = gate410Hist(map[int]int{100: 19, 500: 1})
	if got := st.p95LatencyMs(); got != 100 {
		t.Fatalf("p95 = %v, want 100", got)
	}
	// 18 in bucket 100: the target is only reached in bucket 500.
	st.latencyHist = gate410Hist(map[int]int{100: 18, 500: 2})
	if got := st.p95LatencyMs(); got != 500 {
		t.Fatalf("p95 = %v, want 500", got)
	}
	// 21 samples: target int(21*0.95)=19, reached only in bucket 200.
	st.latencyHist = gate410Hist(map[int]int{100: 18, 200: 3})
	if got := st.p95LatencyMs(); got != 200 {
		t.Fatalf("p95 = %v, want 200", got)
	}
	// All samples in bucket 0: p95 is 0, not -1.
	st.latencyHist = gate410Hist(map[int]int{0: 20})
	if got := st.p95LatencyMs(); got != 0 {
		t.Fatalf("p95 = %v, want 0", got)
	}
	// Fine bucket 1000 reports itself.
	st.latencyHist = gate410Hist(map[int]int{1000: 20})
	if got := st.p95LatencyMs(); got != 1000 {
		t.Fatalf("p95 = %v, want 1000", got)
	}
	// Wide buckets report their band start: 1001->1010, 1100->2000, 1900->10000.
	st.latencyHist = gate410Hist(map[int]int{1001: 20})
	if got := st.p95LatencyMs(); got != 1010 {
		t.Fatalf("p95 = %v, want 1010", got)
	}
	st.latencyHist = gate410Hist(map[int]int{1100: 20})
	if got := st.p95LatencyMs(); got != 2000 {
		t.Fatalf("p95 = %v, want 2000", got)
	}
	st.latencyHist = gate410Hist(map[int]int{1900: 20})
	if got := st.p95LatencyMs(); got != 10000 {
		t.Fatalf("p95 = %v, want 10000", got)
	}
	// 100 samples: target 95; 94 in bucket 50, 6 in bucket 60 -> 60.
	st.latencyHist = gate410Hist(map[int]int{50: 94, 60: 6})
	if got := st.p95LatencyMs(); got != 60 {
		t.Fatalf("p95 = %v, want 60", got)
	}
	st.latencyHist = gate410Hist(map[int]int{50: 95, 60: 5})
	if got := st.p95LatencyMs(); got != 50 {
		t.Fatalf("p95 = %v, want 50", got)
	}
}

func TestGate410BMergedP95(t *testing.T) {
	if got := mergedP95(gate410Hist(map[int]int{100: 19})); got != -1 {
		t.Fatalf("19-sample merged p95 = %v, want -1", got)
	}
	if got := mergedP95(gate410Hist(map[int]int{100: 19, 500: 1})); got != 100 {
		t.Fatalf("merged p95 = %v, want 100", got)
	}
	if got := mergedP95(gate410Hist(map[int]int{100: 18, 500: 2})); got != 500 {
		t.Fatalf("merged p95 = %v, want 500", got)
	}
	if got := mergedP95(gate410Hist(map[int]int{0: 20})); got != 0 {
		t.Fatalf("merged p95 = %v, want 0", got)
	}
	if got := mergedP95(gate410Hist(map[int]int{1001: 20})); got != 1010 {
		t.Fatalf("merged p95 = %v, want 1010", got)
	}
	if got := mergedP95(gate410Hist(map[int]int{1900: 20})); got != 10000 {
		t.Fatalf("merged p95 = %v, want 10000", got)
	}
	if got := mergedP95(gate410Hist(map[int]int{50: 94, 60: 6})); got != 60 {
		t.Fatalf("merged p95 = %v, want 60", got)
	}
}

func TestGate410BRetryAfterHonouredWait(t *testing.T) {
	cases := []struct {
		ra      time.Duration
		present bool
		cap     time.Duration
		want    time.Duration
	}{
		{120 * time.Second, false, 30 * time.Second, 0},
		{0, false, 30 * time.Second, 0},
		{0, true, 30 * time.Second, 10 * time.Second},
		{5 * time.Second, true, 30 * time.Second, 10 * time.Second},
		{9999 * time.Millisecond, true, 30 * time.Second, 10 * time.Second},
		{10 * time.Second, true, 30 * time.Second, 10 * time.Second},
		{10001 * time.Millisecond, true, 30 * time.Second, 10001 * time.Millisecond},
		{20 * time.Second, true, 30 * time.Second, 20 * time.Second},
		{30 * time.Second, true, 30 * time.Second, 30 * time.Second},
		{30*time.Second + time.Nanosecond, true, 30 * time.Second, 30 * time.Second},
		{45 * time.Second, true, 30 * time.Second, 30 * time.Second},
		{45 * time.Second, true, 0, 45 * time.Second},
		{45 * time.Second, true, -time.Second, 45 * time.Second},
		{5 * time.Second, true, 3 * time.Second, 10 * time.Second},
		{20 * time.Second, true, 5 * time.Second, 5 * time.Second},
	}
	for _, tc := range cases {
		if got := retryAfterHonouredWait(tc.ra, tc.present, tc.cap); got != tc.want {
			t.Fatalf("retryAfterHonouredWait(%v,%v,%v) = %v, want %v", tc.ra, tc.present, tc.cap, got, tc.want)
		}
	}
}

func TestGate410BClassifyRetryAfter(t *testing.T) {
	cases := []struct {
		ra       time.Duration
		present  bool
		cap      time.Duration
		wait     time.Duration
		decision string
		abandon  bool
	}{
		{120 * time.Second, false, 30 * time.Second, 0, "", false},
		{0, true, 30 * time.Second, 10 * time.Second, RetryDecisionFloored, false},
		{9999 * time.Millisecond, true, 30 * time.Second, 10 * time.Second, RetryDecisionFloored, false},
		{10 * time.Second, true, 30 * time.Second, 10 * time.Second, RetryDecisionHonoured, false},
		{20 * time.Second, true, 30 * time.Second, 20 * time.Second, RetryDecisionHonoured, false},
		{30 * time.Second, true, 30 * time.Second, 30 * time.Second, RetryDecisionHonoured, false},
		{30*time.Second + time.Nanosecond, true, 30 * time.Second, 30 * time.Second, RetryDecisionCapped, false},
		{45 * time.Second, true, 30 * time.Second, 30 * time.Second, RetryDecisionCapped, false},
		{45 * time.Second, true, 0, 45 * time.Second, RetryDecisionHonoured, false},
		{59999 * time.Millisecond, true, 30 * time.Second, 30 * time.Second, RetryDecisionCapped, false},
		{60 * time.Second, true, 30 * time.Second, 0, RetryDecisionAbandoned, true},
		{60 * time.Second, true, 5 * time.Second, 0, RetryDecisionAbandoned, true},
		{120 * time.Second, true, 0, 0, RetryDecisionAbandoned, true},
		{5 * time.Second, true, 3 * time.Second, 10 * time.Second, RetryDecisionFloored, false},
		{20 * time.Second, true, 5 * time.Second, 5 * time.Second, RetryDecisionCapped, false},
	}
	for _, tc := range cases {
		wait, decision, abandon := classifyRetryAfter(tc.ra, tc.present, tc.cap)
		if wait != tc.wait || decision != tc.decision || abandon != tc.abandon {
			t.Fatalf("classifyRetryAfter(%v,%v,%v) = (%v,%q,%v), want (%v,%q,%v)",
				tc.ra, tc.present, tc.cap, wait, decision, abandon, tc.wait, tc.decision, tc.abandon)
		}
	}
}

func gate410Engine(t *testing.T, cfg Config) *Engine {
	t.Helper()
	eng := NewEngine(map[string]provider.Client{"p": okClient("x"), "q": okClient("y")}, nil, cfg)
	t.Cleanup(eng.Stop)
	return eng
}

func TestGate410BNoteAttemptStats(t *testing.T) {
	eng := gate410Engine(t, testConfig())

	// Empty provider ID records nothing.
	eng.noteAttemptStats("", "m", "k", true, 100)
	if len(eng.attemptStats) != 0 || len(eng.keyAttempts) != 0 {
		t.Fatalf("empty provider recorded stats: %v %v", eng.attemptStats, eng.keyAttempts)
	}

	// First success: EWMA is the latency itself, histogram bucket set.
	eng.noteAttemptStats("p", "m", "k1", true, 100)
	st := eng.attemptStats[pairKey("p", "m")]
	if st == nil {
		t.Fatal("no stats recorded")
	}
	if st.attempts != 1 || st.successes != 1 {
		t.Fatalf("attempts/successes = %d/%d, want 1/1", st.attempts, st.successes)
	}
	if st.latencyEWMA != 100 {
		t.Fatalf("first EWMA = %v, want 100", st.latencyEWMA)
	}
	if st.latencyHist[100] != 1 {
		t.Fatalf("hist[100] = %d, want 1", st.latencyHist[100])
	}
	if st.recentLen != 1 || st.recentPos != 1 || !st.recent[0] {
		t.Fatalf("recent = len %d pos %d [0] %v, want 1/1/true", st.recentLen, st.recentPos, st.recent[0])
	}
	if eng.keyAttempts[ClientKey("p", "k1")] != 1 {
		t.Fatalf("keyAttempts = %d, want 1", eng.keyAttempts[ClientKey("p", "k1")])
	}

	// Second success: EWMA = 0.8*100 + 0.2*200 = 120.
	eng.noteAttemptStats("p", "m", "k1", true, 200)
	if st.attempts != 2 || st.successes != 2 {
		t.Fatalf("attempts/successes = %d/%d, want 2/2", st.attempts, st.successes)
	}
	if want := 0.8*100 + 0.2*200; st.latencyEWMA != want {
		t.Fatalf("EWMA = %v, want %v", st.latencyEWMA, want)
	}
	if eng.keyAttempts[ClientKey("p", "k1")] != 2 {
		t.Fatalf("keyAttempts = %d, want 2", eng.keyAttempts[ClientKey("p", "k1")])
	}

	// Third success at 50: EWMA = 0.8*120 + 0.2*50 = 106.
	eng.noteAttemptStats("p", "m", "k2", true, 50)
	if want := 0.8*(0.8*100+0.2*200) + 0.2*50; st.latencyEWMA != want {
		t.Fatalf("EWMA = %v, want %v", st.latencyEWMA, want)
	}
	if eng.keyAttempts[ClientKey("p", "k2")] != 1 {
		t.Fatalf("keyAttempts k2 = %d, want 1", eng.keyAttempts[ClientKey("p", "k2")])
	}

	// Failure: attempts and recent move, successes/EWMA/histogram do not.
	ewmaBefore := st.latencyEWMA
	eng.noteAttemptStats("p", "m", "k1", false, 999)
	if st.attempts != 4 || st.successes != 3 {
		t.Fatalf("attempts/successes = %d/%d, want 4/3", st.attempts, st.successes)
	}
	if st.latencyEWMA != ewmaBefore {
		t.Fatalf("failure moved EWMA: %v -> %v", ewmaBefore, st.latencyEWMA)
	}
	if st.latencyHist[999] != 0 {
		t.Fatalf("failure recorded histogram bucket 999")
	}
	if st.recentLen != 4 || st.recent[3] {
		t.Fatalf("recent after failure = len %d [3] %v, want 4/false", st.recentLen, st.recent[3])
	}

	// Zero latency success lands in bucket 0.
	eng.noteAttemptStats("p", "m", "k1", true, 0)
	if st.latencyHist[0] != 1 {
		t.Fatalf("hist[0] = %d, want 1", st.latencyHist[0])
	}
	// Over-range latency clamps into the last bucket.
	eng.noteAttemptStats("p", "m", "k1", true, 25000)
	if st.latencyHist[1900] != 1 {
		t.Fatalf("hist[1900] = %d, want 1", st.latencyHist[1900])
	}
	// Negative latency: EWMA still updates, no bucket is touched.
	histSum := 0
	for _, c := range st.latencyHist {
		histSum += c
	}
	ewmaBefore = st.latencyEWMA
	eng.noteAttemptStats("p", "m", "k1", true, -5)
	histSumAfter := 0
	for _, c := range st.latencyHist {
		histSumAfter += c
	}
	if histSumAfter != histSum {
		t.Fatalf("negative latency changed histogram: %d -> %d", histSum, histSumAfter)
	}
	if want := 0.8*ewmaBefore + 0.2*(-5); st.latencyEWMA != want {
		t.Fatalf("EWMA after negative latency = %v, want %v", st.latencyEWMA, want)
	}

	// The recent ring wraps and recentLen caps at the window size.
	eng2 := gate410Engine(t, testConfig())
	for i := 0; i < qualityRecentWindow+3; i++ {
		eng2.noteAttemptStats("p", "m", "k", i%2 == 0, 10)
	}
	st2 := eng2.attemptStats[pairKey("p", "m")]
	if st2.recentLen != qualityRecentWindow {
		t.Fatalf("recentLen = %d, want capped %d", st2.recentLen, qualityRecentWindow)
	}
	if st2.recentPos != 3 {
		t.Fatalf("recentPos = %d, want 3 (wrapped)", st2.recentPos)
	}
	if st2.attempts != qualityRecentWindow+3 {
		t.Fatalf("attempts = %d, want %d", st2.attempts, qualityRecentWindow+3)
	}
}

func TestGate410BPairStats(t *testing.T) {
	eng := gate410Engine(t, testConfig())
	if ps, ok := eng.pairStats("p", "m"); ok || ps.ProviderID != "p" || ps.Attempts != 0 {
		t.Fatalf("missing pair = (%+v,%v), want zero/false", ps, ok)
	}
	eng.attemptStats[pairKey("p", "m")] = &providerStats{provider: "p", model: "m", attempts: 0, successes: 0}
	if _, ok := eng.pairStats("p", "m"); ok {
		t.Fatal("zero-attempt pair reported as present")
	}
	st := gate410Stats([]bool{true, true, false, true})
	st.attempts, st.successes, st.latencyEWMA = 7, 3, 123.5
	st.latencyHist = gate410Hist(map[int]int{100: 19, 500: 1})
	eng.attemptStats[pairKey("p", "m")] = st
	ps, ok := eng.pairStats("p", "m")
	if !ok {
		t.Fatal("pair not found")
	}
	if ps.ProviderID != "p" || ps.Attempts != 7 || ps.Successes != 3 || ps.Failures != 4 {
		t.Fatalf("pair counts = %+v, want p/7/3/4", ps)
	}
	if ps.SuccessRate != float64(3)/float64(7) {
		t.Fatalf("SuccessRate = %v, want %v", ps.SuccessRate, float64(3)/float64(7))
	}
	if ps.RecentSuccessRate != 0.75 {
		t.Fatalf("RecentSuccessRate = %v, want 0.75", ps.RecentSuccessRate)
	}
	if ps.LatencyMs != 123.5 || ps.LatencyP95Ms != 100 || ps.Samples != 7 {
		t.Fatalf("latency/samples = %v/%v/%d, want 123.5/100/7", ps.LatencyMs, ps.LatencyP95Ms, ps.Samples)
	}
}

func TestGate410BProviderStats(t *testing.T) {
	eng := gate410Engine(t, testConfig())
	if ps, ok := eng.ProviderStats("p"); ok || ps.ProviderID != "p" {
		t.Fatalf("no data = (%+v,%v), want zero/false", ps, ok)
	}
	m1 := &providerStats{attempts: 10, successes: 8, latencyEWMA: 100, latencyHist: gate410Hist(map[int]int{100: 12})}
	m2 := &providerStats{attempts: 10, successes: 2, latencyEWMA: 300, latencyHist: gate410Hist(map[int]int{100: 8})}
	eng.attemptStats[pairKey("p", "m1")] = m1
	eng.attemptStats[pairKey("p", "m2")] = m2
	// Prefix sibling and empty-model keys must not leak into p.
	eng.attemptStats[pairKey("p2", "m1")] = &providerStats{attempts: 99, successes: 99, latencyEWMA: 999}
	eng.attemptStats["p|"] = &providerStats{attempts: 77, successes: 77, latencyEWMA: 888}

	ps, ok := eng.ProviderStats("p")
	if !ok {
		t.Fatal("provider stats not found")
	}
	if ps.Attempts != 20 || ps.Successes != 10 || ps.Failures != 10 || ps.Samples != 20 {
		t.Fatalf("aggregate counts = %+v, want 20/10/10/20", ps)
	}
	if ps.SuccessRate != 0.5 {
		t.Fatalf("SuccessRate = %v, want 0.5", ps.SuccessRate)
	}
	// Success-weighted EWMA: (100*8 + 300*2) / 10 = 140.
	if ps.LatencyMs != 140 {
		t.Fatalf("LatencyMs = %v, want 140", ps.LatencyMs)
	}
	// Merged histogram: 20 samples in bucket 100 -> p95 100.
	if ps.LatencyP95Ms != 100 {
		t.Fatalf("LatencyP95Ms = %v, want 100", ps.LatencyP95Ms)
	}

	// A provider whose pairs all have zero attempts has no signal.
	eng.attemptStats[pairKey("z", "m")] = &providerStats{attempts: 0, successes: 0}
	if _, ok := eng.ProviderStats("z"); ok {
		t.Fatal("zero-attempt provider reported as present")
	}
	// Attempts with zero successes: rate 0, latency 0 (never NaN), p95 -1.
	eng.attemptStats[pairKey("z", "m")] = &providerStats{attempts: 5, successes: 0, latencyEWMA: 999}
	ps, ok = eng.ProviderStats("z")
	if !ok {
		t.Fatal("zero-success provider not found")
	}
	if ps.Attempts != 5 || ps.Successes != 0 || ps.Failures != 5 || ps.SuccessRate != 0 {
		t.Fatalf("zero-success aggregate = %+v, want 5/0/5/0", ps)
	}
	if ps.LatencyMs != 0 || math.IsNaN(ps.LatencyMs) {
		t.Fatalf("LatencyMs = %v, want 0", ps.LatencyMs)
	}
	if ps.LatencyP95Ms != -1 {
		t.Fatalf("LatencyP95Ms = %v, want -1", ps.LatencyP95Ms)
	}
	// A zero-attempt pair beside a live pair contributes nothing.
	eng.attemptStats[pairKey("z", "m2")] = &providerStats{attempts: 0, successes: 0, latencyEWMA: 555}
	ps, _ = eng.ProviderStats("z")
	if ps.Attempts != 5 || ps.LatencyMs != 0 {
		t.Fatalf("zero-attempt pair leaked: %+v", ps)
	}
}

func TestGate410BAllProviderStats(t *testing.T) {
	eng := gate410Engine(t, testConfig())
	if got := eng.AllProviderStats(); len(got) != 0 {
		t.Fatalf("empty engine AllProviderStats = %v, want empty", got)
	}
	b1 := gate410Stats([]bool{true, true, true, false})
	b1.attempts, b1.successes, b1.latencyEWMA = 6, 4, 50
	b1.latencyHist = gate410Hist(map[int]int{50: 20})
	a1 := gate410Stats([]bool{false, false, false, false})
	a1.attempts, a1.successes, a1.latencyEWMA = 4, 0, 999
	eng.attemptStats[pairKey("b", "m1")] = b1
	eng.attemptStats[pairKey("a", "m1")] = a1
	// Zero-attempt provider and separator-less keys are excluded.
	eng.attemptStats[pairKey("c", "m1")] = &providerStats{attempts: 0}
	eng.attemptStats["noseparator"] = &providerStats{attempts: 9, successes: 9}
	eng.attemptStats["|m1"] = &providerStats{attempts: 9, successes: 9}

	got := eng.AllProviderStats()
	if len(got) != 2 {
		t.Fatalf("AllProviderStats len = %d, want 2: %+v", len(got), got)
	}
	// Provider-ID order: a before b regardless of insertion order.
	if got[0].ProviderID != "a" || got[1].ProviderID != "b" {
		t.Fatalf("order = %q,%q want a,b", got[0].ProviderID, got[1].ProviderID)
	}
	a, b := got[0], got[1]
	if a.Attempts != 4 || a.Successes != 0 || a.Failures != 4 || a.SuccessRate != 0 || a.LatencyMs != 0 {
		t.Fatalf("a aggregate = %+v, want 4/0/4/0/0", a)
	}
	if a.RecentSuccessRate != 0 {
		t.Fatalf("a RecentSuccessRate = %v, want 0", a.RecentSuccessRate)
	}
	if a.LatencyP95Ms != -1 || a.Samples != 4 {
		t.Fatalf("a p95/samples = %v/%d, want -1/4", a.LatencyP95Ms, a.Samples)
	}
	if b.Attempts != 6 || b.Successes != 4 || b.Failures != 2 || b.Samples != 6 {
		t.Fatalf("b aggregate = %+v, want 6/4/2/6", b)
	}
	if b.SuccessRate != float64(4)/float64(6) {
		t.Fatalf("b SuccessRate = %v, want %v", b.SuccessRate, float64(4)/float64(6))
	}
	if b.RecentSuccessRate != 0.75 {
		t.Fatalf("b RecentSuccessRate = %v, want 0.75", b.RecentSuccessRate)
	}
	if b.LatencyMs != 50 || b.LatencyP95Ms != 50 {
		t.Fatalf("b latency = %v/%v, want 50/50", b.LatencyMs, b.LatencyP95Ms)
	}
}

func TestGate410BRateLimitWaitPresent(t *testing.T) {
	eng := gate410Engine(t, testConfig()) // RetryAfterCap 30s
	if got := eng.rateLimitWait(5*time.Second, true, 1); got != 10*time.Second {
		t.Fatalf("present 5s = %v, want floored 10s", got)
	}
	if got := eng.rateLimitWait(20*time.Second, true, 3); got != 20*time.Second {
		t.Fatalf("present 20s = %v, want 20s", got)
	}
	if got := eng.rateLimitWait(45*time.Second, true, 1); got != 30*time.Second {
		t.Fatalf("present 45s = %v, want capped 30s", got)
	}
	if got := eng.rateLimitWait(90*time.Second, true, 1); got != 0 {
		t.Fatalf("present 90s = %v, want 0 (abandoned)", got)
	}
}

func TestGate410BRateLimitWaitBackoff(t *testing.T) {
	cfg := testConfig()
	cfg.BackoffBase = 200 * time.Millisecond
	cfg.BackoffMax = 1000 * time.Second
	eng := gate410Engine(t, cfg)

	seeded := func() float64 {
		eng.rand = rand.New(rand.NewSource(42))
		return rand.New(rand.NewSource(42)).Float64()
	}
	want := func(d time.Duration, f float64) time.Duration {
		return time.Duration(float64(d) * (0.5 + f*0.5))
	}

	// n=1: shift 0, d = base.
	f := seeded()
	if got := eng.rateLimitWait(0, false, 1); got != want(200*time.Millisecond, f) {
		t.Fatalf("n=1 = %v, want %v", got, want(200*time.Millisecond, f))
	}
	// n=0: shift clamps to 0, same d as n=1.
	f = seeded()
	if got := eng.rateLimitWait(0, false, 0); got != want(200*time.Millisecond, f) {
		t.Fatalf("n=0 = %v, want %v", got, want(200*time.Millisecond, f))
	}
	// n=2: shift 1, d = 400ms. n=3: shift 2, d = 800ms.
	f = seeded()
	if got := eng.rateLimitWait(0, false, 2); got != want(400*time.Millisecond, f) {
		t.Fatalf("n=2 = %v, want %v", got, want(400*time.Millisecond, f))
	}
	f = seeded()
	if got := eng.rateLimitWait(0, false, 3); got != want(800*time.Millisecond, f) {
		t.Fatalf("n=3 = %v, want %v", got, want(800*time.Millisecond, f))
	}
	// n=11: shift 10, d = 200ms<<10. n=20: shift clamps to 10, same d.
	f = seeded()
	if got := eng.rateLimitWait(0, false, 11); got != want(200*time.Millisecond<<10, f) {
		t.Fatalf("n=11 = %v, want %v", got, want(200*time.Millisecond<<10, f))
	}
	f = seeded()
	if got := eng.rateLimitWait(0, false, 20); got != want(200*time.Millisecond<<10, f) {
		t.Fatalf("n=20 = %v, want %v (shift clamped)", got, want(200*time.Millisecond<<10, f))
	}

	// d above BackoffMax is capped to BackoffMax before jitter.
	cfg2 := testConfig()
	cfg2.BackoffBase = 200 * time.Millisecond
	cfg2.BackoffMax = 5 * time.Second
	eng2 := gate410Engine(t, cfg2)
	eng2.rand = rand.New(rand.NewSource(7))
	f2 := rand.New(rand.NewSource(7)).Float64()
	if got := eng2.rateLimitWait(0, false, 10); got != want(5*time.Second, f2) {
		t.Fatalf("capped = %v, want %v", got, want(5*time.Second, f2))
	}
	// d exactly at BackoffMax stays (200ms<<2 = 800ms).
	cfg3 := testConfig()
	cfg3.BackoffBase = 200 * time.Millisecond
	cfg3.BackoffMax = 800 * time.Millisecond
	eng3 := gate410Engine(t, cfg3)
	eng3.rand = rand.New(rand.NewSource(9))
	f3 := rand.New(rand.NewSource(9)).Float64()
	if got := eng3.rateLimitWait(0, false, 3); got != want(800*time.Millisecond, f3) {
		t.Fatalf("at-max = %v, want %v", got, want(800*time.Millisecond, f3))
	}
	// Shift overflow (d wraps non-positive) also caps to BackoffMax.
	cfg4 := testConfig()
	cfg4.BackoffBase = time.Duration(1) << 62
	cfg4.BackoffMax = 5 * time.Second
	eng4 := gate410Engine(t, cfg4)
	eng4.rand = rand.New(rand.NewSource(11))
	f4 := rand.New(rand.NewSource(11)).Float64()
	if got := eng4.rateLimitWait(0, false, 5); got != want(5*time.Second, f4) {
		t.Fatalf("overflow = %v, want %v", got, want(5*time.Second, f4))
	}
}

func TestGate410BTransientDelay(t *testing.T) {
	eng := gate410Engine(t, testConfig()) // FailoverRetryDelay unset -> base 200ms
	seeded := func() float64 {
		eng.rand = rand.New(rand.NewSource(123))
		return rand.New(rand.NewSource(123)).Float64()
	}
	base := TransientBackoffBase
	// First retry (prev=0): hi = base, delay is exactly base.
	seeded()
	if got := eng.transientDelay(0); got != base {
		t.Fatalf("prev=0 = %v, want %v", got, base)
	}
	// prev below base/3: hi = prev*3 < base, floored back to base.
	seeded()
	if got := eng.transientDelay(50 * time.Millisecond); got != base {
		t.Fatalf("prev=50ms = %v, want %v", got, base)
	}
	// prev=200ms: hi = 600ms, delay = base + f*(hi-base).
	f := seeded()
	want := base + time.Duration(f*float64(600*time.Millisecond-base))
	if got := eng.transientDelay(200 * time.Millisecond); got != want {
		t.Fatalf("prev=200ms = %v, want %v", got, want)
	}
	// prev=1s: hi = 3s capped to 2s.
	f = seeded()
	want = base + time.Duration(f*float64(TransientBackoffCap-base))
	if got := eng.transientDelay(time.Second); got != want {
		t.Fatalf("prev=1s = %v, want %v", got, want)
	}
	// prev=666ms: hi = 1998ms, just under the cap.
	f = seeded()
	want = base + time.Duration(f*float64(1998*time.Millisecond-base))
	if got := eng.transientDelay(666 * time.Millisecond); got != want {
		t.Fatalf("prev=666ms = %v, want %v", got, want)
	}
	// Configured FailoverRetryDelay becomes the base.
	cfg := testConfig()
	cfg.FailoverRetryDelay = 50 * time.Millisecond
	eng2 := gate410Engine(t, cfg)
	eng2.rand = rand.New(rand.NewSource(5))
	if got := eng2.transientDelay(0); got != 50*time.Millisecond {
		t.Fatalf("configured base prev=0 = %v, want 50ms", got)
	}
	eng2.rand = rand.New(rand.NewSource(5))
	f2 := rand.New(rand.NewSource(5)).Float64()
	want = 50*time.Millisecond + time.Duration(f2*float64(300*time.Millisecond-50*time.Millisecond))
	if got := eng2.transientDelay(100 * time.Millisecond); got != want {
		t.Fatalf("configured base prev=100ms = %v, want %v", got, want)
	}
}

func TestGate410BAttemptCost(t *testing.T) {
	att := Attempt{ProviderID: "p", Model: "m"}
	priceCalls := 0
	cfg := testConfig()
	cfg.PriceFunc = func(providerID, model string, promptTokens, completionTokens int) float64 {
		priceCalls++
		if providerID != "p" || model != "m" {
			t.Errorf("PriceFunc called with %q/%q", providerID, model)
		}
		return float64(promptTokens)*0.001 + float64(completionTokens)*0.002
	}
	eng := gate410Engine(t, cfg)
	if got := eng.attemptCost(att, nil); got != 0 {
		t.Fatalf("nil resp cost = %v, want 0", got)
	}
	resp := &provider.ChatResponse{Usage: provider.Usage{PromptTokens: 100, CompletionTokens: 50}}
	if got := eng.attemptCost(att, resp); got != 100*0.001+50*0.002 {
		t.Fatalf("cost = %v, want %v", got, 100*0.001+50*0.002)
	}
	// Prompt-only and completion-only usage both price.
	resp = &provider.ChatResponse{Usage: provider.Usage{PromptTokens: 100}}
	if got := eng.attemptCost(att, resp); got != 100*0.001 {
		t.Fatalf("prompt-only cost = %v, want %v", got, 100*0.001)
	}
	resp = &provider.ChatResponse{Usage: provider.Usage{CompletionTokens: 50}}
	if got := eng.attemptCost(att, resp); got != 50*0.002 {
		t.Fatalf("completion-only cost = %v, want %v", got, 50*0.002)
	}
	// No reported usage prices at zero without consulting PriceFunc;
	// a local estimate prices at zero the same way.
	callsBefore := priceCalls
	resp = &provider.ChatResponse{Usage: provider.Usage{}}
	if got := eng.attemptCost(att, resp); got != 0 {
		t.Fatalf("empty usage cost = %v, want 0", got)
	}
	if priceCalls != callsBefore {
		t.Fatalf("empty usage consulted PriceFunc (%d -> %d)", callsBefore, priceCalls)
	}
	resp = &provider.ChatResponse{Usage: provider.Usage{PromptTokens: 100, CompletionTokens: 50, LocalEstimate: true}}
	if got := eng.attemptCost(att, resp); got != 0 {
		t.Fatalf("local-estimate cost = %v, want 0", got)
	}
	if priceCalls != callsBefore {
		t.Fatalf("local estimate consulted PriceFunc (%d -> %d)", callsBefore, priceCalls)
	}
	// No PriceFunc: never priced.
	eng2 := gate410Engine(t, testConfig())
	resp = &provider.ChatResponse{Usage: provider.Usage{PromptTokens: 100, CompletionTokens: 50}}
	if got := eng2.attemptCost(att, resp); got != 0 {
		t.Fatalf("unpriced cost = %v, want 0", got)
	}
}

func TestGate410BBudgetGate(t *testing.T) {
	att := Attempt{ProviderID: "p", Model: "m"}
	budget := 1.0
	req := testReq()
	req.BudgetUSD = &budget
	req.BudgetStrict = true

	calls := 0
	var gotPrompt, gotCompletion int
	cfg := testConfig()
	cfg.PriceFunc = func(providerID, model string, promptTokens, completionTokens int) float64 {
		calls++
		gotPrompt, gotCompletion = promptTokens, completionTokens
		return 0.25
	}
	eng := gate410Engine(t, cfg)

	// spent 0.5 + est 0.25 = 0.75 <= 1.0: allowed, estimate reported.
	blocked, est := eng.budgetGate(req, att, 0.5)
	if blocked || est != 0.25 {
		t.Fatalf("under budget = (%v,%v), want (false,0.25)", blocked, est)
	}
	if calls != 1 || gotPrompt <= 0 || gotCompletion != 0 {
		t.Fatalf("PriceFunc calls=%d prompt=%d completion=%d, want 1/>0/0", calls, gotPrompt, gotCompletion)
	}
	// spent + est exactly at the budget: allowed (strictly-greater rule).
	blocked, est = eng.budgetGate(req, att, 0.75)
	if blocked || est != 0.25 {
		t.Fatalf("at budget = (%v,%v), want (false,0.25)", blocked, est)
	}
	// One cent over: blocked.
	blocked, est = eng.budgetGate(req, att, 0.76)
	if !blocked || est != 0.25 {
		t.Fatalf("over budget = (%v,%v), want (true,0.25)", blocked, est)
	}
	// Non-strict mode never blocks but still reports the estimate.
	req.BudgetStrict = false
	blocked, est = eng.budgetGate(req, att, 99)
	if blocked || est != 0.25 {
		t.Fatalf("non-strict = (%v,%v), want (false,0.25)", blocked, est)
	}
	req.BudgetStrict = true
	// No budget on the request: gate cannot price, PriceFunc untouched.
	calls = 0
	noBudget := testReq()
	blocked, est = eng.budgetGate(noBudget, att, 0)
	if blocked || est != 0 || calls != 0 {
		t.Fatalf("no budget = (%v,%v,calls %d), want (false,0,0)", blocked, est, calls)
	}
	// Zero or negative priced estimate: gate cannot move the decision.
	cfg.PriceFunc = func(string, string, int, int) float64 { return 0 }
	eng = gate410Engine(t, cfg)
	if blocked, est := eng.budgetGate(req, att, 99); blocked || est != 0 {
		t.Fatalf("zero estimate = (%v,%v), want (false,0)", blocked, est)
	}
	cfg.PriceFunc = func(string, string, int, int) float64 { return -1 }
	eng = gate410Engine(t, cfg)
	if blocked, est := eng.budgetGate(req, att, 99); blocked || est != 0 {
		t.Fatalf("negative estimate = (%v,%v), want (false,0)", blocked, est)
	}
	// No PriceFunc wired: never blocks.
	eng = gate410Engine(t, testConfig())
	if blocked, est := eng.budgetGate(req, att, 99); blocked || est != 0 {
		t.Fatalf("no PriceFunc = (%v,%v), want (false,0)", blocked, est)
	}
	// Empty request on a native wire: the prompt count is zero, so
	// the gate stays open and never prices the attempt.
	calls = 0
	cfg.PriceFunc = func(string, string, int, int) float64 { calls++; return 0.25 }
	native := okClient("x")
	native.wireFormat = "anthropic"
	engN := NewEngine(map[string]provider.Client{"p": native}, nil, cfg)
	t.Cleanup(engN.Stop)
	empty := provider.ChatRequest{BudgetUSD: &budget, BudgetStrict: true}
	if blocked, est := engN.budgetGate(empty, att, 99); blocked || est != 0 || calls != 0 {
		t.Fatalf("empty request = (%v,%v,calls %d), want (false,0,0)", blocked, est, calls)
	}
}

func TestGate410BTtftSlow(t *testing.T) {
	cfg := testConfig()
	cfg.PredictiveTtftMs = 100
	eng := gate410Engine(t, cfg)
	if eng.ttftSlow("p") {
		t.Fatal("no samples reported slow")
	}
	for i := 0; i < ttftMinSamples-1; i++ {
		eng.recordTTFT("p", 500*time.Millisecond)
	}
	if eng.ttftSlow("p") {
		t.Fatal("below minimum samples reported slow")
	}
	eng.recordTTFT("p", 500*time.Millisecond)
	if !eng.ttftSlow("p") {
		t.Fatal("5 samples at 500ms not reported slow")
	}
	// Average exactly at the threshold is not slow (strictly greater).
	for i := 0; i < ttftMinSamples; i++ {
		eng.recordTTFT("q", 100*time.Millisecond)
	}
	if eng.ttftSlow("q") {
		t.Fatal("average == threshold reported slow")
	}
	eng.recordTTFT("q", 106*time.Millisecond) // avg = 606/6 = 101ms
	if !eng.ttftSlow("q") {
		t.Fatal("average 101ms over 100ms threshold not slow")
	}
	// Predictor disabled: never slow however bad the samples.
	cfg.PredictiveTtftMs = 0
	eng2 := gate410Engine(t, cfg)
	for i := 0; i < ttftMinSamples; i++ {
		eng2.recordTTFT("p", 10*time.Second)
	}
	if eng2.ttftSlow("p") {
		t.Fatal("disabled predictor reported slow")
	}
	cfg.PredictiveTtftMs = -5
	eng3 := gate410Engine(t, cfg)
	for i := 0; i < ttftMinSamples; i++ {
		eng3.recordTTFT("p", 10*time.Second)
	}
	if eng3.ttftSlow("p") {
		t.Fatal("negative threshold reported slow")
	}
}

func TestGate410BInvalidBodyReason(t *testing.T) {
	// JSON error payloads fail; plain text and tool-call bodies pass that arm.
	if reason, bad := invalidBodyReason(`{"error":"boom"}`, false, ResponseValidationConfig{}); !bad || reason != "body carries a top-level error payload" {
		t.Fatalf("error payload = (%q,%v)", reason, bad)
	}
	if _, bad := invalidBodyReason(`{"error":"boom"}`, true, ResponseValidationConfig{}); bad {
		t.Fatal("tool-call body failed the JSON arm")
	}
	if reason, bad := invalidBodyReason(`{"choices":[]}`, false, ResponseValidationConfig{}); !bad || reason != "body carries an empty choices array" {
		t.Fatalf("empty choices = (%q,%v)", reason, bad)
	}
	if _, bad := invalidBodyReason("plain answer", false, ResponseValidationConfig{}); bad {
		t.Fatal("plain text failed")
	}
	if _, bad := invalidBodyReason("", false, ResponseValidationConfig{}); bad {
		t.Fatal("empty body failed the built-in predicate")
	}
	// Forbidden substrings: exact reason, empty entries ignored.
	cfg := ResponseValidationConfig{ForbiddenSubstrings: []string{"", "secret"}}
	if reason, bad := invalidBodyReason("the secret plan", false, cfg); !bad || reason != `response contains forbidden substring "secret"` {
		t.Fatalf("forbidden = (%q,%v)", reason, bad)
	}
	if _, bad := invalidBodyReason("the public plan", false, cfg); bad {
		t.Fatal("clean body failed forbidden check")
	}
	// Substring checks still apply to tool-call bodies.
	if _, bad := invalidBodyReason("the secret plan", true, cfg); !bad {
		t.Fatal("tool-call body skipped substring checks")
	}
	// Required substrings.
	cfg = ResponseValidationConfig{RequiredSubstrings: []string{"", "answer"}}
	if reason, bad := invalidBodyReason("no match here", false, cfg); !bad || reason != `response is missing required substring "answer"` {
		t.Fatalf("required = (%q,%v)", reason, bad)
	}
	if _, bad := invalidBodyReason("the answer is 42", false, cfg); bad {
		t.Fatal("body with required substring failed")
	}
	if _, bad := invalidBodyReason("", false, cfg); !bad {
		t.Fatal("empty body passed required check")
	}
	// Minimum length: exactly at the minimum passes, one short fails.
	cfg = ResponseValidationConfig{MinContentLength: 5}
	if _, bad := invalidBodyReason("12345", false, cfg); bad {
		t.Fatal("content at minimum length failed")
	}
	if reason, bad := invalidBodyReason("1234", false, cfg); !bad || reason != "response content is shorter than the configured minimum" {
		t.Fatalf("short content = (%q,%v)", reason, bad)
	}
	// Zero minimum disables the length check.
	if _, bad := invalidBodyReason("", false, ResponseValidationConfig{MinContentLength: 0}); bad {
		t.Fatal("zero minimum failed empty content")
	}
	// Check order: forbidden beats required beats length.
	cfg = ResponseValidationConfig{
		ForbiddenSubstrings: []string{"x"},
		RequiredSubstrings:  []string{"y"},
		MinContentLength:    100,
	}
	if reason, _ := invalidBodyReason("x", false, cfg); !strings.Contains(reason, "forbidden") {
		t.Fatalf("order forbidden first = %q", reason)
	}
	if reason, _ := invalidBodyReason("z", false, cfg); !strings.Contains(reason, "required") {
		t.Fatalf("order required second = %q", reason)
	}
}

type gate410SessionTracker struct {
	calls []struct {
		provider, key string
		resetAt       time.Time
	}
}

func (g *gate410SessionTracker) RecordLimit(provider, key string, resetAt time.Time) {
	g.calls = append(g.calls, struct {
		provider, key string
		resetAt       time.Time
	}{provider, key, resetAt})
}
func (g *gate410SessionTracker) ResetTime(string, string, time.Time) (time.Time, bool) {
	return time.Time{}, false
}
func (g *gate410SessionTracker) CooldownUntil(string, string, time.Time) (time.Time, bool) {
	return time.Time{}, false
}
func (g *gate410SessionTracker) BackoffUntil(string, string, time.Time) (time.Time, bool) {
	return time.Time{}, false
}

func TestGate410BRecordSessionLimit(t *testing.T) {
	eng := gate410Engine(t, testConfig())
	att := Attempt{ProviderID: "p", Model: "m", KeyID: "k1"}
	reset := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	// No tracker installed: recording is a no-op (and must not panic).
	eng.recordSessionLimit(att, &adaptive.RateLimitSignals{SessionLimitResetAt: &reset})

	tr := &gate410SessionTracker{}
	eng.SetSessionLimits(tr)
	// Nil signal and empty signal record nothing.
	eng.recordSessionLimit(att, nil)
	eng.recordSessionLimit(att, &adaptive.RateLimitSignals{})
	if len(tr.calls) != 0 {
		t.Fatalf("empty signals recorded: %v", tr.calls)
	}
	// A stated reset is recorded verbatim.
	eng.recordSessionLimit(att, &adaptive.RateLimitSignals{SessionLimitResetAt: &reset})
	if len(tr.calls) != 1 || tr.calls[0].provider != "p" || tr.calls[0].key != "k1" || !tr.calls[0].resetAt.Equal(reset) {
		t.Fatalf("reset record = %+v", tr.calls)
	}
	// Status-only and claim-only signals earn the transient (zero) record.
	eng.recordSessionLimit(att, &adaptive.RateLimitSignals{SessionLimitStatus: "limited"})
	eng.recordSessionLimit(att, &adaptive.RateLimitSignals{SessionLimitClaim: "weekly"})
	if len(tr.calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(tr.calls))
	}
	if !tr.calls[1].resetAt.IsZero() || !tr.calls[2].resetAt.IsZero() {
		t.Fatalf("transient records must carry zero reset: %+v", tr.calls)
	}
}

func TestGate410BRelayThresholdValues(t *testing.T) {
	// handoffThresholdValue: usable fraction (0,1) wins, else 0.85.
	for _, tc := range []struct{ in, want float64 }{
		{0, defaultRelayHandoffThreshold},
		{-0.1, defaultRelayHandoffThreshold},
		{0.5, 0.5},
		{0.999, 0.999},
		{1, defaultRelayHandoffThreshold},
		{1.5, defaultRelayHandoffThreshold},
	} {
		r := &relayState{handoffThreshold: tc.in}
		if got := r.handoffThresholdValue(); got != tc.want {
			t.Fatalf("handoffThresholdValue(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
	// exhaustionThresholdValue: usable fraction in (handoff, 1] wins, else 0.95.
	for _, tc := range []struct{ handoff, ex, want float64 }{
		{0, 0, defaultRelayExhaustionThreshold},
		{0.8, 0.9, 0.9},
		{0.8, 1, 1},
		{0.8, 1.0001, defaultRelayExhaustionThreshold},
		{0.85, 0.85, defaultRelayExhaustionThreshold},
		{0.85, 0.86, 0.86},
		{0.92, 0.9, defaultRelayExhaustionThreshold},
		{0.8, -0.5, defaultRelayExhaustionThreshold},
		{0, 0.9, 0.9},
		{2, 0.9, 0.9}, // invalid handoff resolves to 0.85 first
	} {
		r := &relayState{handoffThreshold: tc.handoff, exhaustionThreshold: tc.ex}
		if got := r.exhaustionThresholdValue(); got != tc.want {
			t.Fatalf("exhaustionThresholdValue(h=%v,ex=%v) = %v, want %v", tc.handoff, tc.ex, got, tc.want)
		}
	}
	// maxMessagesValue: positive wins, else 30.
	for _, tc := range []struct{ in, want int }{
		{0, defaultRelayMaxMessages},
		{-5, defaultRelayMaxMessages},
		{1, 1},
		{7, 7},
	} {
		r := &relayState{maxMessages: tc.in}
		if got := r.maxMessagesValue(); got != tc.want {
			t.Fatalf("maxMessagesValue(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestGate410BFormatRelayMessagesForEstimate(t *testing.T) {
	msgs := []RelayMessage{
		{Role: "user", Content: " hi "},
		{Role: "assistant", Content: "   "},
		{Role: "system", Content: "x"},
		{Role: "", Content: "y"},
	}
	want := "[1] USER:\nhi\n\n[3] SYSTEM:\nx\n\n[4] UNKNOWN:\ny\n\n"
	if got := formatRelayMessagesForEstimate(msgs); got != want {
		t.Fatalf("format = %q, want %q", got, want)
	}
	if got := formatRelayMessagesForEstimate(nil); got != "" {
		t.Fatalf("empty format = %q, want empty", got)
	}
	one := []RelayMessage{{Role: "Developer", Content: "a\nb"}}
	if got := formatRelayMessagesForEstimate(one); got != "[1] DEVELOPER:\na\nb\n\n" {
		t.Fatalf("format = %q", got)
	}
}

func gate410RelayMsgs(specs ...struct{ role, content string }) []RelayMessage {
	out := make([]RelayMessage, len(specs))
	for i, s := range specs {
		out[i] = RelayMessage{Role: s.role, Content: s.content}
	}
	return out
}

func TestGate410BSelectRelayMessages(t *testing.T) {
	if got := selectRelayMessages(nil, 5); got != nil {
		t.Fatalf("nil selection = %v, want nil", got)
	}
	// Non-positive cap resolves to the default 30.
	var many []RelayMessage
	for i := 0; i < 35; i++ {
		many = append(many, RelayMessage{Role: "user", Content: string(rune('a' + i%26))})
	}
	got := selectRelayMessages(many, 0)
	if len(got) != defaultRelayMaxMessages {
		t.Fatalf("default-cap selection len = %d, want %d", len(got), defaultRelayMaxMessages)
	}
	if got[0].Content != many[5].Content || got[len(got)-1].Content != many[34].Content {
		t.Fatalf("default-cap window = %q..%q, want %q..%q", got[0].Content, got[len(got)-1].Content, many[5].Content, many[34].Content)
	}
	// System and developer messages are pinned ahead of the recent window.
	msgs := gate410RelayMsgs(
		struct{ role, content string }{"user", "u1"},
		struct{ role, content string }{"system", "sys"},
		struct{ role, content string }{"user", "u2"},
		struct{ role, content string }{"developer", "dev"},
		struct{ role, content string }{"user", "u3"},
		struct{ role, content string }{"user", "u4"},
	)
	got = selectRelayMessages(msgs, 2)
	wantRoles := []string{"sys", "dev", "u3", "u4"}
	if len(got) != len(wantRoles) {
		t.Fatalf("pinned selection = %+v, want %v", got, wantRoles)
	}
	for i, w := range wantRoles {
		if got[i].Content != w {
			t.Fatalf("pinned selection[%d] = %q, want %q", i, got[i].Content, w)
		}
	}
	// Exactly at the cap: everything is kept.
	got = selectRelayMessages(msgs, 4)
	if len(got) != 6 {
		t.Fatalf("at-cap selection len = %d, want 6", len(got))
	}
	// One over the cap drops exactly the oldest non-system message.
	got = selectRelayMessages(msgs, 3)
	if len(got) != 5 || got[2].Content != "u2" {
		t.Fatalf("over-cap selection = %+v, want sys,dev,u2,u3,u4", got)
	}
}

func TestGate410BSelectRelayMessagesBudget(t *testing.T) {
	// Each 3900-char user message formats to ~978 tokens; with the
	// system line the budget (8000) admits exactly 8 of 10.
	big := strings.Repeat("a", 3900)
	msgs := []RelayMessage{{Role: "system", Content: "sys"}}
	for i := 0; i < 10; i++ {
		msgs = append(msgs, RelayMessage{Role: "user", Content: big})
	}
	got := selectRelayMessages(msgs, 30)
	if len(got) != 9 {
		t.Fatalf("budget selection len = %d, want 9 (system + 8)", len(got))
	}
	if got[0].Role != "system" {
		t.Fatalf("budget selection lost the system pin: %+v", got[0])
	}
	if est := relayEstimateTokens(formatRelayMessagesForEstimate(got)); est > maxRelayHistoryTokens {
		t.Fatalf("selection estimate = %d tokens, over budget %d", est, maxRelayHistoryTokens)
	}
	// One more user message would break the budget: the trim stopped
	// at the exact boundary, not early.
	withOneMore := append(append([]RelayMessage(nil), got[:1]...), RelayMessage{Role: "user", Content: big})
	withOneMore = append(withOneMore, got[1:]...)
	if est := relayEstimateTokens(formatRelayMessagesForEstimate(withOneMore)); est <= maxRelayHistoryTokens {
		t.Fatalf("selection trimmed too far: estimate with one more = %d, budget %d", est, maxRelayHistoryTokens)
	}

	// No system pin and every message over budget alone: the last
	// message survives as the fallback.
	huge := strings.Repeat("b", 40000)
	got = selectRelayMessages([]RelayMessage{
		{Role: "user", Content: huge},
		{Role: "assistant", Content: huge},
	}, 30)
	if len(got) != 1 || got[0].Role != "assistant" {
		t.Fatalf("over-budget fallback = %+v, want last message only", got)
	}
	// A huge system pin with one small user message: the fallback
	// returns the system pin alone.
	got = selectRelayMessages([]RelayMessage{
		{Role: "system", Content: huge},
		{Role: "user", Content: "small"},
	}, 30)
	if len(got) != 1 || got[0].Role != "system" {
		t.Fatalf("system fallback = %+v, want system only", got)
	}
}

func TestGate410BDegradedHandoff(t *testing.T) {
	r := &relayState{}
	h := r.degradedHandoff([]RelayMessage{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "yo"},
	})
	if h.Summary != "user: hi\nassistant: yo" || h.MessageCount != 2 || h.Summarised {
		t.Fatalf("degraded handoff = %+v", h)
	}
	h = r.degradedHandoff(nil)
	if h.Summary != "" || h.MessageCount != 0 || h.Summarised {
		t.Fatalf("empty degraded handoff = %+v", h)
	}
	// A transcript of exactly maxDegradedTranscriptChars is kept whole.
	exact := RelayMessage{Role: "u", Content: strings.Repeat("a", maxDegradedTranscriptChars-4)}
	h = r.degradedHandoff([]RelayMessage{exact})
	if strings.Contains(h.Summary, "truncated") {
		t.Fatalf("exact-fit transcript truncated: %q...", h.Summary[:50])
	}
	if len(h.Summary) != maxDegradedTranscriptChars-1 { // trailing newline trimmed
		t.Fatalf("exact-fit summary len = %d, want %d", len(h.Summary), maxDegradedTranscriptChars-1)
	}
	// One char over: the line is cut at the cap and the marker appended.
	line1 := RelayMessage{Role: "u", Content: strings.Repeat("a", 1996)} // line = 2000 chars
	line2 := RelayMessage{Role: "u", Content: strings.Repeat("b", 1997)} // line = 2001 chars
	h = r.degradedHandoff([]RelayMessage{line1, line2, {Role: "u", Content: "never"}})
	want := "u: " + strings.Repeat("a", 1996) + "\n" + "u: " + strings.Repeat("b", 1997) + "\n[transcript truncated]"
	if h.Summary != want {
		t.Fatalf("truncated summary mismatch:\n got tail %q\nwant tail %q", h.Summary[len(h.Summary)-60:], want[len(want)-60:])
	}
	if h.MessageCount != 3 {
		t.Fatalf("MessageCount = %d, want 3", h.MessageCount)
	}
	// Exactly filling the cap with two lines, then a third: marker only.
	fit1 := RelayMessage{Role: "u", Content: strings.Repeat("a", 1996)}
	fit2 := RelayMessage{Role: "u", Content: strings.Repeat("b", 1996)}
	h = r.degradedHandoff([]RelayMessage{fit1, fit2, {Role: "u", Content: "x"}})
	want = "u: " + strings.Repeat("a", 1996) + "\n" + "u: " + strings.Repeat("b", 1996) + "\n" + "\n[transcript truncated]"
	if h.Summary != want {
		t.Fatalf("cap-fill summary mismatch:\n got tail %q\nwant tail %q", h.Summary[len(h.Summary)-60:], want[len(want)-60:])
	}
}

func TestGate410BRelayRecordAttempt(t *testing.T) {
	newState := func() *relayState {
		return &relayState{providers: []string{"codex"}}
	}
	ok := func(pct float64) relayOutcome {
		return relayOutcome{Provider: "codex", Model: "m", Success: true, PercentUsed: pct, QuotaKnown: true}
	}
	// At the handoff threshold exactly: triggers. Just below: does not.
	r := newState()
	if !r.recordAttempt(ok(0.85)) {
		t.Fatal("percent == handoff threshold did not trigger")
	}
	if !r.handoffWanted || r.attempts != 1 || r.fromProvider != "codex" || r.fromModel != "m" {
		t.Fatalf("state after trigger = %+v", r)
	}
	r = newState()
	if r.recordAttempt(ok(0.8499)) {
		t.Fatal("percent below handoff threshold triggered")
	}
	// At the exhaustion threshold exactly: does not trigger.
	r = newState()
	if r.recordAttempt(ok(0.95)) {
		t.Fatal("percent == exhaustion threshold triggered")
	}
	r = newState()
	if !r.recordAttempt(ok(0.9499)) {
		t.Fatal("percent below exhaustion threshold did not trigger")
	}
	// Unknown quota never triggers.
	r = newState()
	unknown := ok(0.9)
	unknown.QuotaKnown = false
	if r.recordAttempt(unknown) {
		t.Fatal("unknown quota triggered")
	}
	// Provider matching is case-insensitive; other providers never trigger.
	r = newState()
	upper := ok(0.9)
	upper.Provider = "CODEX"
	if !r.recordAttempt(upper) {
		t.Fatal("case-insensitive provider did not trigger")
	}
	r = newState()
	other := ok(0.9)
	other.Provider = "other"
	if r.recordAttempt(other) {
		t.Fatal("non-allowlisted provider triggered")
	}
	if r.attempts != 1 || r.fromProvider != "other" {
		t.Fatalf("attempt not recorded for other provider: %+v", r)
	}
	// Failure triggers only with relayOnError.
	r = newState()
	fail := relayOutcome{Provider: "codex", Model: "m", Success: false}
	if r.recordAttempt(fail) {
		t.Fatal("failure triggered without relayOnError")
	}
	r.relayOnError = true
	if !r.recordAttempt(fail) {
		t.Fatal("failure did not trigger with relayOnError")
	}
	// An active handoff blocks regeneration.
	r = newState()
	r.handoff = &RelayHandoff{}
	if r.recordAttempt(ok(0.9)) {
		t.Fatal("active handoff regenerated")
	}
	// The want expiry is set once, on the first trigger.
	r = newState()
	r.handoffWanted = true
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r.wantExpiresAt = stamp
	if !r.recordAttempt(ok(0.9)) {
		t.Fatal("re-trigger failed")
	}
	if !r.wantExpiresAt.Equal(stamp) {
		t.Fatalf("want expiry refreshed: %v -> %v", stamp, r.wantExpiresAt)
	}
	// Messages are stored through selection (default cap 30).
	r = newState()
	var msgs []RelayMessage
	for i := 0; i < 40; i++ {
		msgs = append(msgs, RelayMessage{Role: "user", Content: "m"})
	}
	withMsgs := ok(0.1)
	withMsgs.Messages = msgs
	r.recordAttempt(withMsgs)
	if len(r.messages) != defaultRelayMaxMessages {
		t.Fatalf("stored messages = %d, want %d", len(r.messages), defaultRelayMaxMessages)
	}
	// An outcome without messages leaves the stored window alone.
	r.recordAttempt(ok(0.1))
	if len(r.messages) != defaultRelayMaxMessages {
		t.Fatalf("stored messages cleared: %d", len(r.messages))
	}
	if r.attempts != 2 {
		t.Fatalf("attempts = %d, want 2", r.attempts)
	}
}

func TestGate410BHasSiblingKeyAttempt(t *testing.T) {
	att := Attempt{ProviderID: "p", Model: "m", KeyID: "k1"}
	active := []Attempt{
		{ProviderID: "p", Model: "m", KeyID: "k1"},
		{ProviderID: "p", Model: "m", KeyID: "k2"},
		{ProviderID: "q", Model: "m", KeyID: "k3"},
	}
	if !hasSiblingKeyAttempt(active, 0, att) {
		t.Fatal("sibling at index 1 not found from 0")
	}
	if !hasSiblingKeyAttempt(active, 1, att) {
		t.Fatal("sibling at index == from not found")
	}
	if hasSiblingKeyAttempt(active, 2, att) {
		t.Fatal("sibling before from counted")
	}
	if hasSiblingKeyAttempt(active, 3, att) {
		t.Fatal("from beyond end found a sibling")
	}
	// Same key only: no sibling.
	same := []Attempt{{ProviderID: "p", KeyID: "k1"}, {ProviderID: "p", KeyID: "k1"}}
	if hasSiblingKeyAttempt(same, 0, att) {
		t.Fatal("same key counted as sibling")
	}
	// Empty sibling key does not count.
	emptyKey := []Attempt{{ProviderID: "p", KeyID: ""}}
	if hasSiblingKeyAttempt(emptyKey, 0, att) {
		t.Fatal("empty key counted as sibling")
	}
	// An attempt without a key has no siblings by definition.
	noKey := Attempt{ProviderID: "p", Model: "m"}
	if hasSiblingKeyAttempt(active, 0, noKey) {
		t.Fatal("keyless attempt found a sibling")
	}
	// Different provider with a different key is not a sibling.
	diffProv := []Attempt{{ProviderID: "q", KeyID: "k9"}}
	if hasSiblingKeyAttempt(diffProv, 0, att) {
		t.Fatal("different provider counted as sibling")
	}
}

func TestGate410BCapabilityFailoverIndex(t *testing.T) {
	cfg := testConfig()
	cfg.ToolCapability = func(providerID, model string) (bool, bool) {
		switch model {
		case "capable":
			return true, true
		case "incapable":
			return false, true
		case "maybe":
			return true, false
		}
		return false, false
	}
	eng := gate410Engine(t, cfg)
	active := []Attempt{
		{ProviderID: "p", Model: "incapable"},
		{ProviderID: "p", Model: "maybe"},
		{ProviderID: "p", Model: "capable"},
		{ProviderID: "p", Model: "capable"},
	}
	if got := eng.capabilityFailoverIndex(active, 0); got != 2 {
		t.Fatalf("index from 0 = %d, want 2 (first confirmed-capable)", got)
	}
	if got := eng.capabilityFailoverIndex(active, 2); got != 2 {
		t.Fatalf("index from 2 = %d, want 2", got)
	}
	if got := eng.capabilityFailoverIndex(active, 3); got != 3 {
		t.Fatalf("index from 3 = %d, want 3", got)
	}
	if got := eng.capabilityFailoverIndex(active, 4); got != -1 {
		t.Fatalf("index from 4 = %d, want -1", got)
	}
	none := []Attempt{{ProviderID: "p", Model: "incapable"}, {ProviderID: "p", Model: "maybe"}}
	if got := eng.capabilityFailoverIndex(none, 0); got != -1 {
		t.Fatalf("no capable target = %d, want -1", got)
	}
	// No hook: nothing is confirmed capable.
	eng2 := gate410Engine(t, testConfig())
	if got := eng2.capabilityFailoverIndex(active, 0); got != -1 {
		t.Fatalf("nil hook = %d, want -1", got)
	}
}

func TestGate410BPreScreenAttempts(t *testing.T) {
	eng := gate410Engine(t, testConfig()) // BreakerThreshold 5, BreakerOpenFor 1m
	atts := []Attempt{
		{ProviderID: "p", Model: "m", KeyID: "k1"},
		{ProviderID: "q", Model: "m", KeyID: "k1"},
	}
	if got := eng.preScreenAttempts(nil, CooldownHard, nil); len(got) != 0 {
		t.Fatalf("empty prescreen = %v", got)
	}
	if got := eng.preScreenAttempts(atts, CooldownHard, nil); len(got) != 2 {
		t.Fatalf("healthy prescreen kept %d, want 2", len(got))
	}
	// Breaker at threshold, opened just now: p is filtered, q stays.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 5, openedAt: time.Now()}
	trace := &routetrace.RouteTrace{}
	got := eng.preScreenAttempts(atts, CooldownHard, trace)
	if len(got) != 1 || got[0].ProviderID != "q" {
		t.Fatalf("open-breaker prescreen = %+v, want only q", got)
	}
	if outcome(trace, 0) != "skipped_breaker" {
		t.Fatalf("trace outcome = %q, want skipped_breaker", outcome(trace, 0))
	}
	// One failure below threshold: kept.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 4, openedAt: time.Now()}
	if got := eng.preScreenAttempts(atts, CooldownHard, nil); len(got) != 2 {
		t.Fatalf("below-threshold prescreen kept %d, want 2", len(got))
	}
	// At threshold but never opened (zero openedAt): kept.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 9}
	if got := eng.preScreenAttempts(atts, CooldownHard, nil); len(got) != 2 {
		t.Fatalf("never-opened prescreen kept %d, want 2", len(got))
	}
	// Open window elapsed: kept again.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 5, openedAt: time.Now().Add(-2 * time.Minute)}
	if got := eng.preScreenAttempts(atts, CooldownHard, nil); len(got) != 2 {
		t.Fatalf("elapsed-window prescreen kept %d, want 2", len(got))
	}
	// Hard cooldown filters; soft mode does not; an expired cooldown does not.
	delete(eng.breakers, "p")
	eng.cooldowns[ClientKey("p", "k1")] = time.Now().Add(time.Minute)
	trace = &routetrace.RouteTrace{}
	got = eng.preScreenAttempts(atts, CooldownHard, trace)
	if len(got) != 1 || got[0].ProviderID != "q" {
		t.Fatalf("cooldown prescreen = %+v, want only q", got)
	}
	if outcome(trace, 0) != "skipped_cooldown" {
		t.Fatalf("trace outcome = %q, want skipped_cooldown", outcome(trace, 0))
	}
	if got := eng.preScreenAttempts(atts, CooldownSoftDemote, nil); len(got) != 2 {
		t.Fatalf("soft-mode prescreen kept %d, want 2", len(got))
	}
	eng.cooldowns[ClientKey("p", "k1")] = time.Now().Add(-time.Minute)
	if got := eng.preScreenAttempts(atts, CooldownHard, nil); len(got) != 2 {
		t.Fatalf("expired-cooldown prescreen kept %d, want 2", len(got))
	}
	// A cooldown on a different key does not filter this attempt.
	eng.cooldowns[ClientKey("p", "other")] = time.Now().Add(time.Minute)
	if got := eng.preScreenAttempts(atts, CooldownHard, nil); len(got) != 2 {
		t.Fatalf("other-key cooldown prescreen kept %d, want 2", len(got))
	}
}

func TestGate410BBreakerStates(t *testing.T) {
	eng := gate410Engine(t, testConfig()) // clients p,q; threshold 5; openFor 1m
	states := eng.BreakerStates()
	if len(states) != 2 {
		t.Fatalf("BreakerStates len = %d, want 2", len(states))
	}
	byID := map[string]BreakerStatus{}
	for _, bs := range states {
		byID[bs.ProviderID] = bs
	}
	p := byID["p"]
	if p.Open || p.State != BreakerClosed || p.Threshold != 5 || p.ConsecutiveFailures != 0 || p.WindowOpen {
		t.Fatalf("fresh breaker state = %+v", p)
	}
	if p.Profile != AuthProfileAPIKey {
		t.Fatalf("profile = %q, want %q", p.Profile, AuthProfileAPIKey)
	}

	// Open breaker: opened 10s ago with a 60s window -> 50s remaining.
	// (12 failures clears the api-key profile's degrade threshold 7
	// and open threshold 12, so the reported state is OPEN.)
	opened := time.Now().Add(-10 * time.Second)
	eng.breakers["p"] = &breakerState{consecutiveFailures: 12, openedAt: opened, openFor: 60 * time.Second, trips: 2, lastReason: "server_error"}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.Open || p.State != BreakerOpen {
		t.Fatalf("open breaker = %+v", p)
	}
	if p.RemainingSeconds != 50 {
		t.Fatalf("RemainingSeconds = %d, want 50", p.RemainingSeconds)
	}
	if p.ConsecutiveFailures != 12 || p.Trips != 2 || p.LastReason != "server_error" || p.OpenFor != 60*time.Second {
		t.Fatalf("open breaker fields = %+v", p)
	}
	if !p.OpenedAt.Equal(opened) {
		t.Fatalf("OpenedAt = %v, want %v", p.OpenedAt, opened)
	}

	// Window just elapsed: remaining rounds to 0 -> not open, HALF_OPEN.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 12, openedAt: time.Now().Add(-60400 * time.Millisecond), openFor: 60 * time.Second}
	p = byIDOf(eng.BreakerStates(), "p")
	if p.Open || p.RemainingSeconds != 0 || p.State != BreakerHalfOpen {
		t.Fatalf("elapsed breaker = %+v, want closed-remaining HALF_OPEN", p)
	}
	// Half a second left: ceil -> 1s remaining, open.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 12, openedAt: time.Now().Add(-59500 * time.Millisecond), openFor: 60 * time.Second}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.Open || p.RemainingSeconds != 1 {
		t.Fatalf("near-elapsed breaker = %+v, want open with 1s", p)
	}
	// Below threshold with an openedAt stamp: OpenedAt is not reported.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 4, openedAt: time.Now(), openFor: 60 * time.Second}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.OpenedAt.IsZero() || p.Open {
		t.Fatalf("below-threshold breaker = %+v, want no OpenedAt", p)
	}
	// At threshold but never opened: no OpenedAt, not open.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 5}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.OpenedAt.IsZero() || p.Open {
		t.Fatalf("never-opened breaker = %+v", p)
	}
	// Exactly at the operator threshold (5) with a live open window:
	// OpenedAt is reported and the breaker reads open.
	opened5 := time.Now().Add(-10 * time.Second)
	eng.breakers["p"] = &breakerState{consecutiveFailures: 5, openedAt: opened5, openFor: 60 * time.Second}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.Open || !p.OpenedAt.Equal(opened5) || p.RemainingSeconds != 50 {
		t.Fatalf("at-threshold open breaker = %+v, want open with OpenedAt and 50s", p)
	}
	// Past the degrade threshold but never opened: DEGRADED, not open.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 8}
	p = byIDOf(eng.BreakerStates(), "p")
	if p.Open || p.State != BreakerDegraded || !p.OpenedAt.IsZero() {
		t.Fatalf("degraded breaker = %+v, want DEGRADED closed", p)
	}

	// Window breaker open with no consecutive state: OPEN by window.
	delete(eng.breakers, "p")
	now := time.Now()
	eng.windowBreakers["p"] = &windowBreakerState{
		events:    []time.Time{now, now, now},
		openUntil: now.Add(time.Minute),
		trips:     1,
	}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.WindowOpen || !p.Open || p.State != BreakerOpen {
		t.Fatalf("window-open breaker = %+v", p)
	}
	if p.WindowFailures != 3 {
		t.Fatalf("WindowFailures = %d, want 3", p.WindowFailures)
	}
	// Window open overrides a below-threshold consecutive state.
	eng.breakers["p"] = &breakerState{consecutiveFailures: 1}
	p = byIDOf(eng.BreakerStates(), "p")
	if !p.Open || p.State != BreakerOpen || p.ConsecutiveFailures != 1 {
		t.Fatalf("window override = %+v", p)
	}
	// Expired window: not open.
	eng.windowBreakers["p"] = &windowBreakerState{openUntil: now.Add(-time.Minute)}
	delete(eng.breakers, "p")
	p = byIDOf(eng.BreakerStates(), "p")
	if p.WindowOpen || p.Open || p.State != BreakerClosed {
		t.Fatalf("expired window = %+v", p)
	}
}

func byIDOf(states []BreakerStatus, id string) BreakerStatus {
	for _, bs := range states {
		if bs.ProviderID == id {
			return bs
		}
	}
	return BreakerStatus{ProviderID: "<missing>"}
}

func TestGate410BNoteFailureGuards(t *testing.T) {
	eng := gate410Engine(t, testConfig())
	att := Attempt{ProviderID: "p", Model: "m", KeyID: "k1"}
	c429 := 3

	// A shed call (ErrLimited) is not a failure: no stats, no breaker.
	trace := &routetrace.RouteTrace{}
	rl, wait, ab := eng.noteFailure(trace, attemptResult{att: att, err: adaptive.ErrLimited, called: false}, &c429, CooldownHard, "", "")
	if rl || wait != 0 || ab {
		t.Fatalf("shed = (%v,%v,%v), want all zero", rl, wait, ab)
	}
	if outcome(trace, 0) != "skipped_concurrency_limit" {
		t.Fatalf("shed outcome = %q", outcome(trace, 0))
	}
	if _, ok := eng.ProviderStats("p"); ok {
		t.Fatal("shed call recorded stats")
	}
	if c429 != 3 {
		t.Fatalf("shed touched consecutive429: %d", c429)
	}

	// Caller cancellation: no stats even though the call was made.
	trace = &routetrace.RouteTrace{}
	rl, wait, ab = eng.noteFailure(trace, attemptResult{att: att, err: context.Canceled, called: true, latencyMs: 5}, &c429, CooldownHard, "", "")
	if rl || wait != 0 || ab {
		t.Fatalf("canceled = (%v,%v,%v)", rl, wait, ab)
	}
	if _, ok := eng.ProviderStats("p"); ok {
		t.Fatal("canceled call recorded stats")
	}
	// Deadline exceeded: same.
	eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: context.DeadlineExceeded, called: true}, &c429, CooldownHard, "", "")
	if _, ok := eng.ProviderStats("p"); ok {
		t.Fatal("deadline call recorded stats")
	}

	// A failure that never reached the provider: breaker counts it,
	// stats do not, and the 429 ladder resets.
	trace = &routetrace.RouteTrace{}
	rl, wait, ab = eng.noteFailure(trace, attemptResult{att: att, err: errors.New("boom"), called: false, latencyMs: 7}, &c429, CooldownHard, "", "")
	if rl || wait != 0 || ab {
		t.Fatalf("uncalled failure = (%v,%v,%v)", rl, wait, ab)
	}
	if _, ok := eng.ProviderStats("p"); ok {
		t.Fatal("uncalled failure recorded stats")
	}
	if st := eng.breakers["p"]; st == nil || st.consecutiveFailures != 1 {
		t.Fatalf("breaker after uncalled failure = %+v, want 1 failure", st)
	}
	if c429 != 0 {
		t.Fatalf("consecutive429 = %d, want reset to 0", c429)
	}
	if outcome(trace, 0) != "error" {
		t.Fatalf("uncalled outcome = %q, want error", outcome(trace, 0))
	}

	// A called failure records stats and counts toward the breaker.
	eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: errors.New("boom"), called: true, latencyMs: 7}, &c429, CooldownHard, "", "")
	ps, ok := eng.ProviderStats("p")
	if !ok || ps.Attempts != 1 || ps.Successes != 0 || ps.Failures != 1 {
		t.Fatalf("stats after called failure = (%+v,%v)", ps, ok)
	}
	if st := eng.breakers["p"]; st.consecutiveFailures != 2 {
		t.Fatalf("breaker failures = %d, want 2", st.consecutiveFailures)
	}

	// Unknown provider: stats recorded, breaker untouched, early return.
	ghost := Attempt{ProviderID: "ghost", Model: "m"}
	eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: ghost, err: errors.New("boom"), called: true}, &c429, CooldownHard, "", "")
	if _, ok := eng.ProviderStats("ghost"); !ok {
		t.Fatal("ghost failure recorded no stats")
	}
	if _, exists := eng.breakers["ghost"]; exists {
		t.Fatal("ghost failure created breaker state")
	}
}

func TestGate410BNoteFailureRateLimit(t *testing.T) {
	eng := gate410Engine(t, testConfig()) // RetryAfterCap 30s
	att := Attempt{ProviderID: "p", Model: "m", KeyID: "k1"}
	c429 := 0

	// Plain 429 with a 5s hint: floored to 10s, ladder climbs, key cools.
	rle := &provider.RateLimitError{RetryAfter: 5 * time.Second, RetryAfterPresent: true, Body: "slow down"}
	trace := &routetrace.RouteTrace{}
	rl, wait, ab := eng.noteFailure(trace, attemptResult{att: att, err: rle, called: true, latencyMs: 3}, &c429, CooldownHard, "", "")
	if !rl || wait != 10*time.Second || ab {
		t.Fatalf("429 hint 5s = (%v,%v,%v), want (true,10s,false)", rl, wait, ab)
	}
	if c429 != 1 {
		t.Fatalf("consecutive429 = %d, want 1", c429)
	}
	if outcome(trace, 0) != "rate_limited" {
		t.Fatalf("429 outcome = %q", outcome(trace, 0))
	}
	until, cooling := eng.cooldowns[ClientKey("p", "k1")]
	if !cooling {
		t.Fatal("429 set no cooldown")
	}
	if d := time.Until(until); d <= 9*time.Second || d > 10*time.Second {
		t.Fatalf("cooldown remaining = %v, want ~10s", d)
	}
	// A 429 never counts toward the breaker.
	if st := eng.breakers["p"]; st != nil && st.consecutiveFailures != 0 {
		t.Fatalf("429 counted toward breaker: %+v", st)
	}

	// Hint at/above 60s: abandoned for this request, wait 0, still cools capped.
	rle = &provider.RateLimitError{RetryAfter: 90 * time.Second, RetryAfterPresent: true, Body: "slow down"}
	rl, wait, ab = eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: rle, called: true}, &c429, CooldownHard, "", "")
	if !rl || wait != 0 || !ab {
		t.Fatalf("429 hint 90s = (%v,%v,%v), want (true,0,true)", rl, wait, ab)
	}
	if c429 != 2 {
		t.Fatalf("consecutive429 = %d, want 2", c429)
	}
	until = eng.cooldowns[ClientKey("p", "k1")]
	if d := time.Until(until); d <= 29*time.Second || d > 30*time.Second {
		t.Fatalf("abandoned cooldown remaining = %v, want ~30s (capped)", d)
	}

	// Quota-exhausted 429: abandoned, no ladder climb, honoured-hint cooldown.
	rle = &provider.RateLimitError{RetryAfter: 5 * time.Second, RetryAfterPresent: true, Body: "insufficient_quota"}
	rl, wait, ab = eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: rle, called: true}, &c429, CooldownHard, "", "")
	if !rl || wait != 0 || !ab {
		t.Fatalf("quota 429 = (%v,%v,%v), want (true,0,true)", rl, wait, ab)
	}
	if c429 != 2 {
		t.Fatalf("quota 429 climbed ladder: %d", c429)
	}
	until = eng.cooldowns[ClientKey("p", "k1")]
	if d := time.Until(until); d <= 9*time.Second || d > 10*time.Second {
		t.Fatalf("quota cooldown remaining = %v, want ~10s", d)
	}
	// Quota 429 without a hint cools for the 60s quota cooldown.
	rle = &provider.RateLimitError{Body: "out of credits"}
	rl, wait, ab = eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: rle, called: true}, &c429, CooldownHard, "", "")
	if !rl || wait != 0 || !ab {
		t.Fatalf("hintless quota 429 = (%v,%v,%v)", rl, wait, ab)
	}
	until = eng.cooldowns[ClientKey("p", "k1")]
	if d := time.Until(until); d <= 59*time.Second || d > 60*time.Second {
		t.Fatalf("hintless quota cooldown = %v, want ~60s", d)
	}

	// Concurrency-limit 429: 1s wait, no ladder climb, 1s cooldown.
	rle = &provider.RateLimitError{Body: "concurrency limit reached"}
	rl, wait, ab = eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: rle, called: true}, &c429, CooldownHard, "", "")
	if !rl || wait != ConcurrencyLimitCooldown || ab {
		t.Fatalf("concurrency 429 = (%v,%v,%v), want (true,1s,false)", rl, wait, ab)
	}
	if c429 != 2 {
		t.Fatalf("concurrency 429 climbed ladder: %d", c429)
	}
	until = eng.cooldowns[ClientKey("p", "k1")]
	if d := time.Until(until); d <= 0 || d > time.Second {
		t.Fatalf("concurrency cooldown = %v, want ~1s", d)
	}
}

func TestGate410BNoteFailureLedger(t *testing.T) {
	ledger := &fakeLedger{}
	eng := NewEngine(map[string]provider.Client{"p": okClient("x")}, ledger, testConfig())
	t.Cleanup(eng.Stop)
	att := Attempt{ProviderID: "p", Model: "m", KeyID: "k1"}
	c429 := 0
	// Uncalled failure: nothing billed, nothing recorded.
	eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: errors.New("boom"), called: false}, &c429, CooldownHard, "key", "")
	if ledger.count() != 0 {
		t.Fatalf("uncalled failure recorded %d ledger rows", ledger.count())
	}
	// Called failure: one ledger row with the failure marked.
	eng.noteFailure(&routetrace.RouteTrace{}, attemptResult{att: att, err: errors.New("boom"), called: true, latencyMs: 11}, &c429, CooldownHard, "key", "")
	if ledger.count() != 1 {
		t.Fatalf("called failure recorded %d ledger rows, want 1", ledger.count())
	}
	call := ledger.calls[0]
	if call.provider != "p" || call.model != "m" || call.ok || call.latencyMs != 11 {
		t.Fatalf("ledger call = %+v", call)
	}
}

package strategy

// Boundary-exact tests for the ordering, quota, and wiring
// primitives. Each assertion pins an edge the production code
// documents (a boundary value, a tie rule, a sentinel), so a
// one-character change to a comparison or an arithmetic operator
// in these functions fails a test here.

import (
	"math/rand"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/scoring"
)

// stubSource is a rand.Source returning queued Int63 values, so a
// test can place a draw exactly on a boundary (Float64()==0.5,
// Intn landing on a chosen index) instead of hoping a seed does.
type stubSource struct {
	vals []int64
	i    int
}

func (s *stubSource) Int63() int64 {
	v := s.vals[s.i%len(s.vals)]
	s.i++
	return v
}

func (s *stubSource) Seed(int64) {}

func stubRand(vals ...int64) (*rand.Rand, *stubSource) {
	src := &stubSource{vals: vals}
	return rand.New(src), src
}

func TestRngIdentityAndNil(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	if got := rng(r); got != r {
		t.Fatal("rng(r) must return r itself")
	}
	if got := rng(nil); got == nil {
		t.Fatal("rng(nil) must return a fresh non-nil source")
	}
}

func TestShuffleTargetsExactDraws(t *testing.T) {
	targets := []OrderingTarget{{Provider: "p", Model: "a"}, {Provider: "p", Model: "b"}}
	// n=2: one draw, Intn(2). Int63=0 -> j=0 -> swap(1,0).
	r, src := stubRand(0)
	out := ShuffleTargets(targets, r)
	if out[0].Model != "b" || out[1].Model != "a" {
		t.Fatalf("shuffle with j=0 = [%s %s], want [b a]", out[0].Model, out[1].Model)
	}
	if src.i != 1 {
		t.Fatalf("shuffle of 2 consumed %d draws, want exactly 1", src.i)
	}
	// Intn(2)=1 (both Int31n and Int63n read 1) -> swap(1,1).
	r2, src2 := stubRand(1<<32 | 1)
	out2 := ShuffleTargets(targets, r2)
	if out2[0].Model != "a" || out2[1].Model != "b" {
		t.Fatalf("shuffle with j=1 = [%s %s], want [a b]", out2[0].Model, out2[1].Model)
	}
	if src2.i != 1 {
		t.Fatalf("shuffle of 2 consumed %d draws, want exactly 1", src2.i)
	}
	if targets[0].Model != "a" {
		t.Fatal("ShuffleTargets mutated its input")
	}
}

func TestOrderFillFirstZeroQuotaDemoted(t *testing.T) {
	targets := []OrderingTarget{
		{Provider: "p", Model: "zero", QuotaRemaining: 0},
		{Provider: "p", Model: "live", QuotaRemaining: 5},
		{Provider: "p", Model: "neg", QuotaRemaining: -1},
		{Provider: "p", Model: "live2", QuotaRemaining: 3},
	}
	out := OrderFillFirst(targets)
	want := []string{"live", "live2", "zero", "neg"}
	for i, w := range want {
		if out[i].Model != w {
			t.Fatalf("OrderFillFirst[%d] = %s, want %s (full: %v)", i, out[i].Model, w, out)
		}
	}
}

func TestOrderP2CSingleTargetAndCollisionBump(t *testing.T) {
	one := []OrderingTarget{{Provider: "p", Model: "only", Score: 1}}
	out := OrderP2C(one, rand.New(rand.NewSource(3)))
	if len(out) != 1 || out[0].Model != "only" {
		t.Fatalf("OrderP2C single = %v, want [only]", out)
	}
	// n=3: Intn(3)=1, Intn(2)=1 (stub values read the same via
	// Int31n and Int63n). second collides with first and must
	// bump to 2; target 2 has the higher score and must win.
	targets := []OrderingTarget{
		{Provider: "p", Model: "m0", Score: 0},
		{Provider: "p", Model: "m1", Score: 0},
		{Provider: "p", Model: "m2", Score: 10},
	}
	r, _ := stubRand(1<<32, 1<<32|1)
	out = OrderP2C(targets, r)
	if out[0].Model != "m2" {
		t.Fatalf("OrderP2C collision bump winner = %s, want m2", out[0].Model)
	}
	// Tie on score and latency keeps the first-drawn target:
	// Intn(3)=0, Intn(2)=1.
	r2, _ := stubRand(3<<32, 1<<32|1)
	tied := []OrderingTarget{
		{Provider: "p", Model: "m0", Score: 5},
		{Provider: "p", Model: "m1", Score: 5},
		{Provider: "p", Model: "m2", Score: 5},
	}
	out = OrderP2C(tied, r2)
	if out[0].Model != "m0" {
		t.Fatalf("OrderP2C tie winner = %s, want first-drawn m0", out[0].Model)
	}
}

func TestWeightedDrawBoundaries(t *testing.T) {
	// Draw exactly on the cumulative boundary: weights [1,1],
	// Float64()=0.5 -> draw=1.0 -> after the first subtraction
	// draw==0, and draw<=0 returns the first target.
	targets := []OrderingTarget{
		{Provider: "p", Model: "first", Weight: 1},
		{Provider: "p", Model: "second", Weight: 1},
	}
	r, _ := stubRand(1 << 62) // Float64() == 0.5
	got, ok := WeightedDraw(targets, r)
	if !ok || got.Model != "first" {
		t.Fatalf("WeightedDraw boundary = %v,%v, want first,true", got.Model, ok)
	}
	// All-zero weights fall back to a uniform pick: Intn(3) with
	// Int63=5 -> 2.
	zero := []OrderingTarget{
		{Provider: "p", Model: "z0"},
		{Provider: "p", Model: "z1"},
		{Provider: "p", Model: "z2"},
	}
	r2, _ := stubRand(2<<32 | 3) // Intn(3) -> 2 via Int31n or Int63n
	got, ok = WeightedDraw(zero, r2)
	if !ok || got.Model != "z2" {
		t.Fatalf("WeightedDraw all-zero = %v,%v, want z2,true", got.Model, ok)
	}
	if _, ok := WeightedDraw(nil, r2); ok {
		t.Fatal("WeightedDraw(nil) must report false")
	}
}

func TestOrderWeightedFallbackTieOrder(t *testing.T) {
	targets := []OrderingTarget{
		{Provider: "p", Model: "sel", Weight: 1},
		{Provider: "p", Model: "r1", Weight: 2},
		{Provider: "p", Model: "r2", Weight: 2},
		{Provider: "p", Model: "r3", Weight: 3},
	}
	out := OrderWeightedFallback(targets, targets[0], false)
	want := []string{"sel", "r3", "r1", "r2"}
	for i, w := range want {
		if out[i].Model != w {
			t.Fatalf("OrderWeightedFallback[%d] = %s, want %s", i, out[i].Model, w)
		}
	}
}

func TestStrictRandomDeckCycleProperties(t *testing.T) {
	targets := []OrderingTarget{
		{Provider: "p", Model: "a"},
		{Provider: "p", Model: "b"},
		{Provider: "p", Model: "c"},
	}
	for seed := int64(0); seed < 200; seed++ {
		d := &StrictRandomDeck{}
		r := rand.New(rand.NewSource(seed))
		leaders := make([]string, 0, 6)
		for i := 0; i < 6; i++ {
			out := d.Order(targets, r)
			if len(out) != 3 {
				t.Fatalf("seed %d call %d: len %d, want 3", seed, i, len(out))
			}
			leaders = append(leaders, out[0].Model)
		}
		seen := map[string]bool{}
		for _, l := range leaders[:3] {
			if seen[l] {
				t.Fatalf("seed %d: leader %s repeated within first cycle %v", seed, l, leaders)
			}
			seen[l] = true
		}
		if leaders[3] == leaders[2] {
			t.Fatalf("seed %d: first leader of second cycle repeats last of first: %v", seed, leaders)
		}
	}
	// A changed target set rebuilds the deck: leaders after the
	// change come only from the new set and cover it.
	d := &StrictRandomDeck{}
	r := rand.New(rand.NewSource(11))
	d.Order(targets, r)
	other := []OrderingTarget{{Provider: "p", Model: "x"}, {Provider: "p", Model: "y"}}
	l1 := d.Order(other, r)[0].Model
	l2 := d.Order(other, r)[0].Model
	if l1 == l2 || (l1 != "x" && l1 != "y") || (l2 != "x" && l2 != "y") {
		t.Fatalf("deck after set change dealt %s,%s, want x and y once each", l1, l2)
	}
}

func TestOrderQuotaWeightedExactDraw(t *testing.T) {
	in := []QuotaSnapshot{
		{Provider: "p", Model: "s1", Score: 1},
		{Provider: "p", Model: "s2", Score: 2},
		{Provider: "p", Model: "s3", Score: 3},
	}
	// Float64()=0.5 -> r=3.0 over weights [1,2,3]: cumulative
	// 1,3,6 -> first strictly greater than 3 is index 2 (s3).
	// Rest follows by descending score: s2, s1.
	r, _ := stubRand(1 << 62)
	out := OrderQuotaWeighted(in, r)
	want := []string{"s3", "s2", "s1"}
	for i, w := range want {
		if out[i].Model != w {
			t.Fatalf("OrderQuotaWeighted[%d] = %s, want %s", i, out[i].Model, w)
		}
	}
	// Draw landing on index 0 keeps index 0 as winner (pick 0 is
	// a real pick, not "no pick"). Float64()=0 -> r=0 -> index 0.
	// The second queued value would make a uniform redraw land
	// on index 2, so a redraw is observable.
	r2, _ := stubRand(0, 2<<32|3)
	out = OrderQuotaWeighted(in, r2)
	if out[0].Model != "s1" {
		t.Fatalf("OrderQuotaWeighted index-0 winner = %s, want s1", out[0].Model)
	}
	// Every weight zero: uniform pick from rnd (Intn(3)=2).
	zero := []QuotaSnapshot{
		{Provider: "p", Model: "z0"},
		{Provider: "p", Model: "z1"},
		{Provider: "p", Model: "z2"},
	}
	r3, _ := stubRand(2<<32 | 3) // Intn(3) -> 2
	out = OrderQuotaWeighted(zero, r3)
	if out[0].Model != "z2" {
		t.Fatalf("OrderQuotaWeighted all-zero winner = %s, want z2", out[0].Model)
	}
}

func TestOrderResetAwareTieKeepsInputOrder(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	mk := func(model string) QuotaSnapshot {
		return QuotaSnapshot{Provider: "p", Model: model, Score: 0.8, Util5h: 0.2, Util7d: 0.3, QuotaRemaining: 0.7, ResetAt: now.Add(time.Hour)}
	}
	in := []QuotaSnapshot{mk("first"), mk("second")}
	out := OrderResetAware(in, now)
	if out[0].Model != "first" || out[1].Model != "second" {
		t.Fatalf("OrderResetAware tie = [%s %s], want input order", out[0].Model, out[1].Model)
	}
}

func TestExpiryFirstFloorAndTie(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// Exactly at the exhausted floor the score is 0.
	atFloor := QuotaSnapshot{Provider: "p", Model: "floor", QuotaRemaining: QuotaExhaustedFloor, ExpiresAt: now.Add(2 * time.Hour)}
	if got := ExpiryFirstScore(atFloor, now); got != 0 {
		t.Fatalf("ExpiryFirstScore at floor = %v, want 0", got)
	}
	// Above the floor: usable / hours = 0.5 / 2 = 0.25.
	above := QuotaSnapshot{Provider: "p", Model: "above", QuotaRemaining: 0.5, ExpiresAt: now.Add(2 * time.Hour)}
	if got := ExpiryFirstScore(above, now); got != 0.25 {
		t.Fatalf("ExpiryFirstScore above floor = %v, want 0.25", got)
	}
	// No deadline: usable alone.
	noDeadline := QuotaSnapshot{Provider: "p", Model: "open", QuotaRemaining: 0.5}
	if got := ExpiryFirstScore(noDeadline, now); got != 0.5 {
		t.Fatalf("ExpiryFirstScore no deadline = %v, want 0.5", got)
	}
	// Equal nonzero scores keep input order.
	a := QuotaSnapshot{Provider: "p", Model: "a", QuotaRemaining: 0.5, ExpiresAt: now.Add(2 * time.Hour)}
	b := QuotaSnapshot{Provider: "p", Model: "b", QuotaRemaining: 0.5, ExpiresAt: now.Add(2 * time.Hour)}
	out := OrderExpiryFirst([]QuotaSnapshot{a, b}, now)
	if out[0].Model != "a" || out[1].Model != "b" {
		t.Fatalf("OrderExpiryFirst tie = [%s %s], want input order", out[0].Model, out[1].Model)
	}
}

func TestSixteenInputsSentinelsAndBoundaries(t *testing.T) {
	// Zero signals: every unknown sentinel stays -1, free cost 0
	// is a real price, exhausted quota hint reads 0.
	in := SixteenInputsFromSignals(scoring.Signals{})
	if in.LatencyP95Ms != -1 || in.MaxLatencyMs != -1 || in.SuccessRate != -1 ||
		in.LatencyStdDevMs != -1 || in.MaxStdDevMs != -1 || in.SpecificityScore != -1 ||
		in.ContextTokens != -1 || in.CachedPromptFraction != -1 || in.ResetInSeconds != -1 {
		t.Fatalf("zero-signal sentinels wrong: %+v", in)
	}
	if in.CostPer1M != 0 {
		t.Fatalf("CostPer1M for free price = %v, want 0", in.CostPer1M)
	}
	if in.QuotaRemainingPct != 0 {
		t.Fatalf("QuotaRemainingPct with hint 0 = %v, want 0 (exhausted)", in.QuotaRemainingPct)
	}
	// Measured fraction 0 with positive hint stays unknown (-1):
	// the >0 test on the fraction is strict.
	in = SixteenInputsFromSignals(scoring.Signals{QuotaRemainingPct: 0, QuotaHint: 5})
	if in.QuotaRemainingPct != -1 {
		t.Fatalf("QuotaRemainingPct fraction 0 hint 5 = %v, want -1", in.QuotaRemainingPct)
	}
	in = SixteenInputsFromSignals(scoring.Signals{QuotaRemainingPct: 42, QuotaHint: 5})
	if in.QuotaRemainingPct != 42 {
		t.Fatalf("QuotaRemainingPct 42 = %v, want 42", in.QuotaRemainingPct)
	}
	// p95 falls back to p50 only when p95 is absent.
	in = SixteenInputsFromSignals(scoring.Signals{LatencyP95Ms: 0, LatencyMs: 250})
	if in.LatencyP95Ms != 250 {
		t.Fatalf("LatencyP95Ms fallback = %v, want 250", in.LatencyP95Ms)
	}
	in = SixteenInputsFromSignals(scoring.Signals{LatencyP95Ms: 300, LatencyMs: 250})
	if in.LatencyP95Ms != 300 {
		t.Fatalf("LatencyP95Ms measured = %v, want 300", in.LatencyP95Ms)
	}
	// Success rate is read only with measured attempts; a
	// measured 0 is a real 0.
	in = SixteenInputsFromSignals(scoring.Signals{Attempts: 0, SuccessRate: 0.7})
	if in.SuccessRate != -1 {
		t.Fatalf("SuccessRate without attempts = %v, want -1", in.SuccessRate)
	}
	in = SixteenInputsFromSignals(scoring.Signals{Attempts: 3, SuccessRate: 0})
	if in.SuccessRate != 0 {
		t.Fatalf("SuccessRate measured 0 = %v, want 0", in.SuccessRate)
	}
	// Breaker: open wins over closed; closed alone reads closed.
	in = SixteenInputsFromSignals(scoring.Signals{BreakerOpen: true, BreakerClosed: true})
	if in.Breaker != scoring.BreakerOpen {
		t.Fatalf("Breaker open+closed = %v, want Open", in.Breaker)
	}
	in = SixteenInputsFromSignals(scoring.Signals{BreakerClosed: true})
	if in.Breaker != scoring.BreakerClosed {
		t.Fatalf("Breaker closed = %v, want Closed", in.Breaker)
	}
	// Eval pass rate clamps to [0,1]; unknown eval falls back to
	// the measured quality score.
	in = SixteenInputsFromSignals(scoring.Signals{Eval: scoring.EvalSignal{Known: true, PassRate: 1.4}})
	if in.QualityScore != 1 {
		t.Fatalf("QualityScore eval 1.4 = %v, want clamped 1", in.QualityScore)
	}
	in = SixteenInputsFromSignals(scoring.Signals{Eval: scoring.EvalSignal{Known: true, PassRate: -0.2}})
	if in.QualityScore != 0 {
		t.Fatalf("QualityScore eval -0.2 = %v, want clamped 0", in.QualityScore)
	}
	in = SixteenInputsFromSignals(scoring.Signals{QualityScore: 0.66})
	if in.QualityScore != 0.66 {
		t.Fatalf("QualityScore fallback = %v, want 0.66", in.QualityScore)
	}
	// Connection count, context window, reset pass through.
	in = SixteenInputsFromSignals(scoring.Signals{ConnectionCount: 7, ContextWindow: 128000, ResetAt: time.Now().Add(90 * time.Second)})
	if in.ConnectionCount != 7 || in.ModelContextTokens != 128000 {
		t.Fatalf("passthrough = count %v window %v, want 7 / 128000", in.ConnectionCount, in.ModelContextTokens)
	}
	if in.ResetInSeconds <= 89 || in.ResetInSeconds > 90 {
		t.Fatalf("ResetInSeconds = %v, want in (89,90]", in.ResetInSeconds)
	}
}

func TestReorderAttemptsKeyDisambiguation(t *testing.T) {
	chain := []router.Attempt{
		{ProviderID: "p1", Model: "m1", KeyID: "k1"},
		{ProviderID: "p1", Model: "m1", KeyID: "k2"},
		{ProviderID: "p2", Model: "m2", KeyID: "k3"},
	}
	keys := []attemptKey{
		{provider: "p1", model: "m1", key: "k2"},
		{provider: "p2", model: "m2"},
	}
	out := reorderAttempts(chain, keys)
	if len(out) != 3 || out[0].KeyID != "k2" || out[1].KeyID != "k3" || out[2].KeyID != "k1" {
		t.Fatalf("reorderAttempts = %v, want [k2 k3 k1]", out)
	}
}

func TestToOrderingTargetsBoundaries(t *testing.T) {
	chain := []router.Attempt{{ProviderID: "p", Model: "m"}}
	signals := func(string, string) scoring.Signals {
		return scoring.Signals{QuotaHint: 0, Attempts: -1, LatencyMs: 42}
	}
	out := toOrderingTargets(chain, signals, balancedScorer())
	if out[0].QuotaRemaining != 0 {
		t.Fatalf("QuotaRemaining hint 0 = %v, want 0", out[0].QuotaRemaining)
	}
	if out[0].Attempts != 0 {
		t.Fatalf("Attempts unknown = %v, want 0", out[0].Attempts)
	}
	if out[0].LatencyMs != 42 {
		t.Fatalf("LatencyMs = %v, want 42", out[0].LatencyMs)
	}
	signals2 := func(string, string) scoring.Signals {
		return scoring.Signals{QuotaHint: 1, Attempts: 4}
	}
	out = toOrderingTargets(chain, signals2, balancedScorer())
	if out[0].QuotaRemaining != 1 || out[0].Attempts != 4 {
		t.Fatalf("QuotaRemaining/Attempts = %v/%v, want 1/4", out[0].QuotaRemaining, out[0].Attempts)
	}
}

//go:build !race

package router

// rankingCostBoundUS is the per-ordering ranking cost bound
// asserted by TestQualityLoopRankingCostBenchmark without the
// race detector: 100 us. This is the real speed assertion —
// the quality-loop ranking must stay flat and cheap on the
// request path — and the non-race unit shards enforce it on
// every run. The test asserts the fastest of ten measured
// batches against this bound (contention only adds wall-clock
// time, so the fastest batch is the closest estimate of the
// ranking's own cost); a genuinely slower ranking raises even
// the fastest batch and fails. The bound is unchanged from
// the original single-batch form; only the estimator changed,
// plus the race-detector load allowance in
// ranking_bound_race_test.go.
const rankingCostBoundUS = 100

//go:build race

package router

// rankingCostBoundUS is the per-ordering ranking cost bound
// asserted by TestQualityLoopRankingCostBenchmark under the
// race detector: 300 us. Race instrumentation plus parallel
// package execution on a shared CI runner inflates this
// wall-clock measurement well past the production budget on
// unchanged code: the original single-batch form measured
// 140 us/ordering in the full -race gate on main 092d8ad
// (2026-12-20, run 50551432578) with zero router files changed
// since the previous green main, and 102-143 us across four
// earlier PR runs. Locally the unfixed test failed 10/10
// under -race (134-319 us); with the fastest-of-ten estimator
// the same code measures 109-112 us under -race, so 300 us
// keeps >2x headroom over the worst observed value while
// still catching a gross (>=3x the production budget)
// regression. The strict production-speed assertion is the
// non-race 100 us bound in ranking_bound_test.go, enforced by
// the unit shards; this file asserts only that the
// race-detector run does not regress grossly. The ranking
// code is unmodified; only the test's load allowance changed.
const rankingCostBoundUS = 300

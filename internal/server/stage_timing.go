// Bench-only per-stage request timing: the implementation lives in
// internal/stage so the engine (internal/router) records into the
// same table. See that package for the gating and output contract.
package server

import "github.com/raunakiitp/codvian-router/internal/stage"

// stageBegin records one stage's elapsed time (no-op unless
// CODVIAN_BENCH_STAGE_TIMING=1).
func stageBegin(name string) func() { return stage.Begin(name) }

// dumpStageTimings prints the per-stage table (no-op unless timing
// is on).
func dumpStageTimings() { stage.Dump() }

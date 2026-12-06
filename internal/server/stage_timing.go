// Bench-only per-stage request timing: the implementation lives in
// internal/stage so the engine (internal/router) records into the
// same table. See that package for the gating and output contract.
package server

import (
	"fmt"

	"github.com/raunakiitp/codvian-router/internal/stage"
)

// stageBegin records one stage's elapsed time (no-op unless
// CODVIAN_BENCH_STAGE_TIMING=1).
func stageBegin(name string) func() { return stage.Begin(name) }

// dumpStageTimings prints the per-stage table (no-op unless timing
// is on). For a bench run it also dumps the provider connection-pool
// dial/close counters, so a profile run can prove whether the relay
// reuses warm connections or pays a fresh (SSRF-guarded) dial per
// request.
func dumpStageTimings() { stage.Dump() }

// dumpStageAndPools prints the stage table AND the pool counters; the
// shutdown handler calls this so a bench run captures both.
func (s *Server) dumpStageAndPools() {
	stage.Dump()
	if !stage.Enabled() {
		return
	}
	if s.poolStats == nil {
		fmt.Println("== pool stats (bench-only) == (no pool lister wired)")
		return
	}
	stats := s.poolStats.PoolStats()
	fmt.Println("== pool stats (bench-only, dials/closes since boot) ==")
	if len(stats) == 0 {
		fmt.Println("(no pools)")
		return
	}
	for _, st := range stats {
		fmt.Printf("provider=%-18s keyfp=%-12s requests=%d dials=%d reused=%d idle=%d total=%d\n",
			st.ProviderID, st.KeyFingerprint, st.Requests, st.Dials, st.Reused, st.Idle, st.Total)
	}
}

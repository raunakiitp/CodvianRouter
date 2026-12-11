// G45: per-provider comparison endpoint.
//
// GET /api/eval/compare/providers?suite=&run= returns the derived
// per-provider view over one multi-engine run: per-provider pass rates and
// case counts, plus the per-model pass rates (reused from the scorecard)
// for the same (provider, model, suite) legs. Every number is derived from
// real recorded runs (eval.Store.ProviderComparison); a suite with no
// multi-engine run answers Runs 0 with empty slices, the honest
// "no multi-engine run recorded yet" the dashboard renders — never a
// zero-filled table.
package server

import (
	"net/http"
	"strconv"
)

// handleEvalProviderCompare (GET /api/eval/compare/providers?suite=&run=)
// builds the per-provider comparison for a multi-engine run. An unknown
// suite (when one is named) or an unknown run id is a 404, so a client
// never mistakes "not found" for "no data yet".
func (s *Server) handleEvalProviderCompare(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureEvalStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "eval store unavailable: "+err.Error())
		return
	}
	q := r.URL.Query()
	suite := q.Get("suite")
	if suite != "" {
		if _, known := st.SuiteCases(suite); !known {
			writeError(w, http.StatusNotFound, "unknown suite "+strconv.Quote(suite))
			return
		}
	}
	runID := q.Get("run")
	if runID != "" {
		if _, ok := st.GetMultiEngineRun(runID); !ok {
			writeError(w, http.StatusNotFound, "no such multi-engine run "+strconv.Quote(runID))
			return
		}
	}
	writeJSON(w, http.StatusOK, st.ProviderComparison(suite, runID))
}

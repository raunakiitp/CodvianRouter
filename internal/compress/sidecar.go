// Package compress — G64 lane: the lean-context engine.
//
// The lean-context engine compacts tool-output-heavy messages in
// process: tool outputs are compacted hard, prose skeletonised,
// tool-call structure and argument fidelity preserved. It is lossy
// and runs only under the lossy opt-in (see ModeLeanContext and
// ResolveMode). There is no sidecar: NewLeanSidecar and the
// LeanSidecar offload surface were removed because no production
// caller ever configured one, so the identical compaction always
// runs in-process and a missing sidecar can never fail a request.
package compress

import (
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// runLeanContext is the registry run function for the lean-context
// engine: it compacts in-process and never fails the request.
func runLeanContext(in []provider.Message, ctx EngineContext) []provider.Message {
	return LeanContextMessages(in)
}

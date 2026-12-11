package strategy

// ResetProcessState reinitialises the process-wide strategy stores
// (chain-state and LKGP ordering). The ranker consults these
// singletons, so state accumulated by an earlier run in the same
// process — a previous bench iteration, an earlier test — changes how
// the next chain is ordered. A benchmark rig must be reproducible
// across runs, and a fresh CLI invocation always starts with empty
// stores, so callers that measure (internal/costbench.Run) reset them
// first. Not safe for concurrent use: call it before starting the
// engine, never while requests are in flight.
func ResetProcessState() {
	DefaultChainStates = NewChainStateStore()
	DefaultLKGPRegistry = NewLKGPRegistry()
}

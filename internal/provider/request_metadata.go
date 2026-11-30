package provider

// RequestMetadata carries optional per-request metadata (A8.1). Only
// the caller-controlled guardrail disable list rides here today; it may
// grow more fields without touching ChatRequest.
type RequestMetadata struct {
	// DisabledGuardrails lists guardrails the caller wants skipped (A8.1).
	// Injection can never be disabled here, by anyone.
	DisabledGuardrails []string `json:"disabledGuardrails,omitempty"`
}

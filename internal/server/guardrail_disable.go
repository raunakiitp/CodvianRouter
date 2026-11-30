package server

import (
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// guardrail_disable.go - A8.1 caller-controlled disable channels.
// The API caller may skip some guardrails through five channels: a
// disabledGuardrails setting on the API key, the same field in the
// request body, the same field inside request metadata, a request
// header, and a legacy header. Injection can NEVER be disabled by any
// channel, by anyone - guardrails.ApplyDisables re-adds it. The
// operator per-key scope stays the outer allowlist; these channels
// only subtract from it.

const (
	headerDisabled       = "X-Codvian-Disabled-Guardrails"
	headerDisabledLegacy = "X-Codvian-Disable-Guardrails"
)

func headerDisableList(r *http.Request) []string {
	var out []string
	for _, h := range []string{headerDisabled, headerDisabledLegacy} {
		for _, v := range r.Header.Values(h) {
			for _, part := range strings.Split(v, ",") {
				if t := strings.TrimSpace(part); t != "" {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

func requestDisableList(req *provider.ChatRequest) []string {
	if req == nil {
		return nil
	}
	var out []string
	out = append(out, req.DisabledGuardrails...)
	if req.Metadata != nil {
		out = append(out, req.Metadata.DisabledGuardrails...)
	}
	return out
}

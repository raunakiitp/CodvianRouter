package server

import (
	"strings"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// applyKeyRoutingOverrides applies the authenticated key's stored
// routing-strategy override to one request. The lookup is scoped by
// req.CallerID (the key identity resolved during authentication), so
// an override on one key can never affect another key using the same
// endpoint or the same model.
//
// An exact model entry wins over the "*" fallback. An explicit
// per-request strategy keeps its existing precedence; otherwise the
// key override replaces the global/per-chain strategy for this
// request. The map is read under keyMu, the same lock key mutations
// use, so a concurrent operator update cannot race the request path.
func (s *Server) applyKeyRoutingOverrides(req *provider.ChatRequest) {
	if s == nil || s.cfg == nil || req == nil || req.CallerID == "" || strings.TrimSpace(req.Strategy) != "" {
		return
	}

	s.keyMu.RLock()
	key, ok := s.cfg.FindGatewayKey(req.CallerID)
	s.keyMu.RUnlock()
	if !ok || len(key.RoutingOverrides) == 0 {
		return
	}
	if strategyName := strings.TrimSpace(key.RoutingOverrides[req.Model]); strategyName != "" {
		req.Strategy = strategyName
		return
	}
	if strategyName := strings.TrimSpace(key.RoutingOverrides["*"]); strategyName != "" {
		req.Strategy = strategyName
	}
}

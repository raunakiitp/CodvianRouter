// Recorded-traffic router-decision replay (G41, lane C3): server side.
//
// After a chat request is served by a provider, the production call site
// in handleChatCompletions records the request (redacted, size-bounded
// body) together with the router decision in the ledger. ReplayTraffic
// re-routes a recorded row through the engine and diffs the replayed
// decision against the recorded one — an empty diff means the router
// would make the same decision now as it did then.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// trafficRecord is the production call site that records each served
// chat request for replay. It is wired in New when a ledger is
// configured; tests may neutralise it to prove the recording guard
// bites (a server with trafficRecord == nil records nothing).
type trafficRecordFunc func(ctx context.Context, keyID, method, path, model string, body []byte, dec ledger.RouterDecision) (int64, error)

// recordTrafficForReplay records the served request at the G41 replay
// call site: the request's redacted, bounded body plus the router
// decision that served it. A nil hook, a missing decision record, or a
// ledger write failure is logged, never fatal — recording never
// withholds a response.
func (s *Server) recordTrafficForReplay(ctx context.Context, r *http.Request, rawBody []byte, model string) {
	hook := s.trafficRecord
	if hook == nil {
		return
	}
	requestID, ok := router.RequestIDFromCtx(ctx)
	if !ok {
		s.logger.Printf("traffic: no request id on context; not recording")
		return
	}
	info, ok := s.lastDecisionFor(requestID)
	if !ok {
		// The engine has no decision record paired with this
		// request (a concurrent request overwrote the global slot,
		// or the engine was never given an id for it). Record
		// nothing rather than attributing the decision to
		// another request.
		s.logger.Printf("traffic: no routing decision paired with request %s; not recording", requestID)
		return
	}
	dec := ledger.RouterDecision{
		Provider:   info.Provider,
		Model:      info.Model,
		Strategy:   info.Strategy,
		Reason:     info.Reason,
		RegionStep: info.RegionStep,
	}
	if _, err := hook(ctx, s.callerKeyID(r), r.Method, r.URL.Path, model, rawBody, dec); err != nil {
		s.logger.Printf("traffic: record failed: %v", err)
	}
}

// ReplayTraffic re-routes one recorded traffic row through the engine
// and returns the replayed router decision plus a human-readable diff
// against the recorded decision. The diff is empty exactly when every
// decision field matches — a non-empty diff is the replay's signal that
// the router would route the same recorded request differently now.
//
// Replay never dials a provider the test harness has not wired: it
// re-uses this server's engine (real router.Engine over whatever
// clients the server was constructed with), so the replayed decision is
// a genuine router decision, not a status check.
//
// Replay isolation: the replay carries its own request ID so it adds a
// separate entry in the engine's bounded id index and never overwrites
// the live request's paired decision (LastRoutingFor(liveID) stays intact).
func (s *Server) ReplayTraffic(ctx context.Context, rt *ledger.RecordedTraffic) (ledger.RouterDecision, string, error) {
	var req provider.ChatRequest
	if err := json.Unmarshal(rt.RequestBody, &req); err != nil {
		return ledger.RouterDecision{}, "", fmt.Errorf("traffic: replay: decode recorded body: %w", err)
	}
	// A replay re-routes the recorded request as a single non-streaming
	// request: it diffs the routing decision, it never re-streams
	// upstream. The recorded body is untouched.
	req.Stream = false

	// Replay isolation: give the replay its own request ID so the
	// engine stores its routing decision separately from the live
	// request's paired record (LastRoutingFor(liveID) stays intact).
	replayReqID := fmt.Sprintf("replay-%d", rt.ID)
	replayCtx := router.WithRequestID(ctx, replayReqID)

	if _, err := s.engine.Chat(replayCtx, req); err != nil {
		return ledger.RouterDecision{}, "", fmt.Errorf("traffic: replay: engine routed request: %w", err)
	}
	rep, ok := s.engine.(strategyReporter)
	if !ok {
		return ledger.RouterDecision{}, "", fmt.Errorf("traffic: replay: engine does not report routing decisions")
	}
	info, ok := rep.LastRoutingFor(replayReqID)
	if !ok {
		return ledger.RouterDecision{}, "", fmt.Errorf("traffic: replay: engine recorded no routing decision for replay %s", replayReqID)
	}
	replayed := ledger.RouterDecision{
		Provider:   info.Provider,
		Model:      info.Model,
		Strategy:   info.Strategy,
		Reason:     info.Reason,
		RegionStep: info.RegionStep,
	}
	return replayed, decisionDiff(rt.Decision, replayed), nil
}

// decisionDiff returns a human-readable, field-by-field diff between the
// recorded and replayed router decisions, or "" when they agree.
func decisionDiff(recorded, replayed ledger.RouterDecision) string {
	var d []string
	field := func(name, recorded, replayed string) {
		if recorded != replayed {
			d = append(d, fmt.Sprintf("%s: recorded=%q replayed=%q", name, recorded, replayed))
		}
	}
	field("provider", recorded.Provider, replayed.Provider)
	field("model", recorded.Model, replayed.Model)
	field("strategy", recorded.Strategy, replayed.Strategy)
	field("reason", recorded.Reason, replayed.Reason)
	field("region_step", recorded.RegionStep, replayed.RegionStep)
	if len(d) == 0 {
		return ""
	}
	return strings.Join(d, "; ")
}

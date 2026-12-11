package router

import (
	"context"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/autorouter"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestAutoDecideDispatch drives auto/decide through the real
// dispatchAutoVariant seam. With NO decider installed the entry point is
// OFF: dispatch still HANDLES the id and the request fails closed with
// the honest unknown-variant error — never a silent downgrade to plain
// auto (the fallback provider is never dialled). With the in-process
// decider installed the request serves without error and the decision
// note names the backend and the picked model.
func TestAutoDecideDispatch(t *testing.T) {
	eng, fakes := newAutoVariantTestEngine(t)
	installAutoCatalog(t, autoVariantCatalog())

	decideReq := func() provider.ChatRequest {
		return provider.ChatRequest{
			Model:    "auto/decide",
			Messages: []provider.Message{{Role: "user", Content: "pick a model for this"}},
		}
	}

	// OFF (default): no decider -> handled, but fail-closed with the
	// honest unknown-variant error, no downgrade to the AutoRoute stub.
	_, disp, handled := eng.dispatchAutoVariant(context.Background(), decideReq())
	if !handled {
		t.Fatal("auto/decide (no decider) was not handled by variant dispatch")
	}
	if disp.Err == nil {
		t.Fatal("auto/decide with no decider: expected a fail-closed error, got none")
	}
	if !strings.Contains(disp.Err.Error(), "unknown auto variant") {
		t.Errorf("off error = %q, want the honest unknown-variant error", disp.Err.Error())
	}
	if fakes["provFallback"].chats != 0 {
		t.Errorf("fallback provider chats = %d, want 0 (no silent downgrade)", fakes["provFallback"].chats)
	}

	// Enabled: install the in-process decider and serve the request
	// through the same dispatch seam.
	eng.cfg.Decider = autorouter.InProcessDecider{}
	req, disp2, handled2 := eng.dispatchAutoVariant(context.Background(), decideReq())
	if !handled2 {
		t.Fatal("auto/decide (decider installed) was not handled by variant dispatch")
	}
	if disp2.Err != nil {
		t.Fatalf("auto/decide dispatch errored: %v", disp2.Err)
	}
	if req.Model == "" || req.Model == "auto/decide" {
		t.Fatalf("auto/decide resolved to %q, want a concrete catalog model", req.Model)
	}
	if disp2.Strategy != "decide" {
		t.Errorf("dispatch strategy = %q, want decide", disp2.Strategy)
	}
	dec, ok := eng.LastAutoDecision()
	if !ok {
		t.Fatal("LastAutoDecision: no decision recorded for auto/decide")
	}
	if dec.Model != req.Model {
		t.Errorf("decision model = %q, want %q", dec.Model, req.Model)
	}
	if !strings.Contains(dec.Reason, autorouter.DeciderBackendInProcess) || !strings.Contains(dec.Reason, req.Model) {
		t.Errorf("decision reason %q does not name the backend and picked model", dec.Reason)
	}

	// End-to-end: a real Chat(auto/decide) serves the picked model
	// without error and never touches the AutoRoute fallback stub.
	resp, err := autoChat(t, eng, "auto/decide", "pick a model end to end")
	if err != nil {
		t.Fatalf("Chat(auto/decide) error: %v", err)
	}
	if resp == nil || resp.Content == "" {
		t.Fatal("Chat(auto/decide) returned an empty response")
	}
	if fakes["provFallback"].chats != 0 {
		t.Errorf("fallback provider chats = %d, want 0", fakes["provFallback"].chats)
	}
}

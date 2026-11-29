package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

// TestScopeFilteredListingOffByDefault: without the opt-in flag, a
// scoped caller sees the full manifest — today's behaviour is
// unchanged (listing is not calling; the scope check still gates
// every tools/call).
func TestScopeFilteredListingOffByDefault(t *testing.T) {
	s := newTestServer()
	raw := s.HandleWithIdentity(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
		GatewayKeyClient("key-models", []string{ScopeReadModels}))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	result, _ := out["result"].(map[string]any)
	if result["error"] != nil {
		t.Fatalf("tools/list errored: %v", result["error"])
	}
	tools, _ := result["tools"].([]any)
	if len(tools) != len(Tools()) {
		t.Fatalf("unfiltered tools/list = %d tools, want all %d", len(tools), len(Tools()))
	}
}

// TestScopeFilteredListingHidesUncallableTools: with the opt-in on,
// a scoped caller sees only the tools its scopes permit calling.
func TestScopeFilteredListingHidesUncallableTools(t *testing.T) {
	s := newTestServer().WithScopeFilteredListing(true)
	list := func(scopes []string) []string {
		t.Helper()
		raw := s.HandleWithIdentity(context.Background(),
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
			GatewayKeyClient("key-1", scopes))
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("response is not JSON: %v", err)
		}
		if out["error"] != nil {
			t.Fatalf("tools/list with scopes %v errored: %v", scopes, out["error"])
		}
		result, _ := out["result"].(map[string]any)
		var names []string
		for _, e := range result["tools"].([]any) {
			names = append(names, e.(map[string]any)["name"].(string))
		}
		return names
	}
	// mcp:read:models only: only model_list is announced.
	if got := list([]string{ScopeReadModels}); len(got) != 1 || got[0] != "model_list" {
		t.Errorf("read:models listing = %v, want [model_list]", got)
	}
	// mcp:read:status: router_status plus the two status tools.
	if got := list([]string{ScopeReadStatus}); len(got) != 3 ||
		got[0] != "router_status" || got[1] != "heartbeat" || got[2] != "tool_search" {
		t.Errorf("read:status listing = %v, want [router_status heartbeat tool_search]", got)
	}
	// mcp:read:providers: provider_list and provider_discovery.
	if got := list([]string{ScopeReadProviders}); len(got) != 2 ||
		got[0] != "provider_list" || got[1] != "provider_discovery" {
		t.Errorf("read:providers listing = %v, want [provider_list provider_discovery]", got)
	}
	// `*`: everything.
	if got := list([]string{"*"}); len(got) != len(Tools()) {
		t.Errorf("star listing = %d tools, want all %d", len(got), len(Tools()))
	}
	// No scopes: nothing.
	if got := list([]string{}); len(got) != 0 {
		t.Errorf("empty listing = %v, want empty", got)
	}
}

// TestScopeFilteredToolSearchHidesUncallableTools: tool_search agrees
// with the filtered tools/list — a scoped caller cannot discover a
// tool it cannot call.
func TestScopeFilteredToolSearchHidesUncallableTools(t *testing.T) {
	s := newTestServer().WithScopeFilteredListing(true)
	search := func(scopes []string, query string) []string {
		t.Helper()
		msg := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tool_search","arguments":{"query":"` + query + `"}}}`
		raw := s.HandleWithIdentity(context.Background(), []byte(msg),
			GatewayKeyClient("key-1", scopes))
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("response is not JSON: %v", err)
		}
		if out["error"] != nil {
			t.Fatalf("tool_search with scopes %v errored: %v", scopes, out["error"])
		}
		result, _ := out["result"].(map[string]any)
		sc, _ := result["structuredContent"].(map[string]any)
		var names []string
		for _, e := range sc["tools"].([]any) {
			names = append(names, e.(map[string]any)["name"].(string))
		}
		return names
	}
	// mcp:read:status may call tool_search: it discovers exactly the
	// status tools.
	if got := search([]string{ScopeReadStatus}, ""); len(got) != 3 ||
		got[0] != "router_status" || got[1] != "heartbeat" || got[2] != "tool_search" {
		t.Errorf("status listing = %v, want [router_status heartbeat tool_search]", got)
	}
	if got := search([]string{ScopeReadStatus}, "router"); len(got) != 1 || got[0] != "router_status" {
		t.Errorf("router query (status key) = %v, want [router_status]", got)
	}
	// explain_route needs mcp:read:routing: invisible to a status-only key,
	// whatever the query.
	if got := search([]string{ScopeReadStatus}, "explain"); len(got) != 0 {
		t.Errorf("explain query (status key) = %v, want empty", got)
	}
	// A models-only key cannot call tool_search at all: scope denial,
	// not an empty list. That path is covered by
	// TestScopeFilteredListingCallStillDeniedNotUnknown.
}

// TestScopeFilteredListingCallStillDeniedNotUnknown: filtering is a
// listing concern only. Calling a tool hidden from a scoped caller's
// listing is still a scope denial (-32002), never -32602 unknown tool:
// visibility and scope enforcement stay separate paths.
func TestScopeFilteredListingCallStillDeniedNotUnknown(t *testing.T) {
	s := newTestServer().WithScopeFilteredListing(true)
	raw := s.HandleWithIdentity(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tool_search","arguments":{"query":"provider"}}}`),
		GatewayKeyClient("key-1", []string{ScopeReadModels}))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	errBody, _ := out["error"].(map[string]any)
	if errBody["code"] != float64(ScopeDeniedCode) {
		t.Fatalf("tool_search code = %v, want %d (scope denied, not unknown tool)",
			errBody["code"], ScopeDeniedCode)
	}
}

// TestManageScopesDoNotExpandIntoToolScopes: manage scopes never widen
// into the read scopes a tool requires — on listings or in discovery.
func TestManageScopesDoNotExpandIntoToolScopes(t *testing.T) {
	s := newTestServer().WithScopeFilteredListing(true)
	scopes := []string{"mcp:manage:routing"}
	raw := s.HandleWithIdentity(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
		GatewayKeyClient("key-1", scopes))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	result, _ := out["result"].(map[string]any)
	var names []string
	for _, e := range result["tools"].([]any) {
		names = append(names, e.(map[string]any)["name"].(string))
	}
	want := []string{"create_combo", "set_routing_strategy", "switch_combos"}
	if len(names) != len(want) {
		t.Fatalf("manage:routing listing = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("manage:routing listing = %v, want %v", names, want)
		}
	}
	// explain_route / list_combos need mcp:read:routing: manage:routing
	// alone does not cover them — hidden from listing, denied on call.
	for _, name := range []string{"explain_route", "list_combos"} {
		raw := s.HandleWithIdentity(context.Background(),
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":{}}}`),
			GatewayKeyClient("key-1", scopes))
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("response is not JSON: %v", err)
		}
		errBody, _ := out["error"].(map[string]any)
		if errBody["code"] != float64(ScopeDeniedCode) {
			t.Fatalf("%s with manage:routing code = %v, want %d", name, errBody["code"], ScopeDeniedCode)
		}
	}
}

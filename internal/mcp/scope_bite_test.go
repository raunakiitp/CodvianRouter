package mcp

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/plugins"
)

// TestPluginWriteScopeBite: plugin_enable/plugin_disable require
// ScopeManageOps (AND semantics). A caller holding only the read
// capability scope is denied with -32002; granting ScopeManageOps
// allows the call. This is the bite: if someone weakens the
// declared scope on plugin_enable/plugin_disable (e.g. to
// ScopeReadCapabilities), this test fails — the read-only caller
// would unexpectedly succeed.
func TestPluginWriteScopeBite(t *testing.T) {
	reg := plugins.New()
	plug, err := plugins.NewHeaderAddPlugin("X-Test", "v")
	if err != nil {
		t.Fatalf("building real builtin plugin: %v", err)
	}
	if err := reg.Register(plug, false); err != nil {
		t.Fatalf("registering plugin: %v", err)
	}
	s := New(&g30PluginFake{fakeSource: &fakeSource{}, reg: reg}, "0.1.0").
		WithClientIdentity(GatewayKeyClient("scope-test", []string{ScopeReadCapabilities}))

	// Read-only scope cannot enable or disable a plugin.
	g30ErrCode(t, s, []string{ScopeReadCapabilities}, "plugin_enable", map[string]any{"name": "header-add"}, ScopeDeniedCode)
	g30ErrCode(t, s, []string{ScopeReadCapabilities}, "plugin_disable", map[string]any{"name": "header-add"}, ScopeDeniedCode)

	// With ScopeManageOps the call is a real write (plugin exists,
	// registry is mutated).
	s2 := New(&g30PluginFake{fakeSource: &fakeSource{}, reg: reg}, "0.1.0").
		WithClientIdentity(GatewayKeyClient("scope-test-2", []string{ScopeReadCapabilities, ScopeManageOps}))
	got := g30Result(t, s2, []string{ScopeReadCapabilities, ScopeManageOps}, "plugin_enable", map[string]any{"name": "header-add"})
	if got["enabled"] != true {
		t.Fatalf("plugin_enable with ScopeManageOps = %v, want enabled=true", got)
	}
	got = g30Result(t, s2, []string{ScopeReadCapabilities, ScopeManageOps}, "plugin_disable", map[string]any{"name": "header-add"})
	if got["enabled"] != false {
		t.Fatalf("plugin_disable with ScopeManageOps = %v, want enabled=false", got)
	}
}

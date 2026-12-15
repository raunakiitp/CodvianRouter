package main

import (
	"os"
	"strings"
	"testing"
)

// TestProxyPoolHealthServeGuard fails if the serve-path construction of
// ProxyPoolHealth (WireProxyPoolHealth + the ProductionPoolHealth
// assignment, plus the serve-mode health monitor) is removed from
// runServe in main.go. The MCP path has its own guard
// (pool_webhooks_guard_test.go); this one covers runServe, so a pool
// transition during serve cannot silently stop emitting webhooks.
func TestProxyPoolHealthServeGuard(t *testing.T) {
	path := "main.go"
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(b)
	if !strings.Contains(src, "webhooks.WireProxyPoolHealth") {
		t.Fatal("serve-path guard: production call site missing: webhooks.WireProxyPoolHealth not called in runServe")
	}
	if !strings.Contains(src, "webhooks.ProductionPoolHealth = ph") {
		t.Fatal("serve-path guard: production call site missing: webhooks.ProductionPoolHealth not assigned in runServe")
	}
	if !strings.Contains(src, "proxyPoolHealthMonitor(watchCtx") {
		t.Fatal("serve-path guard: serve-mode pool health monitoring missing: proxyPoolHealthMonitor not started in runServe")
	}
}

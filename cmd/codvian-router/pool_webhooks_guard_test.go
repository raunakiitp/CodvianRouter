package main

import (
	"os"
	"strings"
	"testing"
)

// TestProxyPoolHealthCallSiteGuard fails if the production construction of
// NewProxyPoolHealth with the server dispatcher is removed from runMCP.
func TestProxyPoolHealthCallSiteGuard(t *testing.T) {
	path := "doctor_configure_mcp.go"
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(b)
	if !strings.Contains(src, "webhooks.WireProxyPoolHealth") {
		t.Fatal("production call site missing: webhooks.WireProxyPoolHealth not called in runMCP")
	}
	if !strings.Contains(src, "webhooks.ProductionPoolHealth = ph") {
		t.Fatal("production call site missing: webhooks.ProductionPoolHealth not assigned in runMCP")
	}
}

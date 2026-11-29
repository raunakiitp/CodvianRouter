package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/mcp"
)

// TestMCPConnectScopeGatesTransport: opening the SSE transport requires the
// gateway key to hold mcp:connect. A valid MCP key that holds only a read
// family scope is refused before a session exists. Fail-when-removed:
// deleting the gate check makes this key open a stream (200).
func TestMCPConnectScopeGatesTransport(t *testing.T) {
	srv, keys := newMCPHTTPTestServer(t)
	enableMCPTransport(t, srv, keys.admin, "streamable")
	body := rpcBody(1, "initialize", "{}")
	// A key without mcp:connect is refused before a session exists.
	rec := doMCPStreamPost(t, srv, keys.noConnect, "", body)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no-connect key: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), mcp.ScopeConnect) {
		t.Fatalf("body = %s, want %s named", rec.Body.String(), mcp.ScopeConnect)
	}
	// A key that holds mcp:connect establishes the session.
	ok := doMCPStreamPost(t, srv, keys.wide, "", body)
	if ok.Code != http.StatusOK {
		t.Fatalf("connect key: status %d, want 200: %s", ok.Code, ok.Body.String())
	}
}

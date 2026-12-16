// M13 memory consolidation e2e: proves the request path and
// restart recall work through the running HTTP server and engine.
//
// The test starts a real server with a temp data dir, enables the
// MCP streamable transport, authenticates with a memory-scoped key,
// calls memory_add via tools/call, waits for the consolidated facts
// to appear, restarts the server (new process state, same data dir),
// and verifies facts_only recall returns the promoted facts. It also
// proves facts survive raw memory clear: after the restart, a
// memory_clear on the raw memory leaves the facts intact and
// recallable.
package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
)

func TestMemConsE2E(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.DefaultConfig(dataDir)

	// Issue an admin key for enabling transports
	kAdmin, rawAdmin, err := config.IssueKey("admin", []string{"admin", "mcp:connect"}, 0)
	if err != nil {
		t.Fatalf("IssueKey admin: %v", err)
	}
	if err := cfg.AddGatewayKey(kAdmin); err != nil {
		t.Fatalf("AddGatewayKey admin: %v", err)
	}

	// Issue a memory key for memory_add/search
	kMem, rawMem, err := config.IssueKey("mem-test", []string{"mcp:manage:memory", "mcp:destructive", "mcp:connect"}, 0)
	if err != nil {
		t.Fatalf("IssueKey mem: %v", err)
	}
	if err := cfg.AddGatewayKey(kMem); err != nil {
		t.Fatalf("AddGatewayKey mem: %v", err)
	}

	// Build the first server (process #1)
	srv1 := newTestServer(t, &fakeEngine{}, WithConfig(cfg))

	// Enable Streamable HTTP transport using the existing helper
	enableMCPTransport(t, srv1, rawAdmin, "streamable")

	// Start an MCP session via initialize
	sessID := initializeSession(t, srv1, rawMem)
	if sessID == "" {
		t.Fatal("no session id from initialize")
	}

	// Call memory_add with a durable fact sentence
	addResp := callTool(t, srv1, rawMem, sessID, "memory_add", map[string]any{
		"text": "My backend is Go and I prefer dark mode.",
	})
	if addResp["id"] == nil {
		t.Fatalf("memory_add failed: %v", addResp)
	}
	memID := addResp["id"].(string)
	t.Logf("memory_add id: %s", memID)

	// Poll for the consolidated facts to appear via memory_search facts_only=true
	// The request path triggers consolidation immediately, but the worker is
	// async; wait up to 5s.
	deadline := time.Now().Add(5 * time.Second)
	var factText string
	for time.Now().Before(deadline) {
		searchResp := callTool(t, srv1, rawMem, sessID, "memory_search", map[string]any{
			"query":      "backend",
			"facts_only": true,
		})
		if factsIf := searchResp["facts"]; factsIf != nil {
			facts := factsIf.([]interface{})
			if len(facts) > 0 {
				factText = facts[0].(map[string]any)["fact"].(string)
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if factText == "" {
		t.Fatal("facts_only search did not return the consolidated fact within deadline")
	}
	// Verify the fact text
	if !strings.Contains(factText, "backend") || !strings.Contains(factText, "Go") {
		t.Errorf("consolidated fact text %q does not contain expected substrings", factText)
	}
	t.Logf("consolidated fact: %s", factText)

	// Also verify raw memory is still there (memory_search without facts_only)
	rawSearch := callTool(t, srv1, rawMem, sessID, "memory_search", map[string]any{
		"query": "backend",
	})
	if rawSearch["count"] == nil || int(rawSearch["count"].(float64)) == 0 {
		t.Error("raw memory_search after consolidation returned 0 entries; raw memory should survive")
	}
	t.Logf("raw entries count: %.0f", rawSearch["count"].(float64))

	// --- Restart: close server 1, build server 2 with SAME config (keys persist) ---
	srv1.Close()

	// Debug: read the facts file directly to verify it exists
	factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
	if b, err := os.ReadFile(factsPath); err == nil {
		t.Logf("facts file after srv1.Close: %s", string(b))
	} else {
		t.Logf("facts file read error: %v", err)
	}

	// Reuse the SAME config (cfg) which already has the keys added.
	// In a real process restart, the keys are persisted in the data dir;
	// here the in-memory config retains them across the server restart.
	srv2 := newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	enableMCPTransport(t, srv2, rawAdmin, "streamable")

	sessID2 := initializeSession(t, srv2, rawMem)
	if sessID2 == "" {
		t.Fatal("no session id from initialize after restart")
	}

	// Recall the fact via memory_search facts_only=true
	recallResp := callTool(t, srv2, rawMem, sessID2, "memory_search", map[string]any{
		"query":      "backend",
		"facts_only": true,
	})
	if recallResp["facts"] == nil {
		t.Fatal("facts_only recall after restart returned no facts")
	}
	recallFacts := recallResp["facts"].([]interface{})
	if len(recallFacts) == 0 {
		t.Fatal("facts_only recall after restart returned empty facts")
	}
	recallText := recallFacts[0].(map[string]any)["fact"].(string)
	if recallText != factText {
		t.Errorf("recalled fact %q does not match original %q", recallText, factText)
	}
	t.Logf("recalled fact after restart: %s", recallText)

	// --- Prove facts are independent of raw memory: clear raw, facts remain ---
	clearResp := callTool(t, srv2, rawMem, sessID2, "memory_clear", map[string]any{})
	if clearResp["cleared"] == nil || int(clearResp["cleared"].(float64)) == 0 {
		t.Fatal("memory_clear did not clear raw memory")
	}
	t.Logf("cleared %d raw entries", int(clearResp["cleared"].(float64)))

	// Raw search should now be empty
	rawAfterClear := callTool(t, srv2, rawMem, sessID2, "memory_search", map[string]any{
		"query": "backend",
	})
	if rawAfterClear["count"] != nil && int(rawAfterClear["count"].(float64)) != 0 {
		t.Errorf("raw memory_search after clear returned %v entries, want 0", rawAfterClear["count"])
	}

	// Facts recall should still work
	factsAfterClear := callTool(t, srv2, rawMem, sessID2, "memory_search", map[string]any{
		"query":      "backend",
		"facts_only": true,
	})
	if factsAfterClear["facts"] == nil {
		t.Fatal("facts_only after raw clear returned no facts")
	}
	factsAfter := factsAfterClear["facts"].([]interface{})
	if len(factsAfter) == 0 {
		t.Fatal("facts_only after raw clear returned empty facts")
	}
	if factsAfter[0].(map[string]any)["fact"].(string) != factText {
		t.Errorf("fact after clear mismatch: %v", factsAfter[0].(map[string]any)["fact"])
	}
	t.Logf("fact survived raw clear: %s", factsAfter[0].(map[string]any)["fact"])
}

// --- helpers using existing mcp_http_test.go functions ---

// initializeSession sends initialize and returns the Mcp-Session-Id.
func initializeSession(t *testing.T, srv *Server, key string) string {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"e2e-test","version":"0"}}}`
	rec := doMCPStreamPost(t, srv, key, "", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize: status %d: %s", rec.Code, rec.Body.String())
	}
	sessID := rec.Header().Get("Mcp-Session-Id")
	if sessID == "" {
		// Fallback: sometimes the session ID is in the response body
		var resp map[string]any
		if json.Unmarshal(rec.Body.Bytes(), &resp) == nil {
			if result, ok := resp["result"].(map[string]any); ok {
				if sid, ok := result["sessionId"].(string); ok {
					sessID = sid
				}
			}
		}
	}
	return sessID
}

// callTool sends a tools/call JSON-RPC request and returns the
// structuredContent result map.
func callTool(t *testing.T, srv *Server, key, sessionID, tool string, args map[string]any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	rec := doMCPStreamPost(t, srv, key, sessionID, string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/call %s: status %d: %s", tool, rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("tools/call response not JSON: %v", err)
	}
	result, _ := resp["result"].(map[string]any)
	if result == nil {
		result = map[string]any{}
	}
	if sc, ok := result["structuredContent"].(map[string]any); ok {
		return sc
	}
	// Fallback: some tools return content array; parse the first text
	if content, ok := result["content"].([]interface{}); ok && len(content) > 0 {
		if txt, ok := content[0].(map[string]any)["text"].(string); ok {
			var sc map[string]any
			if json.Unmarshal([]byte(txt), &sc) == nil {
				return sc
			}
		}
	}
	return map[string]any{}
}

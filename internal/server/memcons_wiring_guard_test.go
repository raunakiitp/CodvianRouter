// M13 memory consolidation wiring guard: proves the production
// request-path and periodic-pass wiring is present and fails when
// either is removed.
//
// This test exercises the real HTTP server and the real MCP
// streamable transport with a memory-scoped key. It does NOT use
// any test-only seams: the server is constructed via the production
// New() path, the consolidator is wired from cfg.DataDir, and the
// memory_add tool path calls Request. The periodic pass is enabled
// with a short interval to prove it runs independently.
//
// Bite procedure (run manually to prove the guard fails when wiring
// is removed):
//  1. Run this test: it should PASS.
//  2. Neutralise the request-path wiring: in internal/mcp/tools_ops.go,
//     comment out the `s.consolidator.Request(s.callerID())` line in
//     toolMemoryAdd. Rebuild and run this test: it should FAIL
//     (TestMemConsWiring/RequestPath times out).
//  3. Restore the line, rebuild, run: PASS.
//  4. Neutralise the periodic wiring: in internal/server/server.go,
//     comment out `s.wireMemoryConsolidation()` or change the
//     interval to a negative value in the test. Run: FAIL
//     (TestMemConsWiring/PeriodicPass times out).
//  5. Restore, rebuild, run: PASS.
package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/mcp"
)

func TestMemConsWiring(t *testing.T) {
	// Subtest 1: Request path triggers consolidation.
	// Disable periodic pass (interval < 0) so ONLY the request path
	// can produce facts. If the toolMemoryAdd -> Request wiring is
	// removed, this subtest times out.
	t.Run("RequestPath", func(t *testing.T) {
		dataDir := t.TempDir()
		cfg := config.DefaultConfig(dataDir)
		// Negative interval = periodic pass disabled
		srv := newTestServer(t, &fakeEngine{},
			WithConfig(cfg),
			WithMemoryConsolidationInterval(-1*time.Second),
		)

		kAdmin, rawAdmin, _ := config.IssueKey("admin", []string{"admin", "mcp:connect"}, 0)
		cfg.AddGatewayKey(kAdmin)
		kMem, rawMem, _ := config.IssueKey("mem", []string{"mcp:manage:memory", "mcp:destructive", "mcp:connect"}, 0)
		cfg.AddGatewayKey(kMem)

		enableMCPTransport(t, srv, rawAdmin, "streamable")
		sessID := initializeSession(t, srv, rawMem)
		if sessID == "" {
			t.Fatal("no session id")
		}

		// Call memory_add with a promotable fact
		addResp := callTool(t, srv, rawMem, sessID, "memory_add", map[string]any{
			"text": "I use Rust for the CLI.",
		})
		if addResp["id"] == nil {
			t.Fatalf("memory_add failed: %v", addResp)
		}

		// Poll for the fact to appear via facts_only search.
		// The request path is async; wait up to 5s.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			searchResp := callTool(t, srv, rawMem, sessID, "memory_search", map[string]any{
				"query":      "rust",
				"facts_only": true,
			})
			if factsIf := searchResp["facts"]; factsIf != nil {
				facts := factsIf.([]interface{})
				if len(facts) > 0 && strings.Contains(facts[0].(map[string]any)["fact"].(string), "Rust") {
					return // PASS: request path worked
				}
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("RequestPath: facts_only search did not return the consolidated fact within deadline — request-path wiring may be missing")
	})

	// Subtest 2: Periodic pass sweeps callers without a Request call.
	// Use a short interval (50ms) and pre-seed raw memory without
	// calling memory_add. The periodic loop should pick it up. If the
	// periodic loop wiring (wireMemoryConsolidation -> Start) is
	// removed, this subtest times out.
	t.Run("PeriodicPass", func(t *testing.T) {
		dataDir := t.TempDir()
		cfg := config.DefaultConfig(dataDir)
		// Short interval for fast test; periodic pass enabled
		srv := newTestServer(t, &fakeEngine{},
			WithConfig(cfg),
			WithMemoryConsolidationInterval(50*time.Millisecond),
		)

		kAdmin, rawAdmin, _ := config.IssueKey("admin", []string{"admin", "mcp:connect"}, 0)
		cfg.AddGatewayKey(kAdmin)
		kMem, rawMem, _ := config.IssueKey("mem", []string{"mcp:manage:memory", "mcp:destructive", "mcp:connect"}, 0)
		cfg.AddGatewayKey(kMem)

		// Pre-seed raw memory DIRECTLY using the gateway key's ID as
		// the caller namespace. The periodic pass consolidates per
		// caller, and the memory_search facts_only=true will search
		// under the same caller (the gateway key ID).
		mem := mcp.NewMemoryStore(filepath.Join(dataDir, "mcp", "memory.jsonl"))
		if _, err := mem.Add(kMem.ID, "I prefer Go for backends."); err != nil {
			t.Fatal(err)
		}

		enableMCPTransport(t, srv, rawAdmin, "streamable")
		sessID := initializeSession(t, srv, rawMem)
		if sessID == "" {
			t.Fatal("no session id")
		}

		// Poll for the fact to appear via facts_only search.
		// The periodic loop runs every 50ms; wait up to 3s.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			searchResp := callTool(t, srv, rawMem, sessID, "memory_search", map[string]any{
				"query":      "backend",
				"facts_only": true,
			})
			if factsIf := searchResp["facts"]; factsIf != nil {
				facts := factsIf.([]interface{})
				if len(facts) > 0 && strings.Contains(facts[0].(map[string]any)["fact"].(string), "Go") {
					return // PASS: periodic pass worked
				}
			}
			time.Sleep(200 * time.Millisecond)
		}
		// Debug: check facts file
		factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
		if b, err := os.ReadFile(factsPath); err == nil {
			t.Logf("facts file at failure: %s", string(b))
		} else {
			t.Logf("facts file read error: %v", err)
		}
		// Also check memory file
		memPath := filepath.Join(dataDir, "mcp", "memory.jsonl")
		if b, err := os.ReadFile(memPath); err == nil {
			t.Logf("memory file at failure: %s", string(b))
		}
		t.Fatal("PeriodicPass: facts_only search did not return the consolidated fact within deadline — periodic-pass wiring may be missing")
	})
}

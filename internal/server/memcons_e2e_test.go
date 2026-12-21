// M13 memory consolidation e2e: proves the request path and
// restart recall work through TWO REAL SERVER PROCESSES.
//
// The test builds the production binary (cmd/codvian-router) with
// -buildvcs=false, starts it as a separate OS process with a temp
// data dir and a config file, enables the MCP streamable transport,
// authenticates with a memory-scoped key, calls memory_add via
// tools/call, waits for the consolidated facts to appear, then
// STOPS that process and starts a SECOND process with the same data
// dir and the same config. The fact is recalled through the new
// process — a genuine cross-process restart, not a second
// in-process server instance. It also proves facts survive raw
// memory clear in the restarted process.
//
// Deterministic by construction: temp data dir, one binary built
// from the tree under test, a reserved loopback port, bounded
// timeouts, and every wait is a poll on an observed state (no
// sleep-as-proof).
package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// memconsLogBuffer is a mutex-guarded bytes.Buffer. os/exec copies
// the child's stdout/stderr into the buffer from its own goroutine
// while the test reads it (startup line, failure dumps); a plain
// bytes.Buffer is not safe for that concurrent use and the race
// detector flags it, so every access goes through the mutex.
type memconsLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *memconsLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *memconsLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// memconsProc is one spawned router process (pid + captured output).
// Exactly one goroutine reaps the process (done), which makes early
// death observable while waiting for readiness instead of a silent
// 60 s timeout.
type memconsProc struct {
	cmd     *exec.Cmd
	logs    *memconsLogBuffer
	addr    string
	done    chan error
	waited  bool
	exitErr error
}

// waitBounded blocks up to d for the process to exit. It reports
// whether the exit was observed; repeated calls are safe.
func (p *memconsProc) waitBounded(d time.Duration) bool {
	if p.waited {
		return true
	}
	select {
	case p.exitErr = <-p.done:
		p.waited = true
		return true
	case <-time.After(d):
		return false
	}
}

// startRouterProcess builds nothing: it execs an already-built
// binary with the given config file and listen address, waits for
// /healthz to answer, and returns the process handle. The caller
// owns stopping it.
func startRouterProcess(t *testing.T, bin, cfgPath, addr string) *memconsProc {
	t.Helper()
	cmd := exec.Command(bin, "--config", cfgPath, "serve", "--listen", addr)
	cmd.Env = append(os.Environ(),
		// Isolate the process from the operator's real home/data dirs.
		"CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1",
	)
	logs := &memconsLogBuffer{}
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start router process: %v", err)
	}
	p := &memconsProc{cmd: cmd, logs: logs, addr: addr, done: make(chan error, 1)}
	go func() { p.done <- cmd.Wait() }()
	t.Cleanup(func() { p.stop(t) })

	// Readiness: poll /healthz with a bounded deadline. A process
	// that dies early fails loudly with its captured output.
	deadline := time.Now().Add(60 * time.Second)
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		select {
		case p.exitErr = <-p.done:
			p.waited = true
			t.Fatalf("router process pid %d exited before becoming healthy (%v):\n%s", cmd.Process.Pid, p.exitErr, logs.String())
		default:
		}
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == `{"status":"ok"}` {
				return p
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("router process pid %d never became healthy:\n%s", cmd.Process.Pid, logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stop terminates the process and waits for it to exit, bounded.
// It is idempotent so the cleanup path after an explicit stop is
// harmless.
func (p *memconsProc) stop(t *testing.T) {
	t.Helper()
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	if p.waited {
		return
	}
	_ = p.cmd.Process.Kill()
	if !p.waitBounded(15 * time.Second) {
		t.Logf("router process pid %d did not exit within 15s after kill", p.cmd.Process.Pid)
	}
}

// stopGraceful asks the process to shut itself down through its own
// production admin endpoint (POST /admin/shutdown, LOCAL_ONLY tier +
// admin scope) and waits for the OS process to exit, bounded. If the
// endpoint is unreachable or the process lingers, it falls back to
// kill so the test never leaks a process.
func (p *memconsProc) stopGraceful(t *testing.T, adminKey string) {
	t.Helper()
	if p.waited {
		return
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+p.addr+"/admin/shutdown", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+adminKey)
		client := &http.Client{Timeout: 5 * time.Second}
		if resp, err := client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted {
				t.Logf("POST /admin/shutdown on pid %d: status %d (falling back to kill)", p.cmd.Process.Pid, resp.StatusCode)
			}
		} else {
			t.Logf("POST /admin/shutdown on pid %d: %v (falling back to kill)", p.cmd.Process.Pid, err)
		}
	}
	if p.waitBounded(20 * time.Second) {
		return
	}
	t.Logf("router process pid %d did not exit within 20s of the shutdown request; killing", p.cmd.Process.Pid)
	_ = p.cmd.Process.Kill()
	if !p.waitBounded(10 * time.Second) {
		t.Fatalf("router process pid %d would not exit", p.cmd.Process.Pid)
	}
}

// waitPortFree polls until nothing accepts connections on addr, so
// the restarted process can bind the same address deterministically.
func waitPortFree(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("address %s still accepting connections 15s after the first process stopped", addr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// memconsHTTP posts one JSON-RPC message to the streamable transport
// of a REAL router process over HTTP and returns status, headers and
// body.
func memconsHTTP(t *testing.T, base, key, sessionID, body string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/mcp/stream", strings.NewReader(body))
	if err != nil {
		t.Fatalf("build MCP request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+key)
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/mcp/stream: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(raw)
}

// memconsInitialize opens a streamable session on a real process and
// returns the Mcp-Session-Id.
func memconsInitialize(t *testing.T, base, key string) string {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"e2e-process-test","version":"0"}}}`
	code, hdr, respBody := memconsHTTP(t, base, key, "", body)
	if code != http.StatusOK {
		t.Fatalf("initialize: status %d: %s", code, respBody)
	}
	sess := hdr.Get("Mcp-Session-Id")
	if sess == "" {
		var resp map[string]any
		if json.Unmarshal([]byte(respBody), &resp) == nil {
			if result, ok := resp["result"].(map[string]any); ok {
				if sid, ok := result["sessionId"].(string); ok {
					sess = sid
				}
			}
		}
	}
	return sess
}

// memconsCallTool calls one tool over HTTP on a real process and
// returns the structuredContent map.
func memconsCallTool(t *testing.T, base, key, sessionID, tool string, args map[string]any) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatalf("marshal tools/call: %v", err)
	}
	code, _, respBody := memconsHTTP(t, base, key, sessionID, string(body))
	if code != http.StatusOK {
		t.Fatalf("tools/call %s: status %d: %s", tool, code, respBody)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(respBody), &resp); err != nil {
		t.Fatalf("tools/call %s response is not JSON: %v: %s", tool, err, respBody)
	}
	result, _ := resp["result"].(map[string]any)
	if result == nil {
		result = map[string]any{}
	}
	if sc, ok := result["structuredContent"].(map[string]any); ok {
		return sc
	}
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

// memconsEnableTransport flips the streamable transport on through
// the production admin endpoint of a real process.
func memconsEnableTransport(t *testing.T, base, adminKey string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/mcp/status",
		strings.NewReader(`{"transport":"streamable","enabled":true}`))
	if err != nil {
		t.Fatalf("build /api/mcp/status request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+adminKey)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/mcp/status: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable streamable transport: status %d: %s", resp.StatusCode, raw)
	}
}

// writeMemconsConfig writes a temp config carrying the data dir and
// the two gateway keys the test uses, and returns its path.
func writeMemconsConfig(t *testing.T, dataDir string) (string, string, string) {
	t.Helper()
	cfg := config.DefaultConfig(dataDir)

	kAdmin, rawAdmin, err := config.IssueKey("admin", []string{"admin", "mcp:connect"}, 0)
	if err != nil {
		t.Fatalf("IssueKey admin: %v", err)
	}
	if err := cfg.AddGatewayKey(kAdmin); err != nil {
		t.Fatalf("AddGatewayKey admin: %v", err)
	}
	kMem, rawMem, err := config.IssueKey("mem-test", []string{"mcp:manage:memory", "mcp:destructive", "mcp:connect"}, 0)
	if err != nil {
		t.Fatalf("IssueKey mem: %v", err)
	}
	if err := cfg.AddGatewayKey(kMem); err != nil {
		t.Fatalf("AddGatewayKey mem: %v", err)
	}

	cfgPath := filepath.Join(dataDir, "config.json")
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	return cfgPath, rawAdmin, rawMem
}

// buildRouterBinary builds the production binary into a temp dir.
// -buildvcs=false is required: the local git.exe cannot stamp VCS
// state on this host, and the binary never reads the stamp.
func buildRouterBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "codvian-router")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, "./cmd/codvian-router")
	build.Dir = filepath.Join("..", "..")
	build.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/codvian-router: %v\n%s", err, out)
	}
	return bin
}

// freeLoopbackAddr reserves a loopback port and releases it, so the
// spawned processes can bind a fixed address.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// TestMemConsE2E proves the memory-consolidation fact survives a
// REAL process restart: process #1 records and consolidates it,
// process #2 (same data dir, same config, different PID) recalls it.
func TestMemConsE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("memory-consolidation e2e (real binary, two processes) skipped in -short mode")
	}

	bin := buildRouterBinary(t)
	dataDir := t.TempDir()
	cfgPath, rawAdmin, rawMem := writeMemconsConfig(t, dataDir)
	addr := freeLoopbackAddr(t)
	base := "http://" + addr

	// --- Process #1: record + consolidate ---
	p1 := startRouterProcess(t, bin, cfgPath, addr)
	t.Logf("process #1 pid=%d addr=%s (startup: %s)", p1.cmd.Process.Pid, addr, firstLine(p1.logs.String()))
	memconsEnableTransport(t, base, rawAdmin)

	sess1 := memconsInitialize(t, base, rawMem)
	if sess1 == "" {
		t.Fatal("no session id from initialize on process #1")
	}

	addResp := memconsCallTool(t, base, rawMem, sess1, "memory_add", map[string]any{
		"text": "My backend is Go and I prefer dark mode.",
	})
	if addResp["id"] == nil {
		t.Fatalf("memory_add failed on process #1: %v", addResp)
	}
	memID, _ := addResp["id"].(string)
	t.Logf("process #1 memory_add id: %s", memID)

	// Poll the observed state: facts_only must return the promoted
	// fact before we restart. Bounded at 10s; the request path
	// consolidates immediately.
	deadline := time.Now().Add(10 * time.Second)
	var factText string
	for time.Now().Before(deadline) {
		searchResp := memconsCallTool(t, base, rawMem, sess1, "memory_search", map[string]any{
			"query":      "backend",
			"facts_only": true,
		})
		if factsIf := searchResp["facts"]; factsIf != nil {
			if facts, ok := factsIf.([]interface{}); ok && len(facts) > 0 {
				factText, _ = facts[0].(map[string]any)["fact"].(string)
				if factText != "" {
					break
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if factText == "" {
		t.Fatalf("facts_only search did not return the consolidated fact within deadline (process #1 logs:\n%s)", p1.logs.String())
	}
	if !strings.Contains(factText, "backend") || !strings.Contains(factText, "Go") {
		t.Errorf("consolidated fact text %q does not contain the expected substrings", factText)
	}
	t.Logf("process #1 consolidated fact: %s", factText)

	// Raw memory is still there in process #1.
	rawSearch := memconsCallTool(t, base, rawMem, sess1, "memory_search", map[string]any{"query": "backend"})
	if rawSearch["count"] == nil || int(rawSearch["count"].(float64)) == 0 {
		t.Error("raw memory_search on process #1 returned 0 entries; raw memory should survive consolidation")
	}

	// --- Stop process #1 for real (its own graceful shutdown) ---
	pid1 := p1.cmd.Process.Pid
	p1.stopGraceful(t, rawAdmin)
	waitPortFree(t, addr)
	t.Logf("process #1 pid=%d stopped (exit state: %v)", pid1, p1.cmd.ProcessState)

	// The facts artifact is on disk in the data dir, written by
	// process #1 and left for process #2.
	factsPath := filepath.Join(dataDir, "mcp", "memory-facts.jsonl")
	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatalf("reading facts file written by process #1: %v", err)
	}
	if !strings.Contains(string(factsRaw), "backend") {
		t.Errorf("facts file %s does not contain the recorded fact: %s", factsPath, factsRaw)
	}
	t.Logf("facts file on disk after process #1 exit: %s", strings.TrimSpace(string(factsRaw)))

	// --- Process #2: same data dir, same config, NEW process ---
	p2 := startRouterProcess(t, bin, cfgPath, addr)
	t.Logf("process #2 pid=%d addr=%s (startup: %s)", p2.cmd.Process.Pid, addr, firstLine(p2.logs.String()))
	if p2.cmd.Process.Pid == pid1 {
		t.Fatalf("process #2 reused pid %d — this is not a real process restart", pid1)
	}
	memconsEnableTransport(t, base, rawAdmin)

	sess2 := memconsInitialize(t, base, rawMem)
	if sess2 == "" {
		t.Fatal("no session id from initialize on process #2")
	}

	// Recall the fact through the NEW process.
	recallResp := memconsCallTool(t, base, rawMem, sess2, "memory_search", map[string]any{
		"query":      "backend",
		"facts_only": true,
	})
	recallFacts, _ := recallResp["facts"].([]interface{})
	if len(recallFacts) == 0 {
		t.Fatalf("facts_only recall on process #2 returned no facts — the fact did not survive the process restart (process #2 logs:\n%s)", p2.logs.String())
	}
	recallText, _ := recallFacts[0].(map[string]any)["fact"].(string)
	if recallText != factText {
		t.Errorf("recalled fact %q does not match the fact recorded by process #1 %q", recallText, factText)
	}
	t.Logf("process #2 (%d) recalled fact written by process #1 (%d): %s", p2.cmd.Process.Pid, pid1, recallText)

	// --- Prove facts are independent of raw memory: clear raw, facts remain ---
	clearResp := memconsCallTool(t, base, rawMem, sess2, "memory_clear", map[string]any{})
	if clearResp["cleared"] == nil || int(clearResp["cleared"].(float64)) == 0 {
		t.Fatalf("memory_clear on process #2 did not clear raw memory: %v", clearResp)
	}
	t.Logf("cleared %d raw entries on process #2", int(clearResp["cleared"].(float64)))

	rawAfterClear := memconsCallTool(t, base, rawMem, sess2, "memory_search", map[string]any{"query": "backend"})
	if rawAfterClear["count"] != nil && int(rawAfterClear["count"].(float64)) != 0 {
		t.Errorf("raw memory_search after clear on process #2 returned %v entries, want 0", rawAfterClear["count"])
	}

	factsAfterClear := memconsCallTool(t, base, rawMem, sess2, "memory_search", map[string]any{
		"query":      "backend",
		"facts_only": true,
	})
	factsAfter, _ := factsAfterClear["facts"].([]interface{})
	if len(factsAfter) == 0 {
		t.Fatal("facts_only after raw clear on process #2 returned no facts")
	}
	if got, _ := factsAfter[0].(map[string]any)["fact"].(string); got != factText {
		t.Errorf("fact after raw clear mismatch: %q, want %q", got, factText)
	}
	t.Logf("fact survived raw clear in process #2: %s", factsAfter[0].(map[string]any)["fact"])
}

// --- in-process helpers used by memcons_wiring_guard_test.go ---
//
// The wiring guard exercises the production New() path in-process;
// these helpers post to that server through the same streamable
// transport the e2e drives over a real socket.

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

// firstLine returns the first non-empty line of s (the startup
// line a router process prints), for the process-restart evidence.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(line)
		}
	}
	return "(no output yet)"
}

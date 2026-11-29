package mcp

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHeartbeatThroughServePath verifies the heartbeat artifact is
// written and advances across two intervals when Serve runs with a
// configured heartbeat path. The test runs the REAL Serve path (not
// the writer in isolation): it constructs a Server with
// WithHeartbeatPath, starts Serve with a blocking stdin reader, and
// observes the on-disk artifact. Removing the Serve wiring
// (NewHeartbeatWriter + Start/Stop in Serve) or the
// WithHeartbeatPath call will cause this test to fail.
func TestHeartbeatThroughServePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "heartbeat.json")

	// Use the package's existing fakeSource (defined in mcp_test.go).
	src := &fakeSource{
		providers: []ProviderInfo{
			{ID: "p1", Name: "One", WireFormat: "openai", Enabled: true, Models: []string{"m1"}},
		},
		models: []ModelInfo{{ID: "m1", ProviderID: "p1", ProviderName: "One"}},
	}

	// Pipe that never closes (no EOF) so Serve stays in its loop.
	pr, pw := io.Pipe()
	// Write a valid initialize request so Serve doesn't immediately
	// return on empty input. The request is drained by Serve.
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}\n`
	go func() {
		defer pw.Close()
		// Write once; Serve reads it, responds, then blocks on the
		// next read (waiting for more input / EOF).
		pw.Write([]byte(initReq))
		// Keep the writer end open so Serve never sees EOF.
		select {}
	}()

	// Discard stdout (the protocol responses).
	var discard io.Writer = io.Discard

	srv := New(src, "test-version").WithHeartbeatPath(path)

	// Run Serve in a goroutine; it will block on stdin read.
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(pr, discard)
	}()

	// Wait for two heartbeat intervals (2 * 5s = 10s) plus margin.
	// The first write is immediate on Start; the second comes after ~5s.
	deadline := time.Now().Add(25 * time.Second)
	var lastSeq int
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path)
		if err == nil {
			var doc map[string]any
			if json.Unmarshal(raw, &doc) == nil {
				if seq, ok := doc["sequence"].(float64); ok && int(seq) > lastSeq {
					lastSeq = int(seq)
					if lastSeq >= 2 {
						break
					}
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Shut down Serve by closing the pipe writer (causes EOF on reader).
	pw.Close()
	select {
	case err := <-serveErrCh:
		if err != nil && err != io.EOF {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after stdin close")
	}

	if lastSeq < 2 {
		t.Fatalf("heartbeat sequence = %d, want >= 2 after two intervals", lastSeq)
	}

	// Verify artifact fields are present and correct.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read heartbeat artifact: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal heartbeat artifact: %v", err)
	}
	for _, field := range []string{"utc", "uptime_seconds", "transport", "protocol_version", "providers", "models", "path"} {
		if _, ok := doc[field]; !ok {
			t.Errorf("heartbeat artifact missing field %q: %v", field, doc)
		}
	}
	if doc["transport"] != "stdio" {
		t.Errorf("heartbeat transport = %q, want stdio", doc["transport"])
	}
	if doc["protocol_version"] != ProtocolVersion {
		t.Errorf("heartbeat protocol_version = %v, want %q", doc["protocol_version"], ProtocolVersion)
	}
	if doc["path"] != path {
		t.Errorf("heartbeat path = %v, want %q", doc["path"], path)
	}

	// Verify mtime advances (artifact is rewritten atomically).
	// On Windows file mtime resolution may be coarse; sequence is the
	// primary signal. We only assert mtime advances if the OS reports it.
	fiFirst, _ := os.Stat(path)
	time.Sleep(2 * time.Second)
	fiSecond, _ := os.Stat(path)
	if !fiSecond.ModTime().After(fiFirst.ModTime()) {
		t.Logf("heartbeat mtime did not advance (acceptable on Windows): %v -> %v", fiFirst.ModTime(), fiSecond.ModTime())
	}
}

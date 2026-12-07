package server

import (
	"bytes"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// countingWriter counts the Write calls it receives and keeps the bytes.
type countingWriter struct {
	mu     sync.Mutex
	writes int
	buf    bytes.Buffer
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes++
	return c.buf.Write(p)
}

func (c *countingWriter) snapshot() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writes, c.buf.String()
}

// A15 continuation: the access line is written on EVERY request, and a
// synchronous per-line write put a file syscall (plus the log.Logger
// mutex) in front of every response - measured on this host at 4,212
// req/s and a 6.24 ms p50 for a /healthz request (32-way), against
// 15,276 req/s and 1.12 ms without it.
//
// This proves the file write is BATCHED: many access lines must reach
// the destination in far fewer writes than there were lines, and every
// line must still arrive.
//
// FAILS WHEN REMOVED: write the access line straight to the
// destination again (no batching writer) and the destination receives
// one write per line - the count equals the number of lines and the
// assertion below fails.
func TestAccessLogFileWritesAreBatched(t *testing.T) {
	cw := &countingWriter{}
	srv := newTestServer(t, &fakeEngine{}, WithLogger(log.New(cw, "", 0)))
	const lines = 25
	for i := 0; i < lines; i++ {
		doReq(t, srv, http.MethodPost, "/v1/chat/completions",
			`{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`, "test-key-123")
	}
	// Closing flushes the batching writer.
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	writes, out := cw.snapshot()
	got := strings.Count(out, "method=POST")
	if got != lines {
		t.Fatalf("access lines in the log = %d, want %d (no line may be lost)", got, lines)
	}
	if writes >= lines {
		t.Fatalf("the access log reached the destination in %d writes for %d lines; the file write must be batched (want fewer writes than lines)", writes, lines)
	}
}

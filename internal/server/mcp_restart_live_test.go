package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestMCPHTTPRestartTearsDownSSESession proves POST /api/mcp/restart
// tears down a LIVE SSE session: the open GET stream ends (client reads
// EOF), subsequent POST to the session returns 404, and GET
// /api/mcp/status reports 0 SSE sessions. This is a live fail-when-
// removed test — if the restart route or its session-termination logic
// is deleted, this test fails.
func TestMCPHTTPRestartTearsDownSSESession(t *testing.T) {
	srv, keys := newMCPHTTPTestServer(t)
	enableMCPTransport(t, srv, keys.admin, "sse")
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := ts.Client()

	// Open the SSE stream (GET).
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/mcp/sse", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+keys.read)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/mcp/sse: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /api/mcp/sse: status %d, want 200: %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("GET /api/mcp/sse Content-Type = %q, want text/event-stream", ct)
	}

	// Read the endpoint event to get the session ID.
	events := make(chan sseEvent, 8)
	errs := make(chan error, 1)
	go streamEvents(t, bufio.NewReader(resp.Body), events, errs)
	ev := readSSEEventTimeout(t, events, errs, 5*time.Second)
	if ev.event != "endpoint" {
		t.Fatalf("first SSE event = %q, want endpoint", ev.event)
	}
	sessionID := strings.TrimPrefix(ev.data, "/api/mcp/sse?session_id=")
	if sessionID == ev.data || sessionID == "" {
		t.Fatalf("endpoint data = %q, want /api/mcp/sse?session_id=<id>", ev.data)
	}

	// Verify the session is live via status (1 SSE session).
	if st := mcpStatus(t, srv); st.SSE.Sessions != 1 {
		t.Fatalf("SSE sessions before restart = %d, want 1", st.SSE.Sessions)
	}

	// POST /api/mcp/restart with admin key.
	restartReq := httptest.NewRequest(http.MethodPost, "/api/mcp/restart", nil)
	restartReq.Header.Set("Authorization", "Bearer "+keys.admin)
	restartRec := httptest.NewRecorder()
	srv.ServeHTTP(restartRec, restartReq)
	if restartRec.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/restart: status %d, want 200: %s", restartRec.Code, restartRec.Body.String())
	}
	var restartResp mcpRestartResponse
	if err := json.Unmarshal(restartRec.Body.Bytes(), &restartResp); err != nil {
		t.Fatalf("restart response not JSON: %v", err)
	}
	if restartResp.SSE < 1 {
		t.Fatalf("restart sse_terminated = %d, want >= 1", restartResp.SSE)
	}

	// The SSE stream should now be closed: the next read from the
	// response body returns io.EOF (or the streamEvents goroutine
	// reports an error). We read events with a short timeout — the
	// stream should have ended.
	select {
	case <-events:
		t.Fatal("expected SSE stream to end after restart, but got another event")
	case err := <-errs:
		// Expected: the stream reader got EOF or connection closed.
		if err != io.EOF && !strings.Contains(err.Error(), "closed") {
			t.Fatalf("SSE stream error after restart = %v, want EOF or closed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE stream to end after restart")
	}

	// Subsequent POST to the terminated session must return 404.
	postReq := httptest.NewRequest(http.MethodPost, "/api/mcp/sse?session_id="+sessionID, strings.NewReader(rpcBody(1, "tools/list", "")))
	postReq.Header.Set("Authorization", "Bearer "+keys.read)
	postRec := httptest.NewRecorder()
	srv.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusNotFound {
		body, _ := io.ReadAll(postRec.Body)
		t.Fatalf("POST after restart: status %d, want 404: %s", postRec.Code, body)
	}

	// Status should now show 0 SSE sessions.
	if st := mcpStatus(t, srv); st.SSE.Sessions != 0 {
		t.Fatalf("SSE sessions after restart = %d, want 0", st.SSE.Sessions)
	}
}

package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// cursorUpstream is a fake Cursor Cloud Agents API: it records every
// request, creates an agent on POST /v1/agents, accepts follow-up runs on
// POST /v1/agents/{id}/runs, and serves a terminal result on the run
// stream. Every request is recorded so the E2E can prove what the
// upstream received on each turn.
type cursorUpstream struct {
	mu   sync.Mutex
	reqs []recordedReq
}

type recordedReq struct {
	Method string
	Path   string
	Body   string
}

func (u *cursorUpstream) record(method, path, body string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.reqs = append(u.reqs, recordedReq{method, path, body})
}

func (u *cursorUpstream) snapshot() []recordedReq {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]recordedReq, len(u.reqs))
	copy(out, u.reqs)
	return out
}

func (u *cursorUpstream) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		u.record(r.Method, r.URL.Path, string(body))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/agents":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"agent":{"id":"agent-1"},"run":{"id":"run-1"}}`)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/agents/") && strings.HasSuffix(r.URL.Path, "/runs"):
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"run":{"id":"run-2"}}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stream"):
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: result\ndata: {\"runId\":\"run-2\",\"status\":\"FINISHED\",\"text\":\"license section added\"}\n\n")
		default:
			http.Error(w, "unexpected cursor request: "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	})
}

// TestCursorFollowupE2E drives a real multi-turn conversation through the
// cursor client against a fake upstream: turn 1 creates the agent (the
// whole conversation rides in the create prompt), turn 2 follows up on
// the same agent with only the new user turn. It proves the upstream
// received the correct continuation on each turn.
func TestCursorFollowupE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	c, err := NewCursorClient(ts.URL, "sk-cursor-test")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}
	ctx := context.Background()

	// Turn 1: conversation creation. The whole conversation is the prompt.
	res1, err := c.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "add a readme"}},
	})
	if err != nil {
		t.Fatalf("turn 1 Chat: %v", err)
	}
	if res1.Content != "license section added" {
		t.Errorf("turn 1 content = %q, want %q", res1.Content, "license section added")
	}

	reqs := u.snapshot()
	var createCalls, streamCalls int
	var createBody string
	for _, r := range reqs {
		switch {
		case r.Method == http.MethodPost && r.Path == "/v1/agents":
			createCalls++
			createBody = r.Body
		case r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/stream"):
			streamCalls++
		}
	}
	if createCalls != 1 {
		t.Errorf("turn 1: expected exactly one agent create, got %d", createCalls)
	}
	if streamCalls != 1 {
		t.Errorf("turn 1: expected exactly one stream call, got %d", streamCalls)
	}
	if !strings.Contains(createBody, "add a readme") {
		t.Errorf("turn 1 create body did not carry the conversation: %s", createBody)
	}

	// Turn 2: follow-up. The upstream must see POST /v1/agents/agent-1/runs
	// carrying only the new user turn — prior messages must NOT be re-sent,
	// the agent holds them server-side.
	res2, err := c.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "add a readme"},
			{Role: "assistant", Content: "done, added README.md"},
			{Role: "user", Content: "also add a license section"},
		},
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("turn 2 ChatStream: %v", err)
	}
	if res2.Content != "license section added" {
		t.Errorf("turn 2 content = %q, want %q", res2.Content, "license section added")
	}

	reqs = u.snapshot()
	createCalls, streamCalls = 0, 0
	var followCalls int
	var followBody, followPath string
	for _, r := range reqs {
		if r.Method == http.MethodPost && r.Path == "/v1/agents" {
			createCalls++
		} else if r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs") {
			followCalls++
			followPath = r.Path
			followBody = r.Body
		} else if r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/stream") {
			streamCalls++
		}
	}
	if createCalls != 1 {
		t.Errorf("after turn 2: expected still exactly one agent create (no re-create), got %d", createCalls)
	}
	if followCalls != 1 {
		t.Errorf("turn 2: expected exactly one follow-up run call, got %d", followCalls)
	}
	if !strings.HasPrefix(followPath, "/v1/agents/agent-1/runs") {
		t.Errorf("turn 2 follow-up path = %q, want /v1/agents/agent-1/runs (resume turn 1's agent)", followPath)
	}
	if !strings.Contains(followBody, `"text":"also add a license section"`) {
		t.Errorf("turn 2 follow-up body did not carry the new turn: %s", followBody)
	}
	if strings.Contains(followBody, "add a readme") || strings.Contains(followBody, "done, added README.md") {
		t.Errorf("turn 2 follow-up body carried prior turns the agent already holds: %s", followBody)
	}
	if streamCalls != 2 {
		t.Errorf("expected two stream calls total (one per turn), got %d", streamCalls)
	}
}

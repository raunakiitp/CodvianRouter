package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// cursorUpstream is a fake Cursor Cloud Agents API: it records every
// request, creates an agent on POST /v1/agents, accepts follow-up runs on
// POST /v1/agents/{id}/runs, and serves a terminal result on the run
// stream. Every request is recorded so the E2E can prove what the
// upstream received on each turn.
type cursorUpstream struct {
	mu       sync.Mutex
	reqs     []recordedReq
	agentSeq int
}

type recordedReq struct {
	Method string
	Path   string
	Body   string
	// Headers of interest recorded per request so the E2E can prove auth
	// headers and adapter-added headers reach the upstream on every path.
	Authz      string
	XCursorKey string
	XAdapter   string
}

func (u *cursorUpstream) record(method, path, body, authz, xCursorKey, xAdapter string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.reqs = append(u.reqs, recordedReq{method, path, body, authz, xCursorKey, xAdapter})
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
		u.record(r.Method, r.URL.Path, string(body),
			r.Header.Get("Authorization"), r.Header.Get("X-Cursor-Key"), r.Header.Get("X-Adapter"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"items":[{"id":"composer-2"},{"id":"composer-1"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/agents":
			u.agentSeq++
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"agent":{"id":"agent-%d"},"run":{"id":"run-%d"}}`, u.agentSeq, u.agentSeq)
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
	c, err := NewCursorClient(ts.URL, "«redacted:sk-…»")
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

// TestCursorFollowupE2E_Encoding tests that follow-up text is properly
// JSON-encoded (quotes, newlines, backslashes) when sent to the upstream.
// The upstream receives the exact text without double-encoding.
func TestCursorFollowupE2E_Encoding(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	c, err := NewCursorClient(ts.URL, "sk-test")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}
	ctx := context.Background()

	// Turn 1: create agent
	_, err = c.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "initial"}},
	})
	if err != nil {
		t.Fatalf("turn 1 Chat: %v", err)
	}

	// Turn 2: follow-up with special characters
	// The text contains: quote ", newline \n, backslash \
	specialText := `say "hello\nworld\"`
	_, err = c.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "initial"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: specialText},
		},
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("turn 2 ChatStream: %v", err)
	}

	reqs := u.snapshot()
	var followBody string
	for _, r := range reqs {
		if r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs") {
			followBody = r.Body
			break
		}
	}
	if followBody == "" {
		t.Fatal("no follow-up /runs request recorded")
	}
	// Parse the follow-up body to verify the text is JSON-encoded exactly once.
	var fup struct {
		Prompt struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(followBody), &fup); err != nil {
		t.Fatalf("follow-up body is not valid JSON: %v: %s", err, followBody)
	}
	if fup.Prompt.Text != specialText {
		t.Errorf("follow-up decoded text = %q, want %q", fup.Prompt.Text, specialText)
	}
}

// TestCursorFreshConversationE2E tests that a fresh conversation (history
// that diverges from the history the client last served) creates a new agent
// instead of silently following up on the previous one.
// Arm 1: same conversation turn 2 -> /runs on the same agent.
// Arm 2: fresh client, new conversation -> new POST /v1/agents, never /runs
// on the old agent.
// Arm 3: SAME client as arm 1, divergent history (not a cold client) -> new
// POST /v1/agents with no /runs on the old agent.
func TestCursorFreshConversationE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()

	// --- Arm 1: same conversation continues on same agent ---
	c1, err := NewCursorClient(ts.URL, "sk-test-1")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}
	ctx := context.Background()

	_, err = c1.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "turn 1"}},
	})
	if err != nil {
		t.Fatalf("arm1 turn1: %v", err)
	}

	_, err = c1.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "turn 1"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "turn 2 same"},
		},
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("arm1 turn2: %v", err)
	}

	reqs := u.snapshot()
	var createCalls1, followCalls1 int
	for _, r := range reqs {
		if r.Method == http.MethodPost && r.Path == "/v1/agents" {
			createCalls1++
		} else if r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs") {
			followCalls1++
		}
	}
	if createCalls1 != 1 {
		t.Errorf("arm1: expected 1 agent create, got %d", createCalls1)
	}
	if followCalls1 != 1 {
		t.Errorf("arm1: expected 1 follow-up /runs, got %d", followCalls1)
	}

	// --- Arm 2: fresh conversation (different history) creates new agent ---
	// Use a different client to simulate a fresh conversation without state.
	c2, err := NewCursorClient(ts.URL, "sk-test-2")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}

	_, err = c2.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "completely different start"}},
	})
	if err != nil {
		t.Fatalf("arm2 turn1: %v", err)
	}

	reqs = u.snapshot()
	var createCalls2 int
	for _, r := range reqs {
		if r.Method == http.MethodPost && r.Path == "/v1/agents" {
			createCalls2++
		}
	}
	// Should have created 2 agents total (one per client)
	if createCalls2 != 2 {
		t.Errorf("arm2: expected 2 agent creates (fresh conversation), got %d", createCalls2)
	}

	// Verify arm2 turn 2 follows up on the NEW agent (agent-2), not the old one
	_, err = c2.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "completely different start"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "turn 2 fresh"},
		},
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("arm2 turn2: %v", err)
	}

	reqs = u.snapshot()
	var createCalls3, followCalls3 int
	var followPath3 string
	for _, r := range reqs {
		if r.Method == http.MethodPost && r.Path == "/v1/agents" {
			createCalls3++
		} else if r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs") {
			followCalls3++
			followPath3 = r.Path
		}
	}
	if createCalls3 != 2 {
		t.Errorf("arm2 after turn2: expected still 2 agent creates, got %d", createCalls3)
	}
	if followCalls3 != 2 {
		t.Errorf("arm2 after turn2: expected 2 follow-up /runs total, got %d", followCalls3)
	}
	// The follow-up should be on agent-2 (the fresh conversation's agent)
	if !strings.HasPrefix(followPath3, "/v1/agents/agent-2/runs") {
		t.Errorf("arm2 follow-up path = %q, want /v1/agents/agent-2/runs (fresh conversation's agent)", followPath3)
	}

	// --- Arm 3: same client, divergent history (not a cold client) ---
	// c1 already served arm 1's conversation on agent-1. Send a history that
	// diverges from that served prefix (an added system prompt), so the
	// continuation check must fail even though the client object is the same
	// one that served agent-1 — a cold client is not needed to get a fresh
	// conversation. The client must create a new agent and never replay
	// /runs on agent-1.
	counts := func() (creates, follows, oldAgentFollows int, lastFollowPath string) {
		for _, r := range u.snapshot() {
			switch {
			case r.Method == http.MethodPost && r.Path == "/v1/agents":
				creates++
			case r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs"):
				follows++
				lastFollowPath = r.Path
				if r.Path == "/v1/agents/agent-1/runs" {
					oldAgentFollows++
				}
			}
		}
		return creates, follows, oldAgentFollows, lastFollowPath
	}

	createsBefore, followsBefore, oldBefore, _ := counts()

	diverged := []Message{
		{Role: "system", Content: "you are a different assistant"},
		{Role: "user", Content: "turn 1"},
		{Role: "assistant", Content: "ok"},
		{Role: "user", Content: "turn 2 same"},
		{Role: "user", Content: "turn 3 after divergence"},
	}
	if _, err := c1.ChatStream(ctx, ChatRequest{Model: "composer-2", Messages: diverged}, func(string) error { return nil }); err != nil {
		t.Fatalf("arm3 turn1 (same client, divergent history): %v", err)
	}

	createsAfter, followsAfter, oldAfter, _ := counts()
	if createsAfter != createsBefore+1 {
		t.Errorf("arm3: expected exactly one new agent create for the divergent history, got %d creates (was %d)", createsAfter, createsBefore)
	}
	if followsAfter != followsBefore {
		t.Errorf("arm3: expected no follow-up /runs for the divergent history, follows went %d -> %d", followsBefore, followsAfter)
	}
	if oldAfter != oldBefore {
		t.Errorf("arm3: /runs on the old agent agent-1 went from %d to %d; a divergent history must not follow up on it", oldBefore, oldAfter)
	}

	// Turn 2 of the divergent conversation: the new agent is resumed, and the
	// old agent still sees no /runs.
	_, err = c1.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: append(append([]Message{}, diverged...),
			Message{Role: "assistant", Content: "ok"},
			Message{Role: "user", Content: "turn 4 after divergence"},
		),
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("arm3 turn2 (continue the new agent): %v", err)
	}

	createsFinal, followsFinal, oldFinal, lastFollowPath := counts()
	if createsFinal != createsAfter {
		t.Errorf("arm3 turn2: expected no further agent create, creates went %d -> %d", createsAfter, createsFinal)
	}
	if followsFinal != followsAfter+1 {
		t.Errorf("arm3 turn2: expected exactly one follow-up on the new agent, follows went %d -> %d", followsAfter, followsFinal)
	}
	if lastFollowPath != "/v1/agents/agent-3/runs" {
		t.Errorf("arm3 turn2 follow-up path = %q, want /v1/agents/agent-3/runs (the new agent)", lastFollowPath)
	}
	if oldFinal != oldBefore {
		t.Errorf("arm3: /runs on the old agent agent-1 changed from %d to %d; a divergent history must never follow up on it", oldBefore, oldFinal)
	}
}

// TestCursorProductionPathE2E drives a two-turn conversation through the
// production NewClient factory path (WithWireFormat(WireFormatCursor)),
// proving turn 2 reaches /v1/agents/{id}/runs via the factory-wired cursor
// client. This is the bite test: removing the WireFormatCursor NewClient
// case makes this test FAIL (exit 1); restoring it makes it PASS (exit 0).
func TestCursorProductionPathE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	client, err := NewClient(ts.URL, "sk-factory",
		WithWireFormat(WireFormatCursor),
		WithAllowPrivateDestinations(true),
	)
	if err != nil {
		t.Fatalf("NewClient(cursor): %v", err)
	}
	ctx := context.Background()

	// Turn 1: create agent
	res1, err := client.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "factory turn 1"}},
	})
	if err != nil {
		t.Fatalf("turn 1 Chat: %v", err)
	}
	if res1.Content != "license section added" {
		t.Errorf("turn 1 content = %q, want %q", res1.Content, "license section added")
	}

	reqs := u.snapshot()
	var createCalls int
	for _, r := range reqs {
		if r.Method == http.MethodPost && r.Path == "/v1/agents" {
			createCalls++
		}
	}
	if createCalls != 1 {
		t.Errorf("turn 1: expected exactly one agent create via factory, got %d", createCalls)
	}

	// Turn 2: follow-up must reach /v1/agents/agent-1/runs
	res2, err := client.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "factory turn 1"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "factory turn 2"},
		},
	}, func(string) error { return nil })
	if err != nil {
		t.Fatalf("turn 2 ChatStream: %v", err)
	}
	if res2.Content != "license section added" {
		t.Errorf("turn 2 content = %q, want %q", res2.Content, "license section added")
	}

	reqs = u.snapshot()
	var followCalls int
	var followPath string
	for _, r := range reqs {
		if r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs") {
			followCalls++
			followPath = r.Path
		}
	}
	if followCalls != 1 {
		t.Errorf("turn 2: expected exactly one follow-up /runs via factory, got %d", followCalls)
	}
	if !strings.HasPrefix(followPath, "/v1/agents/agent-1/runs") {
		t.Errorf("turn 2 follow-up path = %q, want /v1/agents/agent-1/runs via factory", followPath)
	}
}

// TestCursorListModelsE2E proves ListModels hits GET /v1/models and returns
// items[].id (guardian item #1). Neutralise: blank the ListModels body or
// make /v1/models 404 -> the test fails; restore -> passes.
func TestCursorListModelsE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	c, err := NewCursorClient(ts.URL, "sk-test")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}
	ctx := context.Background()
	models, err := c.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0] != "composer-2" || models[1] != "composer-1" {
		t.Errorf("ListModels = %v, want [composer-2 composer-1]", models)
	}
	reqs := u.snapshot()
	var modelCalls int
	for _, r := range reqs {
		if r.Method == http.MethodGet && r.Path == "/v1/models" {
			modelCalls++
		}
	}
	if modelCalls != 1 {
		t.Errorf("expected exactly one GET /v1/models, got %d", modelCalls)
	}
}

// TestCursorListModelsItemsFirstE2E is the bite test for guardian item #1:
// it mocks Cursor's documented items[].id shape and asserts ListModels
// returns both ids. If production code reverts to data-only parsing, this
// test FAILS (exit 1); restore items-first parsing -> exit 0.
func TestCursorListModelsItemsFirstE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	c, err := NewCursorClient(ts.URL, "sk-test")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}
	ctx := context.Background()
	models, err := c.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0] != "composer-2" || models[1] != "composer-1" {
		t.Errorf("ListModels = %v, want [composer-2 composer-1]", models)
	}
}

// TestCursorAuthHeadersE2E proves authHeaders are forwarded on all three
// cursor paths (create /v1/agents, follow-up /v1/agents/{id}/runs, stream)
// and on ListModels (guardian item #2). Neutralise: drop applyAuth from a
// path -> its request lacks X-Cursor-Key and this test fails; restore -> passes.
func TestCursorAuthHeadersE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	c := &cursorClient{
		baseURL:     strings.TrimRight(ts.URL, "/"),
		apiKey:      "sk-test",
		http:        &http.Client{Timeout: 120 * time.Second},
		authHeaders: map[string]string{"X-Cursor-Key": "token-123"},
		agents:      map[string]string{},
		convs:       map[string]*cursorConversation{},
	}
	ctx := context.Background()

	// ListModels path.
	if _, err := c.ListModels(ctx); err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	// Turn 1: create path.
	if _, err := c.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "create me"}},
	}); err != nil {
		t.Fatalf("turn 1 Chat: %v", err)
	}
	// Turn 2: follow-up (runs) + stream paths.
	if _, err := c.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "create me"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "follow up"},
		},
	}, func(string) error { return nil }); err != nil {
		t.Fatalf("turn 2 ChatStream: %v", err)
	}

	reqs := u.snapshot()
	var models, create, runs, stream int
	for _, r := range reqs {
		switch {
		case r.Method == http.MethodGet && r.Path == "/v1/models":
			models++
		case r.Method == http.MethodPost && r.Path == "/v1/agents":
			create++
		case r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/v1/agents/") && strings.HasSuffix(r.Path, "/runs"):
			runs++
		case r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/stream"):
			stream++
		}
		if r.XCursorKey != "token-123" {
			t.Errorf("%s %s: X-Cursor-Key = %q, want token-123 (authHeaders not forwarded)", r.Method, r.Path, r.XCursorKey)
		}
		if r.Method == http.MethodPost && r.Path == "/v1/agents" && strings.Contains(r.Body, "Authorization") {
			t.Errorf("%s %s: body leaked Authorization header into JSON body: %s", r.Method, r.Path, r.Body)
		}
	}
	if models != 1 || create != 1 || runs != 1 || stream != 2 {
		t.Errorf("path counts: models=%d create=%d runs=%d stream=%d, want 1 1 1 2", models, create, runs, stream)
	}
}

// TestCursorSetHTTPAdapterE2E proves setHTTPAdapter rewrites outgoing
// requests on every cursor path (guardian item #3). Neutralise: drop the
// adapted() call from post/runStream -> X-Adapter missing and this test
// fails; restore -> passes.
func TestCursorSetHTTPAdapterE2E(t *testing.T) {
	u := &cursorUpstream{}
	ts := httptest.NewServer(u.handler())
	defer ts.Close()
	c := &cursorClient{
		baseURL:    strings.TrimRight(ts.URL, "/"),
		apiKey:     "sk-test",
		http:       &http.Client{Timeout: 120 * time.Second},
		providerID: "cursor",
		httpAdapter: func(ctx context.Context, providerID string, req *http.Request) (*http.Request, error) {
			if providerID != "cursor" {
				return nil, errors.New("cursor adapter: wrong provider id")
			}
			req.Header.Set("X-Adapter", "applied")
			return req, nil
		},
		agents: map[string]string{},
		convs:  map[string]*cursorConversation{},
	}
	ctx := context.Background()
	if _, err := c.ListModels(ctx); err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if _, err := c.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "create me"}},
	}); err != nil {
		t.Fatalf("turn 1 Chat: %v", err)
	}
	if _, err := c.ChatStream(ctx, ChatRequest{
		Model: "composer-2",
		Messages: []Message{
			{Role: "user", Content: "create me"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "follow up"},
		},
	}, func(string) error { return nil }); err != nil {
		t.Fatalf("turn 2 ChatStream: %v", err)
	}
	reqs := u.snapshot()
	var paths int
	for _, r := range reqs {
		if r.XAdapter != "applied" {
			t.Errorf("%s %s: X-Adapter = %q, want applied (adapter not wired)", r.Method, r.Path, r.XAdapter)
		}
		if r.Method == http.MethodGet && r.Path == "/v1/models" ||
			(r.Method == http.MethodPost && (r.Path == "/v1/agents" || strings.HasSuffix(r.Path, "/runs"))) ||
			(r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/stream")) {
			paths++
		}
	}
	if paths != 5 {
		t.Errorf("expected 5 cursor-path requests (models, agents, runs, 2x stream), got %d", paths)
	}
}

// TestCursorFailedCreateRecoveryE2E proves a failed agent create does not
// wedge retries into POST /v1/agents//runs (guardian item #4). The first
// create fails (upstream 500); a retry of the same turn must re-create the
// agent (two POST /v1/agents total) and never POST /v1/agents//runs with an
// empty id. Neutralise: remove the empty-agentID guard -> the retry hits
// /v1/agents//runs (404 here) and this test fails; restore -> passes.
func TestCursorFailedCreateRecoveryE2E(t *testing.T) {
	ctx := context.Background()
	type failUpstream struct {
		mu          sync.Mutex
		createCalls int
		paths       []string
	}
	fu := &failUpstream{}
	fsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fu.mu.Lock()
		fu.createCalls++
		fu.paths = append(fu.paths, r.URL.Path)
		n := fu.createCalls
		fu.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		_ = body
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/agents" && n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, `{"error":"create failed"}`)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/agents" {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"agent":{"id":"agent-recovered"},"run":{"id":"run-1"}}`)
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/agents/") && strings.HasSuffix(r.URL.Path, "/runs") {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"run":{"id":"run-2"}}`)
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: result\ndata: {\"runId\":\"run-2\",\"status\":\"FINISHED\",\"text\":\"done\"}\n\n")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer fsrv.Close()

	fc, err := NewCursorClient(fsrv.URL, "sk-test")
	if err != nil {
		t.Fatalf("NewCursorClient: %v", err)
	}

	// First call: create fails -> error returned, no /runs call.
	if _, err := fc.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "turn 1"}},
	}); err == nil {
		t.Fatal("expected create failure to surface")
	}

	// Retry the same turn: must re-create the agent (createCalls -> 2) and
	// then follow up on the recovered agent, never POST /v1/agents//runs.
	if _, err := fc.Chat(ctx, ChatRequest{
		Model:    "composer-2",
		Messages: []Message{{Role: "user", Content: "turn 1"}},
	}); err != nil {
		t.Fatalf("retry Chat: %v", err)
	}

	var createCalls int
	for _, p := range fu.paths {
		if p == "/v1/agents" {
			createCalls++
		}
	}
	if createCalls != 2 {
		t.Errorf("expected exactly 2 agent creates (failed + recovered), got %d", createCalls)
	}
	for _, p := range fu.paths {
		if p == "/v1/agents//runs" {
			t.Errorf("retry followed up on an empty agent id: POST %s (wedge not recovered)", p)
		}
	}
}

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/translate"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// cursorClient speaks Cursor's Cloud Agents API (the documented surface at
// api.cursor.com: POST /v1/agents to create an agent, POST
// /v1/agents/{id}/runs to follow up on an existing agent's conversation,
// GET /v1/agents/{id}/runs/{runId}/stream for the run's SSE events).
//
// Cursor is an agent-orchestration surface, not a chat-completions API:
// the agent holds the conversation server-side, so a follow-up turn sends
// only the new user turn. This client consumes the translate registry's
// openai -> cursor pair:
//   - ConvertCursorCreateRequest (Pair.Request) for conversation creation
//   - TranslateFollowup (Pair.Followup / ConvertCursorFollowupRequest) for follow-up turns
//   - ConvertCursorRunResult      (Pair.Response)     for the terminal run result
//   - TranslateCursorStream       (Pair.Stream)       for the run's SSE stream
//
// It is wire-level only: there is no Cursor credential flow here (no OAuth,
// no API-key minting). The API key is sent as a Bearer token on every
// request exactly as configured.
//
// Conversation state: the client keys the last-created cursor agent by
// model. A follow-up turn for the same model resumes that agent and posts
// only the new user turn to /v1/agents/{id}/runs. One live conversation
// per (client, model): separate conversations for the same model require
// separate clients, because the chat request carries no conversation id
// the router could resume on. That limit is stated, not hidden.
type cursorClient struct {
	baseURL string
	apiKey  string
	http    *http.Client

	mu     sync.Mutex
	agents map[string]string // model -> last created cursor agent id
}

// NewCursorClient builds a client for Cursor's Cloud Agents API at baseURL
// (e.g. https://api.cursor.com). apiKey is sent as Bearer on every request.
func NewCursorClient(baseURL, apiKey string) (*cursorClient, error) {
	if strings.TrimSpace(baseURL) == "" {
		return nil, errors.New("cursor: base URL is required")
	}
	return &cursorClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 120 * time.Second},
		agents:  map[string]string{},
	}, nil
}

// Chat performs one non-streaming cursor completion: create the agent on
// the first turn for the model, follow up on the agent on later turns,
// then read the run's stream to its terminal result.
func (c *cursorClient) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	return c.chat(ctx, req, false, nil)
}

// ChatStream performs one cursor completion, calling onDelta for each
// assistant text delta in order.
func (c *cursorClient) ChatStream(ctx context.Context, req ChatRequest, onDelta func(string) error) (*ChatResponse, error) {
	return c.chat(ctx, req, true, onDelta)
}

// ListModels reports no models: Cursor's documented surface has no
// OpenAI-shaped model list (/v1/models does not exist there), so the
// client advertises nothing instead of inventing models. The router
// advertises models through its own catalog.
func (c *cursorClient) ListModels(context.Context) ([]string, error) {
	return nil, nil
}

// TestKey has no standalone endpoint to hit on the agents surface: the key
// is sent on every request and a failed request reports it honestly.
func (c *cursorClient) TestKey(context.Context) error {
	return nil
}

func (c *cursorClient) chat(ctx context.Context, req ChatRequest, stream bool, onDelta func(string) error) (*ChatResponse, error) {
	last := lastUserText(req.Messages)
	if last == "" {
		return nil, errors.New("cursor: the request must end with a user turn")
	}

	c.mu.Lock()
	agentID, have := c.agents[req.Model]
	c.mu.Unlock()

	var runID string
	if !have {
		// Turn 1 of this conversation: create the agent carrying the whole
		// conversation as the prompt, through the registered pair's
		// Request converter.
		create, err := translate.ConvertCursorCreateRequest(wire.ChatCompletionRequest{
			Model:    req.Model,
			Messages: reqMessages(req.Messages),
		})
		if err != nil {
			return nil, err
		}
		createBody := create
		resp, err := c.post(ctx, "agents", createBody)
		if err != nil {
			return nil, err
		}
		var created translate.CursorAgentCreateResponse
		if err := json.Unmarshal(resp, &created); err != nil {
			return nil, fmt.Errorf("cursor: decode create response: %w", err)
		}
		if created.Agent.ID == "" {
			return nil, errors.New("cursor: create response named no agent")
		}
		c.mu.Lock()
		c.agents[req.Model] = created.Agent.ID
		c.mu.Unlock()
		agentID = created.Agent.ID
		runID = created.Run.ID
	} else {
		// Follow-up turn: resume the agent and send only the new user
		// turn through the pair's Followup converter -- this pair's
		// production caller.
		follow, err := translate.TranslateFollowup(translate.FormatOpenAI, translate.FormatCursor, wire.ChatCompletionRequest{
			Model:    req.Model,
			Messages: []wire.ChatMessage{{Role: "user", Content: wireMessageText(last).Content}},
		})
		if err != nil {
			return nil, err
		}
		followBody := follow.(*translate.CursorAgentFollowupRequest)
		resp, err := c.post(ctx, "agents/"+agentID+"/runs", followBody)
		if err != nil {
			return nil, err
		}
		var run struct {
			Run translate.CursorRun `json:"run"`
		}
		if err := json.Unmarshal(resp, &run); err != nil {
			return nil, fmt.Errorf("cursor: decode follow-up run response: %w", err)
		}
		if run.Run.ID == "" {
			return nil, errors.New("cursor: follow-up response named no run")
		}
		runID = run.Run.ID
	}

	res, err := c.runStream(ctx, agentID, runID, req.Model, stream, onDelta)
	if err != nil {
		return nil, err
	}
	return &ChatResponse{
		Content:      res.Content,
		Model:        req.Model,
		FinishReason: res.FinishReason,
	}, nil
}

// lastUserText returns the text of the last message when it is a user
// turn, and "" otherwise. A follow-up may only carry the new user turn.
func lastUserText(msgs []Message) string {
	if len(msgs) == 0 {
		return ""
	}
	last := msgs[len(msgs)-1]
	if last.Role != "user" {
		return ""
	}
	return last.Content
}

// reqMessages copies the request's messages into wire chat messages.
// wire.Content is JSON-encoded, so plain text becomes a JSON string.
func reqMessages(msgs []Message) []wire.ChatMessage {
	out := make([]wire.ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		encoded, err := json.Marshal(m.Content)
		if err != nil {
			encoded = []byte(`""`)
		}
		out = append(out, wire.ChatMessage{Role: m.Role, Content: encoded})
	}
	return out
}

// wireMessageText wraps plain text as a JSON-string wire message.
func wireMessageText(text string) wire.ChatMessage {
	return wire.ChatMessage{Role: "user", Content: json.RawMessage(`"` + text + `"`)}
}

// post JSON-encodes body, POSTs it to {baseURL}/v1/segment, and returns
// the response body. Non-2xx answers an *UpstreamError.
func (c *cursorClient) post(ctx context.Context, segment string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/"+segment, strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: string(out),
			Retryable: resp.StatusCode == 429 || resp.StatusCode >= 500}
	}
	return out, nil
}

// runStream GETs the run's SSE stream and translates it into OpenAI
// chunks, streaming deltas through onDelta when non-nil.
func (c *cursorClient) runStream(ctx context.Context, agentID, runID, model string, stream bool, onDelta func(string) error) (*wire.StreamResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/v1/agents/"+agentID+"/runs/"+runID+"/stream", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out, _ := io.ReadAll(resp.Body)
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: string(out),
			Retryable: resp.StatusCode == 429 || resp.StatusCode >= 500}
	}
	emit := func(chunk wire.ChatChunk) error {
		if !stream {
			return nil
		}
		if len(chunk.Choices) == 0 || chunk.Choices[0].Delta.Content == "" {
			return nil
		}
		return onDelta(chunk.Choices[0].Delta.Content)
	}
	res, err := translate.TranslateCursorStream(resp.Body, model, emit)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

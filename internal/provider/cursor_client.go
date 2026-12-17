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
//
// Fresh-conversation detection: the client compares each incoming
// request's message history exactly (role + content) against the history
// it last served. If the served history is a prefix of the incoming
// history, the conversation continues on the same agent; otherwise a new
// agent is created. This prevents silently following up on a stale agent
// when the user starts a new chat.
type cursorClient struct {
	baseURL    string
	apiKey     string
	http       *http.Client
	customHTTP bool
	// authHeaders, when non-nil, are the exact auth headers resolved by
	// the catalog for this client (nil means the legacy Bearer default).
	authHeaders map[string]string
	// providerID and httpAdapter are set by the registry via setHTTPAdapter
	// (CHECKLIST 201); ad-hoc clients carry "" and nil.
	providerID  string
	httpAdapter HTTPAdapterFunc

	mu     sync.Mutex
	agents map[string]string              // model -> last created cursor agent id
	convs  map[string]*cursorConversation // model -> conversation state (agentID + history)
}

type cursorConversation struct {
	agentID string
	history []Message
}

// NewCursorClient builds a client for Cursor's Cloud Agents API at baseURL
// (e.g. https://api.cursor.com). apiKey is sent as Bearer on every request
// unless authHeaders are supplied via newCursorClientWithTransport.
func NewCursorClient(baseURL, apiKey string) (*cursorClient, error) {
	if strings.TrimSpace(baseURL) == "" {
		return nil, errors.New("cursor: base URL is required")
	}
	return &cursorClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 120 * time.Second},
		agents:  map[string]string{},
		convs:   map[string]*cursorConversation{},
	}, nil
}

// newCursorClientWithTransport builds a cursorClient using an existing
// http.Client (already configured with TFO/egress transport and auth headers
// via WithAuthHeaders). This is the production factory path from NewClient.
func newCursorClientWithTransport(baseURL, apiKey string, httpClient *http.Client, customHTTP bool, authHeaders map[string]string) *cursorClient {
	return &cursorClient{
		baseURL:     strings.TrimRight(baseURL, "/"),
		apiKey:      apiKey,
		http:        httpClient,
		customHTTP:  customHTTP,
		authHeaders: authHeaders,
		agents:      map[string]string{},
		convs:       map[string]*cursorConversation{},
	}
}

// setHTTPAdapter attaches the plugin provider-adapter hook to this client
// (registry only, CHECKLIST 201). The adapter rewrites each outgoing
// request after auth headers are applied; an error fails closed.
func (c *cursorClient) setHTTPAdapter(providerID string, fn HTTPAdapterFunc) {
	c.providerID = providerID
	c.httpAdapter = fn
}

// applyAuth sets the exact auth headers on req: the catalog-resolved
// authHeaders when non-nil (no Bearer default), otherwise the legacy
// Authorization: Bearer apiKey.
func (c *cursorClient) applyAuth(req *http.Request) {
	if c.authHeaders != nil {
		for k, v := range c.authHeaders {
			req.Header.Set(k, v)
		}
		return
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

// adapted clones req through the httpAdapter when one is installed, failing
// closed on error (the unadapted request is never sent).
func (c *cursorClient) adapted(ctx context.Context, req *http.Request) (*http.Request, error) {
	if c.httpAdapter == nil {
		return req, nil
	}
	adapted, err := c.httpAdapter(ctx, c.providerID, req)
	if err != nil {
		return nil, err
	}
	if adapted == nil {
		return nil, errors.New("cursor: provider adapter returned a nil request")
	}
	return adapted, nil
}

// attachPoolTransport swaps this client's transport for a warm pooled
// one (see internal/provider/pool.go). It is a no-op for a client
// built with a custom HTTP client (WithHTTPClient): the caller owns
// that transport and the router must not replace it.
func (c *cursorClient) attachPoolTransport(rt http.RoundTripper) {
	if c.customHTTP {
		return
	}
	c.http.Transport = rt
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

// ListModels returns the model IDs from GET /v1/models (items[].id).
// Cursor's Cloud Agents API lists the models the key can use; the router
// also advertises models through its own catalog, but this surface is
// real and the client must not pretend it does not exist.
func (c *cursorClient) ListModels(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	c.applyAuth(req)
	req, err = c.adapted(ctx, req)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out, _ := io.ReadAll(resp.Body)
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: string(out)}
	}
	var m struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		// data[] is accepted only as a fallback; items[] is parsed first
		// so Cursor's documented shape is honoured.
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, fmt.Errorf("cursor: decode models list: %w", err)
	}
	out := make([]string, 0, len(m.Items))
	for _, d := range m.Items {
		if d.ID != "" {
			out = append(out, d.ID)
		}
	}
	if len(out) == 0 {
		for _, d := range m.Data {
			if d.ID != "" {
				out = append(out, d.ID)
			}
		}
	}
	return out, nil
}

// TestKey probes the authenticated agents-surface endpoint (GET /v1/agents)
// to verify the API key. A 2xx response means the key is valid; 401/403
// means the key is rejected; any other status (including 404 if the
// endpoint doesn't exist) returns a typed "cannot verify" error rather
// than unconditional nil, so the registry add path reports an honest result.
func (c *cursorClient) TestKey(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/agents", nil)
	if err != nil {
		return err
	}
	c.applyAuth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("cursor: key rejected (%d)", resp.StatusCode)
	default:
		// Endpoint may not exist (404) or not implemented (405); cannot
		// verify the key against the agents surface without inventing a
		// request. Return a typed error so the registry records an honest
		// failure instead of claiming the key is valid.
		return &CursorKeyUnverifiableError{StatusCode: resp.StatusCode}
	}
}

// CursorKeyUnverifiableError is returned by TestKey when the agents-surface
// probe endpoint exists but cannot confirm key validity (e.g. 404/405).
// It is NOT a valid key; the registry treats it as a test failure.
type CursorKeyUnverifiableError struct {
	StatusCode int
}

func (e *CursorKeyUnverifiableError) Error() string {
	return fmt.Sprintf("cursor: cannot verify key (agents probe status %d)", e.StatusCode)
}

// IsCursorKeyUnverifiable reports whether err is a CursorKeyUnverifiableError.
func IsCursorKeyUnverifiable(err error) bool {
	_, ok := err.(*CursorKeyUnverifiableError)
	return ok
}

func (c *cursorClient) chat(ctx context.Context, req ChatRequest, stream bool, onDelta func(string) error) (*ChatResponse, error) {
	last := lastUserText(req.Messages)
	if last == "" {
		return nil, errors.New("cursor: the request must end with a user turn")
	}

	// Compare the incoming conversation history against the last served
	// history to detect fresh conversations. The comparison covers the full
	// message list (roles and content) so a divergence in system prompt, user
	// turns, or assistant replies is detected. The last served history must be
	// a prefix of the incoming history for a continuation; otherwise a new
	// agent is created.

	c.mu.Lock()
	conv, haveConv := c.convs[req.Model]
	var agentID string
	var followUp bool
	if haveConv {
		// Check if the last served history is a prefix of the incoming history
		if len(req.Messages) >= len(conv.history) && slicesEqual(req.Messages[:len(conv.history)], conv.history) {
			agentID = conv.agentID
			followUp = true
		}
	}
	if !haveConv || !followUp {
		// Fresh conversation: create a new agent
		followUp = false
		conv = &cursorConversation{
			agentID: "",
			history: req.Messages,
		}
		c.convs[req.Model] = conv
	} else {
		// Same conversation: update history to the new full history
		conv.history = req.Messages
	}
	c.mu.Unlock()

	var runID string
	if !followUp {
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
			// Failed create: drop the half-baked conversation so a retry
			// re-creates the agent instead of following up on an empty id
			// (POST /v1/agents//runs). Never leave a conv with agentID="".
			c.mu.Lock()
			delete(c.convs, req.Model)
			delete(c.agents, req.Model)
			c.mu.Unlock()
			return nil, err
		}
		var created translate.CursorAgentCreateResponse
		if err := json.Unmarshal(resp, &created); err != nil {
			c.mu.Lock()
			delete(c.convs, req.Model)
			delete(c.agents, req.Model)
			c.mu.Unlock()
			return nil, fmt.Errorf("cursor: decode create response: %w", err)
		}
		if created.Agent.ID == "" {
			c.mu.Lock()
			delete(c.convs, req.Model)
			delete(c.agents, req.Model)
			c.mu.Unlock()
			return nil, errors.New("cursor: create response named no agent")
		}
		c.mu.Lock()
		conv.agentID = created.Agent.ID
		c.agents[req.Model] = created.Agent.ID
		agentID = created.Agent.ID
		c.mu.Unlock()
		runID = created.Run.ID
	} else {
		// Follow-up turn: resume the agent and send only the new user
		// turn through the pair's Followup converter -- this pair's
		// production caller.
		if agentID == "" {
			return nil, errors.New("cursor: no agent to follow up on")
		}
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
// It uses json.Marshal to properly escape quotes, newlines, backslashes, etc.
func wireMessageText(text string) wire.ChatMessage {
	encoded, err := json.Marshal(text)
	if err != nil {
		encoded = []byte(`""`)
	}
	return wire.ChatMessage{Role: "user", Content: json.RawMessage(encoded)}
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
	c.applyAuth(req)
	req, err = c.adapted(ctx, req)
	if err != nil {
		return nil, err
	}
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
	c.applyAuth(req)
	req, err = c.adapted(ctx, req)
	if err != nil {
		return nil, err
	}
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

// slicesEqual compares two message slices for exact equality.
func slicesEqual(a, b []Message) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Content != b[i].Content {
			return false
		}
	}
	return true
}

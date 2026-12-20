package server

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// TestB18KeyRoutingOverrideE2E proves the complete stored-key path:
//
//   - an operator stores a model-specific routing override on one key;
//   - the override is persisted in the config file;
//   - GET /dashboard/keys/{id}/routing reads that stored value back;
//   - the override changes the real router's decision for that key;
//   - another key on the same /v1/chat/completions path is unaffected.
//
// The router is real. The two provider clients are deterministic test
// upstreams, but strategy selection, request dispatch and the serving
// provider all run through internal/router.
func TestB18KeyRoutingOverrideE2E(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Routing.GlobalStrategy = "priority"

	adminKey, adminRaw, err := config.IssueKey("b18-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue admin key: %v", err)
	}
	overrideKey, overrideRaw, err := config.IssueKey("b18-override", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue override key: %v", err)
	}
	plainKey, plainRaw, err := config.IssueKey("b18-plain", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue plain key: %v", err)
	}
	for _, key := range []config.GatewayKey{adminKey, overrideKey, plainKey} {
		if err := cfg.AddGatewayKey(key); err != nil {
			t.Fatalf("add gateway key %s: %v", key.ID, err)
		}
	}

	// The real router sees a two-target chain in declared order. The
	// cheapest strategy reverses that order, so the served content
	// identifies the routing decision without depending on a response
	// header or a mocked server Engine.
	eng := router.NewEngine(map[string]provider.Client{
		"p-first":  &b18StaticClient{content: "served-by-first"},
		"p-second": &b18StaticClient{content: "served-by-second"},
	}, nil, router.Config{
		Strategy: "priority",
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{
				{ProviderID: "p-first", Model: model},
				{ProviderID: "p-second", Model: model},
			}
		},
		StrategyHook: func(name string) func([]router.Attempt) []router.Attempt {
			return func(chain []router.Attempt) []router.Attempt {
				if name != "cheapest" {
					return chain
				}
				out := append([]router.Attempt(nil), chain...)
				for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
					out[i], out[j] = out[j], out[i]
				}
				return out
			}
		},
	})

	path := filepath.Join(t.TempDir(), "config.json")
	srv := newTestServer(t, eng,
		WithConfig(cfg),
		WithConfigPersist(func() error { return cfg.Save(path) }),
	)

	rec := doReq(t, srv, http.MethodPost, "/admin/keys/"+overrideKey.ID,
		`{"routing_overrides":{"b18-model":"cheapest"}}`, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("store routing override = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// The override is real persisted per-key configuration, not an
	// in-memory response-only value.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read persisted config: %v", err)
	}
	var persisted config.Config
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("decode persisted config: %v", err)
	}
	stored, ok := persisted.FindGatewayKey(overrideKey.ID)
	if !ok {
		t.Fatalf("persisted config has no key %s", overrideKey.ID)
	}
	if got := stored.RoutingOverrides["b18-model"]; got != "cheapest" {
		t.Fatalf("persisted routing override = %q, want cheapest", got)
	}

	rec = doReq(t, srv, http.MethodGet, "/dashboard/keys/"+overrideKey.ID+"/routing", "", adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("get key routing = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var feed struct {
		KeyID          string            `json:"key_id"`
		GlobalStrategy string            `json:"global_strategy"`
		Overrides      map[string]string `json:"overrides"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode key routing feed: %v", err)
	}
	if feed.KeyID != overrideKey.ID {
		t.Fatalf("key_id = %q, want %q", feed.KeyID, overrideKey.ID)
	}
	if feed.GlobalStrategy != "priority" {
		t.Fatalf("global_strategy = %q, want priority", feed.GlobalStrategy)
	}
	if got := feed.Overrides["b18-model"]; got != "cheapest" {
		t.Fatalf("routing feed override = %q, want cheapest", got)
	}

	body := `{"model":"b18-model","messages":[{"role":"user","content":"hello"}]}`
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key chat = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-second" {
		t.Fatalf("override key served %q, want the cheapest-strategy target", got)
	}

	// Same endpoint, same model, same running server: a key without an
	// override keeps the global priority decision.
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key chat = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-first" {
		t.Fatalf("plain key served %q, want the unchanged priority target", got)
	}
}

// b18Fixtures issues an admin key, an override key and a plain key, adds
// them to cfg, and returns a real-engine test server plus the raw keys
// and the two key ids. Every surface test reuses it so the only variable
// under test is the request path.
func b18Fixtures(t *testing.T, eng *router.Engine) (*Server, string, string, string, string, string) {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Routing.GlobalStrategy = "priority"
	cfg.A2AEnabled = true

	adminKey, adminRaw, err := config.IssueKey("b18-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue admin key: %v", err)
	}
	overrideKey, overrideRaw, err := config.IssueKey("b18-override", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue override key: %v", err)
	}
	plainKey, plainRaw, err := config.IssueKey("b18-plain", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue plain key: %v", err)
	}
	for _, key := range []config.GatewayKey{adminKey, overrideKey, plainKey} {
		if err := cfg.AddGatewayKey(key); err != nil {
			t.Fatalf("add gateway key %s: %v", key.ID, err)
		}
	}

	path := filepath.Join(t.TempDir(), "config.json")
	srv := newTestServer(t, eng,
		WithConfig(cfg),
		WithConfigPersist(func() error { return cfg.Save(path) }))
	return srv, adminRaw, overrideRaw, plainRaw, overrideKey.ID, plainKey.ID
}

// b18Engine is the real router engine behind every surface test: a
// two-target chain in declared order, where the "cheapest" strategy
// reverses it, so the served content identifies the routing decision.
//
// The engine carries its production epsilon exploration
// (exploreLeastSampled): under a non-priority strategy an unsampled
// candidate behind a sampled front candidate is promoted to the
// front with probability 0.1. A test that issues two cheapest
// requests on one engine before p-first has been sampled therefore
// flakes; issue the override request first (both candidates
// unsampled, exploration is a no-op) or use a fresh engine per
// phase, as TestB18KeyRoutingOverrideSurvivesRestart does.
func b18Engine() *router.Engine {
	return router.NewEngine(map[string]provider.Client{
		"p-first":  &b18StaticClient{content: "served-by-first"},
		"p-second": &b18StaticClient{content: "served-by-second"},
	}, nil, router.Config{
		Strategy: "priority",
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{
				{ProviderID: "p-first", Model: model},
				{ProviderID: "p-second", Model: model},
			}
		},
		StrategyHook: func(name string) func([]router.Attempt) []router.Attempt {
			return func(chain []router.Attempt) []router.Attempt {
				if name != "cheapest" {
					return chain
				}
				out := append([]router.Attempt(nil), chain...)
				for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
					out[i], out[j] = out[j], out[i]
				}
				return out
			}
		},
	})
}

const b18Model = "b18-model"

const b18OverrideBody = `{"routing_overrides":{"b18-model":"cheapest"}}`

const b18ChatBody = `{"model":"b18-model","messages":[{"role":"user","content":"hello"}]}`

// b18StoreOverride persists one model-specific override on one key
// through the key-update API, exactly as an operator would.
func b18StoreOverride(t *testing.T, srv *Server, keyID, adminRaw string) {
	t.Helper()
	rec := doReq(t, srv, http.MethodPost, "/admin/keys/"+keyID, b18OverrideBody, adminRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("store routing override = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// b18AssertServed posts one chat-shaped request on one surface under one
// key and asserts the serving content matches the want. The override key
// must reach "served-by-second" (the cheapest-strategy target); the plain
// key must stay on "served-by-first" (the global priority target).
func b18AssertServed(t *testing.T, srv *Server, path, overrideRaw, plainRaw string) {
	t.Helper()
	rec := doReq(t, srv, http.MethodPost, path, b18ChatBody, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key %s = %d, want 200: %s", path, rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-second" {
		t.Fatalf("override key served %q on %s, want the cheapest-strategy target", got, path)
	}

	rec = doReq(t, srv, http.MethodPost, path, b18ChatBody, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key %s = %d, want 200: %s", path, rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-first" {
		t.Fatalf("plain key served %q on %s, want the unchanged priority target", got, path)
	}
}

// TestB18KeyRoutingOverrideAnthropicRelay: POST /v1/relay/chat/completions
// runs through handleChatCompletions, so per-key overrides must flip it too.
func TestB18KeyRoutingOverrideAnthropicRelay(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)
	b18AssertServed(t, srv, "/v1/relay/chat/completions", overrideRaw, plainRaw)
}

// TestB18KeyRoutingOverrideMessages: POST /v1/messages (Anthropic dialect)
// must apply per-key routing overrides via relay.go/handleMessagesTranslated.
func TestB18KeyRoutingOverrideMessages(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	// POST /v1/messages with an Anthropic-shaped body.
	body := `{"model":"b18-model","messages":[{"role":"user","content":"hello"}]}`
	rec := doReq(t, srv, http.MethodPost, "/v1/messages", body, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key /v1/messages = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var anthropicResp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anthropicResp); err != nil {
		t.Fatalf("decode /v1/messages response: %v", err)
	}
	var got string
	for _, block := range anthropicResp.Content {
		if block.Type == "text" {
			got += block.Text
		}
	}
	if got = strings.TrimSpace(got); got != "served-by-second" {
		t.Fatalf("override key /v1/messages served %q, want the cheapest-strategy target", got)
	}

	rec = doReq(t, srv, http.MethodPost, "/v1/messages", body, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key /v1/messages = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anthropicResp); err != nil {
		t.Fatalf("decode /v1/messages response: %v", err)
	}
	got = ""
	for _, block := range anthropicResp.Content {
		if block.Type == "text" {
			got += block.Text
		}
	}
	if got = strings.TrimSpace(got); got != "served-by-first" {
		t.Fatalf("plain key /v1/messages served %q, want the unchanged priority target", got)
	}
}

// b18VerbatimEngine is a real router engine with a two-provider chain
// so the "cheapest" strategy can reverse the order. The relay resolver
// will provide a single-attempt target (verbatim path).
func b18VerbatimEngine() *router.Engine {
	return router.NewEngine(map[string]provider.Client{
		"p-first":  &b18StaticClient{content: "served-by-first"},
		"p-second": &b18StaticClient{content: "served-by-second"},
	}, nil, router.Config{
		Strategy: "priority",
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{
				{ProviderID: "p-first", Model: model},
				{ProviderID: "p-second", Model: model},
			}
		},
		StrategyHook: func(name string) func([]router.Attempt) []router.Attempt {
			return func(chain []router.Attempt) []router.Attempt {
				if name != "cheapest" {
					return chain
				}
				out := append([]router.Attempt(nil), chain...)
				for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
					out[i], out[j] = out[j], out[i]
				}
				return out
			}
		},
	})
}

// TestB18KeyRoutingOverrideMessagesVerbatim: POST /v1/messages with a
// single-attempt relay target (verbatim path) must still honour per-key
// routing overrides by forcing translation through the engine.
func TestB18KeyRoutingOverrideMessagesVerbatim(t *testing.T) {
	eng := b18VerbatimEngine()

	// Mock Anthropic server that returns "served-by-first" (simulating
	// the p-first provider). The verbatim path will forward to this.
	anth := &anthropicMock{jsonBody: `{"type":"message","role":"assistant","content":[{"type":"text","text":"served-by-first"}],"model":"b18-model","stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`}
	anthSrv := httptest.NewServer(anth.handler(t))
	t.Cleanup(anthSrv.Close)

	// Relay resolver with a single-attempt anthropic target.
	resolver := &fakeRelayResolver{targets: map[string]*relayTarget{
		"b18-model": {
			ProviderID: "p-first", ProviderName: "Anthropic", WireFormat: "anthropic",
			BaseURL: anthSrv.URL, AuthHeaders: map[string]string{"x-api-key": "sk-ant-test"},
			UpstreamModel: "b18-model", Attempts: 1,
		},
	}}

	cfg := config.DefaultConfig(t.TempDir())
	cfg.Routing.GlobalStrategy = "priority"
	cfg.A2AEnabled = true

	adminKey, adminRaw, err := config.IssueKey("b18-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue admin key: %v", err)
	}
	overrideKey, overrideRaw, err := config.IssueKey("b18-override", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue override key: %v", err)
	}
	plainKey, plainRaw, err := config.IssueKey("b18-plain", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue plain key: %v", err)
	}
	for _, key := range []config.GatewayKey{adminKey, overrideKey, plainKey} {
		if err := cfg.AddGatewayKey(key); err != nil {
			t.Fatalf("add gateway key %s: %v", key.ID, err)
		}
	}

	path := filepath.Join(t.TempDir(), "config.json")
	srv := newTestServer(t, eng,
		WithConfig(cfg),
		WithConfigPersist(func() error { return cfg.Save(path) }),
		WithRelayResolver(resolver),
	)

	// Store override on the override key.
	b18StoreOverride(t, srv, overrideKey.ID, adminRaw)

	// POST /v1/messages with an Anthropic-shaped body. The single-attempt
	// target would normally select the verbatim path, but the per-key
	// override forces translation so the engine applies the "cheapest"
	// strategy, which reverses the chain (p-second serves).
	body := `{"model":"b18-model","messages":[{"role":"user","content":"hello"}]}`
	rec := doReq(t, srv, http.MethodPost, "/v1/messages", body, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key /v1/messages verbatim = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var anthropicResp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anthropicResp); err != nil {
		t.Fatalf("decode /v1/messages response: %v", err)
	}
	var got string
	for _, block := range anthropicResp.Content {
		if block.Type == "text" {
			got += block.Text
		}
	}
	if got = strings.TrimSpace(got); got != "served-by-second" {
		t.Fatalf("override key /v1/messages verbatim served %q, want the cheapest-strategy target (override forced translation)", got)
	}

	// Plain key without override: no translation forced, verbatim path
	// serves p-first via the mock.
	rec = doReq(t, srv, http.MethodPost, "/v1/messages", body, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key /v1/messages verbatim = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anthropicResp); err != nil {
		t.Fatalf("decode /v1/messages response: %v", err)
	}
	got = ""
	for _, block := range anthropicResp.Content {
		if block.Type == "text" {
			got += block.Text
		}
	}
	if got = strings.TrimSpace(got); got != "served-by-first" {
		t.Fatalf("plain key /v1/messages verbatim served %q, want the priority target (verbatim)", got)
	}
}

// TestB18KeyRoutingOverrideA2A: POST /a2a message/send must apply
// per-key routing overrides via a2a.go/a2aAdmit.
func TestB18KeyRoutingOverrideA2A(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	// A2A message/send naming b18-model, served-by-second for the
	// override key (cheapest reverses the chain).
	params := fmt.Sprintf(`{"messages":[{"role":"user","content":"hello"}],"model":"%s"}`, b18Model)
	body := a2aSendBody("message/send", params)

	rec := doReq(t, srv, http.MethodPost, "/a2a", body, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key a2a = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("POST /a2a response is not JSON (status %d): %v: %s", rec.Code, err, rec.Body.String())
	}
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("envelope has no result: %v", out)
	}
	task, ok := res["task"].(map[string]any)
	if !ok {
		t.Fatalf("task not in result: %v", res)
	}
	status, _ := task["state"].(string)
	if status != "completed" {
		t.Fatalf("override key task state = %q, want completed", status)
	}
	// The result carries the router's ChatResponse; the content
	// identifies which target served the request.
	raw, err := json.Marshal(task["result"])
	if err != nil {
		t.Fatalf("marshal task result: %v", err)
	}
	var resp provider.ChatResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode task result: %v", err)
	}
	if got := strings.TrimSpace(resp.Content); got != "served-by-second" {
		t.Fatalf("override key a2a served %q, want the cheapest-strategy target", got)
	}

	// Plain key stays on priority: served-by-first.
	rec = doReq(t, srv, http.MethodPost, "/a2a", body, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key a2a = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("POST /a2a response is not JSON (status %d): %v: %s", rec.Code, err, rec.Body.String())
	}
	res, ok = out["result"].(map[string]any)
	if !ok {
		t.Fatalf("envelope has no result: %v", out)
	}
	task, ok = res["task"].(map[string]any)
	if !ok {
		t.Fatalf("task not in result: %v", res)
	}
	status, _ = task["state"].(string)
	if status != "completed" {
		t.Fatalf("plain key task state = %q, want completed", status)
	}
	raw, err = json.Marshal(task["result"])
	if err != nil {
		t.Fatalf("marshal task result: %v", err)
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode task result: %v", err)
	}
	if got := strings.TrimSpace(resp.Content); got != "served-by-first" {
		t.Fatalf("plain key a2a served %q, want the unchanged priority target", got)
	}
}

// TestB18KeyRoutingOverrideResponses: POST /v1/responses translates to the
// canonical chat request and must apply the key override before the engine.
func TestB18KeyRoutingOverrideResponses(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	responsesBody := `{"model":"b18-model","input":"hello"}`
	rec := doReq(t, srv, http.MethodPost, "/v1/responses", responsesBody, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key responses = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var obj struct {
		Output []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &obj); err != nil {
		t.Fatalf("decode responses response: %v", err)
	}
	if len(obj.Output) == 0 || len(obj.Output[0].Content) == 0 {
		t.Fatalf("responses response has no output content: %s", rec.Body.String())
	}
	if got := strings.TrimSpace(obj.Output[0].Content[0].Text); got != "served-by-second" {
		t.Fatalf("override key responses served %q, want the cheapest-strategy target", got)
	}

	rec = doReq(t, srv, http.MethodPost, "/v1/responses", responsesBody, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key responses = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &obj); err != nil {
		t.Fatalf("decode responses response: %v", err)
	}
	if got := strings.TrimSpace(obj.Output[0].Content[0].Text); got != "served-by-first" {
		t.Fatalf("plain key responses served %q, want the unchanged priority target", got)
	}
}

// TestB18KeyRoutingOverrideGeminiNative: POST /v1beta/models/{model}:generateContent
// is the Gemini-native surface; it must apply the key override too.
func TestB18KeyRoutingOverrideGeminiNative(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	geminiBody := `{"contents":[{"parts":[{"text":"hello"}]}]}`
	rec := doReq(t, srv, http.MethodPost, "/v1beta/models/b18-model:generateContent", geminiBody, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key gemini = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var gem struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gem); err != nil {
		t.Fatalf("decode gemini response: %v", err)
	}
	if len(gem.Candidates) == 0 || len(gem.Candidates[0].Content.Parts) == 0 {
		t.Fatalf("gemini response has no candidate content: %s", rec.Body.String())
	}
	if got := strings.TrimSpace(gem.Candidates[0].Content.Parts[0].Text); got != "served-by-second" {
		t.Fatalf("override key gemini served %q, want the cheapest-strategy target", got)
	}

	rec = doReq(t, srv, http.MethodPost, "/v1beta/models/b18-model:generateContent", geminiBody, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key gemini = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gem); err != nil {
		t.Fatalf("decode gemini response: %v", err)
	}
	if got := strings.TrimSpace(gem.Candidates[0].Content.Parts[0].Text); got != "served-by-first" {
		t.Fatalf("plain key gemini served %q, want the unchanged priority target", got)
	}
}

// b18WSClient is a deterministic WebSocket upstream that records the
// strategy it was asked with and serves content off it, so the WS test
// can observe the effective strategy on the wire.
type b18WSClient struct {
	mu        sync.Mutex
	strategy  string
	lastModel string
}

func (c *b18WSClient) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: "served-by-first"}, nil
}

func (c *b18WSClient) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	c.mu.Lock()
	c.strategy = req.Strategy
	c.lastModel = req.Model
	c.mu.Unlock()
	content := "served-by-first"
	if req.Strategy == "cheapest" {
		content = "served-by-second"
	}
	_ = onDelta(content)
	return &provider.ChatResponse{Content: content}, nil
}

func (c *b18WSClient) ListModels(context.Context) ([]string, error) { return nil, nil }

func (c *b18WSClient) TestKey(context.Context) error { return nil }

func (c *b18WSClient) captured() (strategy, model string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.strategy, c.lastModel
}

// b18WSRequest dials /v1/ws as one key and returns every text frame the
// server sent before closing the socket.
func b18WSRequest(t *testing.T, srv *Server, model, key string) string {
	t.Helper()
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()

	q := url.Values{}
	q.Set("model", model)
	q.Set("messages", `[{"role":"user","content":"hello"}]`)
	wsURL := "ws" + httpSrv.URL[4:] + "/v1/ws?" + q.Encode()

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+key)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("websocket dial = %v, want connected", err)
	}
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var frames []string
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}
		frames = append(frames, string(msg))
	}
	return strings.Join(frames, "")
}

// readBatchFileOwned reads a batch result file owned by keyID (batch
// output/error files are owner-scoped; plain st.Open cannot see them).
func readBatchFileOwned(t *testing.T, srv *Server, id, keyID string) string {
	t.Helper()
	st, err := srv.filesStore()
	if err != nil {
		t.Fatal(err)
	}
	rc, _, err := st.OpenFor(id, keyID)
	if err != nil {
		t.Fatalf("open batch file %s: %v", id, err)
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestB18KeyRoutingOverrideWebSocketChat: GET /v1/ws upgrades and streams
// through the engine; the key override must flip the effective strategy.
func TestB18KeyRoutingOverrideWebSocketChat(t *testing.T) {
	wsClient := &b18WSClient{}
	eng := router.NewEngine(map[string]provider.Client{
		"p-first":  wsClient,
		"p-second": wsClient,
	}, nil, router.Config{
		Strategy: "priority",
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{
				{ProviderID: "p-first", Model: model},
				{ProviderID: "p-second", Model: model},
			}
		},
		StrategyHook: func(name string) func([]router.Attempt) []router.Attempt {
			return func(chain []router.Attempt) []router.Attempt {
				if name != "cheapest" {
					return chain
				}
				out := append([]router.Attempt(nil), chain...)
				for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
					out[i], out[j] = out[j], out[i]
				}
				return out
			}
		},
	})
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, eng)

	// Plain key: no override, global strategy, strategy empty on the wire.
	frames := b18WSRequest(t, srv, b18Model, plainRaw)
	if !strings.Contains(frames, "served-by-first") {
		t.Fatalf("plain key WS served %q, want the priority target", frames)
	}
	if strategy, _ := wsClient.captured(); strategy != "" {
		t.Fatalf("plain key WS strategy = %q, want empty (no override applied)", strategy)
	}

	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	// Override key: cheapest strategy applied on the WS path.
	frames = b18WSRequest(t, srv, b18Model, overrideRaw)
	if !strings.Contains(frames, "served-by-second") {
		t.Fatalf("override key WS served %q, want the cheapest-strategy target", frames)
	}
	if strategy, _ := wsClient.captured(); strategy != "cheapest" {
		t.Fatalf("override key WS strategy = %q, want cheapest", strategy)
	}
}

// TestB18KeyRoutingOverrideLegacyCompletions: POST /v1/completions must
// apply the key override before the engine.
func TestB18KeyRoutingOverrideLegacyCompletions(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, _ := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	legacyBody := `{"model":"b18-model","prompt":"hello"}`
	rec := doReq(t, srv, http.MethodPost, "/v1/completions", legacyBody, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key completions = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var comp struct {
		Choices []struct {
			Text string `json:"text"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &comp); err != nil {
		t.Fatalf("decode completions response: %v", err)
	}
	if len(comp.Choices) == 0 {
		t.Fatalf("completions response has no choices: %s", rec.Body.String())
	}
	if got := strings.TrimSpace(comp.Choices[0].Text); got != "served-by-second" {
		t.Fatalf("override key completions served %q, want the cheapest-strategy target", got)
	}

	rec = doReq(t, srv, http.MethodPost, "/v1/completions", legacyBody, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key completions = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &comp); err != nil {
		t.Fatalf("decode completions response: %v", err)
	}
	if got := strings.TrimSpace(comp.Choices[0].Text); got != "served-by-first" {
		t.Fatalf("plain key completions served %q, want the unchanged priority target", got)
	}
}

// TestB18KeyRoutingOverrideBatches: POST /v1/batches executes every line
// as the batch owner; the owner's override must flip each line's routing.
func TestB18KeyRoutingOverrideBatches(t *testing.T) {
	srv, adminRaw, overrideRaw, plainRaw, overrideKeyID, plainKeyID := b18Fixtures(t, b18Engine())
	b18StoreOverride(t, srv, overrideKeyID, adminRaw)

	batchLine := func(model string) string {
		line, err := json.Marshal(map[string]any{
			"custom_id": "req-1",
			"method":    "POST",
			"url":       "/v1/chat/completions",
			"body": map[string]any{
				"model": model,
				"messages": []any{
					map[string]any{"role": "user", "content": "hi"},
				},
			},
		})
		if err != nil {
			t.Fatalf("marshal batch line: %v", err)
		}
		return string(line) + "\n"
	}

	runBatch := func(t *testing.T, raw, keyID string, want string) {
		t.Helper()
		in := seedBatchInputOwned(t, srv, keyID, batchLine(b18Model))
		create, err := json.Marshal(map[string]any{
			"input_file_id":     in.ID,
			"endpoint":          "/v1/chat/completions",
			"completion_window": "24h",
		})
		if err != nil {
			t.Fatalf("marshal batch create: %v", err)
		}
		rec := doReq(t, srv, http.MethodPost, "/v1/batches", string(create), raw)
		if rec.Code != http.StatusOK {
			t.Fatalf("batch create = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		done := waitBatchStatus(t, srv, decodeBatch(t, rec).ID, "completed")
		if done.OutputFileID == nil {
			t.Fatal("completed batch has no output_file_id")
		}
		output := readBatchFileOwned(t, srv, *done.OutputFileID, keyID)
		if !strings.Contains(output, want) {
			t.Fatalf("batch output %q does not contain %q", output, want)
		}
	}

	t.Run("override key", func(t *testing.T) {
		runBatch(t, overrideRaw, overrideKeyID, "served-by-second")
	})
	t.Run("plain key", func(t *testing.T) {
		runBatch(t, plainRaw, plainKeyID, "served-by-first")
	})
}

// TestB18KeyRoutingOverrideSurvivesRestart proves the overrides survive a
// server-level restart: the override is stored and persisted on one
// server instance, then a brand-new instance loads the same config file
// and still flips routing for that key.
func TestB18KeyRoutingOverrideSurvivesRestart(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Routing.GlobalStrategy = "priority"

	adminKey, adminRaw, err := config.IssueKey("b18-admin", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue admin key: %v", err)
	}
	overrideKey, overrideRaw, err := config.IssueKey("b18-restart-override", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue override key: %v", err)
	}
	plainKey, plainRaw, err := config.IssueKey("b18-restart-plain", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("issue plain key: %v", err)
	}
	for _, key := range []config.GatewayKey{adminKey, overrideKey, plainKey} {
		if err := cfg.AddGatewayKey(key); err != nil {
			t.Fatalf("add gateway key %s: %v", key.ID, err)
		}
	}

	path := filepath.Join(t.TempDir(), "config.json")
	eng := b18Engine()
	srv := newTestServer(t, eng,
		WithConfig(cfg),
		WithConfigPersist(func() error { return cfg.Save(path) }))

	// Store the override through the API; the handler persists the
	// config file before it answers 200.
	b18StoreOverride(t, srv, overrideKey.ID, adminRaw)

	body := b18ChatBody
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key chat before restart = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-second" {
		t.Fatalf("served %q before restart, want the cheapest-strategy target", got)
	}

	// Restart: a brand-new server instance loads the persisted config
	// file. No override is re-submitted; the stored value must speak for
	// itself.
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("load persisted config: %v", err)
	}
	stored, ok := loaded.FindGatewayKey(overrideKey.ID)
	if !ok || stored.RoutingOverrides["b18-model"] != "cheapest" {
		t.Fatalf("persisted override did not survive reload: %+v", stored)
	}

	// The restarted instance gets a brand-new engine, as a real
	// restart would: the engine's per-(provider, model) attempt
	// stats are in-memory only (NewEngine starts them empty), so a
	// restarted process explores from a clean slate. Sharing the
	// first instance's engine would leak its sampled-pair state
	// across the simulated restart: the pre-restart cheapest
	// request samples p-second, leaving p-first as the only
	// unsampled candidate, and the engine's epsilon exploration
	// (qualityloop.go exploreLeastSampled, eps 0.1) then promotes
	// p-first to the front of the post-restart cheapest chain
	// about one run in ten — a test artefact, not a restart
	// failure of the persisted override.
	srv2 := newTestServer(t, b18Engine(),
		WithConfig(loaded),
		WithConfigPersist(func() error { return loaded.Save(path) }))

	rec = doReq(t, srv2, http.MethodPost, "/v1/chat/completions", body, overrideRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("override key chat after restart = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-second" {
		t.Fatalf("override key served %q after restart, want the cheapest-strategy target", got)
	}

	rec = doReq(t, srv2, http.MethodPost, "/v1/chat/completions", body, plainRaw)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain key chat after restart = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := b18ServedContent(t, rec.Body.Bytes()); got != "served-by-first" {
		t.Fatalf("plain key served %q after restart, want the unchanged priority target", got)
	}
}

// TestB18KeyRoutingOverrideCallSitePresent is the call-site guard. It
// parses every production request surface and requires each one to call
// the per-key enforcement helper. Neutralising any one call site makes
// this test fail even when the helper and its unit tests still exist.
func TestB18KeyRoutingOverrideCallSitePresent(t *testing.T) {
	sites := []struct {
		file, funcName string
	}{
		{"server.go", "handleChatCompletions"},
		{"server.go", "handleWebSocketChat"},
		{"responses.go", "handleResponses"},
		{"gemini_native.go", "geminiGenerate"},
		{"legacy_completions.go", "handleLegacyCompletions"},
		{"batches.go", "runBatchWorker"},
		{"relay.go", "handleMessagesTranslated"},
		{"relay.go", "handleMessages"},
		{"a2a.go", "a2aAdmit"},
	}

	for _, site := range sites {
		t.Run(site.funcName, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, site.file, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", site.file, err)
			}

			var handler *ast.FuncDecl
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Name.Name == site.funcName {
					handler = fn
					break
				}
			}
			if handler == nil {
				t.Fatalf("%s not found in %s", site.funcName, site.file)
			}

			called := false
			ast.Inspect(handler.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "applyKeyRoutingOverrides" {
					called = true
					return false
				}
				return true
			})
			if !called {
				t.Fatalf("%s.%s does not call applyKeyRoutingOverrides; per-key routing overrides would not be enforced on this surface", site.file, site.funcName)
			}
		})
	}
}

type b18StaticClient struct{ content string }

func (c *b18StaticClient) Chat(context.Context, provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: c.content}, nil
}

func (c *b18StaticClient) ChatStream(context.Context, provider.ChatRequest, func(string) error) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: c.content}, nil
}

func (c *b18StaticClient) ListModels(context.Context) ([]string, error) { return nil, nil }

func (c *b18StaticClient) TestKey(context.Context) error { return nil }

func b18ServedContent(t *testing.T, body []byte) string {
	t.Helper()
	var response chatCompletionResponse
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode chat response: %v", err)
	}
	if len(response.Choices) != 1 {
		t.Fatalf("chat choices = %d, want 1", len(response.Choices))
	}
	return strings.TrimSpace(response.Choices[0].Message.Content)
}

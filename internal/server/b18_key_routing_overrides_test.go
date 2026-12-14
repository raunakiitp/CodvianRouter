package server

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// TestB18KeyRoutingOverrideCallSitePresent is the call-site guard. It
// parses server.go and requires handleChatCompletions to call the
// per-key enforcement helper. Neutralising that one call makes this
// test fail even when the helper and its unit tests still exist.
func TestB18KeyRoutingOverrideCallSitePresent(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "server.go", nil, 0)
	if err != nil {
		t.Fatalf("parse server.go: %v", err)
	}

	var handler *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "handleChatCompletions" {
			handler = fn
			break
		}
	}
	if handler == nil {
		t.Fatal("handleChatCompletions not found in server.go")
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
		t.Fatal("handleChatCompletions does not call applyKeyRoutingOverrides; per-key routing overrides would not be enforced")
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

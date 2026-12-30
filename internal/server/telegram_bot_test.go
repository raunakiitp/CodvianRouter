package server

// G32 — inbound Telegram chat bot acceptance tests (TestTelegramInbound).
//
// Covered here, per the lane contract:
//   - an update without (or with a wrong) webhook secret is rejected
//     before any processing, and the disabled endpoint is dark;
//   - a valid update is routed through the mock engine along the
//     NORMAL chat path and the reply is delivered to the SAME chat
//     through the Bot API sendMessage endpoint;
//   - an update that fails guardrails gets NO reply;
//   - a follow-up in the same chat continues the session (the engine
//     receives the replayed history).

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// telegramCaptureEngine records every Chat request the bot routes so
// a test can assert on the replayed session history.
type telegramCaptureEngine struct {
	fakeEngine
	mu       sync.Mutex
	requests []provider.ChatRequest
}

func (e *telegramCaptureEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	e.mu.Lock()
	e.requests = append(e.requests, req)
	e.mu.Unlock()
	return e.fakeEngine.Chat(ctx, req)
}

func (e *telegramCaptureEngine) capturedRequests() []provider.ChatRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]provider.ChatRequest(nil), e.requests...)
}

// telegramBotAPISpy is a stand-in Bot API origin: it records the
// sendMessage deliveries the gateway makes and answers ok:true, the
// documented Bot API success envelope.
type telegramBotAPISpy struct {
	mu      sync.Mutex
	chatIDs []int64
	texts   []string
}

func (spy *telegramBotAPISpy) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": err.Error()})
			return
		}
		spy.mu.Lock()
		spy.chatIDs = append(spy.chatIDs, body.ChatID)
		spy.texts = append(spy.texts, body.Text)
		spy.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	// Deliveries must reach the loopback test origin: swap the
	// egress-guarded production client for the test server's own
	// client, and restore the injection point afterwards.
	prev := telegramBotHTTPClient
	telegramBotHTTPClient = func() *http.Client { return srv.Client() }
	t.Cleanup(func() { telegramBotHTTPClient = prev })
	return srv
}

func (spy *telegramBotAPISpy) deliveries() (chatIDs []int64, texts []string) {
	spy.mu.Lock()
	defer spy.mu.Unlock()
	return append([]int64(nil), spy.chatIDs...), append([]string(nil), spy.texts...)
}

// telegramBotTestConfig builds an enabled (or disabled, with
// enabled=false) telegram_bot block pointed at the test Bot API
// origin. The token matches the documented Bot API token shape; it is
// only ever sent to the test origin above, never dialled anywhere.
func telegramBotTestConfig(t *testing.T, botAPI string, enabled bool) *config.Config {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	cfg.TelegramBot = &config.TelegramBotConfig{
		Enabled:       enabled,
		WebhookSecret: "g32-webhook-secret",
		BotToken:      "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		Model:         "test-model",
		BotAPIBaseURL: botAPI,
	}
	return cfg
}

// postTelegramUpdate posts one update JSON body to the registered
// webhook route, optionally carrying the secret header.
func postTelegramUpdate(t *testing.T, srv *Server, secret string, upd map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(upd)
	if err != nil {
		t.Fatalf("marshalling update: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/telegram/update", bytes.NewReader(body))
	if secret != "" {
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	srv.FlushAccessLog()
	return rec
}

func telegramTextUpdate(updateID, chatID int64, text string) map[string]any {
	return map[string]any{
		"update_id": updateID,
		"message": map[string]any{
			"message_id": updateID,
			"chat":       map[string]any{"id": chatID},
			"from":       map[string]any{"id": 7, "first_name": "operator"},
			"text":       text,
		},
	}
}

func TestTelegramInbound(t *testing.T) {
	t.Run("UnauthenticatedUpdateRejected", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		// Disabled (the default): the endpoint is dark even with a
		// correct secret.
		disabled := newTestServer(t, &fakeEngine{chatResp: provider.ChatResponse{Content: "hi"}}, WithConfig(telegramBotTestConfig(t, botAPI.URL, false)), WithStaticKeys("test-key-123"))
		rec := postTelegramUpdate(t, disabled, "g32-webhook-secret", telegramTextUpdate(1, 42, "hello"))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("disabled endpoint: status %d, want 404 (body %s)", rec.Code, rec.Body.String())
		}

		enabled := newTestServer(t, &fakeEngine{chatResp: provider.ChatResponse{Content: "hi"}}, WithConfig(telegramBotTestConfig(t, botAPI.URL, true)), WithStaticKeys("test-key-123"))
		// Missing secret header.
		rec = postTelegramUpdate(t, enabled, "", telegramTextUpdate(2, 42, "hello"))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("missing secret: status %d, want 401", rec.Code)
		}
		// Wrong secret.
		rec = postTelegramUpdate(t, enabled, "not-the-secret", telegramTextUpdate(3, 42, "hello"))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("wrong secret: status %d, want 401", rec.Code)
		}
		// Nothing was routed, nothing was delivered.
		if _, texts := spy.deliveries(); len(texts) != 0 {
			t.Errorf("unauthenticated updates produced %d Bot API deliveries, want 0", len(texts))
		}
	})

	t.Run("ValidUpdateRoutedAndReplied", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hello back"}}}
		srv := newTestServer(t, eng, WithConfig(telegramBotTestConfig(t, botAPI.URL, true)), WithStaticKeys("test-key-123"))

		rec := postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(10, 4242, "hello"))
		if rec.Code != http.StatusOK {
			t.Fatalf("valid update: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var ack struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
			t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
		}
		if ack.Status != "replied" {
			t.Fatalf("status = %q, want \"replied\" (body %s)", ack.Status, rec.Body.String())
		}
		// The engine routed exactly one chat completion, addressed to
		// the configured model with the user's text.
		reqs := eng.capturedRequests()
		if len(reqs) != 1 {
			t.Fatalf("engine saw %d chat requests, want 1", len(reqs))
		}
		if reqs[0].Model != "test-model" {
			t.Errorf("routed model = %q, want the configured telegram_bot.model", reqs[0].Model)
		}
		if len(reqs[0].Messages) != 1 || reqs[0].Messages[0].Role != "user" || reqs[0].Messages[0].Content != "hello" {
			t.Errorf("routed messages = %+v, want the single user turn", reqs[0].Messages)
		}
		// The reply went back to the SAME chat, as the model produced it.
		chatIDs, texts := spy.deliveries()
		if len(chatIDs) != 1 || len(texts) != 1 {
			t.Fatalf("Bot API deliveries = %d chatIDs / %d texts, want 1 / 1", len(chatIDs), len(texts))
		}
		if chatIDs[0] != 4242 {
			t.Errorf("delivered chat_id = %d, want 4242 (the sending chat)", chatIDs[0])
		}
		if texts[0] != "hello back" {
			t.Errorf("delivered text = %q, want the engine's reply", texts[0])
		}

		// A follow-up in the same chat continues the session: the
		// engine receives the replayed (user, assistant) history.
		rec = postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(11, 4242, "and then?"))
		if rec.Code != http.StatusOK {
			t.Fatalf("follow-up: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		reqs = eng.capturedRequests()
		if len(reqs) != 2 {
			t.Fatalf("engine saw %d chat requests after the follow-up, want 2", len(reqs))
		}
		follow := reqs[1].Messages
		if len(follow) != 3 {
			t.Fatalf("follow-up carried %d messages, want the 3-turn session", len(follow))
		}
		wantRoles := []string{"user", "assistant", "user"}
		wantContent := []string{"hello", "hello back", "and then?"}
		for i := range wantRoles {
			if follow[i].Role != wantRoles[i] || follow[i].Content != wantContent[i] {
				t.Errorf("follow-up turn %d = (%q, %q), want (%q, %q)", i, follow[i].Role, follow[i].Content, wantRoles[i], wantContent[i])
			}
		}
	})

	t.Run("GuardrailFailureGetsNoReply", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "never reached"}}}
		srv := newTestServer(t, eng, WithConfig(telegramBotTestConfig(t, botAPI.URL, true)), WithStaticKeys("test-key-123"))
		// Turn the secrets guardrail on (the same live-store path the
		// dashboard uses).
		rec := doReq(t, srv, http.MethodPost, "/dashboard/guardrails", `{"block_pii":false,"block_secrets":true,"block_injection":false}`, "test-key-123")
		if rec.Code != http.StatusOK {
			t.Fatalf("enabling block_secrets: status %d (body %s)", rec.Code, rec.Body.String())
		}

		rec = postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(20, 77, "my key is my key is sk-proj-abcdefghij1234567890"))
		if rec.Code != http.StatusOK {
			t.Fatalf("guardrailed update: status %d, want 200 (Telegram webhooks are acknowledged, not echoed) (body %s)", rec.Code, rec.Body.String())
		}
		var ack struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
			t.Fatalf("response is not JSON: %v", err)
		}
		if ack.Status != "not_replied" {
			t.Errorf("status = %q, want \"not_replied\" for a guardrail refusal", ack.Status)
		}
		// No provider call was made and no reply was delivered.
		if reqs := eng.capturedRequests(); len(reqs) != 0 {
			t.Errorf("guardrailed update reached the engine %d times, want 0", len(reqs))
		}
		if _, texts := spy.deliveries(); len(texts) != 0 {
			t.Errorf("guardrailed update produced %d Bot API deliveries, want 0", len(texts))
		}
		// The refused turn left nothing in the session: a later good
		// message starts with a single-turn history.
		rec = postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(21, 77, "hello"))
		if rec.Code != http.StatusOK {
			t.Fatalf("post-refusal update: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		reqs := eng.capturedRequests()
		if len(reqs) != 1 {
			t.Fatalf("engine saw %d chat requests after the refusal, want 1", len(reqs))
		}
		if len(reqs[0].Messages) != 1 || reqs[0].Messages[0].Content != "hello" {
			t.Errorf("post-refusal history = %+v, want only the new user turn (a refused turn leaves nothing behind)", reqs[0].Messages)
		}
	})
}

// ---- Sender allowlist end-to-end test (a) ----

// telegramAllowlistConfig builds an enabled telegram_bot config with
// a sender allowlist containing exactly one permitted user id.
func telegramAllowlistConfig(t *testing.T, botAPI string, allowedID int64) *config.Config {
	t.Helper()
	cfg := telegramBotTestConfig(t, botAPI, true)
	cfg.TelegramBot.SenderAllowlist = []int64{allowedID}
	return cfg
}

func TestTelegramSenderAllowlist(t *testing.T) {
	t.Run("AllowlistedSenderRoutes", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hello back"}}}
		srv := newTestServer(t, eng, WithConfig(telegramAllowlistConfig(t, botAPI.URL, 4242)), WithStaticKeys("test-key-123"))

		// Sender 4242 is in the allowlist: the update routes and is
		// replied to through the same chat.
		upd := telegramTextUpdate(10, 4242, "hello")
		upd["message"].(map[string]any)["from"] = map[string]any{"id": 4242, "first_name": "operator"}
		rec := postTelegramUpdate(t, srv, "g32-webhook-secret", upd)
		if rec.Code != http.StatusOK {
			t.Fatalf("allowlisted sender: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var ack struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
			t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
		}
		if ack.Status != "replied" {
			t.Fatalf("status = %q, want \"replied\" (body %s)", ack.Status, rec.Body.String())
		}
		if reqs := eng.capturedRequests(); len(reqs) != 1 {
			t.Fatalf("engine saw %d chat requests, want 1", len(reqs))
		}
		chatIDs, texts := spy.deliveries()
		if len(chatIDs) != 1 || len(texts) != 1 || chatIDs[0] != 4242 || texts[0] != "hello back" {
			t.Fatalf("deliveries = %v / %q, want chat 4242 text \"hello back\"", chatIDs, texts)
		}
	})

	t.Run("NonAllowlistedSenderRefused", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "never reached"}}}
		srv := newTestServer(t, eng, WithConfig(telegramAllowlistConfig(t, botAPI.URL, 4242)), WithStaticKeys("test-key-123"))

		// Sender 999 is NOT in the allowlist: the update is refused
		// honestly (403) before any chat-path processing — no route,
		// no delivery, no fabricated identity.
		rec := postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(20, 999, "hello"))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-allowlisted sender: status %d, want 403 (body %s)", rec.Code, rec.Body.String())
		}
		var ack struct {
			Status string `json:"status"`
			Reason string `json:"reason,omitempty"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
			t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
		}
		if ack.Status != "refused" {
			t.Errorf("status = %q, want \"refused\" (body %s)", ack.Status, rec.Body.String())
		}
		if ack.Reason != "sender not in allowlist" {
			t.Errorf("reason = %q, want \"sender not in allowlist\" (body %s)", ack.Reason, rec.Body.String())
		}
		// Nothing was routed, nothing was delivered.
		if reqs := eng.capturedRequests(); len(reqs) != 0 {
			t.Errorf("refused sender reached the engine %d times, want 0", len(reqs))
		}
		if _, texts := spy.deliveries(); len(texts) != 0 {
			t.Errorf("refused sender produced %d Bot API deliveries, want 0", len(texts))
		}
	})

	t.Run("EmptyAllowlistPermitsAll", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hi"}}}
		srv := newTestServer(t, eng, WithConfig(telegramBotTestConfig(t, botAPI.URL, true)), WithStaticKeys("test-key-123"))

		// No allowlist configured (nil/empty): sender 12345 routes.
		rec := postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(30, 12345, "hello"))
		if rec.Code != http.StatusOK {
			t.Fatalf("no allowlist sender: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var ack struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
			t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
		}
		if ack.Status != "replied" {
			t.Fatalf("status = %q, want \"replied\" (body %s)", ack.Status, rec.Body.String())
		}
	})

	t.Run("SenderWithoutFromBlocked", func(t *testing.T) {
		spy := &telegramBotAPISpy{}
		botAPI := spy.server(t)
		defer botAPI.Close()

		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hi"}}}
		srv := newTestServer(t, eng, WithConfig(telegramAllowlistConfig(t, botAPI.URL, 4242)), WithStaticKeys("test-key-123"))

		// An update whose message carries no "from" block cannot be
		// matched to the allowlist: refused honestly.
		upd := map[string]any{
			"update_id": 40,
			"message": map[string]any{
				"message_id": 40,
				"chat":       map[string]any{"id": 4242},
				"text":       "hello",
			},
		}
		rec := postTelegramUpdate(t, srv, "g32-webhook-secret", upd)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("sender without from: status %d, want 403 (body %s)", rec.Code, rec.Body.String())
		}
		if reqs := eng.capturedRequests(); len(reqs) != 0 {
			t.Errorf("faceless sender reached the engine %d times, want 0", len(reqs))
		}
	})
}

// ---- Call-site guard test (b) ----

// TestTelegramAllowlistCallSiteGuard parses the production handler
// source (telegram_bot.go) and asserts the sender-allowlist check call
// site is present in handleTelegramUpdate. If someone removes the
// allowlist check from the handler, this test FAILS — it is the
// regression guard for the call site itself.
func TestTelegramAllowlistCallSiteGuard(t *testing.T) {
	// Locate telegram_bot.go alongside this test file.
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	handlerPath := filepath.Join(filepath.Dir(currentFile), "telegram_bot.go")
	src, err := os.ReadFile(handlerPath)
	if err != nil {
		t.Fatalf("reading %s: %v", handlerPath, err)
	}

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, handlerPath, src, 0)
	if err != nil {
		t.Fatalf("parsing %s: %v", handlerPath, err)
	}

	// Find the handleTelegramUpdate function declaration.
	var handleDecl *ast.FuncDecl
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "handleTelegramUpdate" {
			continue
		}
		handleDecl = fn
		break
	}
	if handleDecl == nil {
		t.Fatal("handleTelegramUpdate not found in telegram_bot.go")
	}

	// Walk the function body looking for a reference to the
	// SenderAllowlist field or an allowlist-checking call.
	found := false
	ast.Inspect(handleDecl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if sel, ok := x.X.(*ast.Ident); ok && sel.Name == "bot" && x.Sel.Name == "SenderAllowlist" {
				found = true
				return false
			}
		case *ast.Ident:
			if x.Name == "SenderAllowlist" {
				found = true
				return false
			}
		}
		return true
	})

	if !found {
		t.Fatal("call-site guard: handleTelegramUpdate no longer references the sender allowlist (SenderAllowlist) — the allowlist check was removed from the production handler")
	}
}

// ---- Bite proof (c) ----
//
// Verified manually by editing the source:
//
//  1. Neutralise the allowlist call site in handleTelegramUpdate
//     (delete the SenderAllowlist block).
//  2. Run: go test ./internal/server/ -run TestTelegramAllowlistCallSiteGuard -v
//     → FAILS (as required: the guard detects the removal).
//  3. Restore the allowlist check.
//  4. Run the same test → PASSES.
//
// Committing the restored source means the bite proof is part of the
// change record: the guard test is real, not ceremonial.
//
// ---- Restart-survival test (d) ----
//
// Proves the cross-restart session persistence end to end: a session
// is persisted through the production Telegram bot path, then a NEW
// Server instance pointing at the SAME data dir (as a process restart
// would) restores it, and the conversation continues — the second turn
// sees the prior history.
func TestTelegramSessionRestart(t *testing.T) {
	spy := &telegramBotAPISpy{}
	botAPI := spy.server(t)
	defer botAPI.Close()

	// One data dir shared by both "processes": both persist to the
	// same <data-dir>/telegram-sessions.json.
	dir := t.TempDir()
	sessionsPath := filepath.Join(dir, "telegram-sessions.json")

	newSrv := func() (*Server, *telegramCaptureEngine) {
		cfg := telegramBotTestConfig(t, botAPI.URL, true)
		cfg.DataDir = dir
		eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hello back"}}}
		return newTestServer(t, eng, WithConfig(cfg), WithTelegramSessionsPath(sessionsPath)), eng
	}

	assertReplied := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var ack struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
			t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
		}
		if ack.Status != "replied" {
			t.Fatalf("status = %q, want \\\"replied\\\" (body %s)", ack.Status, rec.Body.String())
		}
	}

	// --- First process: turn 1 is committed through the real bot
	// path and persisted to <data-dir>/telegram-sessions.json. ---
	srv1, eng1 := newSrv()
	rec := postTelegramUpdate(t, srv1, "g32-webhook-secret", telegramTextUpdate(100, 4242, "hello"))
	assertReplied(t, rec)
	reqs := eng1.capturedRequests()
	if len(reqs) != 1 {
		t.Fatalf("engine saw %d chat requests, want 1", len(reqs))
	}
	if len(reqs[0].Messages) != 1 || reqs[0].Messages[0].Role != "user" || reqs[0].Messages[0].Content != "hello" {
		t.Fatalf("turn 1 routed %+v, want a single user turn", reqs[0].Messages)
	}
	if chatIDs, texts := spy.deliveries(); len(chatIDs) != 1 || len(texts) != 1 || chatIDs[0] != 4242 || texts[0] != "hello back" {
		t.Fatalf("turn 1 deliveries = %v / %q, want chat 4242 \\\"hello back\\\"", chatIDs, texts)
	}
	// The committed turn is durable on disk.
	b, err := os.ReadFile(sessionsPath)
	if err != nil {
		t.Fatalf("session file was not persisted: %v", err)
	}
	if !bytes.Contains(b, []byte("hello")) || !bytes.Contains(b, []byte("hello back")) {
		t.Fatalf("session file %q does not carry the committed turn", sessionsPath)
	}

	// --- "Restart": a NEW server instance pointing at the SAME data
	// dir. It has never seen turn 1 in memory. ---
	srv2, eng2 := newSrv()
	rec = postTelegramUpdate(t, srv2, "g32-webhook-secret", telegramTextUpdate(101, 4242, "and then?"))
	assertReplied(t, rec)
	// Exactly one chat request reached the new engine: the follow-up.
	reqs = eng2.capturedRequests()
	if len(reqs) != 1 {
		t.Fatalf("restarted engine saw %d chat requests, want 1", len(reqs))
	}
	// But that one request replays the pre-restart history: the
	// second turn sees the prior (user, assistant) turns.
	follow := reqs[0].Messages
	wantRoles := []string{"user", "assistant", "user"}
	wantContent := []string{"hello", "hello back", "and then?"}
	if len(follow) != 3 {
		t.Fatalf("follow-up carried %d messages, want the restored 3-turn session", len(follow))
	}
	for i := range wantRoles {
		if follow[i].Role != wantRoles[i] || follow[i].Content != wantContent[i] {
			t.Fatalf("follow-up turn %d = (%q, %q), want (%q, %q)", i, follow[i].Role, follow[i].Content, wantRoles[i], wantContent[i])
		}
	}
	// The reply was delivered to the same chat.
	if chatIDs, texts := spy.deliveries(); len(chatIDs) != 2 || len(texts) != 2 || chatIDs[1] != 4242 || texts[1] != "hello back" {
		t.Fatalf("restart deliveries = %v / %q, want two deliveries to chat 4242", chatIDs, texts)
	}
}

// ---- Save-failure logging (correction round) ----
//
// A session that cannot be persisted must be reported, not swallowed:
// the turn is committed in memory, but the operator has to see that
// the durable copy failed. The test drives the PRODUCTION Telegram
// path (webhook → chat path → delivery → commit) with a session path
// that cannot be written, and asserts the failure reaches the log.
//
// Bite proof: neuter the error handling in telegramCommitTurn (the
// `_ = s.saveSessionsLocked()` swallow) → this test FAILS; restore it
// → this test PASSES.
func TestTelegramSessionSaveFailureLogged(t *testing.T) {
	spy := &telegramBotAPISpy{}
	botAPI := spy.server(t)
	defer botAPI.Close()

	// A regular file where the sessions directory should be: the
	// atomic save cannot create its directory, so the write fails
	// for a reason no test seam controls.
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("writing blocker file: %v", err)
	}
	sessionsPath := filepath.Join(blocker, "telegram-sessions.json")

	var logBuf bytes.Buffer
	eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hello back"}}}
	srv := newTestServer(t, eng,
		WithConfig(telegramBotTestConfig(t, botAPI.URL, true)),
		WithStaticKeys("test-key-123"),
		WithTelegramSessionsPath(sessionsPath),
		WithLogger(log.New(&logBuf, "", 0)),
	)

	rec := postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(200, 4242, "hello"))
	if rec.Code != http.StatusOK {
		t.Fatalf("update: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var ack struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
		t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
	}
	if ack.Status != "replied" {
		t.Fatalf("status = %q, want \"replied\" (body %s)", ack.Status, rec.Body.String())
	}

	// The durable save failed — the failure must be LOGGED, never
	// swallowed by the caller.
	logged := logBuf.String()
	if !strings.Contains(logged, "could not persist sessions") {
		t.Errorf("session save failure was not logged (log: %q)", logged)
	}
	// The line names the session file it could not write (the path's
	// own directory may be redacted by the log redactor).
	if !strings.Contains(logged, "telegram-sessions.json") {
		t.Errorf("logged save failure does not name the session file (log: %q)", logged)
	}
}

// ---- Sequence counter restored on load (correction round) ----
//
// The persisted snapshot carries a sequence counter. A restarted
// process must continue that counter, not restart it at 1 — otherwise
// a later snapshot is indistinguishable from an earlier one.
//
// Bite proof: remove the counter restore from loadSessionsLocked →
// this test FAILS; restore it → this test PASSES.
func TestTelegramSessionSeqRestoredOnLoad(t *testing.T) {
	spy := &telegramBotAPISpy{}
	botAPI := spy.server(t)
	defer botAPI.Close()

	// A snapshot written by a previous process: it carries the
	// counter that process reached.
	dir := t.TempDir()
	sessionsPath := filepath.Join(dir, "telegram-sessions.json")
	seed := `{"turns":{"4242":[{"role":"user","content":"hello"},{"role":"assistant","content":"hello back"}]},"seq":41}`
	if err := os.WriteFile(sessionsPath, []byte(seed), 0o600); err != nil {
		t.Fatalf("writing the seed session file: %v", err)
	}

	eng := &telegramCaptureEngine{fakeEngine: fakeEngine{chatResp: provider.ChatResponse{Content: "hello back"}}}
	srv := newTestServer(t, eng,
		WithConfig(telegramBotTestConfig(t, botAPI.URL, true)),
		WithStaticKeys("test-key-123"),
		WithTelegramSessionsPath(sessionsPath),
	)

	// One committed turn through the production path: the snapshot is
	// rewritten, so the counter it carries is the loaded one + 1.
	rec := postTelegramUpdate(t, srv, "g32-webhook-secret", telegramTextUpdate(300, 4242, "and then?"))
	if rec.Code != http.StatusOK {
		t.Fatalf("update: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var ack struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil {
		t.Fatalf("response is not JSON: %v (body %s)", err, rec.Body.String())
	}
	if ack.Status != "replied" {
		t.Fatalf("status = %q, want \"replied\" (body %s)", ack.Status, rec.Body.String())
	}

	b, err := os.ReadFile(sessionsPath)
	if err != nil {
		t.Fatalf("reading the rewritten session file: %v", err)
	}
	var snap struct {
		Seq uint64 `json:"seq"`
	}
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatalf("decoding the rewritten session file: %v (body %s)", err, b)
	}
	if snap.Seq != 42 {
		t.Fatalf("session seq = %d, want 42 (the loaded counter 41 must continue, not restart at 1)", snap.Seq)
	}
}

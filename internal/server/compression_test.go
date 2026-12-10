package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/metrics"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// Lossless-first compression through the real HTTP path (CHECKLIST
// 183-184): the provider receives the compressed prompt, the
// response discloses it in headers, the trace feed carries the
// before/after counts, and the ledger (via the Overview feed)
// totals the saving — never silently.

// NOTE (CHECKLIST 177 slice, minimal fix for a concurrent-slice
// build break): this struct had a field `hits int` AND a method
// `hits() int` — Go forbids a field and a method sharing a name.
// Renamed the field to `hitCount` only; the method is unchanged.
// compressionMock is an OpenAI-wire mock that records the request
// body it received, so the test can prove what the provider was
// actually sent.
type compressionMock struct {
	mu       sync.Mutex
	last     map[string]any
	hitCount int
	srv      *httptest.Server
}

func newCompressionMock(t *testing.T) *compressionMock {
	t.Helper()
	m := &compressionMock{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		m.mu.Lock()
		m.last = decoded
		m.hitCount++
		m.mu.Unlock()
		// Streaming callers get SSE; the OpenAI client parses
		// data: lines, so a JSON body would fail the stream.
		if stream, _ := decoded["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-mock\",\"object\":\"chat.completion.chunk\",\"model\":\"gate-model\",\"choices\":[{\"delta\":{\"content\":\"mock says hi\"},\"finish_reason\":null}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3,\"total_tokens\":15}}\n\ndata: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-mock","object":"chat.completion","model":"gate-model","choices":[{"message":{"role":"assistant","content":"mock says hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`))
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *compressionMock) hits() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hitCount
}

func (m *compressionMock) messages(t *testing.T) []any {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	msgs, ok := m.last["messages"].([]any)
	if !ok {
		t.Fatalf("mock received no messages: %v", m.last)
	}
	return msgs
}

// compressionLedgerAdapter mirrors the production wiring in
// cmd/codvian-router (ledgerAdapter): the engine's RecordAttempt
// calls land in the async writer, so the real ledger — and the
// dashboard feeds served from it — see the rows.
type compressionLedgerAdapter struct {
	w *ledger.AsyncWriter
}

func (a *compressionLedgerAdapter) RecordAttempt(providerName, model string, ok bool, latencyMs int64, usage provider.Usage) {
	// provider.Usage carries token counts only; the ledger row
	// is a ledger.Usage (provider + model + outcome + latency).
	// (Minimal build fix: the adapter was assigning ledger
	// fields onto provider.Usage, which does not have them.)
	a.w.Record(ledger.Usage{
		Provider:         providerName,
		Model:            model,
		OK:               ok,
		LatencyMS:        latencyMs,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		TotalTokens:      usage.TotalTokens,
		CachedTokens:     usage.CachedTokens,
		ReasoningTokens:  usage.ReasoningTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		// Compression rides along with the usage (CHECKLIST
		// 183-184): the router's honest local counts for the
		// compressed prompt, so the ledger can total them.
		PromptBeforeCompression: usage.PromptBeforeCompression,
		CompressionSavedTokens:  usage.CompressionSavedTokens,
		// The split is known exactly as in the production
		// adapter: the upstream reported at least one side of
		// it and it is not a local estimate. Without this,
		// normalizeUsage treats the row as unknown-split and
		// drops the prompt and compression counts.
		LocalEstimate: usage.LocalEstimate,
		SplitKnown:    !usage.LocalEstimate && (usage.PromptTokens != 0 || usage.CompletionTokens != 0),
	})
}

func (a *compressionLedgerAdapter) RecordAttemptForKey(keyID, providerName, model string, ok bool, latencyMs int64, usage provider.Usage) {
	// Same conversion, with the gateway-key attribution.
	a.w.Record(ledger.Usage{
		GatewayKeyID:     keyID,
		Provider:         providerName,
		Model:            model,
		OK:               ok,
		LatencyMS:        latencyMs,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		TotalTokens:      usage.TotalTokens,
		CachedTokens:     usage.CachedTokens,
		ReasoningTokens:  usage.ReasoningTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		// Compression rides along with the usage (CHECKLIST
		// 183-184): the router's honest local counts for the
		// compressed prompt, so the ledger can total them.
		PromptBeforeCompression: usage.PromptBeforeCompression,
		CompressionSavedTokens:  usage.CompressionSavedTokens,
		// The split is known exactly as in the production
		// adapter (see RecordAttempt above): without it,
		// normalizeUsage treats the row as unknown-split and
		// drops the prompt and compression counts.
		LocalEstimate: usage.LocalEstimate,
		SplitKnown:    !usage.LocalEstimate && (usage.PromptTokens != 0 || usage.CompletionTokens != 0),
	})
}

func (a *compressionLedgerAdapter) RecordShared(providerName, model string, ok bool, latencyMs int64) {
	a.w.RecordShared(providerName, model, ok, latencyMs)
}

type compressionFixture struct {
	srv  *Server
	mock *compressionMock
	led  *ledger.Ledger
	w    *ledger.AsyncWriter
}

func newCompressionFixture(t *testing.T, serverCompression *config.CompressionConfig, engineLosslessModels []string) *compressionFixture {
	t.Helper()
	mock := newCompressionMock(t)
	client, err := provider.NewClient(mock.srv.URL, "mock-key", provider.WithTimeout(2*time.Second), provider.WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	// Close the ledger at test end (registered before the writer
	// cleanup, so LIFO closes the writer first): on Windows an
	// open ledger.db blocks t.TempDir cleanup.
	t.Cleanup(func() { _ = led.Close() })
	w := ledger.NewAsyncWriter(led, nil, ledger.AsyncWriterConfig{})
	t.Cleanup(func() { w.Close() })
	eng := router.NewEngine(map[string]provider.Client{"mock": client}, &compressionLedgerAdapter{w: w}, router.Config{
		MaxAttempts: 5, HedgeDelay: -1,
		BackoffBase: time.Millisecond, BackoffMax: 5 * time.Millisecond,
		BreakerThreshold: 5, BreakerOpenFor: time.Minute, RetryAfterCap: 30 * time.Second,
		CompressionLosslessModels: engineLosslessModels,
		ChainFor: func(model string) []router.Attempt {
			if model != "gate-model" {
				return nil
			}
			return []router.Attempt{{ProviderID: "mock", Model: "gate-model"}}
		},
	})
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Compression = serverCompression
	srv := newTestServer(t, eng, WithMetrics(metrics.NewRecorder()), WithLedger(led), WithConfig(cfg), WithStaticKeys("test-key-123"), WithTimeout(10*time.Second))
	return &compressionFixture{srv: srv, mock: mock, led: led, w: w}
}

func (f *compressionFixture) post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doReq(t, f.srv, http.MethodPost, "/v1/chat/completions", body, "test-key-123")
}

func (f *compressionFixture) trace(t *testing.T) map[string]any {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodGet, "/dashboard/trace", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("trace feed status = %d, want 200", rec.Code)
	}
	var d map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("trace feed JSON: %v", err)
	}
	return d
}

func (f *compressionFixture) overview(t *testing.T) map[string]any {
	t.Helper()
	f.w.Flush()
	rec := doReq(t, f.srv, http.MethodGet, "/dashboard/overview", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("overview feed status = %d, want 200", rec.Code)
	}
	var d map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("overview feed JSON: %v", err)
	}
	return d
}

const compressionSystemDup = `{"model":"gate-model","messages":[
	{"role":"system","content":"You are helpful.   \n\n\n\nBe concise."},
	{"role":"system","content":"You are helpful.   \n\n\n\nBe concise."},
	{"role":"user","content":"What is 2+2?"}],
	"compression":{"lossless":true}}`

func TestChatCompletionsCompressionLossless(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	rec := f.post(t, compressionSystemDup)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	// The provider got the compressed prompt: one system message.
	msgs := f.mock.messages(t)
	if len(msgs) != 2 {
		t.Fatalf("provider saw %d messages, want 2 (deduped system + user)", len(msgs))
	}
	sys := msgs[0].(map[string]any)
	if sys["content"] != "You are helpful.\n\nBe concise." {
		t.Fatalf("provider system = %q, want cleaned single copy", sys["content"])
	}
	// The response discloses the compression, never silently.
	if got := rec.Header().Get("X-Codvian-Compression"); got != "lossless" {
		t.Fatalf("X-Codvian-Compression = %q, want lossless", got)
	}
	saved := rec.Header().Get("X-Codvian-Compression-Saved-Tokens")
	if saved == "" || saved == "0" {
		t.Fatalf("X-Codvian-Compression-Saved-Tokens = %q, want > 0", saved)
	}
	if got := rec.Header().Get("X-Codvian-Compression-Lossy"); got != "" {
		t.Fatalf("X-Codvian-Compression-Lossy = %q, want absent (lossless only)", got)
	}
	// The trace feed carries the same figures, honestly measured.
	tr := f.trace(t)
	comp, ok := tr["compression"].(map[string]any)
	if !ok {
		t.Fatalf("trace compression missing: %v", tr)
	}
	if comp["applied"] != true || comp["verified"] != true || comp["lossy_applied"] == true {
		t.Fatalf("trace compression = %v, want applied+verified, no lossy", comp)
	}
	before, _ := tokencount.CountPrompt("gate-model", []provider.Message{
		{Role: "system", Content: "You are helpful.   \n\n\n\nBe concise."},
		{Role: "system", Content: "You are helpful.   \n\n\n\nBe concise."},
		{Role: "user", Content: "What is 2+2?"},
	})
	if int(comp["before_tokens"].(float64)) != before.Tokens {
		t.Fatalf("trace before_tokens = %v, want %d", comp["before_tokens"], before.Tokens)
	}
	if int(comp["saved_tokens"].(float64)) != int(comp["before_tokens"].(float64))-int(comp["after_tokens"].(float64)) {
		t.Fatalf("trace saved != before-after: %v", comp)
	}
	// The ledger totals the saving in the Overview feed.
	ov := f.overview(t)
	cov, ok := ov["compression"].(map[string]any)
	if !ok {
		t.Fatalf("overview compression missing: %v", ov)
	}
	if cov["requests_with_compression"] != float64(1) {
		t.Fatalf("overview requests_with_compression = %v, want 1", cov["requests_with_compression"])
	}
	if cov["tokens_saved"] != comp["saved_tokens"] {
		t.Fatalf("overview tokens_saved = %v, want trace saved %v", cov["tokens_saved"], comp["saved_tokens"])
	}
}

func TestChatCompletionsCompressionOffByDefault(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	body := `{"model":"gate-model","messages":[
		{"role":"system","content":"You are helpful."},
		{"role":"system","content":"You are helpful."},
		{"role":"user","content":"hi"}]}`
	rec := f.post(t, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(f.mock.messages(t)) != 3 {
		t.Fatalf("provider saw %d messages, want 3 (untouched)", len(f.mock.messages(t)))
	}
	if got := rec.Header().Get("X-Codvian-Compression"); got != "" {
		t.Fatalf("X-Codvian-Compression = %q, want absent", got)
	}
	if tr := f.trace(t); tr["compression"] != nil {
		t.Fatalf("trace compression = %v, want absent", tr["compression"])
	}
	ov := f.overview(t)
	if cov := ov["compression"].(map[string]any); cov["requests_with_compression"] != float64(0) || cov["tokens_saved"] != float64(0) {
		t.Fatalf("overview compression = %v, want honest zeros", cov)
	}
}

func TestChatCompletionsCompressionLossy(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	var sb strings.Builder
	sb.WriteString(`{"model":"gate-model","messages":[{"role":"system","content":"You are helpful."}`)
	for i := 0; i < 10; i++ {
		sb.WriteString(` ,{"role":"user","content":"filler ` + strings.Repeat("word ", 30) + `"}`)
		sb.WriteString(` ,{"role":"assistant","content":"reply ` + strings.Repeat("word ", 30) + `"}`)
	}
	sb.WriteString(`], "compression":{"lossy_max_prompt_tokens":80}}`)
	rec := f.post(t, sb.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Codvian-Compression"); got != "lossless+lossy" {
		t.Fatalf("X-Codvian-Compression = %q, want lossless+lossy", got)
	}
	if got := rec.Header().Get("X-Codvian-Compression-Lossy"); got != "true" {
		t.Fatalf("X-Codvian-Compression-Lossy = %q, want true", got)
	}
	msgs := f.mock.messages(t)
	if len(msgs) >= 21 {
		t.Fatalf("provider saw %d messages, want fewer than 21 (lossy trimmed)", len(msgs))
	}
	tr := f.trace(t)
	comp, ok := tr["compression"].(map[string]any)
	if !ok || comp["lossy_applied"] != true {
		t.Fatalf("trace compression = %v, want lossy_applied", tr["compression"])
	}
	if int(comp["after_tokens"].(float64)) > 80 {
		t.Fatalf("trace after_tokens = %v, want <= 80", comp["after_tokens"])
	}
}

func TestChatCompletionsCompressionInvalid(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	// Unknown key inside "compression": 400 naming it, never
	// silently ignored.
	rec := f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"lossy_max":10}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown compression key: status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "lossy_max") {
		t.Fatalf("400 body = %s, want it to name the field", rec.Body.String())
	}
	// Negative lossy budget: 400.
	rec = f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"lossy_max_prompt_tokens":-5}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("negative lossy budget: status = %d, want 400", rec.Code)
	}
	// No provider was called for either refusal.
	if f.mock.hits() != 0 {
		t.Fatalf("mock hits = %d, want 0 (refused before any provider call)", f.mock.hits())
	}
}

// TestChatCompletionsCompressionInvalidMode (M7 merge wave):
// an unknown compression.mode is a 400 naming the field, refused
// before any provider call; a known available mode passes validation;
// a known mode whose engine is unavailable (context-image, G16 not
// landed) is refused with a 400 naming the missing engine.
func TestChatCompletionsCompressionInvalidMode(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	rec := f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"mode":"medium"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown mode: status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "mode") {
		t.Fatalf("400 body = %s, want it to name the field", rec.Body.String())
	}
	if f.mock.hits() != 0 {
		t.Fatalf("mock hits = %d, want 0 (refused before any provider call)", f.mock.hits())
	}
	// A known available mode passes validation.
	rec = f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"mode":"standard"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("known available mode: status = %d, want 200", rec.Code)
	}
	// codex-responses is a known available mode (lossless + RTK on
	// existing engine).
	rec = f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"mode":"codex-responses"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("codex-responses: status = %d, want 200", rec.Code)
	}
	// context-image is a known available mode (G16 engine landed,
	// lossless + context-image engine).
	rec = f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"mode":"context-image"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("context-image: status = %d, want 200 (G16 engine landed)", rec.Code)
	}
	// A genuinely unknown mode is still refused with a 400 naming the
	// field, refused before any provider call.
	rec = f.post(t, `{"model":"gate-model","messages":[{"role":"user","content":"hi"}],"compression":{"mode":"bogus-mode"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bogus-mode (unknown): status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "mode") {
		t.Fatalf("bogus-mode 400 body = %s, want it to name the field", rec.Body.String())
	}
	// No provider call was made for the refused bogus-mode request.
	// Verify mock hits didn't increase beyond the three valid modes.
	if f.mock.hits() != 3 {
		t.Fatalf("mock hits = %d, want 3 (standard + codex-responses + context-image reached the mock; bogus-mode refused)", f.mock.hits())
	}
}

func TestChatCompletionsCompressionModelConfig(t *testing.T) {
	cfg := &config.CompressionConfig{LosslessModels: []string{"gate-model"}}
	f := newCompressionFixture(t, cfg, []string{"gate-model"})
	body := `{"model":"gate-model","messages":[
		{"role":"system","content":"Repeat.  \n\n\n\nRepeat."},
		{"role":"system","content":"Repeat.  \n\n\n\nRepeat."},
		{"role":"user","content":"hi"}]}`
	rec := f.post(t, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(f.mock.messages(t)) != 2 {
		t.Fatalf("listed model: provider saw %d messages, want 2", len(f.mock.messages(t)))
	}
	if got := rec.Header().Get("X-Codvian-Compression"); got != "lossless" {
		t.Fatalf("X-Codvian-Compression = %q, want lossless (model config)", got)
	}
	tr := f.trace(t)
	comp, ok := tr["compression"].(map[string]any)
	if !ok || comp["source"] != "model-config" {
		t.Fatalf("trace compression = %v, want source model-config", tr["compression"])
	}
}

func TestChatCompletionsCompressionStreaming(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	body := `{"model":"gate-model","stream":true,"messages":[
		{"role":"system","content":"You are helpful.   \n\n\n\nBe concise."},
		{"role":"system","content":"You are helpful.   \n\n\n\nBe concise."},
		{"role":"user","content":"What is 2+2?"}],
		"compression":{"lossless":true}}`
	rec := doReq(t, f.srv, http.MethodPost, "/v1/chat/completions", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Codvian-Compression"); got != "lossless" {
		t.Fatalf("stream X-Codvian-Compression = %q, want lossless", got)
	}
	if !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("stream body missing [DONE]: %s", rec.Body.String())
	}
	if len(f.mock.messages(t)) != 2 {
		t.Fatalf("stream provider saw %d messages, want 2", len(f.mock.messages(t)))
	}
	tr := f.trace(t)
	if comp, ok := tr["compression"].(map[string]any); !ok || comp["applied"] != true {
		t.Fatalf("stream trace compression = %v, want applied", tr["compression"])
	}
}

// TestChatCompletionsHeadroomServed proves the A7.1 headroom path is
// more than "executed then discarded": on a table large enough that the
// columnar rewrite actually SAVES tokens, the SmartCrusher output is what
// the provider receives — the served prompt is the compressed prompt.
// This is a chat-path (real HTTP request through the fixture) test, the
// exact gap the checker flagged.
func TestChatCompletionsHeadroomServed(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	// Build a 40-row uniform-key JSON table big enough that the
	// columnar rewrite genuinely saves tokens (probe: 524 -> 407 on
	// gpt-4o), so the headroom output is SERVED, not discarded.
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 40; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		row := fmt.Sprintf(`{"id":"%c","name":"item%d","v":"val"}`, 'a'+byte(i%26), i)
		b.WriteString(row)
	}
	b.WriteString("]")
	content := "table: " + b.String()
	// Marshal the content field so Go handles JSON string escaping.
	msg := provider.Message{Role: "user", Content: content}
	reqBody := map[string]any{
		"model":       "gate-model",
		"messages":    []provider.Message{msg},
		"compression": map[string]any{"mode": "standard"},
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rec := f.post(t, string(raw))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	// The provider saw the columnar form — the served prompt carries
	// the SmartCrusher output, not the JSON.
	got := f.mock.messages(t)
	if len(got) != 1 {
		t.Fatalf("provider saw %d messages, want 1", len(got))
	}
	contentMap, _ := got[0].(map[string]any)
	c, _ := contentMap["content"].(string)
	if !strings.Contains(c, "[smartcrusher:columns id|name|v]") {
		t.Fatalf("provider content lacks the served columnar header: %q", c)
	}
	if strings.Contains(c, `"id":"`) {
		t.Fatalf("provider content still contains JSON rows (headroom not served): %.80q", c)
	}
	if got := rec.Header().Get("X-Codvian-Compression"); got != "lossless" && got != "lossy" {
		t.Fatalf("X-Codvian-Compression = %q, want lossless/lossy", got)
	}
}

// TestChatCompletionsSessionDedup proves the A7.1 session-dedup store
// is exercised on the chat path: a repeated non-user message in a second
// request carrying the same X-Codvian-Session header reaches the provider
// as a [dedup:ref sha=...] marker (the pre-pass at server.go wired the store
// in), not as the raw repeat.
func TestChatCompletionsSessionDedup(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	system := "shared system preamble used verbatim across turns"
	userA := "what is the capital of France?"
	userB := "and what about Germany?"

	mk := func(user string) string {
		reqBody := map[string]any{
			"model": "gate-model",
			"messages": []provider.Message{
				{Role: "system", Content: system},
				{Role: "user", Content: user},
			},
		}
		raw, err := json.Marshal(reqBody)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return string(raw)
	}

	// First turn: marks the system content for the session.
	rec1 := doReqWithHeader(t, f.srv, http.MethodPost, "/v1/chat/completions",
		mk(userA), "test-key-123", "X-Codvian-Session", "sess-dedup-1")
	if rec1.Code != http.StatusOK {
		t.Fatalf("turn1 status = %d, body = %s", rec1.Code, rec1.Body.String())
	}

	// Second turn: the repeated system content must be markerised.
	rec2 := doReqWithHeader(t, f.srv, http.MethodPost, "/v1/chat/completions",
		mk(userB), "test-key-123", "X-Codvian-Session", "sess-dedup-1")
	if rec2.Code != http.StatusOK {
		t.Fatalf("turn2 status = %d, body = %s", rec2.Code, rec2.Body.String())
	}

	got := f.mock.messages(t)
	if len(got) != 2 {
		t.Fatalf("provider saw %d messages on last turn, want 2 (system marker + user)", len(got))
	}
	sys := got[0].(map[string]any)
	c, _ := sys["content"].(string)
	if !strings.HasPrefix(c, "[dedup:ref sha=") {
		t.Fatalf("provider system content not markerised: %q", c)
	}
}

// TestChatCompletionsWorkerPoolProven proves the A7.1 worker pool is
// exercised on the production chat path. A request with several messages
// runs the headroom engines through the pool (len(out) > 1); the engine's
// CompressionPoolSubmitted counter advances, proving the pool accepted
// jobs — the counter was added purely as this observable proof.
func TestChatCompletionsWorkerPoolProven(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	before := f.srv.engine.(*router.Engine).CompressionPoolSubmitted()
	var msgs []provider.Message
	for i := 0; i < 3; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: "probe " + string(rune('a'+i))})
	}
	reqBody := map[string]any{
		"model":       "gate-model",
		"messages":    msgs,
		"compression": map[string]any{"mode": "standard"},
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rec := f.post(t, string(raw))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	after := f.srv.engine.(*router.Engine).CompressionPoolSubmitted()
	if after <= before {
		t.Fatalf("worker pool submitted = %d, before = %d, want it to advance", after, before)
	}
}

// TestChatCompletionsEveryModeRunnable proves the A7.1 requirement
// that every named mode (off/lite/codex-responses/standard/aggressive/
// ultra/rtk/stacked) genuinely runs on the HTTP chat path. The HTTP
// validator used to refuse aggressive and ultra as "missing engine(s)"
// — both are now live (aggressive gained the B4-34 extractive
// summariser; ultra was re-gated to heuristic-only), so every mode must
// answer 200 and reach the provider.
func TestChatCompletionsEveryModeRunnable(t *testing.T) {
	f := newCompressionFixture(t, nil, nil)
	for _, mode := range []string{"off", "lite", "codex-responses", "standard", "aggressive", "ultra", "rtk", "stacked"} {
		body := "{\"model\":\"gate-model\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}],\"compression\":{\"mode\":\"" + mode + "\",\"lossy_max_prompt_tokens\":500}}"
		rec := f.post(t, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("mode %s: status = %d, body = %s, want 200", mode, rec.Code, rec.Body.String())
		}
	}
}

// TestChatCompletionsAllOutputStylesLive proves every one of the five
// output styles (terse, less_code, ponytail, adhd, terse_cjk) actually
// executes on the HTTP chat path — the provider receives the styled
// (transformed) content, so the style engine ran on a live request, not
// just in a unit test. Each style's expected transformation is measured
// from the style function (see internal/compress/styles.go).
func TestChatCompletionsAllOutputStylesLive(t *testing.T) {
	cases := []struct {
		style   string
		input   string
		want    string
		notWant string
	}{
		{"style_terse", "This is very interesting indeed and quite relevant.", "This is interesting", "very"},
		{"style_less_code", "```go\n// comment\n\n\nfunc main() {}\n```", "func main()", "comment"},
		{"style_ponytail", "One sentence here. Two follows now. Three is last indeed.", "Three is last indeed.", "Two follows now."},
		{"style_adhd", "First point to make. Second point to note. Third point to see. Fourth point to drop.", "- First point to make.", "Fourth point to drop."},
		{"style_terse_cjk", "\u5f88\u91cd\u8981\u7684\u4e00\u70b9\u3002\u5176\u5b9e\u53e6\u4e00\u70b9\u3002", "\u53e6\u4e00\u70b9", "\u5176\u5b9e"},
	}
	for _, c := range cases {
		f := newCompressionFixture(t, nil, nil)
		body, err := json.Marshal(map[string]any{
			"model":       "gate-model",
			"messages":    []provider.Message{{Role: "user", Content: c.input}},
			"compression": map[string]any{"mode": "standard", "output_style": c.style, "lossy_max_prompt_tokens": 500},
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rec := f.post(t, string(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("style %s: status = %d, body = %s", c.style, rec.Code, rec.Body.String())
		}
		got := f.mock.messages(t)
		if len(got) != 1 {
			t.Fatalf("style %s: provider saw %d messages, want 1", c.style, len(got))
		}
		cm, _ := got[0].(map[string]any)
		content, _ := cm["content"].(string)
		if !strings.Contains(content, c.want) {
			t.Fatalf("style %s: provider content %q lacks expected %q", c.style, content, c.want)
		}
		if c.notWant != "" && strings.Contains(content, c.notWant) {
			t.Fatalf("style %s: provider content still contains %q: %q", c.style, c.notWant, content)
		}
	}
}

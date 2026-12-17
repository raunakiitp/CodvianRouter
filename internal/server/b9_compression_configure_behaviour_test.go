package server

// B9 behaviour guard for the compression_configure MCP tool.
//
// The tool's honest claim is behavioural: configuring a tier through the
// tool a client calls (tools/call compression_configure over Streamable
// HTTP) changes what the production compression path emits for this
// server. This test drives the whole chain — MCP tool handler ->
// serverMCPSource.SetCompressionTier -> (*Server).SetCompressionTier ->
// (*Server).applyCompression -> compress.ApplyWithOptions -> the
// configured SLM/LLM tier endpoint — and asserts the applied output
// differs from the unconfigured run.
//
// Neutralising the wiring (e.g. dropping the srv.SetCompressionTier call
// in serverMCPSource.SetCompressionTier) makes the second run identical
// to the first and fails this test.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// b9TierStub is the refine-tier endpoint: it truncates each message to
// the target the tier asks for, so an applied tier is visible in the
// output.
func b9TierStub(calls *int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tier      string `json:"tier"`
			Text      string `json:"text"`
			MaxTokens int    `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		*calls++
		runes := []rune(req.Text)
		n := req.MaxTokens * 4
		if n < 1 {
			n = 1
		}
		if n > len(runes) {
			n = len(runes)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": string(runes[:n])})
	}))
}

// b9UltraRequest is one ultra-mode lossy request with a message long
// enough for the tier's MinMessageTokens threshold.
func b9UltraRequest() *provider.ChatRequest {
	long := "system note: keep every protected unit intact.\n" +
		strings.Repeat("the quick brown fox jumps over the lazy dog and keeps running ", 40)
	return &provider.ChatRequest{
		Model:       "m",
		Compression: &provider.CompressionRequest{Mode: "ultra", LossyMaxPromptTokens: 400},
		Messages: []provider.Message{
			{Role: "system", Content: "you are a router"},
			{Role: "user", Content: long},
		},
	}
}

// b9ApplyOnce runs the production compression path once and returns the
// resulting messages plus the stamped result.
func b9ApplyOnce(srv *Server) (string, *provider.CompressionResult) {
	req := b9UltraRequest()
	srv.applyCompression(req)
	var b strings.Builder
	for _, m := range req.Messages {
		b.WriteString(m.Role)
		b.WriteString(":")
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String(), req.Compressed
}

func b9HasStep(res *provider.CompressionResult, step string) bool {
	if res == nil {
		return false
	}
	for _, s := range res.Steps {
		if s == step {
			return true
		}
	}
	return false
}

// TestB9CompressionConfigureChangesAppliedOutput is the behaviour guard:
// the MCP tool a client calls is what wires the tier into the production
// apply path, and the applied output changes as a result.
func TestB9CompressionConfigureChangesAppliedOutput(t *testing.T) {
	calls := 0
	stub := b9TierStub(&calls)
	defer stub.Close()

	cfg := config.DefaultConfig(t.TempDir())
	cfg.Compression = &config.CompressionConfig{
		Tier: &config.CompressionTierConfig{
			SLMURL:           stub.URL,
			LLMURL:           stub.URL,
			TargetRatio:      0.40,
			MinMessageTokens: 12,
			TimeoutMS:        5000,
		},
	}
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg))

	// Baseline: no tier configured yet — the production apply path is
	// heuristic-only and never dials the tier endpoint.
	before, beforeRes := b9ApplyOnce(srv)
	if calls != 0 {
		t.Fatalf("unconfigured apply dialled the tier endpoint %d times, want 0", calls)
	}
	if b9HasStep(beforeRes, compress.StepSLMTier) {
		t.Fatalf("unconfigured apply stamped %q: %v", compress.StepSLMTier, beforeRes.Steps)
	}

	// Configure the tier through the MCP tool a client calls.
	configureB9TierOverMCP(t, srv)

	// The same production apply path now refines through the tier and
	// the observed output differs from the unconfigured run.
	after, afterRes := b9ApplyOnce(srv)
	if calls == 0 {
		t.Fatal("configured apply never dialled the tier endpoint")
	}
	if !b9HasStep(afterRes, compress.StepSLMTier) {
		t.Fatalf("configured apply did not stamp %q: %v", compress.StepSLMTier, afterRes.Steps)
	}
	if after == before {
		t.Fatalf("configured apply produced output identical to the unconfigured run:\n%s", after)
	}
	if len(after) >= len(before) {
		t.Fatalf("configured apply output is not shorter: before %d chars, after %d chars", len(before), len(after))
	}
}

// configureB9TierOverMCP enables the Streamable HTTP transport on srv and
// calls tools/call compression_configure as a scoped gateway key — the
// same tool path a client takes, not a direct call into the server.
func configureB9TierOverMCP(t *testing.T, srv *Server) {
	t.Helper()
	_, rawAdmin := issueScopedKey(t, srv.cfg, "b9-behaviour-admin", []string{"chat", "admin", "mcp:connect"})
	_, rawKey := issueScopedKey(t, srv.cfg, "b9-behaviour", []string{"mcp:manage:compression", "mcp:read:compression", "mcp:connect"})
	enableMCPTransport(t, srv, rawAdmin, "streamable")
	sessionID := mcpInitialize(t, srv, rawKey)
	sc := b9MCPCall(t, srv, rawKey, sessionID, 1, "compression_configure", `{"tier":"lossless"}`)
	if sc["tier_configured"] != true {
		t.Fatalf("compression_configure = %v, want tier_configured=true", sc)
	}
}

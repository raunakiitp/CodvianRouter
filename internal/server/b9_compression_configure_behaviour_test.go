package server

// B9 behaviour guards for the compression_configure MCP tool.
//
// The tool's honest claim is behavioural: the tier named through
// the tool a client calls (tools/call compression_configure over
// Streamable HTTP) changes what the production compression path
// emits for this server. These tests drive the whole chain —
// MCP tool handler -> serverMCPSource.SetCompressionTier ->
// (*Server).ConfigureCompressionTier ->
// (*Server).applyCompression -> compress.ApplyWithOptions — and
// assert the applied output differs per tier, that a request's
// own compression signal always wins over the operator default,
// and that "off" disarms a refine tier installed at startup
// (the old no-op reinstall: startup already installed the tier,
// so configuring changed nothing).
//
// Neutralising the wiring (e.g. dropping the
// applyOperatorCompressionDefault call in applyCompression, or
// the refine disarm in ConfigureCompressionTier's "off" arm)
// makes the configured runs identical to the unconfigured ones
// and fails these tests.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// b9TierConfig builds a config whose compression tier endpoints
// point at the stub, the way an operator's config file would.
func b9TierConfig(t *testing.T, stubURL string) *config.Config {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Compression = &config.CompressionConfig{
		Tier: &config.CompressionTierConfig{
			SLMURL:           stubURL,
			LLMURL:           stubURL,
			TargetRatio:      0.40,
			MinMessageTokens: 12,
			TimeoutMS:        5000,
		},
	}
	return cfg
}

// b9UltraRequest is one explicit ultra-mode lossy request with a
// message long enough for the tier's MinMessageTokens threshold.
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

// b9TabularRequest carries no compression signal and a uniform
// JSON table the standard pipeline's SmartCrusher rewrites
// columnar — visible only when the standard default is in force.
func b9TabularRequest() *provider.ChatRequest {
	var rows []string
	for i := 0; i < 12; i++ {
		rows = append(rows, fmt.Sprintf(`{"name":"user-%d","age":%d,"city":"city-%d"}`, i, 20+i, i%3))
	}
	return &provider.ChatRequest{
		Model: "m",
		Messages: []provider.Message{
			{Role: "system", Content: "you are a router"},
			{Role: "user", Content: "summarise this table: [" + strings.Join(rows, ",") + "]"},
		},
	}
}

// b9WhitespaceRequest carries no compression signal and text the
// lossless steps visibly collapse.
func b9WhitespaceRequest() *provider.ChatRequest {
	return &provider.ChatRequest{
		Model: "m",
		Messages: []provider.Message{
			{Role: "system", Content: "you are a router"},
			{Role: "user", Content: "first line   \n\n\n\nsecond line\t\t\n\n\nthird line   "},
		},
	}
}

// b9CapRequest carries an explicit tool-result cap as its only
// compression signal: an old tool result (before the last
// assistant message, so cap-eligible) far over the cap, plus
// the tabular message the standard pipeline would rewrite if
// the operator default leaked in. The old result's lines are
// distinct so the cap path's duplicate-line collapse cannot
// shrink it under the cap before the cap engages.
func b9CapRequest() *provider.ChatRequest {
	var oldSb strings.Builder
	oldSb.WriteString("HEAD-ANCHOR alpha beta gamma\n")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&oldSb, "line %03d of old tool output with some detail here\n", i)
	}
	oldSb.WriteString("TAIL-ANCHOR omega final line\n")
	req := b9TabularRequest()
	req.Compression = &provider.CompressionRequest{ToolResultMaxChars: 300}
	req.Messages = []provider.Message{
		{Role: "system", Content: "you are a router"},
		{Role: "user", Content: "run the tests"},
		{Role: "tool", Content: oldSb.String(), ToolCallID: "call-old"},
		{Role: "assistant", Content: "I will check the results."},
		req.Messages[1],
	}
	return req
}

// b9Apply runs the production compression path once on req and
// returns the resulting messages plus the stamped result.
func b9Apply(srv *Server, req *provider.ChatRequest) (string, *provider.CompressionResult) {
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

// b9TierSession is one Streamable HTTP MCP session scoped for the
// compression tools — the same tool path a client takes.
type b9TierSession struct {
	srv       *Server
	key       string
	sessionID string
	nextID    int
}

func newB9TierSession(t *testing.T, srv *Server) *b9TierSession {
	t.Helper()
	_, rawAdmin := issueScopedKey(t, srv.cfg, "b9-behaviour-admin", []string{"chat", "admin", "mcp:connect"})
	_, rawKey := issueScopedKey(t, srv.cfg, "b9-behaviour", []string{"mcp:manage:compression", "mcp:read:compression", "mcp:connect"})
	enableMCPTransport(t, srv, rawAdmin, "streamable")
	return &b9TierSession{srv: srv, key: rawKey, sessionID: mcpInitialize(t, srv, rawKey), nextID: 1}
}

func (s *b9TierSession) call(t *testing.T, name, args string) map[string]any {
	t.Helper()
	id := s.nextID
	s.nextID++
	return b9MCPCall(t, s.srv, s.key, s.sessionID, id, name, args)
}

func (s *b9TierSession) configure(t *testing.T, tier string) map[string]any {
	t.Helper()
	sc := s.call(t, "compression_configure", fmt.Sprintf(`{"tier":%q}`, tier))
	if sc["tier_configured"] != true {
		t.Fatalf("compression_configure %q = %v, want tier_configured=true", tier, sc)
	}
	return sc
}

// TestB9CompressionTierChangesAppliedOutput is the behaviour
// guard for the operator default: each tier named through the
// MCP tool changes what the production apply path emits for a
// request carrying no compression signal, and a request's own
// signal always wins.
func TestB9CompressionTierChangesAppliedOutput(t *testing.T) {
	calls := 0
	stub := b9TierStub(&calls)
	defer stub.Close()
	srv := newTestServer(t, &fakeEngine{}, WithConfig(b9TierConfig(t, stub.URL)))
	sess := newB9TierSession(t, srv)

	// Baseline: no operator tier configured — a no-signal
	// request passes through uncompressed.
	orig, baseRes := b9Apply(srv, b9TabularRequest())
	if baseRes == nil || baseRes.Applied {
		t.Fatalf("unconfigured apply = %+v, want Applied=false", baseRes)
	}

	// "standard": the tabular request now runs the standard
	// pipeline — SmartCrusher rewrites the table columnar and
	// the result stamps the mode.
	sc := sess.configure(t, "standard")
	if sc["tier_name"] != "standard" || sc["default_mode"] != "standard" {
		t.Fatalf("configure standard read-back = %v, want tier_name=standard default_mode=standard", sc)
	}
	stdOut, stdRes := b9Apply(srv, b9TabularRequest())
	if stdRes.Mode != "standard" {
		t.Fatalf("standard apply Mode = %q, want standard (steps %v)", stdRes.Mode, stdRes.Steps)
	}
	if !b9HasStep(stdRes, compress.StepSmartCrusher) {
		t.Fatalf("standard apply did not stamp %q: %v", compress.StepSmartCrusher, stdRes.Steps)
	}
	if !strings.Contains(stdOut, "[smartcrusher:columns") {
		t.Fatalf("standard apply output carries no columnar table:\n%s", stdOut)
	}
	if stdOut == orig {
		t.Fatal("standard apply produced output identical to the unconfigured run")
	}

	// The read-back tools report the tier under its real name.
	sc = sess.call(t, "compression_tiers", `{}`)
	if od, _ := sc["operator_default"].(map[string]any); od["tier_name"] != "standard" || od["default_mode"] != "standard" {
		t.Fatalf("compression_tiers operator_default = %v, want standard/standard", od)
	}
	sc = sess.call(t, "compression_status", `{}`)
	if ot, _ := sc["operator_tier"].(map[string]any); ot["tier_name"] != "standard" {
		t.Fatalf("compression_status operator_tier = %v, want tier_name=standard", ot)
	}

	// "lite": a different pipeline — no SmartCrusher, different
	// output from standard. The tier NAME selects behaviour.
	sess.configure(t, "lite")
	liteOut, liteRes := b9Apply(srv, b9TabularRequest())
	if liteRes.Mode != "lite" {
		t.Fatalf("lite apply Mode = %q, want lite (steps %v)", liteRes.Mode, liteRes.Steps)
	}
	if b9HasStep(liteRes, compress.StepSmartCrusher) {
		t.Fatalf("lite apply stamped %q: %v", compress.StepSmartCrusher, liteRes.Steps)
	}
	if liteOut == stdOut {
		t.Fatal("lite and standard produced identical output — the tier name changed nothing")
	}

	// "lossless": the lossless steps by default, no mode stamp.
	sess.configure(t, "lossless")
	wsOrig, _ := b9Apply(newTestServer(t, &fakeEngine{}, WithConfig(b9TierConfig(t, stub.URL))), b9WhitespaceRequest())
	wsOut, wsRes := b9Apply(srv, b9WhitespaceRequest())
	if !wsRes.Applied || wsRes.Mode != "" {
		t.Fatalf("lossless apply = %+v, want Applied=true Mode=\"\"", wsRes)
	}
	if wsOut == wsOrig {
		t.Fatal("lossless apply produced output identical to the unconfigured run")
	}

	// The lossless default also fills a pre-existing empty
	// Compression struct (no signal of its own), not only a
	// nil one.
	emptyReq := b9WhitespaceRequest()
	emptyReq.Compression = &provider.CompressionRequest{}
	if _, res := b9Apply(srv, emptyReq); !res.Applied {
		t.Fatalf("lossless default with empty Compression struct = %+v, want Applied=true", res)
	}

	// A request's own signal always wins over the operator
	// default (standard re-armed for these probes).
	sess.configure(t, "standard")

	offReq := b9TabularRequest()
	offReq.Compression = &provider.CompressionRequest{Mode: "off"}
	if _, res := b9Apply(srv, offReq); res.Applied {
		t.Fatalf("explicit mode=off under operator standard = %+v, want Applied=false", res)
	}

	optOut := false
	optReq := b9TabularRequest()
	optReq.Compression = &provider.CompressionRequest{Lossless: &optOut}
	if _, res := b9Apply(srv, optReq); res.Applied {
		t.Fatalf("explicit lossless opt-out under operator standard = %+v, want Applied=false", res)
	}

	// Bare lossy keeps its contract: the extractive pair with
	// no mode filled in by the operator default.
	bareReq := b9UltraRequest()
	bareReq.Compression = &provider.CompressionRequest{LossyMaxPromptTokens: 400}
	_, bareRes := b9Apply(srv, bareReq)
	if bareRes.Mode != "" || bareReq.Compression.Mode != "" {
		t.Fatalf("bare lossy under operator standard: Mode=%q req.Mode=%q, want both empty (steps %v)", bareRes.Mode, bareReq.Compression.Mode, bareRes.Steps)
	}
	if !bareRes.LossyApplied {
		t.Fatalf("bare lossy did not apply lossy trimming: %+v", bareRes)
	}

	// An explicit tool-result cap wins: the operator default
	// fills no mode, the cap stays on the request, and the cap
	// itself still truncates the old tool result. The tabular
	// message would stamp SmartCrusher if the standard default
	// leaked in.
	capReq := b9CapRequest()
	capOut, capRes := b9Apply(srv, capReq)
	if capReq.Compression.Mode != "" || capReq.Compression.ToolResultMaxChars != 300 {
		t.Fatalf("capped request under operator standard: Mode=%q cap=%d, want Mode=\"\" cap=300", capReq.Compression.Mode, capReq.Compression.ToolResultMaxChars)
	}
	if capRes.Mode != "" || b9HasStep(capRes, compress.StepSmartCrusher) {
		t.Fatalf("capped apply Mode=%q steps=%v, want no operator mode stamped", capRes.Mode, capRes.Steps)
	}
	if !b9HasStep(capRes, compress.StepToolResultCap) {
		t.Fatalf("capped apply did not stamp %q: %v", compress.StepToolResultCap, capRes.Steps)
	}
	if strings.Contains(capOut, "[smartcrusher:columns") {
		t.Fatalf("capped apply ran the operator standard pipeline:\n%s", capOut)
	}
	var cappedOld string
	for _, m := range capReq.Messages {
		if m.Role == "tool" {
			cappedOld = m.Content
		}
	}
	if got := len([]rune(cappedOld)); got > 300 {
		t.Fatalf("capped old tool result is %d runes, over the 300 cap", got)
	}
	if !strings.Contains(cappedOld, "...[truncated]") || !strings.Contains(cappedOld, "HEAD-ANCHOR") || !strings.Contains(cappedOld, "TAIL-ANCHOR") {
		t.Fatalf("capped old tool result lost its marker/head/tail: %q", cappedOld)
	}

	// An explicit output style wins: with no lossy budget the
	// style alone is the request's signal, so the operator
	// default fills no mode and the request passes through
	// untouched (a style never drops content outside the
	// lossy opt-in).
	styleReq := b9TabularRequest()
	styleReq.Compression = &provider.CompressionRequest{OutputStyle: compress.EngineStyleTerse}
	styleOut, styleRes := b9Apply(srv, styleReq)
	if styleReq.Compression.Mode != "" || styleReq.Compression.OutputStyle != compress.EngineStyleTerse {
		t.Fatalf("styled request under operator standard: Mode=%q style=%q, want Mode=\"\" style kept", styleReq.Compression.Mode, styleReq.Compression.OutputStyle)
	}
	if styleRes.Applied || styleRes.Mode != "" || styleOut != orig {
		t.Fatalf("style-only apply = %+v, want Applied=false and the original output", styleRes)
	}

	// The style is honoured, not overridden, when the request
	// also carries its lossy opt-in: the terse style runs and
	// the operator default still fills no mode.
	styledReq := &provider.ChatRequest{
		Model:       "m",
		Compression: &provider.CompressionRequest{OutputStyle: compress.EngineStyleTerse, LossyMaxPromptTokens: 500},
		Messages: []provider.Message{
			{Role: "system", Content: "you are a router"},
			{Role: "user", Content: "This is very interesting indeed and quite relevant."},
		},
	}
	styledOut, styledRes := b9Apply(srv, styledReq)
	if styledReq.Compression.Mode != "" || styledRes.Mode != "" {
		t.Fatalf("styled lossy apply: req.Mode=%q Mode=%q, want both empty (steps %v)", styledReq.Compression.Mode, styledRes.Mode, styledRes.Steps)
	}
	if !b9HasStep(styledRes, compress.StepStyleTerse) {
		t.Fatalf("styled lossy apply did not stamp %q: %v", compress.StepStyleTerse, styledRes.Steps)
	}
	if !strings.Contains(styledOut, "This is interesting") || strings.Contains(styledOut, "very") {
		t.Fatalf("terse style did not transform the output:\n%s", styledOut)
	}

	// Under the lossless operator tier the same two signals
	// win: the lossless default is not filled in over a cap
	// or a style (the cap still applies on its own opt-in).
	sess.configure(t, "lossless")

	losslessCapReq := b9CapRequest()
	_, losslessCapRes := b9Apply(srv, losslessCapReq)
	if losslessCapReq.Compression.Lossless != nil || losslessCapReq.Compression.ToolResultMaxChars != 300 {
		t.Fatalf("capped request under operator lossless: Lossless=%v cap=%d, want Lossless unset cap=300", losslessCapReq.Compression.Lossless, losslessCapReq.Compression.ToolResultMaxChars)
	}
	if !b9HasStep(losslessCapRes, compress.StepToolResultCap) {
		t.Fatalf("capped apply under operator lossless did not stamp %q: %v", compress.StepToolResultCap, losslessCapRes.Steps)
	}

	losslessStyleReq := b9WhitespaceRequest()
	losslessStyleReq.Compression = &provider.CompressionRequest{OutputStyle: compress.EngineStyleTerse}
	losslessStyleOut, losslessStyleRes := b9Apply(srv, losslessStyleReq)
	if losslessStyleReq.Compression.Lossless != nil {
		t.Fatalf("styled request under operator lossless: Lossless=%v, want unset (style wins)", *losslessStyleReq.Compression.Lossless)
	}
	if losslessStyleRes.Applied || losslessStyleOut != wsOrig {
		t.Fatalf("style-only apply under operator lossless = %+v, want Applied=false and the original output", losslessStyleRes)
	}

	// "off": back to the unconfigured behaviour.
	sess.configure(t, "off")
	offOut, offRes := b9Apply(srv, b9TabularRequest())
	if offRes.Applied || offOut != orig {
		t.Fatalf("off apply = %+v, want Applied=false and the original output", offRes)
	}
}

// TestB9CompressionTierRefineArmDisarm proves the refine tier
// arm/disarm is real against the startup state: with the tier
// installed at startup (as main.go does from the config file),
// "off" disarms it and "ultra" re-arms it — configuring is not
// a no-op reinstall.
func TestB9CompressionTierRefineArmDisarm(t *testing.T) {
	calls := 0
	stub := b9TierStub(&calls)
	defer stub.Close()
	srv := newTestServer(t, &fakeEngine{}, WithConfig(b9TierConfig(t, stub.URL)))
	// Startup install, exactly as main.go wires it from config.
	srv.SetCompressionTier(compress.NewTierClient(compress.TierConfig{
		SLMURL: stub.URL, LLMURL: stub.URL, TargetRatio: 0.40, MinMessageTokens: 12, Timeout: 5 * time.Second,
	}))
	sess := newB9TierSession(t, srv)

	// Startup-armed: an explicit ultra request refines.
	_, res := b9Apply(srv, b9UltraRequest())
	if calls == 0 || !b9HasStep(res, compress.StepSLMTier) {
		t.Fatalf("startup-armed ultra apply: calls=%d steps=%v, want refine dialled", calls, res.Steps)
	}

	// "off" disarms: the same request no longer dials the
	// endpoint and stamps no refine step.
	sess.configure(t, "off")
	armedCalls := calls
	_, res = b9Apply(srv, b9UltraRequest())
	if calls != armedCalls {
		t.Fatalf("ultra apply after off dialled the tier endpoint %d more times, want 0", calls-armedCalls)
	}
	if b9HasStep(res, compress.StepSLMTier) {
		t.Fatalf("ultra apply after off stamped %q: %v", compress.StepSLMTier, res.Steps)
	}

	// "ultra" re-arms from the config endpoints.
	sc := sess.configure(t, "ultra")
	if sc["refine_active"] != true {
		t.Fatalf("configure ultra read-back = %v, want refine_active=true", sc)
	}
	_, res = b9Apply(srv, b9UltraRequest())
	if calls == armedCalls || !b9HasStep(res, compress.StepSLMTier) {
		t.Fatalf("ultra apply after re-arm: calls=%d steps=%v, want refine dialled", calls, res.Steps)
	}

	// A server that never had a startup install arms the refine
	// tier through the tool alone.
	freshCalls := 0
	freshStub := b9TierStub(&freshCalls)
	defer freshStub.Close()
	fresh := newTestServer(t, &fakeEngine{}, WithConfig(b9TierConfig(t, freshStub.URL)))
	freshSess := newB9TierSession(t, fresh)
	if _, res := b9Apply(fresh, b9UltraRequest()); freshCalls != 0 || b9HasStep(res, compress.StepSLMTier) {
		t.Fatalf("fresh unconfigured ultra apply: calls=%d steps=%v, want heuristic-only", freshCalls, res.Steps)
	}
	freshSess.configure(t, "ultra")
	if _, res := b9Apply(fresh, b9UltraRequest()); freshCalls == 0 || !b9HasStep(res, compress.StepSLMTier) {
		t.Fatalf("fresh ultra apply after configure: calls=%d steps=%v, want refine dialled", freshCalls, res.Steps)
	}
}

// TestConfigureCompressionTierRefusals pins the refusal rules
// at the server write itself: "lossy" and unknown names are
// refused with the state unchanged, an unavailable mode is
// refused exactly when the pipeline is unavailable, names are
// normalised, and "ultra" without configured endpoints still
// sets the default with refine honestly inactive.
func TestConfigureCompressionTierRefusals(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithConfig(config.DefaultConfig(t.TempDir())))

	if _, err := srv.ConfigureCompressionTier("standard"); err != nil {
		t.Fatalf("ConfigureCompressionTier(standard) = %v, want nil", err)
	}
	for _, bad := range []string{"lossy", "banana", ""} {
		if _, err := srv.ConfigureCompressionTier(bad); err == nil {
			t.Errorf("ConfigureCompressionTier(%q) = nil error, want refusal", bad)
		}
		if st := srv.CompressionOperatorState(); st.TierName != "standard" || st.DefaultMode != "standard" {
			t.Errorf("state after refused %q = %+v, want standard/standard unchanged", bad, st)
		}
	}

	// Unavailable-mode refusal mirrors the pipeline truth.
	p, _ := compress.ResolveMode(compress.ModeContextImage, 0, compress.DefaultAvailability())
	_, err := srv.ConfigureCompressionTier("context-image")
	if p.Available && err != nil {
		t.Errorf("ConfigureCompressionTier(context-image) = %v, want nil (pipeline available)", err)
	}
	if !p.Available && err == nil {
		t.Error("ConfigureCompressionTier(context-image) = nil error, want refusal (pipeline unavailable)")
	}

	// Names normalise; ultra without endpoints sets the
	// default and reports refine inactive.
	st, err := srv.ConfigureCompressionTier(" Ultra ")
	if err != nil {
		t.Fatalf("ConfigureCompressionTier(\" Ultra \") = %v, want nil", err)
	}
	if st.TierName != "ultra" || st.DefaultMode != "ultra" || st.RefineActive {
		t.Errorf("state after ultra without endpoints = %+v, want ultra/ultra refine inactive", st)
	}
}

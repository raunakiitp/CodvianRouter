package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/translate"
)

// threadFakeTargets wires a fake relay resolver whose targets name the
// REAL wire formats the gate must consult: one Anthropic-wire target, one
// OpenAI-compatible target (empty wire), and one target speaking a
// test-only thread-capable wire (see registerThreadCapableWire).
func threadFakeTargets() *fakeRelayResolver {
	return &fakeRelayResolver{targets: map[string]*relayTarget{
		"m-anthropic": {ProviderID: "p-anthropic", ProviderName: "Anthropic", WireFormat: "anthropic"},
		"m-openai":    {ProviderID: "p-openai", ProviderName: "OpenAI-compatible", WireFormat: ""},
		"m-gemini":    {ProviderID: "p-gemini", ProviderName: "Gemini", WireFormat: "gemini"},
	}}
}

// registerThreadCapableWire registers a format that DOES support threads
// and returns a restore func. It exists so the gate can be proven to read
// the real target format: with a hardcoded OpenAI check this target's
// thread would still be refused. No other test in this package runs in
// parallel, and the cleanup restores the registry entry it replaced.
func registerThreadCapableWire(t *testing.T) {
	t.Helper()
	const wire = translate.Format("a6-r4-thread-wire")
	prev, had := translate.FormatInfoOf(wire)
	translate.RegisterFormat(&translate.FormatInfo{Name: wire, Supported: true, SupportsThread: true})
	t.Cleanup(func() {
		if had {
			translate.RegisterFormat(prev)
			return
		}
		// No public de-register: replacing it with an unsupported entry
		// restores the "not a thread carrier" fact for any later test.
		translate.RegisterFormat(&translate.FormatInfo{Name: wire, Supported: false, Reason: "test-only format; removed by cleanup"})
	})
}

func threadRequest(t *testing.T, srv *Server, body, threadID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-key-123")
	if threadID != "" {
		req.Header.Set("X-Codvian-Thread", threadID)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestThreadGateRejectsThreadOnRealTargetFormat pins A6-R4: the gate tests
// the wire format the request will ACTUALLY be translated to, so a thread
// on an Anthropic-wire target is refused with 400 thread_unsupported_request
// and the body names that pairing (openai -> claude), not a hardcoded
// OpenAI-to-OpenAI one.
func TestThreadGateRejectsThreadOnRealTargetFormat(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithRelayResolver(threadFakeTargets()))
	body := `{"model":"m-anthropic","messages":[{"role":"user","content":"hello"}]}`
	rec := threadRequest(t, srv, body, "thread-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()
	if !strings.Contains(got, "thread_unsupported_request") {
		t.Fatalf("body = %q, want it to name thread_unsupported_request", got)
	}
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if parsed.Error.Type != "invalid_request_error" {
		t.Errorf("error type = %q, want invalid_request_error", parsed.Error.Type)
	}
	// The refusal must name the REAL resolved pairing. A hardcoded OpenAI
	// check would report "openai -> openai".
	if !strings.Contains(parsed.Error.Message, "openai -> claude") {
		t.Errorf("message = %q, want the resolved openai -> claude pairing", parsed.Error.Message)
	}
	if !strings.Contains(parsed.Error.Message, "thread-123") {
		t.Errorf("message = %q, want it to name the presented thread", parsed.Error.Message)
	}
}

// TestThreadGateReadsTargetFormatNotHardcodedOpenAI is the falsifying test
// for A6-R4: a target wire that DOES declare thread support must let the
// request through. A gate that checks a hardcoded OpenAI format refuses it.
func TestThreadGateReadsTargetFormatNotHardcodedOpenAI(t *testing.T) {
	registerThreadCapableWire(t)
	targets := threadFakeTargets()
	targets.targets["m-thread-capable"] = &relayTarget{
		ProviderID: "p-threads", ProviderName: "Threads", WireFormat: "a6-r4-thread-wire",
	}
	srv := newTestServer(t, &fakeEngine{}, WithRelayResolver(targets))

	body := `{"model":"m-thread-capable","messages":[{"role":"user","content":"hello"}]}`
	rec := threadRequest(t, srv, body, "thread-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (the target format supports threads); body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "thread_unsupported_request") {
		t.Fatal("a thread-capable target format must not be refused as thread_unsupported_request")
	}
}

// TestThreadGateRefusesWhenTargetUnresolved: a thread on a model no
// provider serves yet cannot be proven carryable, so it is refused on the
// same code — never silently dropped on the way to the engine.
func TestThreadGateRefusesWhenTargetUnresolved(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithRelayResolver(threadFakeTargets()))
	body := `{"model":"model-no-provider","messages":[{"role":"user","content":"hello"}]}`
	rec := threadRequest(t, srv, body, "thread-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()
	if !strings.Contains(got, "thread_unsupported_request") ||
		!strings.Contains(got, "could not be resolved") {
		t.Fatalf("body = %q, want thread_unsupported_request naming the unresolved target", got)
	}
}

// TestThreadGateIgnoresUnthreadedRequest: a request without a thread ID
// passes the gate on every target format and is served normally.
func TestThreadGateIgnoresUnthreadedRequest(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithRelayResolver(threadFakeTargets()))
	for _, model := range []string{"m-anthropic", "m-openai", "m-gemini", "model-no-provider"} {
		body := `{"model":"` + model + `","messages":[{"role":"user","content":"hello"}]}`
		rec := threadRequest(t, srv, body, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200; body=%s", model, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "thread_unsupported_request") {
			t.Fatalf("%s: unthreaded request must not be refused as thread_unsupported_request", model)
		}
	}
}

// TestThreadGateUsesOneGateImplementation proves the server calls the
// translate gate rather than re-stating the rule: every format the gate
// refuses is refused by the server on the same code and with the gate's own
// message shape, and a thread is refused before any provider work.
func TestThreadGateUsesOneGateImplementation(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithRelayResolver(threadFakeTargets()))
	body := `{"model":"m-openai","messages":[{"role":"user","content":"hello"}]}`
	rec := threadRequest(t, srv, body, "thread-xyz")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	// The same gate, called directly with the wire the server resolved
	// (an empty wire is OpenAI-compatible by definition), produces the
	// same client-facing text.
	want, ok := translate.ThreadGateMessage(translate.ErrThreadUnsupported("thread-xyz", translate.FormatOpenAI, translate.FormatOpenAI))
	if !ok {
		t.Fatal("gate error does not carry a client-facing message")
	}
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if parsed.Error.Message != want {
		t.Fatalf("message = %q, want the gate's own text %q", parsed.Error.Message, want)
	}
}

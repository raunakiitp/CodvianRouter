// POST /v1/images/generations + POST /v1/images/edits server
// tests (M8.5): validation, verbatim passthrough, the typed
// no-capable-provider 400, the verbatim upstream-error status,
// the 503 when the engine has no images capability, and the
// apitest fixture contracts.
//
// NOTE: the routes are not registered in server.go yet —
// registration is the coordinator's wiring step (see
// internal/server/images.go header). These tests therefore call
// the handlers directly (same package), and exercise the real
// auth gate through requireAuth around the handler.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/apitest"
	"github.com/raunakiitp/codvian-router/internal/plugins"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/routetrace"
)

// imageFakeEngine is a fakeEngine that also serves images, with
// call counters and scripted results. It records the exact
// request the handler handed to the engine, so the tests can
// pin that generations JSON and edits multipart bodies travel
// verbatim.
type imageFakeEngine struct {
	*fakeEngine
	imageCalls int32
	imageResp  *provider.ImageResponse
	imageErr   error
	lastReq    provider.ImageRequest
	trace      *routetrace.RouteTrace
}

func (e *imageFakeEngine) Images(ctx context.Context, req provider.ImageRequest) (*provider.ImageResponse, error) {
	atomic.AddInt32(&e.imageCalls, 1)
	e.lastReq = req
	if e.imageErr != nil {
		return nil, e.imageErr
	}
	if e.imageResp != nil {
		return e.imageResp, nil
	}
	return &provider.ImageResponse{
		StatusCode: 200,
		Body:       json.RawMessage(`{"created":1794000000,"data":[{"b64_json":"AAAABBBB"}],"model":"mock-model","usage":{"input_tokens":10,"output_tokens":15,"total_tokens":25}}`),
		Model:      "mock-model",
		Usage:      provider.Usage{PromptTokens: 10, CompletionTokens: 15, TotalTokens: 25},
	}, nil
}

func (e *imageFakeEngine) LastTrace() *routetrace.RouteTrace { return e.trace }

func doImageReq(t *testing.T, srv *Server, handler http.HandlerFunc, method, path string, body []byte, contentType, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestImagesGenerationsValidation(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	for _, body := range []string{
		`{"prompt":"x"}`,
		`{"model":"m"}`,
		`{"model":"m","prompt":""}`,
		`{"model":"m","prompt":"x","stream":true}`,
		`not json`,
		``,
	} {
		rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", body, rec.Code)
		}
	}
	if eng.imageCalls != 0 {
		t.Errorf("engine calls = %d, want 0 (validation before dialling)", eng.imageCalls)
	}
}

func TestImagesEditsValidation(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	// Not multipart at all.
	rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", []byte(`{"model":"m"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("json edits body: status = %d, want 400", rec.Code)
	}
	// Multipart without a model field.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("prompt", "Add a lighthouse")
	_ = mw.Close()
	rec = doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("multipart without model: status = %d, want 400", rec.Code)
	}
	if eng.imageCalls != 0 {
		t.Errorf("engine calls = %d, want 0", eng.imageCalls)
	}
}

func TestImagesMethodNotAllowed(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodGet, "/v1/images/generations", nil, "", "test-key-123")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

// Auth: the real requireAuth gate around the handler refuses a
// missing or wrong gateway key before the engine is ever called,
// and admits the test key.
func TestImagesAuthRequired(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	gated := srv.requireAuth(srv.handleImagesGenerations)
	body := []byte(`{"model":"mock-model","prompt":"A red sailboat"}`)
	for _, key := range []string{"", "wrong-key"} {
		rec := doImageReq(t, srv, gated, http.MethodPost, "/v1/images/generations", body, "application/json", key)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d, want 401", key, rec.Code)
		}
	}
	if eng.imageCalls != 0 {
		t.Errorf("engine calls = %d, want 0 (auth first)", eng.imageCalls)
	}
	rec := doImageReq(t, srv, gated, http.MethodPost, "/v1/images/generations", body, "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Errorf("test key: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if eng.imageCalls != 1 {
		t.Errorf("engine calls = %d, want 1", eng.imageCalls)
	}
}

// A server whose engine has no images capability answers 503,
// never a faked image.
func TestImagesEngineWithoutCapabilityIs503(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(`{"model":"m","prompt":"x"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

// No capable provider (every target native-wire): an honest 400
// naming the endpoint, never a 502.
func TestImagesNoCapableProviderIs400(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageErr: &router.NoCapableProviderError{Endpoint: provider.EndpointImages, Model: "mock-model"}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(`{"model":"mock-model","prompt":"x"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "images") {
		t.Errorf("body = %q, want it to name the images endpoint", rec.Body.String())
	}
}

// Generations success: the engine's body is returned verbatim,
// the surface is named, and the engine saw the exact JSON the
// client sent.
func TestImagesGenerationsVerbatim(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	body := `{"model":"mock-model","prompt":"A red sailboat","size":"1024x1024"}`
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Codvian-Endpoint"); got != "images" {
		t.Errorf("X-Codvian-Endpoint = %q, want images", got)
	}
	if !strings.Contains(rec.Body.String(), `"b64_json":"AAAABBBB"`) {
		t.Errorf("body = %s, want the engine's b64_json verbatim", rec.Body.String())
	}
	if string(eng.lastReq.Body) != body {
		t.Errorf("engine body = %s, want verbatim %s", eng.lastReq.Body, body)
	}
	if eng.lastReq.Operation != provider.ImageGenerations || eng.lastReq.Model != "mock-model" || eng.lastReq.PromptText != "A red sailboat" {
		t.Errorf("engine request = %+v, want generations/mock-model with the prompt", eng.lastReq)
	}
}

// Edits success: the raw multipart bytes reach the engine byte
// for byte, boundary and binary part included — never decoded
// and rebuilt.
func TestImagesEditsMultipartVerbatim(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "mock-model")
	_ = mw.WriteField("prompt", "Add a lighthouse")
	part, err := mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	// Fake PNG bytes (header + a few payload bytes, not a real image).
	_, _ = part.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02, 0x03})
	_ = mw.Close()
	raw := buf.Bytes()
	rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", raw, mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(eng.lastReq.Body, raw) {
		t.Errorf("engine body differs from the client's raw multipart bytes (%d vs %d bytes)", len(eng.lastReq.Body), len(raw))
	}
	if eng.lastReq.ContentType != mw.FormDataContentType() {
		t.Errorf("engine Content-Type = %q, want %q", eng.lastReq.ContentType, mw.FormDataContentType())
	}
	if eng.lastReq.Operation != provider.ImageEdits || eng.lastReq.Model != "mock-model" || eng.lastReq.PromptText != "Add a lighthouse" {
		t.Errorf("engine request = %+v, want edits/mock-model with the prompt", eng.lastReq)
	}
}

// Upstream errors surface with the upstream's own status and
// error body, verbatim — not a gateway-invented 502.
func TestImagesUpstreamErrorVerbatim(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageErr: &provider.UpstreamError{
		StatusCode: 400,
		Body:       `{"error":{"message":"The image could not be generated: mock policy refusal.","type":"mock_policy_error"}}`,
	}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(`{"model":"mock-model","prompt":"x"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want the upstream's 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "mock policy refusal") {
		t.Errorf("body = %s, want the upstream error body verbatim", rec.Body.String())
	}
}

// A malformed upstream 200 must answer 502, never 200 — the
// reviewer's probe, reproduced: the fake engine returns the
// exact UpstreamError PostImage used to build for an
// unparseable 200 (StatusCode 200, "malformed images
// response: ..."), and the handler must clamp it to 502 so the
// wire and the telemetry (which already logs upstream_5xx)
// agree.
func TestImagesMalformedUpstream200Is502(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageErr: &provider.UpstreamError{
		StatusCode: http.StatusOK,
		Body:       "malformed images response: unexpected end of JSON input",
	}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(`{"model":"mock-model","prompt":"x"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502 (malformed upstream 200 is an upstream failure, never a 200)", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "malformed images response") {
		t.Errorf("body = %q, want the malformed-response error body", rec.Body.String())
	}
}

// A 429 from the engine forwards the upstream's Retry-After
// end to end at server level: 429 + Retry-After header + the
// upstream error body verbatim.
func TestImagesRateLimitRetryAfterForwarded(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageErr: &provider.RateLimitError{
		RetryAfter:        7 * time.Second,
		RetryAfterPresent: true,
		Body:              `{"error":{"message":"rate limited","type":"rate_limit_error"}}`,
	}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(`{"model":"mock-model","prompt":"x"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Errorf("Retry-After = %q, want \"7\"", got)
	}
	if !strings.Contains(rec.Body.String(), "rate limited") {
		t.Errorf("body = %s, want the upstream error body verbatim", rec.Body.String())
	}
}

// A plugin model rewrite on generations reaches the engine and
// the upstream body as the rewritten model: the engine resolves
// the chain for B, the JSON body names B, and the ledger names
// B — never a mix where the body says B and the engine saw A.
func TestImagesPluginModelRewriteSyncsGenerations(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	reg := plugins.New()
	if err := reg.Register(modelRewritePlugin{}, false); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, eng, WithPlugins(reg), WithTimeout(10*time.Second))
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(`{"model":"mock-model","prompt":"A red sailboat"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if eng.lastReq.Model != "rewritten-model" {
		t.Errorf("engine saw model = %q, want %q (the plugin rewrite)", eng.lastReq.Model, "rewritten-model")
	}
	var sent struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(eng.lastReq.Body, &sent); err != nil {
		t.Fatalf("engine body is not valid JSON: %v", err)
	}
	if sent.Model != "rewritten-model" {
		t.Errorf("engine body model = %q, want %q (body and engine must agree on the rewritten model)", sent.Model, "rewritten-model")
	}
}

// Size round-trip e2e: the client asks for an aspect ratio, the
// engine receives the canonical OpenAI size, and the response's
// size maps back to the ratio the client asked for.
func TestImagesSizeRoundTrip(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageResp: &provider.ImageResponse{
		StatusCode: 200,
		Body:       json.RawMessage(`{"created":1794000000,"data":[{"b64_json":"AAAABBBB"}],"model":"mock-model","size":"1792x1024","usage":{"input_tokens":10,"output_tokens":15,"total_tokens":25}}`),
		Model:      "mock-model",
		Usage:      provider.Usage{PromptTokens: 10, CompletionTokens: 15, TotalTokens: 25},
	}}
	srv := newTestServer(t, eng)
	body := `{"model":"mock-model","prompt":"A red sailboat","size":"16:9"}`
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	// The request carried the mapped size upstream.
	if !strings.Contains(string(eng.lastReq.Body), `"size":"1792x1024"`) {
		t.Errorf("engine body = %s, want it to carry the mapped size 1792x1024", eng.lastReq.Body)
	}
	if strings.Contains(string(eng.lastReq.Body), `"size":"16:9"`) {
		t.Error("engine body still carries the client ratio: the size mapping call was not applied")
	}
	// The response mapped the size back to the requested ratio,
	// everything else verbatim.
	if !strings.Contains(rec.Body.String(), `"size":"16:9"`) {
		t.Errorf("client body = %s, want the size mapped back to 16:9", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"b64_json":"AAAABBBB"`) {
		t.Errorf("client body = %s, want the response verbatim apart from the mapped size", rec.Body.String())
	}
	if eng.lastReq.Model != "mock-model" || eng.lastReq.PromptText != "A red sailboat" {
		t.Errorf("engine request = %+v, want generations/mock-model with the prompt", eng.lastReq)
	}
}

// Call-site guard: the aspect-ratio -> size mapping really happens
// at the generations call site. If the OpenAISizeForAspectRatio call
// is removed from resolvedImageSize, the engine receives "16:9"
// instead of "1792x1024" and this test fails; restoring the call
// makes it pass again (that fail/restore cycle is the bite proof).
func TestImagesSizeMappingCallSite(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)

	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"mock-model","prompt":"x","size":"16:9"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(eng.lastReq.Body), `"size":"1792x1024"`) {
		t.Errorf("engine body = %s, want the mapped size 1792x1024 at the call site", eng.lastReq.Body)
	}
	if strings.Contains(string(eng.lastReq.Body), `"size":"16:9"`) {
		t.Error("engine body still carries the client ratio: the size mapping call was not applied")
	}
	// A literal known size passes through unchanged.
	eng = &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv = newTestServer(t, eng)
	rec = doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"mock-model","prompt":"x","size":"1024x1024"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(eng.lastReq.Body), `"size":"1024x1024"`) {
		t.Errorf("engine body = %s, want the known size passed through", eng.lastReq.Body)
	}
	// A malformed size is refused before dialling: zero engine calls.
	eng = &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv = newTestServer(t, eng)
	rec = doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"mock-model","prompt":"x","size":"bogus"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if eng.imageCalls != 0 {
		t.Errorf("engine calls = %d, want 0 (malformed size refused before dialling)", eng.imageCalls)
	}
}

// A size mapping must not COST the request its other fields: an
// aspect-ratio request with n=3, quality and user set (plus
// response_format) reaches the upstream with EVERY field intact and
// only the size mapped. The upstream payload is asserted field by
// field — a re-encode from a reduced struct would drop n,
// response_format, quality and user, and this test fails on that
// field loss.
func TestImagesGenerationsSizeMappingPreservesAllFields(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	body := `{"model":"mock-model","prompt":"A red sailboat","size":"16:9","n":3,"quality":"high","user":"acct-42","response_format":"b64_json"}`
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(eng.lastReq.Body, &sent); err != nil {
		t.Fatalf("engine body is not a JSON object: %v (body: %s)", err, eng.lastReq.Body)
	}
	want := map[string]string{
		"model":           `"mock-model"`,
		"prompt":          `"A red sailboat"`,
		"n":               `3`,
		"quality":         `"high"`,
		"user":            `"acct-42"`,
		"response_format": `"b64_json"`,
		"size":            `"1792x1024"`,
	}
	for name, wantRaw := range want {
		got, ok := sent[name]
		if !ok {
			t.Errorf("upstream payload has no %q field (payload: %s)", name, eng.lastReq.Body)
			continue
		}
		if string(got) != wantRaw {
			t.Errorf("upstream payload field %q = %s, want %s", name, got, wantRaw)
		}
	}
	if len(sent) != len(want) {
		t.Errorf("upstream payload has %d fields, want %d (payload: %s)", len(sent), len(want), eng.lastReq.Body)
	}
	if eng.lastReq.Operation != provider.ImageGenerations || eng.lastReq.Model != "mock-model" || eng.lastReq.PromptText != "A red sailboat" {
		t.Errorf("engine request = %+v, want generations/mock-model with the prompt", eng.lastReq)
	}
}

// An unsupported but WELL-FORMED size ("640x480") must be refused
// honestly before any provider is dialled — never passed through for
// the upstream to accept or reject at a wrong aspect. A malformed
// size is refused the same way, and the refusal body names the size
// that was refused.
func TestImagesGenerationsUnsupportedSizeRejected(t *testing.T) {
	for _, size := range []string{"640x480", "200x100", "bogus", "16/9"} {
		eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
		srv := newTestServer(t, eng)
		body := fmt.Sprintf(`{"model":"mock-model","prompt":"x","size":%q}`, size)
		rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("size %q: status = %d, want 400 (body: %s)", size, rec.Code, rec.Body.String())
			continue
		}
		if eng.imageCalls != 0 {
			t.Errorf("size %q: engine calls = %d, want 0 (refused before dialling)", size, eng.imageCalls)
		}
		if !strings.Contains(rec.Body.String(), size) {
			t.Errorf("size %q: body = %q, want it to name the refused size", size, rec.Body.String())
		}
	}
}

// The edits path maps the size too: an aspect ratio in the multipart
// "size" field becomes the canonical OpenAI size upstream, while
// every other field (n, quality, user) and the binary image part
// travel intact.
func TestImagesEditsSizeMapping(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02, 0x03}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "mock-model")
	_ = mw.WriteField("prompt", "Add a lighthouse")
	_ = mw.WriteField("size", "16:9")
	_ = mw.WriteField("n", "3")
	_ = mw.WriteField("quality", "high")
	_ = mw.WriteField("user", "acct-42")
	part, err := mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(imageBytes); err != nil {
		t.Fatalf("write image part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("mw.Close: %v", err)
	}

	rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	fields, files := readMultipartFields(t, eng.lastReq.Body, eng.lastReq.ContentType)
	want := map[string]string{
		"model":   "mock-model",
		"prompt":  "Add a lighthouse",
		"n":       "3",
		"quality": "high",
		"user":    "acct-42",
		"size":    "1792x1024",
	}
	for name, wantValue := range want {
		got, ok := fields[name]
		if !ok {
			t.Errorf("upstream multipart body has no %q field (fields: %v)", name, fields)
			continue
		}
		if got != wantValue {
			t.Errorf("upstream multipart field %q = %q, want %q", name, got, wantValue)
		}
	}
	if got := files["image"]; !bytes.Equal(got, imageBytes) {
		t.Errorf("upstream image part = %x, want byte-identical %x", got, imageBytes)
	}
	if eng.lastReq.Operation != provider.ImageEdits || eng.lastReq.Model != "mock-model" || eng.lastReq.PromptText != "Add a lighthouse" {
		t.Errorf("engine request = %+v, want edits/mock-model with the prompt", eng.lastReq)
	}
}

// An unsupported but WELL-FORMED size in an edits multipart body is
// refused honestly too, before any provider is dialled: the upstream
// never sees the bad size, and the refusal names it.
func TestImagesEditsUnsupportedSizeRejected(t *testing.T) {
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n'}
	for _, size := range []string{"640x480", "bogus"} {
		eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
		srv := newTestServer(t, eng)
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("model", "mock-model")
		_ = mw.WriteField("prompt", "Add a lighthouse")
		_ = mw.WriteField("size", size)
		part, err := mw.CreateFormFile("image", "in.png")
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		_, _ = part.Write(imageBytes)
		_ = mw.Close()

		rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("size %q: status = %d, want 400 (body: %s)", size, rec.Code, rec.Body.String())
			continue
		}
		if eng.imageCalls != 0 {
			t.Errorf("size %q: engine calls = %d, want 0", size, eng.imageCalls)
		}
		if !strings.Contains(rec.Body.String(), size) {
			t.Errorf("size %q: body = %q, want it to name the refused size", size, rec.Body.String())
		}
	}
}

// A canonical size ("1024x1024") on an edits body needs no mapping:
// the body reaches the engine UNCHANGED — same bytes, same boundary
// — because nothing in it had to change.
func TestImagesEditsCanonicalSizeTravelsVerbatim(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n'}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "mock-model")
	_ = mw.WriteField("prompt", "Add a lighthouse")
	_ = mw.WriteField("size", "1024x1024")
	part, _ := mw.CreateFormFile("image", "in.png")
	_, _ = part.Write(imageBytes)
	_ = mw.Close()
	raw := buf.Bytes()

	rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", raw, mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(eng.lastReq.Body, raw) {
		t.Errorf("engine body differs from the client's multipart bytes (mapped an unchanged size: %d vs %d bytes)", len(eng.lastReq.Body), len(raw))
	}
	if eng.lastReq.ContentType != mw.FormDataContentType() {
		t.Errorf("engine Content-Type = %q, want %q (unchanged size keeps the original boundary)", eng.lastReq.ContentType, mw.FormDataContentType())
	}
}

// readMultipartFields parses a multipart/form-data body into its text
// fields (first value per name wins) and its file parts (name ->
// bytes), for tests asserting what the upstream received.
func readMultipartFields(t *testing.T, body []byte, contentType string) (fields map[string]string, files map[string][]byte) {
	t.Helper()
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("parse content type: %v", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		t.Fatal("content type has no multipart boundary")
	}
	fields = map[string]string{}
	files = map[string][]byte{}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read multipart part: %v", err)
		}
		content, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read multipart part content: %v", err)
		}
		if part.FileName() != "" {
			files[part.FormName()] = content
			continue
		}
		if _, ok := fields[part.FormName()]; !ok {
			fields[part.FormName()] = string(content)
		}
	}
	return fields, files
}

// sniffMultipartFields: model/prompt come out of the raw stream;
// file parts are skipped, not loaded as fields.
func TestSniffMultipartFields(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "mock-model")
	_ = mw.WriteField("prompt", "Add a lighthouse")
	part, _ := mw.CreateFormFile("image", "in.png")
	_, _ = part.Write([]byte{0x89, 'P', 'N', 'G'})
	_ = mw.Close()
	model, prompt, err := sniffMultipartFields(buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	if model != "mock-model" || prompt != "Add a lighthouse" {
		t.Errorf("model=%q prompt=%q, want mock-model / Add a lighthouse", model, prompt)
	}
	if _, _, err := sniffMultipartFields(buf.Bytes(), "multipart/form-data"); err == nil {
		t.Error("missing boundary: want an error, got nil")
	}
}

// --- apitest fixture contracts (m8.5) ---

// Generations 200: the fixture's recorded response is what the
// fake engine returns; apitest.Run pins the handler answers 200
// with the recorded fields.
func TestImagesGenerations200Fixture(t *testing.T) {
	f := apitest.LoadFixture(t, "m8.5", "images-generations-200")
	raw, err := json.Marshal(f.RecordedResponse.Body)
	if err != nil {
		t.Fatalf("marshal recorded response: %v", err)
	}
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageResp: &provider.ImageResponse{
		StatusCode: f.RecordedResponse.Status,
		Body:       json.RawMessage(raw),
		Model:      f.Model,
		Usage:      provider.Usage{PromptTokens: 10, CompletionTokens: 15, TotalTokens: 25},
	}}
	srv := newTestServer(t, eng)
	apitest.Run(t, http.HandlerFunc(srv.handleImagesGenerations), f)
}

// Generations 400: the fixture's recorded error is what the fake
// engine returns as an UpstreamError; the handler must answer
// with the upstream's status and error body.
func TestImagesGenerations400UpstreamErrorFixture(t *testing.T) {
	f := apitest.LoadFixture(t, "m8.5", "images-generations-400-upstream-error")
	raw, err := json.Marshal(f.RecordedResponse.Body)
	if err != nil {
		t.Fatalf("marshal recorded response: %v", err)
	}
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageErr: &provider.UpstreamError{
		StatusCode: f.RecordedResponse.Status,
		Body:       string(raw),
	}}
	srv := newTestServer(t, eng)
	apitest.Run(t, http.HandlerFunc(srv.handleImagesGenerations), f)
}

// Edits 200: the harness cannot send multipart, so the test
// builds a real multipart request itself, loads the fixture for
// the recorded response + assertions, and checks with
// CheckResponse directly.
func TestImagesEdits200Fixture(t *testing.T) {
	f := apitest.LoadFixture(t, "m8.5", "images-edits-200")
	raw, err := json.Marshal(f.RecordedResponse.Body)
	if err != nil {
		t.Fatalf("marshal recorded response: %v", err)
	}
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}, imageResp: &provider.ImageResponse{
		StatusCode: f.RecordedResponse.Status,
		Body:       json.RawMessage(raw),
		Model:      f.Model,
	}}
	srv := newTestServer(t, eng)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", f.Model)
	_ = mw.WriteField("prompt", "Add a lighthouse")
	part, err := mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte{0x89, 'P', 'N', 'G'})
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, f.Path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer test-key-123")
	rec := httptest.NewRecorder()
	srv.handleImagesEdits(rec, req)
	resp := rec.Result()
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	if err := apitest.CheckResponse(resp, respBody, f); err != nil {
		t.Fatalf("apitest: fixture %s/%s: %v", f.Slice, f.Name, err)
	}
}

// Toggle proof: the same 200 response must FAIL when the
// fixture expects a different status.
func TestImagesGenerationsFixtureWrongStatusFails(t *testing.T) {
	f := apitest.LoadFixture(t, "m8.5", "images-generations-200")
	f.Assert.Status = 201 // wrong on purpose: the response is 200
	raw, err := json.Marshal(f.RecordedResponse.Body)
	if err != nil {
		t.Fatalf("marshal recorded response: %v", err)
	}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}}
	if err := apitest.CheckResponse(resp, raw, f); err == nil {
		t.Fatal("CheckResponse accepted a 200 response against assert.status 201")
	} else if !strings.Contains(err.Error(), "status") {
		t.Fatalf("wrong-status error should name status, got: %v", err)
	}
}

// Arbitrary resolution accept tests for gpt-image-2 family models.
// The catalog documents gpt-image-2, gpt-image-2.5-flare, and
// gpt-image-2.5-sunburst as supporting arbitrary resolutions where
// both dimensions are divisible by 16, aspect ratio is between 1:3
// and 3:1, the longest edge is at most 3840, and the pixel count
// is between 655,360 and 8,294,400. These tests verify that the
// three documented example sizes are ACCEPTED and forwarded VERBATIM
// on both generations and edits paths.
func TestImagesArbitraryResolutionAccepted(t *testing.T) {
	acceptSizes := []string{
		"1536x864",  // docs example: 16:9, divisible by 16, within bounds
		"2048x1152", // 16:9, divisible by 16, within bounds
		"3840x2160", // max size: 16:9, divisible by 16, at boundary
	}
	models := []string{
		"gpt-image-2",
		"gpt-image-2.5-flare",
		"gpt-image-2.5-sunburst",
	}
	for _, model := range models {
		for _, size := range acceptSizes {
			t.Run(fmt.Sprintf("generations/%s/%s", model, size), func(t *testing.T) {
				eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
				srv := newTestServer(t, eng)
				body := fmt.Sprintf(`{"model":%q,"prompt":"test","size":%q}`, model, size)
				rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
				if rec.Code != http.StatusOK {
					t.Errorf("model %s size %s: status = %d, want 200 (body: %s)", model, size, rec.Code, rec.Body.String())
					return
				}
				// The size must be forwarded VERBATIM (no mapping).
				if !strings.Contains(string(eng.lastReq.Body), fmt.Sprintf(`"size":%q`, size)) {
					t.Errorf("model %s size %s: engine body = %s, want size forwarded verbatim", model, size, eng.lastReq.Body)
				}
				if eng.lastReq.Model != model {
					t.Errorf("model %s size %s: engine model = %q, want %q", model, size, eng.lastReq.Model, model)
				}
				if eng.imageCalls != 1 {
					t.Errorf("model %s size %s: engine calls = %d, want 1", model, size, eng.imageCalls)
				}
			})
			t.Run(fmt.Sprintf("edits/%s/%s", model, size), func(t *testing.T) {
				eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
				srv := newTestServer(t, eng)
				imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02, 0x03}
				var buf bytes.Buffer
				mw := multipart.NewWriter(&buf)
				_ = mw.WriteField("model", model)
				_ = mw.WriteField("prompt", "test")
				_ = mw.WriteField("size", size)
				part, err := mw.CreateFormFile("image", "in.png")
				if err != nil {
					t.Fatalf("CreateFormFile: %v", err)
				}
				_, _ = part.Write(imageBytes)
				_ = mw.Close()

				rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
				if rec.Code != http.StatusOK {
					t.Errorf("model %s size %s: status = %d, want 200 (body: %s)", model, size, rec.Code, rec.Body.String())
					return
				}
				fields, files := readMultipartFields(t, eng.lastReq.Body, eng.lastReq.ContentType)
				if fields["size"] != size {
					t.Errorf("model %s size %s: upstream size field = %q, want %q (verbatim)", model, size, fields["size"], size)
				}
				if fields["model"] != model {
					t.Errorf("model %s size %s: upstream model = %q, want %q", model, size, fields["model"], model)
				}
				if !bytes.Equal(files["image"], imageBytes) {
					t.Errorf("model %s size %s: image part not byte-identical", model, size)
				}
				if eng.imageCalls != 1 {
					t.Errorf("model %s size %s: engine calls = %d, want 1", model, size, eng.imageCalls)
				}
			})
		}
	}
}

// Arbitrary resolution refuse tests: sizes that are out of bounds or
// don't meet the divisible-by-16 rule must be REFUSED pre-dial with a
// typed error, on both generations and edits paths, for both
// arbitrary-resolution models and non-arbitrary-resolution models.
func TestImagesArbitraryResolutionRefused(t *testing.T) {
	// Refuse cases: (description, size, shouldWorkForArbitraryModels)
	refuseCases := []struct {
		name                   string
		size                   string
		shouldWorkForArbitrary bool // false = should be refused for all models
	}{
		{"non-divisible-by-16", "1536x865", false},      // height not divisible by 16
		{"out-of-bounds-width", "4000x3000", false},     // longest edge above 3840, pixels above max
		{"out-of-bounds-height", "3840x3000", false},    // pixels above the 8,294,400 maximum
		{"aspect-ratio-too-wide", "4000x1000", false},   // 4:1 > 3:1
		{"aspect-ratio-too-tall", "1000x4000", false},   // 1:4 < 1:3
		{"pixel-count-exceeds", "3840x2161", false},     // height not divisible by 16, pixels above max
		{"not-divisible-1000x1000", "1000x1000", false}, // neither divisible by 16
	}
	models := []string{
		"gpt-image-2",
		"gpt-image-2.5-flare",
		"gpt-image-2.5-sunburst",
		"gpt-image-1", // non-arbitrary model
		"dall-e-3",    // non-arbitrary model
		"mock-model",  // non-arbitrary model
	}
	for _, model := range models {
		isArbitrary := isArbitraryResolutionModel(model)
		for _, rc := range refuseCases {
			t.Run(fmt.Sprintf("generations/%s/%s", model, rc.name), func(t *testing.T) {
				eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
				srv := newTestServer(t, eng)
				body := fmt.Sprintf(`{"model":%q,"prompt":"test","size":%q}`, model, rc.size)
				rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
				if rec.Code != http.StatusBadRequest {
					t.Errorf("model %s size %s (%s): status = %d, want 400 (body: %s)", model, rc.size, rc.name, rec.Code, rec.Body.String())
					return
				}
				if eng.imageCalls != 0 {
					t.Errorf("model %s size %s (%s): engine calls = %d, want 0 (refused before dialling)", model, rc.size, rc.name, eng.imageCalls)
				}
				if !strings.Contains(rec.Body.String(), rc.size) {
					t.Errorf("model %s size %s (%s): body = %q, want it to name the refused size", model, rc.size, rc.name, rec.Body.String())
				}
			})
			t.Run(fmt.Sprintf("edits/%s/%s", model, rc.name), func(t *testing.T) {
				eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
				srv := newTestServer(t, eng)
				imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
				var buf bytes.Buffer
				mw := multipart.NewWriter(&buf)
				_ = mw.WriteField("model", model)
				_ = mw.WriteField("prompt", "test")
				_ = mw.WriteField("size", rc.size)
				part, err := mw.CreateFormFile("image", "in.png")
				if err != nil {
					t.Fatalf("CreateFormFile: %v", err)
				}
				_, _ = part.Write(imageBytes)
				_ = mw.Close()

				rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
				if rec.Code != http.StatusBadRequest {
					t.Errorf("model %s size %s (%s): status = %d, want 400 (body: %s)", model, rc.size, rc.name, rec.Code, rec.Body.String())
					return
				}
				if eng.imageCalls != 0 {
					t.Errorf("model %s size %s (%s): engine calls = %d, want 0", model, rc.size, rc.name, eng.imageCalls)
				}
				if !strings.Contains(rec.Body.String(), rc.size) {
					t.Errorf("model %s size %s (%s): body = %q, want it to name the refused size", model, rc.size, rc.name, rec.Body.String())
				}
			})
		}
		// For arbitrary models, also verify that valid arbitrary sizes still work
		// (this is a sanity check that we didn't break the accept path).
		if isArbitrary {
			for _, size := range []string{"1536x864", "2048x1152", "3840x2160"} {
				t.Run(fmt.Sprintf("generations/%s/%s-sanity", model, size), func(t *testing.T) {
					eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
					srv := newTestServer(t, eng)
					body := fmt.Sprintf(`{"model":%q,"prompt":"test","size":%q}`, model, size)
					rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
					if rec.Code != http.StatusOK {
						t.Errorf("model %s size %s (sanity): status = %d, want 200", model, size, rec.Code)
					}
					if eng.imageCalls != 1 {
						t.Errorf("model %s size %s (sanity): engine calls = %d, want 1", model, size, eng.imageCalls)
					}
				})
			}
		}
	}
}

// Bite proof: disable arbitrary resolution acceptance and verify the
// accept tests fail; re-enable and verify they pass. This test runs
// the accept logic directly through validateArbitraryResolution to
// prove the bite.
func TestImagesArbitraryResolutionBiteProof(t *testing.T) {
	// Test the validation function directly.
	acceptCases := []string{"1536x864", "2048x1152", "3840x2160"}
	refuseCases := []string{"1536x865", "4000x3000", "1000x1000", "3840x2161"}

	// Verify accept cases pass validation.
	for _, size := range acceptCases {
		w, h, ok := validateArbitraryResolution(size)
		if !ok {
			t.Errorf("validateArbitraryResolution(%q) = ok=false, want true (accept case)", size)
		}
		if w <= 0 || h <= 0 {
			t.Errorf("validateArbitraryResolution(%q) = (%d, %d), want positive dimensions", size, w, h)
		}
	}

	// Verify refuse cases fail validation.
	for _, size := range refuseCases {
		_, _, ok := validateArbitraryResolution(size)
		if ok {
			t.Errorf("validateArbitraryResolution(%q) = ok=true, want false (refuse case)", size)
		}
	}

	// Bite: temporarily make isArbitraryResolutionModel return false
	// for all models, and verify that the accept sizes would be rejected
	// by resolvedImageSize.
	originalArbitraryModels := arbitraryResolutionModels
	arbitraryResolutionModels = map[string]bool{} // empty = no models support it
	defer func() { arbitraryResolutionModels = originalArbitraryModels }()

	for _, size := range acceptCases {
		mapped, supported := resolvedImageSize(size, "gpt-image-2")
		if supported {
			t.Errorf("bite proof: resolvedImageSize(%q, gpt-image-2) with empty arbitraryResolutionModels = supported=%v, want false", size, supported)
		}
		if mapped != "" {
			t.Errorf("bite proof: resolvedImageSize(%q, gpt-image-2) with empty arbitraryResolutionModels = mapped=%q, want empty", size, mapped)
		}
	}

	// Restore and verify they pass again.
	arbitraryResolutionModels = originalArbitraryModels
	for _, size := range acceptCases {
		mapped, supported := resolvedImageSize(size, "gpt-image-2")
		if !supported {
			t.Errorf("restored: resolvedImageSize(%q, gpt-image-2) = supported=%v, want true", size, supported)
		}
		if mapped != size {
			t.Errorf("restored: resolvedImageSize(%q, gpt-image-2) = mapped=%q, want %q (verbatim)", size, mapped, size)
		}
	}
}

// Documented arbitrary-resolution bounds: both dimensions divisible
// by 16, longest edge at most 3840, aspect ratio between 1:3 and
// 3:1, and a pixel count between 655,360 and 8,294,400. The
// minimum pixel bound and the longest-edge rule (not a 3840x2160
// box) are the parts an earlier validator missed: 640x640 was
// forwarded to an upstream that rejects it, while documented-valid
// portrait and square sizes such as 2160x3840 and 2560x2560 were
// refused.
func TestImagesArbitraryResolutionDocumentedBounds(t *testing.T) {
	accept := []string{
		"2160x3840", // portrait at the longest-edge bound
		"2448x3264", // documented-valid portrait
		"3264x2448", // documented-valid landscape
		"2560x2560", // documented-valid square above 2160 on both edges
		"3840x2160", // pixel-count maximum, exactly 8,294,400
		"1024x640",  // pixel-count minimum, exactly 655,360
		"640x1024",  // pixel-count minimum, portrait
		"3072x1024", // aspect ratio exactly 3:1
		"1024x3072", // aspect ratio exactly 1:3
	}
	for _, size := range accept {
		if _, _, ok := validateArbitraryResolution(size); !ok {
			t.Errorf("validateArbitraryResolution(%q) = ok=false, want true (documented-valid)", size)
		}
		if mapped, supported := resolvedImageSize(size, "gpt-image-2"); !supported || mapped != size {
			t.Errorf("resolvedImageSize(%q, gpt-image-2) = (%q, %v), want (%q, true)", size, mapped, supported, size)
		}
	}
	refuse := []string{
		"640x640",   // 409,600 pixels: below the 655,360 minimum
		"1024x624",  // 638,976 pixels: below the minimum
		"3840x2176", // 8,355,840 pixels: above the 8,294,400 maximum
		"3856x2048", // longest edge above 3840 (pixels and ratio in range)
		"2048x3856", // longest edge above 3840, portrait (pixels and ratio in range)
		"3088x1024", // aspect ratio wider than 3:1
		"1024x3088", // aspect ratio taller than 1:3
		"1536x865",  // height not divisible by 16
	}
	for _, size := range refuse {
		if _, _, ok := validateArbitraryResolution(size); ok {
			t.Errorf("validateArbitraryResolution(%q) = ok=true, want false (outside documented bounds)", size)
		}
		if _, supported := resolvedImageSize(size, "gpt-image-2"); supported {
			t.Errorf("resolvedImageSize(%q, gpt-image-2) = supported=true, want false", size)
		}
	}

	// End to end: below-minimum sizes are refused pre-dial on the
	// generations path, and documented-valid portrait sizes travel
	// verbatim on both paths.
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"gpt-image-2","prompt":"test","size":"640x640"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("generations 640x640: status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if eng.imageCalls != 0 {
		t.Errorf("generations 640x640: engine calls = %d, want 0 (refused before dialling)", eng.imageCalls)
	}

	eng = &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv = newTestServer(t, eng)
	rec = doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"gpt-image-2","prompt":"test","size":"2160x3840"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Errorf("generations 2160x3840: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(eng.lastReq.Body), `"size":"2160x3840"`) {
		t.Errorf("generations 2160x3840: engine body = %s, want size forwarded verbatim", eng.lastReq.Body)
	}

	eng = &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv = newTestServer(t, eng)
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "gpt-image-2")
	_ = mw.WriteField("prompt", "test")
	_ = mw.WriteField("size", "2560x2560")
	part, err := mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(imageBytes)
	_ = mw.Close()
	rec = doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Errorf("edits 2560x2560: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	fields, _ := readMultipartFields(t, eng.lastReq.Body, eng.lastReq.ContentType)
	if fields["size"] != "2560x2560" {
		t.Errorf("edits 2560x2560: upstream size field = %q, want verbatim", fields["size"])
	}

	eng = &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv = newTestServer(t, eng)
	buf.Reset()
	mw = multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "gpt-image-2")
	_ = mw.WriteField("prompt", "test")
	_ = mw.WriteField("size", "640x640")
	part, err = mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(imageBytes)
	_ = mw.Close()
	rec = doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("edits 640x640: status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if eng.imageCalls != 0 {
		t.Errorf("edits 640x640: engine calls = %d, want 0 (refused before dialling)", eng.imageCalls)
	}
}

// The catalog names the arbitrary-resolution family in several ID
// forms (bare, provider-prefixed, and dash-versioned), and clients
// may also qualify a catalog ID with its provider. Every catalog
// form of a documented family member must match; models outside
// the documented family must not be widened by the match.
func TestImagesArbitraryResolutionCatalogModelIDs(t *testing.T) {
	acceptModels := []string{
		"gpt-image-2",
		"gpt-image-2.5-flare",
		"gpt-image-2.5-sunburst",
		"openai/gpt-image-2",
		"openai/gpt-image-2.5-flare",
		"openai/gpt-image-2.5-sunburst",
		"openai-gpt-image-2",
		"gpt-image-2-5-flare",
		"gpt-image-2-5-sunburst",
		"fastrouter/openai/gpt-image-2",
		"digitalocean/openai-gpt-image-2",
		"kenari/gpt-image-2-5-flare",
		"aihubmix/gpt-image-2",
	}
	for _, model := range acceptModels {
		if !isArbitraryResolutionModel(model) {
			t.Errorf("isArbitraryResolutionModel(%q) = false, want true (catalog form of a documented family member)", model)
		}
		eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
		srv := newTestServer(t, eng)
		body := fmt.Sprintf(`{"model":%q,"prompt":"test","size":"2048x1152"}`, model)
		rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
		if rec.Code != http.StatusOK {
			t.Errorf("model %s: status = %d, want 200 (body: %s)", model, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(string(eng.lastReq.Body), `"size":"2048x1152"`) {
			t.Errorf("model %s: engine body = %s, want size forwarded verbatim", model, eng.lastReq.Body)
		}
	}
	// The edits path shares the same family match: a catalog ID
	// forwards an in-bounds arbitrary size verbatim there too.
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "openai/gpt-image-2")
	_ = mw.WriteField("prompt", "test")
	_ = mw.WriteField("size", "2048x1152")
	part, err := mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(imageBytes)
	_ = mw.Close()
	rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", buf.Bytes(), mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Errorf("edits openai/gpt-image-2: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	} else {
		fields, _ := readMultipartFields(t, eng.lastReq.Body, eng.lastReq.ContentType)
		if fields["size"] != "2048x1152" {
			t.Errorf("edits openai/gpt-image-2: upstream size field = %q, want verbatim", fields["size"])
		}
	}

	refuseModels := []string{
		"gpt-image-1",
		"gpt-image-1.5",
		"openai/gpt-image-1",
		"openai/gpt-image-1.5",
		"openai-gpt-image-1",
		"gpt-image-2-c",
		"gpt-image-2-6-flare",
		"dall-e-3",
		"mock-model",
	}
	for _, model := range refuseModels {
		if isArbitraryResolutionModel(model) {
			t.Errorf("isArbitraryResolutionModel(%q) = true, want false (not a documented family member)", model)
		}
		eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
		srv := newTestServer(t, eng)
		body := fmt.Sprintf(`{"model":%q,"prompt":"test","size":"2048x1152"}`, model)
		rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("model %s: status = %d, want 400 (body: %s)", model, rec.Code, rec.Body.String())
		}
		if eng.imageCalls != 0 {
			t.Errorf("model %s: engine calls = %d, want 0 (refused before dialling)", model, eng.imageCalls)
		}
	}
}

// A refusal for an arbitrary-resolution model must name the
// arbitrary bounds the size missed, not only the enumerated
// canonical sizes; a refusal for any other model must not
// advertise bounds that do not apply to it.
func TestImagesArbitraryResolutionRefusalNamesBounds(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"gpt-image-2","prompt":"test","size":"640x640"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("family refusal: status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"655,360", "8,294,400", "3840", "divisible by 16"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("family refusal body = %q, want it to name %q", rec.Body.String(), want)
		}
	}

	eng = &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv = newTestServer(t, eng)
	rec = doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"dall-e-3","prompt":"test","size":"640x640"}`), "application/json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-family refusal: status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "655,360") {
		t.Errorf("non-family refusal body = %q, want no arbitrary-resolution bounds", rec.Body.String())
	}
}

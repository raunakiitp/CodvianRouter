// POST /v1/images/generations and POST /v1/images/edits —
// OpenAI-compatible images passthrough (M8.5).
//
// Design: both calls are routed through the SAME engine as POST
// /v1/chat/completions — chain resolution, budgets, guardrails,
// ledger, route trace — but each is replay-exempt
// (router.ReplayExemption): exactly ONE upstream attempt, never
// replayed onto another target. An images call is single-shot
// generation work paid for per image; a replay would
// double-apply upstream work (and double-bill), so the first
// target actually dialled owns the outcome, success or failure.
//
// The engine never sees the image bytes directly: the handler
// builds a synthetic provider.ChatRequest carrying the prompt
// text (for the shared guardrail / budget / ledger machinery —
// see internal/router/images_passthrough.go) and hands the real
// request to Engine.Images. The synthetic request is never sent
// upstream. Generations travel as raw JSON, edits as raw
// multipart/form-data — forwarded verbatim, never decoded and
// rebuilt, so binary image parts cannot be mangled by a
// re-encode. The ONE exception is the image size mapping: when a
// client asks for an aspect ratio, the size field alone is
// rewritten to the canonical OpenAI size, and only then is the
// body re-encoded (JSON: every other field's value travels
// intact; multipart: every other field and every binary part is
// copied byte for byte). The upstream's response body is returned
// verbatim (b64_json stays b64_json); only the model and usage
// block are parsed, for the ledger and telemetry headers.
//
// OpenAI-compatible wire ONLY: a native-wire provider
// (Anthropic/Gemini/Cohere/Bedrock) is skipped at engine
// selection, and when no target can serve the endpoint the
// answer is an honest 400 naming the limitation — never a
// mistranslation onto a native image surface.
//
// Endpoint names verified against the OpenAI Images API
// (2026-11-19): generations and edits are the only two live
// endpoints. Variations is retired and /v1/images/upscale does
// not exist in the OpenAI API — neither is built here.
//
// COORDINATOR WIRING (this file only defines the handlers; the
// routes live in files this slice must not edit):
//   - internal/server/guard.go route table, next to the
//     embeddings/rerank rows (TierManagement, gateway-key auth,
//     scope "chat" — the embeddings/rerank precedent; see the
//     M8.5 report for the proposal):
//     {Method: "POST", Path: "/v1/images/generations", Tier: TierManagement, Description: "Images generations — OpenAI-compatible, routed through the same engine as chat completions (budgets, guardrails, ledger, route trace) but replay-exempt: exactly one upstream attempt, never replayed onto another target. Gateway-key auth required.", Scopes: []string{"chat"}},
//     {Method: "POST", Path: "/v1/images/edits", Tier: TierManagement, Description: "Images edits — OpenAI-compatible multipart/form-data, forwarded verbatim (never decoded and rebuilt), routed through the same engine as chat completions but replay-exempt: exactly one upstream attempt, never replayed onto another target. Gateway-key auth required.", Scopes: []string{"chat"}},
//   - internal/server/server.go route registration, next to the
//     embeddings/rerank lines:
//     s.register(mux, "POST", "/v1/images/generations", s.handleImagesGenerations)
//     s.register(mux, "POST", "/v1/images/edits", s.handleImagesEdits)
//
// Streaming generations (stream:true) are refused 400 here:
// the passthrough is a single non-streaming POST. The inbound
// body is capped at maxRequestBody (10 MiB, the same cap as
// chat/embeddings — mirrored, not invented): a multi-image edit
// larger than that is refused before any provider is dialled.
// Both caps are open questions for large images; see the M8.5
// report.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/raunakiitp/codvian-router/internal/guardrails"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/translate"
)

// imagesEngine is the optional engine capability these handlers
// need (router.Engine implements it). A server whose engine
// does not implement it answers 503 — an honest "this
// deployment cannot serve this surface", never a faked image.
type imagesEngine interface {
	Images(context.Context, provider.ImageRequest) (*provider.ImageResponse, error)
}

// handleImagesGenerations serves POST /v1/images/generations.
func (s *Server) handleImagesGenerations(w http.ResponseWriter, r *http.Request) {
	s.handleImages(w, r, provider.ImageGenerations)
}

// handleImagesEdits serves POST /v1/images/edits.
func (s *Server) handleImagesEdits(w http.ResponseWriter, r *http.Request) {
	s.handleImages(w, r, provider.ImageEdits)
}

// handleImages is the shared handler for both surfaces: they
// differ only in the request shape (JSON vs multipart) and the
// operation name the engine, ledger and trace carry.
func (s *Server) handleImages(w http.ResponseWriter, r *http.Request, op provider.ImageOperation) {

	// A8.2 per-request PII vault scope (mirrors handleChatCompletions).
	scope := (*guardrails.RequestScope)(nil)
	if s.reversibleVault != nil {
		scope = s.reversibleVault.BeginRequest()
		defer scope.Clear()
	}
	handlerStart := time.Now()
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// Panic isolation, mirroring handleEmbedRerank: a panic
	// anywhere on this request's path must never kill the
	// gateway process. The client gets an honest 502, the panic
	// is counted + logged redacted, and a ledger row is recorded
	// when the engine recorded none.
	var bookReq provider.ChatRequest
	engineCalled := false
	defer func() {
		if v := recover(); v != nil {
			s.noteServerPanic("server_images", v)
			s.writePanicFailure(w)
			if bookReq.Model != "" && (!engineCalled || s.traceHasNoAttempts()) {
				rowCtx, rowCancel := context.WithTimeout(context.Background(), 5*time.Second)
				s.recordPanicRow(rowCtx, s.callerKeyID(r), bookReq, handlerStart)
				rowCancel()
			}
		}
	}()

	// Admission before I/O: a blocked or over-limit key is
	// refused BEFORE the request body is read.
	if s.preBodyAdmission(w, r) {
		return
	}

	// The request body is capped at maxRequestBody (10 MiB, the
	// same cap as chat/embeddings): an unbounded body is a
	// memory-exhaustion vector for the gateway. Multipart edits
	// carry binary image parts, so the cap bites sooner here
	// than on JSON — that is the mirrored limit, flagged open
	// in the M8.5 report, not a per-image judgement.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, "request body too large")
		return
	}

	// Security cluster: a client-supplied Vertex
	// location/project is rejected unless the admin opted in.
	if ov, ok := provider.DetectVertexOverride(body); ok {
		if refused := s.checkClientVertexOverride(w, &ov); refused {
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()

	// A deployment whose engine cannot serve this surface says
	// so up front, before any guardrail or budget is evaluated:
	// 503, not a faked image.
	ie, ok := s.engine.(imagesEngine)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "images are not available on this server")
		return
	}

	// Decode + validate once. Generations is JSON (model,
	// prompt, stream); edits is multipart/form-data whose model
	// and prompt fields are sniffed out of the raw stream — the
	// bytes themselves are never rebuilt.
	var model, prompt string
	contentType := r.Header.Get("Content-Type")
	switch op {
	case provider.ImageGenerations:
		// The JSON body is decoded ONCE into its raw top-level
		// fields. The size mapping patches the "size" field and
		// re-encodes the REST of the body verbatim, so every other
		// field the client sent (n, response_format, quality,
		// user, and any field this gateway does not even know
		// about) reaches the upstream intact. Decoding into a
		// fixed struct instead would DROP every field the struct
		// does not name the moment the size had to change — a
		// silent field loss on the way upstream.
		fields, err := decodeJSONObject(body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
			return
		}
		model, err = jsonStringField(fields, "model")
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
			return
		}
		prompt, err = jsonStringField(fields, "prompt")
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
			return
		}
		stream, err := jsonBoolField(fields, "stream")
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
			return
		}
		if model == "" {
			writeError(w, http.StatusBadRequest, "images generations request model is required")
			return
		}
		if prompt == "" {
			writeError(w, http.StatusBadRequest, "images generations request prompt is required")
			return
		}
		if stream {
			writeError(w, http.StatusBadRequest, "images generations streaming (stream:true) is not supported by this gateway")
			return
		}
		// Translate the requested size into the canonical OpenAI size the
		// upstream request carries: an aspect ratio ("16:9") is mapped
		// through OpenAISizeForAspectRatio; a literal size must be a
		// known OpenAI size (AspectRatioForOpenAISize). A size that is
		// merely WELL-FORMED ("640x480") is NOT supported and is
		// refused here, before any provider is dialled: the gateway
		// never passes a size through that it cannot honour. The body
		// is only re-encoded when the size actually changed, and then
		// ONLY the size field's value changes.
		mapped, sizeErr := mapJSONImageSize(body, fields, model)
		if sizeErr != nil {
			var unsupported *unsupportedImageSizeError
			var encodeErr *imageBodyEncodeError
			switch {
			case errors.As(sizeErr, &unsupported):
				writeError(w, http.StatusBadRequest, "images generations request "+unsupported.Error())
				return
			case errors.As(sizeErr, &encodeErr):
				writeServerError(w, http.StatusInternalServerError, "images generations request could not be re-encoded: "+encodeErr.Error())
				return
			default:
				writeError(w, http.StatusBadRequest, "invalid request: "+sizeErr.Error())
				return
			}
		}
		body = mapped
	case provider.ImageEdits:
		if contentType == "" || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/form-data") {
			writeError(w, http.StatusBadRequest, "images edits request must be multipart/form-data")
			return
		}
		var sniffErr error
		model, prompt, sniffErr = sniffMultipartFields(body, contentType)
		if sniffErr != nil {
			writeError(w, http.StatusBadRequest, "invalid request: "+sniffErr.Error())
			return
		}
		if model == "" {
			writeError(w, http.StatusBadRequest, "images edits request model is required")
			return
		}
		if prompt == "" {
			writeError(w, http.StatusBadRequest, "images edits request prompt is required")
			return
		}
		// The edits path maps the size too: an aspect ratio
		// ("16:9") in the multipart "size" field becomes the
		// canonical OpenAI size the upstream expects. This is the
		// ONE rebuild on the edits path, and it happens ONLY when
		// the size actually changes: every other field and every
		// binary image part is copied byte for byte, and a body
		// whose size needs no change travels verbatim (bytes AND
		// boundary). A size the gateway cannot honour is refused
		// here, before any provider is dialled.
		mapped, mappedContentType, sizeErr := mapMultipartImageSize(body, contentType, model)
		if sizeErr != nil {
			var unsupported *unsupportedImageSizeError
			var encodeErr *imageBodyEncodeError
			switch {
			case errors.As(sizeErr, &unsupported):
				writeError(w, http.StatusBadRequest, "images edits request "+unsupported.Error())
				return
			case errors.As(sizeErr, &encodeErr):
				writeServerError(w, http.StatusInternalServerError, "images edits request could not be re-encoded: "+encodeErr.Error())
				return
			default:
				writeError(w, http.StatusBadRequest, "invalid request: "+sizeErr.Error())
				return
			}
		}
		body, contentType = mapped, mappedContentType
	default:
		writeServerError(w, http.StatusInternalServerError, "unknown images endpoint")
		return
	}

	// Readiness gate: a gateway-provided local capability that
	// is not ready answers 503 with Retry-After here, before
	// any provider is dialled.
	if !s.checkLocalReadiness(w, r, model) {
		return
	}

	// The synthetic bookkeeping request drives the shared
	// guardrail / budget / ledger / metrics machinery (see
	// internal/router/images_passthrough.go: it carries the
	// prompt text as a user message, the endpoint kind, the
	// caller and the budget — never sent upstream). The image
	// bytes are never counted: the local estimate covers the
	// prompt text only.
	bookReq = provider.ChatRequest{
		Model:    model,
		Endpoint: provider.EndpointImages,
		CallerID: s.callerKeyID(r),
	}
	if prompt != "" {
		bookReq.Messages = append(bookReq.Messages, provider.Message{Role: router.RoleUser, Content: prompt})
	}
	// Guardrails run on the prompt text BEFORE any provider is
	// dialled, exactly as on chat completions. A blocked request
	// makes zero provider calls.
	if blocked := s.applyGuardrails(ctx, w, &bookReq, s.keyGuardrailScope(r), scope); blocked {
		return
	}
	// Plugin pre-request hooks: the same pipeline as chat
	// completions, run on the synthetic bookkeeping request
	// after the built-in guardrails and before every budget
	// gate and the engine — a denial happens before any
	// provider is dialled, so it can never cause a retry. A
	// model rewrite by a plugin is synced onto the real
	// request for generations (the JSON body's "model" field
	// is rewritten — the only rebuild on this path, and only
	// when a plugin actually rewrote the model — and the
	// local model variable follows it, so chain, budgets,
	// engine request, body and ledger all name the rewritten
	// model). For edits a
	// model rewrite is NOT applied: rewriting it would mean
	// rebuilding the multipart body and risking the binary
	// parts, so the sniffed model stands and the body travels
	// verbatim. A message-content rewrite is NOT applied on
	// either surface — the prompt travels verbatim inside the
	// body, exactly as the embeddings input does.
	if blocked, newCtx := s.applyPlugins(ctx, w, &bookReq); blocked {
		return
	} else {
		ctx = newCtx
	}
	if bookReq.Model != "" && bookReq.Model != model {
		if op == provider.ImageGenerations {
			rewritten, rewriteErr := rewriteJSONModel(body, bookReq.Model)
			if rewriteErr != nil {
				writeError(w, http.StatusBadRequest, "invalid request: "+rewriteErr.Error())
				return
			}
			body = rewritten
			// Generations: the rewrite is applied, so the
			// rewritten model names the chain, the budgets,
			// the engine request, the body and the ledger —
			// all B, never a mix of A and B.
			model = bookReq.Model
		} else {
			// Edits: the rewrite is deliberately not applied
			// (see above); the engine still routes on the
			// sniffed model. The bookkeeping model is
			// restored so the ledger and trace name the
			// model that was actually served.
			bookReq.Model = model
		}
	}
	// Per-key access schedule (M5.10): a key outside its allowed
	// hours is refused with a 403 here, before any budget is
	// touched.
	if refused := s.checkKeyAccessSchedule(w, r); refused {
		return
	}
	// Per-request budget (X-Codvian-Budget), the prompt budget
	// (estimate from the prompt text) and the key budget: all
	// refused 402/429 BEFORE dialling, with zero provider hits.
	if refused := s.enforceRequestBudget(w, r, &bookReq); refused {
		return
	}
	if refused := s.enforcePromptBudget(w, r, &bookReq); refused {
		return
	}
	// M5.8: the budget check commits the prompt's estimated
	// cost; settled by the defer once this handler returns.
	if resID, refused := s.reserveKeyBudget(w, r, &bookReq); refused {
		return
	} else {
		defer s.settleReservation(resID)
	}
	// Per-key token limits (M5.3): global + model scopes for
	// the requested model, before the traffic check.
	if refused := s.checkKeyTokenLimits(w, r, "", bookReq.Model); refused {
		return
	}
	// Fair-share quota pools (M5.4), quota schedules (M5.9)
	// and internal budgets (M5.11): all decide before the
	// traffic check.
	if refused := s.checkQuotaPools(w, r); refused {
		return
	}
	// Lane D1 key pools (fair-share + lease exclusivity): decided
	// before the traffic check, right after the quota-pool gate.
	if refused := s.checkKeyPools(w, r); refused {
		return
	}
	if refused := s.checkQuotaSchedules(w, r); refused {
		return
	}
	if refused := s.checkInternalBudgets(w, r, bookReq.Model); refused {
		return
	}
	// P1.6 org/team policy: the authenticated key's team allowlists
	// (model, strategy) decide before dispatch, on this dialect too —
	// no alternate API is a policy bypass.
	if !s.enforceTeamPolicy(w, r, bookReq.Model, "") {
		return
	}
	if !s.checkTeamBudget(w, r) {
		return
	}
	// Per-key traffic limits: same pre-call gate as chat
	// completions. The prompt tokens are estimated from the
	// prompt text via the bookkeeping request.
	if refused := s.checkKeyTrafficForChat(w, r, &bookReq); refused {
		return
	}
	// Per-key throttle delay + max sessions (M5.10): after every
	// refusal gate and before the engine is called; the session
	// slot is held for the whole handler via the defer.
	if !s.throttleKeyDelay(r) {
		return
	}
	sessionKey, admitted := s.tryEnterKeySession(w, r)
	if !admitted {
		return
	}
	defer s.exitKeySession(sessionKey)

	imgReq := provider.ImageRequest{
		Operation:    op,
		Model:        model,
		Body:         body,
		ContentType:  contentType,
		PromptText:   prompt,
		CallerID:     bookReq.CallerID,
		BudgetUSD:    bookReq.BudgetUSD,
		BudgetStrict: bookReq.BudgetStrict,
	}
	start := time.Now()
	engineCalled = true
	resp, err := ie.Images(ctx, imgReq)
	if err != nil {
		s.recordImageMetrics(bookReq, "", err, start)
		// Telemetry headers: the trace still names the
		// attempted target; tokens/cost stay absent.
		meta := s.responseMeta(ctx, bookReq, nil, start)
		s.writeResponseHeaders(w, ctx, meta)
		s.recordTelemetry(ctx, meta, s.statusForEngineError(err))
		s.handleImagesEngineError(w, err)
		return
	}

	// Map the upstream size back to the aspect ratio the client
	// asked for ("1792x1024" -> "16:9") via AspectRatioForOpenAISize;
	// an unknown, missing, or ratio-less ("auto") size passes through
	// verbatim.
	resp.Body = translateBackImageSize(resp.Body)

	// Plugin post-response hooks: fail-open, on the delivered
	// response only. The response is synthesised into the chat
	// shape the hooks take: model + usage are real; there is no
	// chat content, so Content stays empty and the finish reason
	// is "stop" — never invented content or tokens. A response
	// with no upstream usage block keeps zero usage, never an
	// estimate.
	pluginResp := &provider.ChatResponse{Model: resp.Model, Usage: resp.Usage, FinishReason: "stop"}
	if pluginResp.Model == "" {
		pluginResp.Model = model
	}
	s.applyPostResponsePlugins(ctx, &bookReq, pluginResp)

	// The response names the surface it came from, so a client
	// (or a log reader) never has to guess whether a 200 was
	// chat, embeddings or images.
	w.Header().Set("X-Codvian-Endpoint", string(provider.EndpointImages))
	// Decision transparency: the single attempt that served
	// this call, with the strategy that ordered its chain and
	// the reason it was chosen.
	s.setDecisionHeader(w, resp.Model, model)
	// Telemetry headers (M2.1, choke point): cost/tokens from
	// the real usage block and ledger price map — a response
	// with no upstream usage block keeps the token/cost headers
	// absent, never 0.
	meta := s.responseMeta(ctx, bookReq, pluginResp, start)
	s.writeResponseHeaders(w, ctx, meta)
	s.recordTelemetry(ctx, meta, http.StatusOK)
	s.recordImageMetrics(bookReq, resp.Model, nil, start)
	// Verbatim: the upstream's response body, byte for byte
	// (b64_json stays b64_json). The status is the engine's
	// success status (200).
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(resp.Body)
}

// handleImagesEngineError maps an engine error from an images
// call onto an HTTP status. A no-capable-provider result is a
// property of the request plus the operator's chain — not a
// provider failure — so it answers an honest 400 naming the
// endpoint, never a 502. An upstream error answers with the
// upstream's OWN status and error body, verbatim (the body the
// typed error carries is redacted and truncated to 64 KiB by
// the provider client at construction — verbatim within that
// bound) — except a status below 400, which is not an error
// status at all and clamps to 502 (a malformed upstream 200).
// Everything else delegates to handleEngineError
// unchanged: a content refusal is 403/-32001, a budget breach
// is 402, a deadline is 504.
func (s *Server) handleImagesEngineError(w http.ResponseWriter, err error) {
	var ncp *router.NoCapableProviderError
	if errors.As(err, &ncp) {
		writeError(w, http.StatusBadRequest, ncp.Error())
		return
	}
	var rl *provider.RateLimitError
	if errors.As(err, &rl) {
		if rl.RetryAfterPresent {
			seconds := int(rl.RetryAfter / time.Second)
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", fmt.Sprintf("%d", seconds))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, rl.Body)
		return
	}
	var qe *provider.QuotaError
	if errors.As(err, &qe) {
		status := qe.StatusCode
		if status < 100 || status > 599 {
			status = http.StatusPaymentRequired
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, qe.Body)
		return
	}
	var ue *provider.UpstreamError
	if errors.As(err, &ue) {
		// An upstream error answers with the upstream's OWN
		// status — but never below 400: a malformed upstream
		// 200 (e.g. a truncated b64_json body) is an upstream
		// failure and clamps to 502, so the wire never says
		// 200 while telemetry says 502.
		status := ue.StatusCode
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, ue.Body)
		return
	}
	s.handleEngineError(w, err)
}

// recordImageMetrics records one images call in the metrics,
// mirroring recordEmbedMetrics but WITHOUT its cache branch and
// WITHOUT failover counting: an images call is never served from
// the cache (so a stale LastCacheHit from a previous chat
// request would misattribute it to "cache"), and a single
// attempt has zero failovers by construction. The
// provider/model come from the engine's route trace (the one
// attempt that ran); the response's model wins when present.
func (s *Server) recordImageMetrics(req provider.ChatRequest, respModel string, err error, started time.Time) {
	rec := s.recorder
	if rec == nil {
		return
	}
	providerName, model := "unknown", req.Model
	if tp, ok := s.engine.(traceProvider); ok {
		if trace := tp.LastTrace(); trace != nil && len(trace.Attempts) > 0 {
			last := trace.Attempts[len(trace.Attempts)-1]
			providerName, model = last.Provider, last.Model
		}
	}
	if respModel != "" {
		model = respModel
	}
	outcome := "ok"
	if err != nil {
		outcome = "error"
		if errors.Is(err, context.DeadlineExceeded) {
			outcome = "timeout"
		}
	}
	rec.IncRequest(providerName, model, outcome)
	rec.ObserveLatency(providerName, model, float64(time.Since(started).Milliseconds()))
}

// sniffMultipartFields extracts the "model" and "prompt" text
// fields from a raw multipart/form-data body WITHOUT rebuilding
// it: the caller keeps the original bytes and forwards them
// verbatim. File parts are discarded as they are read. Only the
// first value of each field is kept.
func sniffMultipartFields(body []byte, contentType string) (model, prompt string, err error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", "", err
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return "", "", errors.New("multipart/form-data request has no boundary")
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", err
		}
		name := part.FormName()
		if part.FileName() != "" || (name != "model" && name != "prompt") {
			_, _ = io.Copy(io.Discard, part)
			continue
		}
		// Text field: bounded by the whole-body cap the caller
		// already applied, so no second cap is invented here.
		value, err := io.ReadAll(part)
		if err != nil {
			return "", "", err
		}
		switch name {
		case "model":
			if model == "" {
				model = string(value)
			}
		case "prompt":
			if prompt == "" {
				prompt = string(value)
			}
		}
	}
	return model, prompt, nil
}

// rewriteJSONModel returns body with its top-level "model"
// field replaced by model. Used only when a plugin rewrote the
// model on a generations (JSON) request; the body is otherwise
// forwarded untouched.
func rewriteJSONModel(body []byte, model string) ([]byte, error) {
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	decoded["model"] = encoded
	return json.Marshal(decoded)
}

// arbitraryResolutionModels is the set of bare model IDs that the
// catalog documents as supporting arbitrary resolutions (the
// gpt-image-2 family). These models accept any WxH where both
// dimensions are divisible by 16, the longest edge is at most 3840,
// the aspect ratio is between 1:3 and 3:1, and the pixel count is
// between 655,360 and 8,294,400.
var arbitraryResolutionModels = map[string]bool{
	"gpt-image-2":            true,
	"gpt-image-2.5-flare":    true,
	"gpt-image-2.5-sunburst": true,
}

// canonicalArbitraryModelID reduces a client-supplied model ID to the
// bare catalog ID of the model it names. Clients address catalog
// models in several forms: bare ("gpt-image-2"), provider-prefixed
// with slashes ("openai/gpt-image-2", "fastrouter/openai/gpt-image-2"),
// with a dash vendor prefix ("openai-gpt-image-2"), and with the
// version written with a dash ("gpt-image-2-5-flare"). Only the leaf
// names the model; the prefixes name the route to it. The result is
// still matched exactly against the documented family, so models
// outside it ("gpt-image-1", "gpt-image-2-c", "gpt-image-2-6-flare")
// are never widened by the reduction.
func canonicalArbitraryModelID(model string) string {
	leaf := strings.TrimSpace(model)
	if i := strings.LastIndex(leaf, "/"); i >= 0 {
		leaf = leaf[i+1:]
	}
	leaf = strings.TrimPrefix(leaf, "openai-")
	if strings.HasPrefix(leaf, "gpt-image-2-5-") {
		leaf = "gpt-image-2.5-" + strings.TrimPrefix(leaf, "gpt-image-2-5-")
	}
	return leaf
}

// isArbitraryResolutionModel reports whether the model ID names one
// of the catalog models documented to support arbitrary resolutions,
// in any of the ID forms clients use for them.
func isArbitraryResolutionModel(model string) bool {
	return arbitraryResolutionModels[canonicalArbitraryModelID(model)]
}

// Documented arbitrary-resolution bounds for the gpt-image-2 family.
// The longest-edge rule is what admits portrait and square sizes
// such as 2160x3840 and 2560x2560; the pixel range is what refuses
// small sizes such as 640x640 (409,600 pixels) that an upstream
// would reject.
const (
	arbitraryResolutionMinPixels = 655360
	arbitraryResolutionMaxPixels = 8294400
	arbitraryResolutionMaxEdge   = 3840
)

// validateArbitraryResolution checks if a WxH size meets the arbitrary
// resolution rules for gpt-image-2 family models:
//   - Both dimensions divisible by 16
//   - Longest edge at most 3840
//   - Aspect ratio between 1:3 and 3:1 (inclusive)
//   - Pixel count between 655,360 and 8,294,400 (inclusive)
func validateArbitraryResolution(size string) (w, h int, ok bool) {
	w, h, ok = translate.ParseOpenAISize(size)
	if !ok {
		return 0, 0, false
	}
	// Both dimensions must be divisible by 16.
	if w%16 != 0 || h%16 != 0 {
		return 0, 0, false
	}
	// Longest edge at most 3840. Checked before any multiplication,
	// so the ratio and pixel arithmetic below only ever sees bounded
	// dimensions.
	if w > arbitraryResolutionMaxEdge || h > arbitraryResolutionMaxEdge {
		return 0, 0, false
	}
	// Aspect ratio between 1:3 and 3:1.
	// This means h/w >= 1/3 and h/w <= 3, or equivalently 3*h >= w and 3*w >= h.
	if 3*h < w || 3*w < h {
		return 0, 0, false
	}
	// Pixel count between 655,360 and 8,294,400.
	if pixels := w * h; pixels < arbitraryResolutionMinPixels || pixels > arbitraryResolutionMaxPixels {
		return 0, 0, false
	}
	return w, h, true
}

// resolvedImageSize translates one client-requested image size into
// the canonical OpenAI "WxH" size the upstream request carries, and
// reports whether the request can be honoured at all.
//
// A recognised aspect ratio ("16:9", "2:3", "3:2") maps to its
// canonical size via OpenAISizeForAspectRatio; a canonical OpenAI size
// ("1024x1024", "1024x1536", "1536x1024", "512x512", "256x256") or
// the literal "auto" is already the target form and is forwarded
// unchanged.
//
// For models that support arbitrary resolutions (gpt-image-2 family),
// a WxH size that meets the arbitrary resolution rules (divisible by
// 16, longest edge at most 3840, aspect ratio 1:3 to 3:1, pixel count
// 655,360 to 8,294,400) is accepted and forwarded VERBATIM with no
// mapping.
//
// A size that is merely WELL-FORMED ("640x480") but does not meet the
// arbitrary resolution rules (or the model doesn't support them) is NOT
// supported: the gateway maps only the sizes it knows and passes on
// nothing it cannot honour — the request is refused, never forwarded
// with a size the upstream would reject. Anything that is not a size
// at all ("bogus") is refused the same way.
func resolvedImageSize(requested string, model string) (string, bool) {
	// Ratios map to their canonical sizes first.
	if mapped, ok := translate.OpenAISizeForAspectRatio(requested); ok {
		return mapped, true
	}
	// Then check if it is a supported literal size (canonical WxH or "auto").
	if translate.IsSupportedOpenAISize(requested) {
		return requested, true
	}
	// For arbitrary-resolution models, check if the size meets the rules.
	// If so, forward it VERBATIM (no mapping).
	if isArbitraryResolutionModel(model) {
		if _, _, ok := validateArbitraryResolution(requested); ok {
			return requested, true
		}
	}
	return "", false
}

// unsupportedImageSizeError names the size the client asked for and
// says why the gateway cannot honour it. It is the honest refusal
// for a size the upstream would reject anyway: a well-formed size
// that is not one of the mapped OpenAI sizes is named as such, never
// quietly passed through. For a model that accepts arbitrary
// resolutions the refusal also names the arbitrary bounds the size
// missed, so the caller can fix the size instead of guessing; for
// any other model it never advertises bounds that do not apply.
type unsupportedImageSizeError struct {
	requested string
	model     string
}

func (e *unsupportedImageSizeError) Error() string {
	reason := "it is not a recognised OpenAI image size or aspect ratio"
	if _, _, ok := translate.ParseOpenAISize(e.requested); ok {
		reason = "it is a well-formed size, but not one of the OpenAI image sizes this gateway maps"
	}
	msg := fmt.Sprintf("size %q is not supported: %s (supported sizes: %s; supported aspect ratios: %s)",
		e.requested,
		reason,
		strings.Join(translate.SupportedOpenAISizes(), ", "),
		strings.Join(translate.SupportedOpenAIRatios(), ", "))
	if isArbitraryResolutionModel(e.model) {
		msg += "; this model also accepts arbitrary sizes whose dimensions are divisible by 16, whose longest edge is at most 3840, whose aspect ratio is between 1:3 and 3:1, and whose pixel count is between 655,360 and 8,294,400"
	}
	return msg
}

// imageBodyEncodeError marks a failure to re-encode a request body
// after the size mapping changed it. It is a gateway fault, not a
// client fault: the handler answers 500, never a 400 that blames the
// caller.
type imageBodyEncodeError struct{ err error }

func (e *imageBodyEncodeError) Error() string { return e.err.Error() }

func (e *imageBodyEncodeError) Unwrap() error { return e.err }

// decodeJSONObject decodes a JSON request body into its raw
// top-level fields. The raw map is what keeps every field the client
// sent: the size mapping patches ONE field in it and re-encodes the
// rest, so a request's other parameters can never be dropped.
func decodeJSONObject(body []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("request body is not a JSON object")
	}
	return fields, nil
}

// jsonStringField returns the named field's string value, or "" when
// the field is absent. A field of the wrong type is an error: a
// malformed request is refused, never silently coerced.
func jsonStringField(fields map[string]json.RawMessage, name string) (string, error) {
	raw, ok := fields[name]
	if !ok {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("field %q must be a string", name)
	}
	return value, nil
}

// jsonBoolField returns the named field's boolean value, false when
// the field is absent. A field of the wrong type is an error.
func jsonBoolField(fields map[string]json.RawMessage, name string) (bool, error) {
	raw, ok := fields[name]
	if !ok {
		return false, nil
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return false, fmt.Errorf("field %q must be a boolean", name)
	}
	return value, nil
}

// marshalJSONFields encodes a raw field map back to JSON. HTML
// escaping is off, so every field's VALUE travels byte for byte;
// only the field ORDER follows Go's map ordering, which no JSON
// reader depends on.
func marshalJSONFields(fields map[string]json.RawMessage) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// mapJSONImageSize translates the "size" field of a JSON images
// request into the canonical OpenAI size and returns the body the
// upstream should receive.
//
// ONLY the size field's value changes: every other field the client
// sent (n, response_format, quality, user, and any field this
// gateway does not know about) travels to the upstream with the value
// it was sent. A body whose size needs no change is returned
// UNCHANGED, byte for byte. A size the gateway cannot honour is an
// error, refused before any provider is dialled.
func mapJSONImageSize(body []byte, fields map[string]json.RawMessage, model string) ([]byte, error) {
	raw, ok := fields["size"]
	if !ok {
		return body, nil
	}
	var requested string
	if err := json.Unmarshal(raw, &requested); err != nil {
		return nil, fmt.Errorf("field \"size\" must be a string")
	}
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return body, nil
	}
	size, supported := resolvedImageSize(requested, model)
	if !supported {
		return nil, &unsupportedImageSizeError{requested: requested, model: model}
	}
	if size == requested {
		return body, nil
	}
	encoded, err := json.Marshal(size)
	if err != nil {
		return nil, &imageBodyEncodeError{err: err}
	}
	fields["size"] = encoded
	out, err := marshalJSONFields(fields)
	if err != nil {
		return nil, &imageBodyEncodeError{err: err}
	}
	return out, nil
}

// mapMultipartImageSize translates the "size" field of a multipart
// images edits request into the canonical OpenAI size, and returns
// the body and content type the upstream should receive.
//
// The body is left UNCHANGED (bytes AND boundary) when the size needs
// no change — the usual case — and rebuilt ONLY when the size
// changes: then every other field and every binary image part is
// copied byte for byte, and the returned content type carries the
// rebuilt body's new boundary. A size the gateway cannot honour is an
// error, refused before any provider is dialled.
func mapMultipartImageSize(body []byte, contentType string, model string) ([]byte, string, error) {
	requested, found, err := multipartFieldValue(body, contentType, "size")
	if err != nil {
		return nil, "", err
	}
	requested = strings.TrimSpace(requested)
	if !found || requested == "" {
		return body, contentType, nil
	}
	size, supported := resolvedImageSize(requested, model)
	if !supported {
		return nil, "", &unsupportedImageSizeError{requested: requested, model: model}
	}
	if size == requested {
		return body, contentType, nil
	}
	out, outContentType, err := rewriteMultipartField(body, contentType, "size", size)
	if err != nil {
		return nil, "", &imageBodyEncodeError{err: err}
	}
	return out, outContentType, nil
}

// multipartFieldValue returns the value of the named TEXT field in a
// multipart/form-data body, WITHOUT rebuilding the body: the caller
// keeps the original bytes and forwards them verbatim. File parts are
// skipped, not loaded as fields.
func multipartFieldValue(body []byte, contentType, name string) (value string, found bool, err error) {
	boundary, err := multipartBoundary(contentType)
	if err != nil {
		return "", false, err
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false, err
		}
		if part.FormName() != name || part.FileName() != "" {
			_, _ = io.Copy(io.Discard, part)
			continue
		}
		// Text field: bounded by the whole-body cap the caller
		// already applied, so no second cap is invented here.
		content, err := io.ReadAll(part)
		if err != nil {
			return "", false, err
		}
		return string(content), true, nil
	}
	return "", false, nil
}

// rewriteMultipartField returns a copy of a multipart/form-data body
// with the named TEXT field's value replaced by newValue, plus the
// content type that matches the rebuilt body (a new boundary). Every
// other field and every binary part is copied byte for byte, so an
// image part can never be mangled by the rebuild.
func rewriteMultipartField(body []byte, contentType, name, newValue string) ([]byte, string, error) {
	boundary, err := multipartBoundary(contentType)
	if err != nil {
		return nil, "", err
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", err
		}
		content, err := io.ReadAll(part)
		if err != nil {
			return nil, "", err
		}
		if part.FormName() == name && part.FileName() == "" {
			content = []byte(newValue)
		}
		w, err := mw.CreatePart(part.Header)
		if err != nil {
			return nil, "", err
		}
		if _, err := w.Write(content); err != nil {
			return nil, "", err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}

// multipartBoundary extracts the boundary parameter of a
// multipart/form-data content type.
func multipartBoundary(contentType string) (string, error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", err
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return "", errors.New("multipart/form-data request has no boundary")
	}
	return boundary, nil
}

// translateBackImageSize maps a recognised "size" field in an images
// response back to its aspect ratio ("1792x1024" -> "16:9") via
// AspectRatioForOpenAISize, so the client sees the ratio it asked
// for. Unknown, missing or unencodable sizes pass through untouched:
// the body is only rebuilt when a size is actually recognised.
func translateBackImageSize(body json.RawMessage) json.RawMessage {
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(body, &decoded); err != nil {
		return body
	}
	raw, ok := decoded["size"]
	if !ok || len(raw) == 0 {
		return body
	}
	var size string
	if err := json.Unmarshal(raw, &size); err != nil {
		return body
	}
	ratio, ok := translate.AspectRatioForOpenAISize(size)
	if !ok {
		return body
	}
	encoded, err := json.Marshal(ratio)
	if err != nil {
		return body
	}
	decoded["size"] = encoded
	out, err := json.Marshal(decoded)
	if err != nil {
		return body
	}
	return json.RawMessage(out)
}

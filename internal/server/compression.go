package server

import (
	"fmt"
	"net/http"

	"github.com/raunakiitp/codvian-router/internal/compress"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// Lossless-first compression on the server path (CHECKLIST 183).
//
// applyCompression runs in handleChatCompletions after the
// guardrails (which must see the original prompt — a blocked
// request never reaches here) and before every budget gate, so
// the pre-send prompt-cost checks price the prompt as it will
// actually be sent. It stamps the result on the request; the
// engine keeps a stamp for the same model and re-decides only
// after an "auto/*" resolve (see router.maybeCompress), so the
// saving is measured once, against the original prompt.
//
// The per-model list comes from the config file's compression
// block (s.cfg.Compression); a nil config or a nil block means
// no model compresses by default. A counting failure never fails
// the request: compress.Apply returns the original messages with
// Applied=false, and the request proceeds uncompressed.

// prefixFreezeEngine is optionally implemented by engines that own
// the process-wide PrefixFreeze hooks (row :939): the router engine
// exports ObservePrefix / PrefixFreezeChecker / AnyCachingProvider
// for the server lane (see router.SetPrefixFreezeHooks, installed
// by main.go). An engine without them (a test fake, or an observer
// not yet installed) simply yields the zero-option decision — the
// same pass as plain compress.Apply.
type prefixFreezeEngine interface {
	ObservePrefix(msgs []provider.Message)
	PrefixFreezeChecker() func([]provider.Message) bool
	AnyCachingProvider() bool
}

// compressionVisionEngine is optionally implemented by engines
// that can affirmatively report whether every target that could
// serve a model accepts image input (router
// Engine.CompressionVisionCapable). The server lane forwards the
// answer into ApplyWithOptions so context-image PNG rendering is
// gated identically at both compression points; an engine without
// it yields the zero value — rendering stays off, context stays
// text.
type compressionVisionEngine interface {
	CompressionVisionCapable(model string) bool
}

// applyCompression compresses req in place (messages + stamp).
// The per-request opt-in rides on req.Compression; the operator's
// per-model list rides on the server config.
//
// Row :939: the decision runs through compress.ApplyWithOptions
// with the cache-aware inputs from the engine — IsCachingProvider
// from AnyCachingProvider, FrozenPrefix from PrefixFreezeChecker
// (nil until main.go installs the observer, when Apply treats it
// as absent) — and observes the system prompt once per request,
// only when this request carries no compression stamp yet, i.e.
// this call is the first compression point for it. The engine's
// maybeCompress uses the same rule: a stamp means an earlier
// compression point already observed it, and observing on every
// call would count one request 2-3 times and trip the freeze
// threshold (3) on the first request.
func (s *Server) applyCompression(req *provider.ChatRequest) {
	var losslessModels []string
	if s.cfg != nil && s.cfg.Compression != nil {
		losslessModels = s.cfg.Compression.LosslessModels
	}
	var opts compress.ApplyOptions
	// G15: the operator-configured SLM/LLM refine tier rides on the
	// same options the engine path uses, so the ultra mode refines on
	// the HTTP path too. Nil = inactive (heuristic-only ultra).
	opts.Tier = s.compressionTier
	if pf, ok := s.engine.(prefixFreezeEngine); ok {
		if req.Compressed == nil {
			pf.ObservePrefix(req.Messages)
		}
		opts = compress.ApplyOptions{
			IsCachingProvider: pf.AnyCachingProvider(),
			HasCacheControl:   false,
			FrozenPrefix:      pf.PrefixFreezeChecker(),
			Tier:              s.compressionTier,
		}
	}
	// A7.1: hand the engine's headroom worker pool into ApplyWithOptions so
	// multi-message headroom work runs off the request goroutine on the
	// server path too (the engine's maybeCompress short-circuits on the
	// stamp the server sets here, so the pool must be passed at this point
	// or headroom never touches it on the HTTP path). Set AFTER the
	// prefixFreeze branch, which rebuilds opts and would drop it.
	if eng, ok := s.engine.(*router.Engine); ok && eng.CompressionPool() != nil {
		opts.Pool = eng.CompressionPool()
	}
	// Vision gate: forward the engine's affirmative vision
	// capability for this model so context-image rendering only
	// happens when every chain target accepts image input. Set
	// after the prefixFreeze branch, which rebuilds opts.
	if ve, ok := s.engine.(compressionVisionEngine); ok {
		opts.VisionCapable = ve.CompressionVisionCapable(req.Model)
	}
	// Row B4-25: the per-request RTK level rides on
	// req.Compression (body field rtk_level, or the
	// X-Codvian-RTK-Level header stashed there by
	// applyCompressionPrePass). An unparseable value means
	// standard — the HTTP layer 400s an unknown body value, and
	// an unknown header value is ignored by the pre-pass.
	if req.Compression != nil && req.Compression.RTKLevel != "" {
		if level, ok := compress.ParseRTKLevel(req.Compression.RTKLevel); ok && level != "" {
			opts.RTKLevel = level
		}
	}
	msgs, res := compress.ApplyWithOptions(req.Model, req.Messages, req.Compression, losslessModels, req.Compressed, opts)
	req.Messages = msgs
	req.Compressed = res

	// Row B4-49: an output style is a lossy extra step on top of
	// the resolved mode pipeline — independent of mode. It runs
	// only under the lossy opt-in; without it nothing changes and
	// nothing is reported (a style must never silently drop
	// content outside the opt-in).
	if req.Compression != nil && req.Compression.OutputStyle != "" && req.Compression.LossyMaxPromptTokens > 0 {
		styled, styleRes := compress.ApplyWithEngines(req.Model, msgs, req.Compression, losslessModels, res, []string{req.Compression.OutputStyle}, s.engineContext(req.Model, req.Compression))
		req.Messages = styled
		if styleRes != nil {
			req.Compressed = styleRes
		}
	}
}

// engineContext builds an EngineContext for the registry
// pre-pass: the request model for token counting, the engine's
// affirmative vision capability for the context-image gate, and
// the RTK level for engines that honor it (headroom tables).
func (s *Server) engineContext(model string, c *provider.CompressionRequest) compress.EngineContext {
	ctx := compress.EngineContext{Model: model}
	if ve, ok := s.engine.(compressionVisionEngine); ok {
		ctx.VisionCapable = ve.CompressionVisionCapable(model)
	}
	if c != nil && c.RTKLevel != "" {
		if level, ok := compress.ParseRTKLevel(c.RTKLevel); ok {
			ctx.RTKLevel = level
		}
	}
	return ctx
}

// compressionModeName is the X-Codvian-Compression value for a
// stamped result: "lossless", "lossy", or "lossless+lossy" (a
// lossy request always runs the lossless steps first, so a lossy
// application is both). "" when nothing applied — no header is
// set then, so an absent header is an honest "not compressed".
func compressionModeName(res *provider.CompressionResult) string {
	if res == nil || !res.Applied {
		return ""
	}
	if res.LossyApplied {
		return "lossless+lossy"
	}
	return "lossless"
}

// setCompressionHeader reports the applied compression on the
// response, so a lossy step is never silent: the mode, the local
// estimate of tokens saved, and an explicit lossy flag when a
// lossy step ran. The saved count is a local tiktoken estimate,
// never a provider-reported number. Called for non-streaming
// responses before the body is written, and at the top of the
// streaming handler before any SSE header can be sent.
func (s *Server) setCompressionHeader(w http.ResponseWriter, req *provider.ChatRequest) {
	mode := compressionModeName(req.Compressed)
	if mode == "" {
		return
	}
	w.Header().Set("X-Codvian-Compression", mode)
	w.Header().Set("X-Codvian-Compression-Saved-Tokens", fmt.Sprintf("%d", req.Compressed.SavedTokens))
	w.Header().Set("X-Codvian-Compression-Prompt-Tokens", fmt.Sprintf("%d", req.Compressed.AfterTokens))
	if req.Compressed.LossyApplied {
		w.Header().Set("X-Codvian-Compression-Lossy", "true")
	}
}

// compressionSummary is the Overview's compression block: window
// totals from the ledger summary (CHECKLIST 183). Requests counts
// successful attempts that carried a compression saving; Tokens
// Saved is the sum of their local-estimate savings. Both are
// honest zeros before any compressed request — the dashboard
// renders that as "no compressed requests yet", never an invented
// saving.
type compressionSummary struct {
	Requests    int `json:"requests_with_compression"`
	TokensSaved int `json:"tokens_saved"`
}

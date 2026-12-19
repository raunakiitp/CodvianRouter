// Package compress — A7.3 SLM/LLM refine tier for the ultra mode.
//
// The ultra mode is heuristic-first: the lite prefix, the extractive
// lossy pair, the lossy headroom engines (Ionizer + Relevance) and the
// B4-33 heuristic pruner (heuristic.go). That pipeline is deterministic
// and runs with no external dependency, but on its own it does NOT beat
// the aggressive mode on the fixed A7.2 corpus unless the heuristic is
// strengthened: measured ultra 0.577 vs aggressive 0.599 after the G16
// heuristic rework — see evalharness/compression_budget.json.
//
// This file adds the optional SLM/LLM refine tier that closes that gap:
// after heuristic pruning, each eligible message is offered to a small
// local model (SLM); when the SLM's rewrite cannot meet the reduction
// target, the message is offered to a full LLM compressor instead. The
// tier is a CLIENT — it makes HTTP calls to operator-configured
// endpoints and applies whatever compressed text they return. Nothing
// here bundles a runtime or ships a model.
//
// Honesty / safety rules this file enforces:
//
//   - The tier runs ONLY when at least one tier endpoint is configured
//     (TierConfig.SLMURL and/or .LLMURL). With no configuration the
//     step is a no-op, so ultra behaves exactly as it did before the
//     tier existed (heuristic-only, factor unchanged).
//   - The tier is deterministic: given the same messages and the same
//     endpoint output it returns the same result. It does no sampling,
//     no randomness, no clocks. Tests drive it through a stub endpoint.
//   - Every accepted rewrite is re-checked against the SAME fidelity
//     gate the lossy path uses (CheckLossy on the single message). A
//     rewrite that would cut a code fence, JSON value or URL — or that
//     is not strictly smaller — is discarded and the original message
//     is kept. The tier can therefore never damage a protected unit.
//   - The tier is never-worse: if the refined prompt is not strictly
//     smaller in measured BPE tokens than its input, the original
//     messages are returned unchanged and nothing is stamped.
package compress

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// Tier tier names, used on the endpoint request so one server can host
// both the small-model and the full-LLM compressor routes.
const (
	tierNameSLM = "slm"
	tierNameLLM = "llm"
)

// Tier defaults. They are CHOSEN operator defaults, not measurements.
const (
	// defaultTierTargetRatio is the per-message output/input token ratio
	// the tier asks the endpoint to reach (0.40 = keep at most 40%).
	defaultTierTargetRatio = 0.40
	// defaultTierMinMessageTokens skips tiny messages: a message under
	// this size has too little to gain for an endpoint round-trip.
	defaultTierMinMessageTokens = 12
	// defaultTierTimeout bounds one endpoint call; a stalled tier must
	// never stall a request (the caller fails open to the original).
	defaultTierTimeout = 5 * time.Second
)

// TierConfig configures the SLM/LLM refine tier. SLMURL is tried first
// for each message; LLMURL is used when the SLM cannot meet
// TargetRatio. An empty URL disables that stage. With both empty the
// tier is inactive and ultra is heuristic-only.
type TierConfig struct {
	SLMURL           string
	LLMURL           string
	TargetRatio      float64       // 0 => defaultTierTargetRatio
	MinMessageTokens int           // 0 => defaultTierMinMessageTokens
	Timeout          time.Duration // 0 => defaultTierTimeout
}

// TierClient is the operator-configured SLM/LLM refine tier. The zero
// value / nil client is inactive. Build one with NewTierClient and hand
// it to ApplyOptions.Tier.
type TierClient struct {
	cfg  TierConfig
	http *http.Client
}

// NewTierClient returns a tier client for cfg. It normalises zero
// fields to their defaults and builds one HTTP client shared by every
// call in a pass.
func NewTierClient(cfg TierConfig) *TierClient {
	if cfg.TargetRatio <= 0 || cfg.TargetRatio >= 1 {
		cfg.TargetRatio = defaultTierTargetRatio
	}
	if cfg.MinMessageTokens <= 0 {
		cfg.MinMessageTokens = defaultTierMinMessageTokens
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTierTimeout
	}
	return &TierClient{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Active reports whether the tier has at least one endpoint configured.
// A nil client is inactive.
func (tc *TierClient) Active() bool {
	return tc != nil && (strings.TrimSpace(tc.cfg.SLMURL) != "" || strings.TrimSpace(tc.cfg.LLMURL) != "")
}

// tierRequest is the wire shape POSTed to an endpoint. Text is one
// message's content; MaxTokens is the target the endpoint should reach.
type tierRequest struct {
	Tier      string `json:"tier"`
	Model     string `json:"model"`
	Text      string `json:"text"`
	MaxTokens int    `json:"max_tokens"`
}

// tierResponse is the wire shape an endpoint returns.
type tierResponse struct {
	Text string `json:"text"`
}

// RefineUltra runs the SLM/LLM refine tier over msgs (the ultra
// pipeline's post-heuristic messages) and returns the refined messages
// plus whether anything was stamped. It is a no-op when the tier is
// inactive. Eligible messages are non-system, non-multimodal, non-empty
// text messages at or above MinMessageTokens.
func (tc *TierClient) RefineUltra(model string, msgs []provider.Message) ([]provider.Message, bool) {
	if !tc.Active() || len(msgs) == 0 {
		return msgs, false
	}
	before, err := tokencount.CountPrompt(model, msgs)
	if err != nil {
		return msgs, false
	}
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)
	changed := false
	for i := range out {
		m := out[i]
		if !tierEligible(m) {
			continue
		}
		c, err := tokencount.CountPrompt(model, []provider.Message{m})
		if err != nil || c.Tokens < tc.cfg.MinMessageTokens {
			continue
		}
		target := int(math.Ceil(float64(c.Tokens) * tc.cfg.TargetRatio))
		if target < 1 {
			target = 1
		}
		// Small-model first.
		text, ok := tc.call(tierNameSLM, model, m.Content, target)
		// Full-LLM compressor where the SLM cannot meet the target.
		if !ok || !tierMeetsTarget(model, text, target) {
			if llmText, llmOK := tc.call(tierNameLLM, model, m.Content, target); llmOK {
				text, ok = llmText, true
			}
		}
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		cand := m
		cand.Content = text
		// Fidelity: the rewrite must not damage a protected unit.
		if safe, _ := CheckLossy([]provider.Message{m}, []provider.Message{cand}); !safe {
			continue
		}
		cc, err := tokencount.CountPrompt(model, []provider.Message{cand})
		if err != nil || cc.Tokens >= c.Tokens {
			continue
		}
		out[i] = cand
		changed = true
	}
	if !changed {
		return msgs, false
	}
	after, err := tokencount.CountPrompt(model, out)
	if err != nil || after.Tokens >= before.Tokens {
		// Never worse: keep the original messages.
		return msgs, false
	}
	return out, true
}

// tierEligible reports whether a message may be rewritten by the tier.
// System/developer prompts are left to the operator's preserve/freeze
// policy; multimodal (part-carrying) messages are never rewritten
// (the fidelity gate requires them byte-identical or dropped whole).
func tierEligible(m provider.Message) bool {
	if m.Role == "system" || m.Role == "developer" {
		return false
	}
	if len(m.Parts) > 0 || m.Content == "" {
		return false
	}
	return true
}

// tierMeetsTarget reports whether text already measures at or under the
// per-message token target (the SLM met the factor).
func tierMeetsTarget(model, text string, target int) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	c, err := tokencount.CountPrompt(model, []provider.Message{{Role: "user", Content: text}})
	if err != nil {
		return false
	}
	return c.Tokens <= target
}

// call POSTs one message to the named endpoint and returns the
// compressed text. Any failure (no URL configured, transport error,
// non-200, malformed JSON) returns ("", false) so the caller keeps the
// original message — the tier fails open, never closed.
func (tc *TierClient) call(tier, model, text string, maxTokens int) (string, bool) {
	url := tc.cfg.SLMURL
	if tier == tierNameLLM {
		url = tc.cfg.LLMURL
	}
	if strings.TrimSpace(url) == "" {
		return "", false
	}
	body, err := json.Marshal(tierRequest{Tier: tier, Model: model, Text: text, MaxTokens: maxTokens})
	if err != nil {
		return "", false
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := tc.http.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var out tierResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", false
	}
	return out.Text, true
}

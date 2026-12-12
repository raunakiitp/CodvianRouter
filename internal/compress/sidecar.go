// Package compress — G64 lane: the optional lean-context sidecar.
//
// The lean-context engine can offload its heavy compaction step to an
// operator-configured sidecar endpoint (a local service). The sidecar
// is an OPTIMISATION, never a dependency:
//
//   - When no sidecar is configured, the engine runs the identical
//     compaction in-process (LeanContextMessages) and the request
//     never sees a difference.
//   - When a sidecar IS configured but is unreachable, times out,
//     returns a non-200, or returns a body the engine cannot use,
//     the engine falls back to the SAME in-process compaction. The
//     request is NEVER failed for a missing or broken sidecar.
//
// The wire shape is deliberately small: POST {model, messages} and
// read back {messages}. Messages carrying multimodal Parts are not
// sent over the wire (Parts are json:"-" on provider.Message and are
// never compressed anyway); a request containing any part-carrying
// message skips the sidecar and compacts in-process instead, so a
// sidecar can never drop a part.
package compress

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// LeanSidecarConfig configures the optional lean-context sidecar.
type LeanSidecarConfig struct {
	// URL is the sidecar endpoint. Empty disables the sidecar.
	URL string
	// Timeout bounds one sidecar call. <= 0 means DefaultLeanSidecarTimeout.
	Timeout time.Duration
	// Client overrides the HTTP client (tests inject one). Nil means a
	// client with the configured timeout.
	Client *http.Client
}

// DefaultLeanSidecarTimeout bounds a sidecar call so an unresponsive
// sidecar cannot stall a request: on timeout the engine falls back
// in-process.
const DefaultLeanSidecarTimeout = 2 * time.Second

// LeanSidecar is an optional offload endpoint for the lean-context
// engine. A nil *LeanSidecar is a valid "no sidecar" value.
type LeanSidecar struct {
	url    string
	client *http.Client
}

// NewLeanSidecar builds a sidecar handle from cfg. A nil receiver and a
// sidecar with an empty URL both mean "no sidecar": Compact reports
// ok=false and the caller compacts in-process.
func NewLeanSidecar(cfg LeanSidecarConfig) *LeanSidecar {
	if cfg.URL == "" {
		return nil
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultLeanSidecarTimeout
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	return &LeanSidecar{url: cfg.URL, client: client}
}

// sidecarRequest / sidecarResponse are the sidecar wire shape.
type sidecarRequest struct {
	Model    string             `json:"model"`
	Messages []provider.Message `json:"messages"`
}

type sidecarResponse struct {
	Messages []provider.Message `json:"messages"`
}

// Compact asks the sidecar to compact msgs. It reports ok=true only on
// a complete, usable response (HTTP 200, parseable body, non-empty
// message list). Every other outcome — no sidecar, part-carrying
// input, transport error, timeout, non-200, bad body — reports
// ok=false so the caller falls back to the in-process compaction. It
// never returns an error and never panics.
func (s *LeanSidecar) Compact(model string, msgs []provider.Message) ([]provider.Message, bool) {
	if s == nil || s.url == "" {
		return nil, false
	}
	// Never ship a part-carrying message: the wire shape drops Parts,
	// so a sidecar could silently lose an image. Fall back instead.
	for _, m := range msgs {
		if len(m.Parts) > 0 {
			return nil, false
		}
	}
	body, err := json.Marshal(sidecarRequest{Model: model, Messages: msgs})
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), DefaultLeanSidecarTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var out sidecarResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, false
	}
	if len(out.Messages) == 0 {
		return nil, false
	}
	return out.Messages, true
}

// runLeanContext is the registry run function for the lean-context
// engine: it offloads to the sidecar when one is configured and
// reachable, and otherwise (or on any sidecar failure) runs the
// identical compaction in-process. It never fails the request.
func runLeanContext(in []provider.Message, ctx EngineContext) []provider.Message {
	if ctx.LeanSidecar != nil {
		if out, ok := ctx.LeanSidecar.Compact("", in); ok && len(out) > 0 {
			return out
		}
	}
	return LeanContextMessages(in)
}

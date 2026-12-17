package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// tierSource is a fake Source that implements the real
// CompressionTierSetter + CompressionTierGetter capability pair the
// serve-mode serverMCPSource implements, backed by a real tier client.
// SetCompressionTier is the same write the production Source performs:
// it builds a TierClient from the configured endpoint and stores it.
type tierSource struct {
	*fakeSource
	slmURL string
	tier   *compress.TierClient
	// setCalls counts CompressionTierSetter writes, so the test can
	// tell a real tool-path write from a field assignment.
	setCalls int
}

func (f *tierSource) CompressionTier() *compress.TierClient { return f.tier }

func (f *tierSource) SetCompressionTier(name string) error {
	tc := compress.NewTierClient(compress.TierConfig{
		SLMURL:           f.slmURL,
		LLMURL:           f.slmURL,
		TargetRatio:      0.40,
		MinMessageTokens: 12,
		Timeout:          5 * time.Second,
	})
	f.tier = tc
	f.setCalls++
	return nil
}

// TestCompressionConfigureWritesThroughSource drives compression_configure
// through the real MCP tool-call path (g30Call → Handle → scope check →
// toolCompressionConfigure) and asserts the tool performed a genuine
// write on the Source's CompressionTierSetter capability — not that a
// test-local field was poked. The behavioural half of this guard (the
// applied compression output actually changing) lives where the
// production apply function does: internal/server,
// TestB9CompressionConfigureChangesAppliedOutput, which configures the
// tier through this same tool over Streamable HTTP and then runs
// (*Server).applyCompression → compress.ApplyWithOptions on it.
func TestCompressionConfigureWritesThroughSource(t *testing.T) {
	tierSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text      string `json:"text"`
			MaxTokens int    `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": req.Text})
	}))
	defer tierSrv.Close()

	ts := &tierSource{fakeSource: &fakeSource{}, slmURL: tierSrv.URL}
	s := New(ts, "0.1.0").WithClientIdentity(LocalOperator())

	// No tier configured → compression_tiers reports only the builtins.
	sc := g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	if tiers, _ := sc["tiers"].([]any); len(tiers) != 2 {
		t.Fatalf("compression_tiers before configure = %d tiers, want 2 (lossless, lossy)", len(tiers))
	}
	if ts.setCalls != 0 {
		t.Fatalf("SetCompressionTier called %d times before any configure, want 0", ts.setCalls)
	}

	// Configure through the tool a client calls.
	sc = g30Result(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "lossless"})
	if sc["tier_configured"] != true || sc["tier_name"] != "lossless" {
		t.Fatalf("compression_configure = %v, want tier_configured=true tier_name=lossless", sc)
	}
	if ts.setCalls != 1 {
		t.Fatalf("SetCompressionTier called %d times after configure, want 1 — the tool did not write through the Source", ts.setCalls)
	}
	if ts.tier == nil || !ts.tier.Active() {
		t.Fatal("the Source carries no active tier after compression_configure")
	}

	// The read-back tool reports the configured tier from the Source.
	sc = g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	tiers, _ := sc["tiers"].([]any)
	if len(tiers) != 3 {
		t.Fatalf("compression_tiers after configure = %d tiers, want 3", len(tiers))
	}
	configured, _ := tiers[2].(map[string]any)
	if configured["configured"] != true {
		t.Fatalf("configured tier not marked configured: %v", configured)
	}

	// An unknown tier is refused and must NOT reach the setter — the
	// server state is unchanged by a rejected configure.
	if out := g30Call(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "banana"}); out["error"] == nil {
		t.Fatal("compression_configure banana: want error, got success")
	}
	if ts.setCalls != 1 {
		t.Fatalf("SetCompressionTier called %d times after a refused configure, want 1", ts.setCalls)
	}
}

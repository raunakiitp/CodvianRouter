package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// tierSource is a fake Source implementing the real
// CompressionTierSetter + CompressionTierStateGetter capability
// pair the serve-mode serverMCPSource implements, with the same
// write semantics as (*Server).ConfigureCompressionTier: the
// named tier is stored, "ultra" arms the refine client built
// from the configured endpoint, "off" clears the default and
// disarms the refine client.
type tierSource struct {
	*fakeSource
	slmURL string
	tier   *compress.TierClient
	// setCalls counts CompressionTierSetter writes, so the test can
	// tell a real tool-path write from a field assignment.
	setCalls    int
	tierName    string
	defaultMode string
}

func (f *tierSource) CompressionTier() *compress.TierClient { return f.tier }

func (f *tierSource) CompressionTierState() CompressionTierState {
	return CompressionTierState{
		TierName:     f.tierName,
		DefaultMode:  f.defaultMode,
		RefineActive: f.tier.Active(),
	}
}

func (f *tierSource) SetCompressionTier(name string) error {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "off":
		f.tierName = "off"
		f.defaultMode = ""
		f.tier = nil
	case "lossless":
		f.tierName = "lossless"
		f.defaultMode = ""
	default:
		mode, err := compress.ParseMode(n)
		if err != nil {
			return err
		}
		f.tierName = string(mode)
		f.defaultMode = string(mode)
		if mode == compress.ModeUltra {
			f.tier = compress.NewTierClient(compress.TierConfig{
				SLMURL:           f.slmURL,
				LLMURL:           f.slmURL,
				TargetRatio:      0.40,
				MinMessageTokens: 12,
				Timeout:          5 * time.Second,
			})
		}
	}
	f.setCalls++
	return nil
}

// TestCompressionConfigureWritesThroughSource drives
// compression_configure through the real MCP tool-call path
// (g30Call → Handle → scope check → toolCompressionConfigure)
// and asserts the tool performed a genuine write on the
// Source's CompressionTierSetter capability, that the read-back
// tools report the configured tier under its real name, and
// that refused configures (unknown name, "lossy") never reach
// the setter. The behavioural half of this guard (the applied
// compression output actually changing on the production path)
// lives where the production apply function does:
// internal/server, TestB9CompressionTierChangesAppliedOutput,
// which configures tiers through this same tool over
// Streamable HTTP and then runs (*Server).applyCompression →
// compress.ApplyWithOptions on them.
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

	// No tier configured → compression_tiers reports only the
	// builtins and an empty operator default.
	sc := g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	if tiers, _ := sc["tiers"].([]any); len(tiers) != 2 {
		t.Fatalf("compression_tiers before configure = %d tiers, want 2 (lossless, lossy)", len(tiers))
	}
	if od, _ := sc["operator_default"].(map[string]any); od["tier_name"] != "" {
		t.Fatalf("operator_default before configure = %v, want empty tier_name", od)
	}
	if ts.setCalls != 0 {
		t.Fatalf("SetCompressionTier called %d times before any configure, want 0", ts.setCalls)
	}

	// Configure a mode tier through the tool a client calls.
	sc = g30Result(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "standard"})
	if sc["tier_configured"] != true || sc["tier_name"] != "standard" || sc["default_mode"] != "standard" {
		t.Fatalf("compression_configure standard = %v, want tier_configured=true tier_name=standard default_mode=standard", sc)
	}
	if ts.setCalls != 1 {
		t.Fatalf("SetCompressionTier called %d times after configure, want 1 — the tool did not write through the Source", ts.setCalls)
	}

	// The read-back tool reports the configured tier under its
	// real name — not a placeholder.
	sc = g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	tiers, _ := sc["tiers"].([]any)
	if len(tiers) != 3 {
		t.Fatalf("compression_tiers after configure = %d tiers, want 3", len(tiers))
	}
	configured, _ := tiers[2].(map[string]any)
	if configured["configured"] != true || configured["name"] != "standard" || configured["default_mode"] != "standard" {
		t.Fatalf("configured tier read-back = %v, want name=standard configured=true default_mode=standard", configured)
	}

	// compression_status reports the operator tier in force.
	sc = g30Result(t, s, []string{ScopeReadCompression}, "compression_status", nil)
	if ot, _ := sc["operator_tier"].(map[string]any); ot["tier_name"] != "standard" || ot["default_mode"] != "standard" {
		t.Fatalf("compression_status operator_tier = %v, want tier_name=standard default_mode=standard", ot)
	}

	// "ultra" arms the refine tier and the read-back says so.
	sc = g30Result(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "ultra"})
	if sc["tier_name"] != "ultra" || sc["refine_active"] != true {
		t.Fatalf("compression_configure ultra = %v, want tier_name=ultra refine_active=true", sc)
	}
	if ts.tier == nil || !ts.tier.Active() {
		t.Fatal("the Source carries no active refine tier after configuring ultra")
	}

	// "off" clears the default and disarms the refine tier.
	sc = g30Result(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "off"})
	if sc["tier_name"] != "off" || sc["default_mode"] != "" || sc["refine_active"] != false {
		t.Fatalf("compression_configure off = %v, want tier_name=off default_mode=\"\" refine_active=false", sc)
	}
	if ts.tier.Active() {
		t.Fatal("refine tier still active after configuring off")
	}

	// Refused configures never reach the setter and leave the
	// state unchanged: an unknown name, and "lossy" (a
	// per-request opt-in, never an operator default).
	callsBefore := ts.setCalls
	if out := g30Call(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "banana"}); out["error"] == nil {
		t.Fatal("compression_configure banana: want error, got success")
	}
	out := g30Call(t, s, []string{ScopeManageCompression}, "compression_configure", map[string]any{"tier": "lossy"})
	if out["error"] == nil {
		t.Fatal("compression_configure lossy: want error, got success")
	}
	if msg, _ := out["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "per-request opt-in") {
		t.Fatalf("compression_configure lossy error = %q, want it to name the per-request opt-in rule", msg)
	}
	if ts.setCalls != callsBefore {
		t.Fatalf("SetCompressionTier called %d times after refused configures, want %d", ts.setCalls, callsBefore)
	}
	if ts.tierName != "off" {
		t.Fatalf("tier state changed by a refused configure: tierName = %q, want off", ts.tierName)
	}
}

// TestCompressionTierNamesMatchParseMode pins the tool's
// advertised mode list to compress.ParseMode: every advertised
// name must parse, and every mode ParseMode accepts must be
// advertised — a drifted list would refuse a real tier or
// advertise a fake one.
func TestCompressionTierNamesMatchParseMode(t *testing.T) {
	advertised := map[string]bool{}
	for _, name := range compressModeNames() {
		advertised[name] = true
		if _, err := compress.ParseMode(name); err != nil {
			t.Errorf("advertised tier %q does not parse as a mode: %v", name, err)
		}
		if !isValidCompressionTier(name) {
			t.Errorf("advertised tier %q is not a valid compression tier", name)
		}
	}
	for _, name := range []string{"off", "lite", "codex-responses", "standard", "aggressive", "ultra", "rtk", "stacked", "context-image", "lean-context"} {
		if _, err := compress.ParseMode(name); err != nil {
			t.Fatalf("ParseMode(%q) = %v; the probe list itself drifted from ParseMode", name, err)
		}
		if !advertised[name] {
			t.Errorf("mode %q parses but is not advertised by the tool", name)
		}
	}
	if isValidCompressionTier("lossy") {
		t.Error("isValidCompressionTier(lossy) = true, want false: lossy is a per-request opt-in, never an operator tier")
	}
}

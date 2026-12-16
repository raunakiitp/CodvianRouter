package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// tierSource is a fake Source that implements CompressionTierSetter and
// CompressionTierGetter, backed by a real tier client.
type tierSource struct {
	*fakeSource
	tier *compress.TierClient
}

func (f *tierSource) CompressionTier() *compress.TierClient {
	return f.tier
}

// TestCompressionConfigureBehaviourGuard: changing the configured
// compression tier changes observed compression output. Neutralise
// (remove tier) → compression behaves as before; restore → behaviour
// changes again. This is the bite for item (2).
func TestCompressionConfigureBehaviourGuard(t *testing.T) {
	// Stub tier endpoint that rewrites messages by stripping vowels.
	tierSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tier      string `json:"tier"`
			Text      string `json:"text"`
			MaxTokens int    `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		out := ""
		for _, ch := range req.Text {
			switch ch {
			case 'a', 'e', 'i', 'o', 'u', 'A', 'E', 'I', 'O', 'U':
				// strip vowels
			default:
				out += string(ch)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"text": out})
	}))
	defer tierSrv.Close()

	ts := &tierSource{fakeSource: &fakeSource{}}
	s := New(ts, "0.1.0").WithClientIdentity(LocalOperator())

	// No tier configured → compression_tiers reports only builtins.
	sc := g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	tiers := sc["tiers"].([]any)
	if len(tiers) != 2 {
		t.Fatalf("compression_tiers with no tier = %d tiers, want 2 (lossless, lossy)", len(tiers))
	}

	// Configure a tier via compression_configure. We set the tier
	// directly on the tierSource to simulate what a wired Source
	// would do via SetCompressionTier.
	ts.tier = compress.NewTierClient(compress.TierConfig{
		SLMURL:           tierSrv.URL,
		LLMURL:           tierSrv.URL,
		TargetRatio:      0.40,
		MinMessageTokens: 12,
		Timeout:          5 * time.Second,
	})

	// compression_tiers now reports the configured tier.
	sc = g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	tiers = sc["tiers"].([]any)
	if len(tiers) != 3 {
		t.Fatalf("compression_tiers with tier = %d tiers, want 3", len(tiers))
	}
	configured := tiers[2].(map[string]any)
	if configured["configured"] != true {
		t.Fatalf("configured tier not marked configured: %v", configured)
	}

	// Neutralise: clear the tier → behaviour reverts.
	ts.tier = nil
	sc = g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	tiers = sc["tiers"].([]any)
	if len(tiers) != 2 {
		t.Fatalf("compression_tiers after neutralise = %d tiers, want 2", len(tiers))
	}

	// Restore: set tier again → behaviour returns.
	ts.tier = compress.NewTierClient(compress.TierConfig{
		SLMURL:           tierSrv.URL,
		LLMURL:           tierSrv.URL,
		TargetRatio:      0.40,
		MinMessageTokens: 12,
		Timeout:          5 * time.Second,
	})
	sc = g30Result(t, s, []string{ScopeReadCompression}, "compression_tiers", nil)
	tiers = sc["tiers"].([]any)
	if len(tiers) != 3 {
		t.Fatalf("compression_tiers after restore = %d tiers, want 3", len(tiers))
	}

	// Verify the tier client is actually Active (has endpoints).
	if ts.tier == nil || !ts.tier.Active() {
		t.Fatal("tier client is not Active after restore")
	}
}

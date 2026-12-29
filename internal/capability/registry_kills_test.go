package capability

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// Pins for the capability builder's evidence rules: every support
// claim must come from its named source, and the absence of a source
// must record unknown/absent - never a guessed support.

func buildOne(t *testing.T, b *Builder, cp *catalog.Provider, reg *provider.Provider) ModelCapabilities {
	t.Helper()
	out := map[string]ModelCapabilities{}
	b.buildModels(out, "prov", cp, reg, []string{"m1"})
	mc, ok := out["prov|m1"]
	if !ok {
		t.Fatalf("buildModels produced no entry for prov|m1 (out=%v)", out)
	}
	return mc
}

func TestBuildModelsNoCatalogEntryIsOperatorConfigUnknown(t *testing.T) {
	mc := buildOne(t, &Builder{}, nil, nil)
	e := mc[CapToolCalling]
	if e.Support != SupportUnknown {
		t.Errorf("tool support without a catalog entry = %q, want %q", e.Support, SupportUnknown)
	}
	if e.Provenance.Source != SourceOperatorConfig {
		t.Errorf("provenance source = %q, want %q", e.Provenance.Source, SourceOperatorConfig)
	}
	if _, ok := mc[CapStreaming]; ok {
		t.Error("streaming recorded with no wire format evidence")
	}
}

func TestBuildModelsCatalogToolCallingEvidence(t *testing.T) {
	cp := &catalog.Provider{ID: "prov", ToolCalling: catalog.ToolCallingSupported, Verification: catalog.VerificationDocs}
	mc := buildOne(t, &Builder{}, cp, nil)
	e := mc[CapToolCalling]
	if e.Support != SupportSupported {
		t.Errorf("supported tool calling = %q, want %q", e.Support, SupportSupported)
	}
	if e.Provenance.Verification != VerificationVerified || e.Provenance.Confidence != "high" {
		t.Errorf("docs-verified provenance = (%q, %q), want (verified, high)", e.Provenance.Verification, e.Provenance.Confidence)
	}
	// Reference-only verification is not docs verification.
	cp2 := &catalog.Provider{ID: "prov", ToolCalling: catalog.ToolCallingSupported, Verification: catalog.VerificationReference}
	e2 := buildOne(t, &Builder{}, cp2, nil)[CapToolCalling]
	if e2.Provenance.Verification != VerificationUnverified || e2.Provenance.Confidence != "medium" {
		t.Errorf("reference provenance = (%q, %q), want (unverified, medium)", e2.Provenance.Verification, e2.Provenance.Confidence)
	}
	// Emulated tool calling is NOT native support.
	cp3 := &catalog.Provider{ID: "prov", ToolCalling: catalog.ToolCallingEmulated, Verification: catalog.VerificationDocs}
	e3 := buildOne(t, &Builder{}, cp3, nil)[CapToolCalling]
	if e3.Support != SupportUnsupported {
		t.Errorf("emulated tool calling = %q, want %q", e3.Support, SupportUnsupported)
	}
}

func TestBuildModelsWireFormatStreamingAndChatAPIs(t *testing.T) {
	// OpenAI wire: streaming + chat + responses supported, and the
	// OpenAI-compatible passthrough endpoints supported.
	cp := &catalog.Provider{ID: "prov", WireFormats: []catalog.WireFormat{catalog.WireOpenAI}}
	mc := buildOne(t, &Builder{}, cp, nil)
	for _, c := range []Capability{CapStreaming, CapAPIChat, CapAPIResponses, CapAPIEmbeddings, CapAPIRerank, CapAPIImages, CapAPIAudio} {
		if mc[c].Support != SupportSupported {
			t.Errorf("openai wire: %s = %q, want %q", c, mc[c].Support, SupportSupported)
		}
	}
	// Anthropic and Gemini wires also carry the chat APIs.
	for _, wf := range []catalog.WireFormat{catalog.WireAnthropic, catalog.WireGemini} {
		cpA := &catalog.Provider{ID: "prov", WireFormats: []catalog.WireFormat{wf}}
		mcA := buildOne(t, &Builder{}, cpA, nil)
		if mcA[CapAPIChat].Support != SupportSupported || mcA[CapAPIResponses].Support != SupportSupported {
			t.Errorf("%s wire: chat=%q responses=%q, want both supported", wf, mcA[CapAPIChat].Support, mcA[CapAPIResponses].Support)
		}
		if mcA[CapAPIEmbeddings].Support != SupportUnsupported {
			t.Errorf("%s wire: embeddings passthrough = %q, want %q (native wire)", wf, mcA[CapAPIEmbeddings].Support, SupportUnsupported)
		}
	}
	// Cohere wire: streaming supported, but the chat APIs are NOT
	// claimed from a wire format that does not carry them.
	cpC := &catalog.Provider{ID: "prov", WireFormats: []catalog.WireFormat{catalog.WireCohere}}
	mcC := buildOne(t, &Builder{}, cpC, nil)
	if mcC[CapStreaming].Support != SupportSupported {
		t.Errorf("cohere wire: streaming = %q, want %q", mcC[CapStreaming].Support, SupportSupported)
	}
	if _, ok := mcC[CapAPIChat]; ok {
		t.Error("cohere wire: CapAPIChat claimed from a wire format that does not carry it")
	}
	if _, ok := mcC[CapAPIResponses]; ok {
		t.Error("cohere wire: CapAPIResponses claimed from a wire format that does not carry it")
	}
}

func TestBuildModelsUnknownWireFormatRecordsUnknown(t *testing.T) {
	cp := &catalog.Provider{ID: "prov", WireFormats: []catalog.WireFormat{catalog.WireUnknown}}
	mc := buildOne(t, &Builder{}, cp, nil)
	e, ok := mc[CapStreaming]
	if !ok || e.Support != SupportUnknown {
		t.Errorf("unknown wire: streaming = (%q, present=%v), want unknown recorded", e.Support, ok)
	}
	if _, ok := mc[CapAPIEmbeddings]; ok {
		t.Error("unknown wire: passthrough endpoints claimed without wire evidence")
	}
	// No wire formats at all: no streaming entry, no passthrough.
	mc2 := buildOne(t, &Builder{}, &catalog.Provider{ID: "prov"}, nil)
	if _, ok := mc2[CapStreaming]; ok {
		t.Error("no wire formats: streaming entry recorded without evidence")
	}
	if _, ok := mc2[CapAPIChat]; ok {
		t.Error("no wire formats: chat API entry recorded without evidence")
	}
}

func TestBuildModelsRegistryContextWindowBoundary(t *testing.T) {
	reg := &provider.Provider{Models: []provider.Model{{ID: "m1", ContextWindow: 0}}}
	mc := buildOne(t, &Builder{}, nil, reg)
	if _, ok := mc[CapContextWindow]; ok {
		t.Error("context window 0 recorded as a supported capability")
	}
	reg.Models[0].ContextWindow = 1
	mc = buildOne(t, &Builder{}, nil, reg)
	if mc[CapContextWindow].Support != SupportSupported {
		t.Errorf("context window 1: support = %q, want %q", mc[CapContextWindow].Support, SupportSupported)
	}
}

func TestBuildModelsMaxOutputTokensNeedsPinnedValue(t *testing.T) {
	reg := &provider.Provider{Models: []provider.Model{{ID: "m1"}}}
	if _, ok := buildOne(t, &Builder{}, nil, reg)[CapMaxOutputTokens]; ok {
		t.Error("max output tokens claimed with no FixedParams at all")
	}
	reg.Models[0].FixedParams = &provider.ModelFixedParams{}
	if _, ok := buildOne(t, &Builder{}, nil, reg)[CapMaxOutputTokens]; ok {
		t.Error("max output tokens claimed with FixedParams but no pinned MaxTokens")
	}
	pinned := 4096
	reg.Models[0].FixedParams.MaxTokens = &pinned
	if e := buildOne(t, &Builder{}, nil, reg)[CapMaxOutputTokens]; e.Support != SupportSupported {
		t.Errorf("pinned MaxTokens: support = %q, want %q", e.Support, SupportSupported)
	}
}

type fakeSync struct{ window int }

func (f fakeSync) SyncedContextWindow(providerID, model string) (int, bool) {
	return f.window, f.window > 0
}
func (f fakeSync) SyncedPriceUSD(providerID, model string) (float64, float64, bool) {
	return 0, 0, false
}
func (f fakeSync) SyncedModality(providerID, model string) (bool, bool, bool, bool) {
	return false, false, false, false
}

func TestBuildModelsSyncEnrichmentAppliedWhenActive(t *testing.T) {
	mc := buildOne(t, &Builder{Sync: fakeSync{window: 128000}}, nil, nil)
	e, ok := mc[CapContextWindow]
	if !ok || e.Support != SupportSupported || e.Provenance.Source != SourceModelsDevSync {
		t.Errorf("active sync: context window = (%q, %q, present=%v), want models.dev-supported", e.Support, e.Provenance.Source, ok)
	}
	mc2 := buildOne(t, &Builder{Sync: fakeSync{window: 0}}, nil, nil)
	if _, ok := mc2[CapContextWindow]; ok {
		t.Error("sync reporting no window still recorded a context window")
	}
}

func TestModelDiscoveryOnlyLookup(t *testing.T) {
	// No registry: the catalog is the source. A real catalog
	// provider/model pair resolves; an unknown model does not.
	var provID, modelID string
	for _, p := range catalog.All() {
		if len(p.Models) > 0 {
			provID, modelID = p.ID, p.Models[0]
			break
		}
	}
	if provID == "" {
		t.Fatal("catalog has no provider with models")
	}
	b := &Builder{}
	if _, ok := b.Model(provID, modelID); !ok {
		t.Errorf("Model(%q, %q) not found in discovery-only mode", provID, modelID)
	}
	if _, ok := b.Model(provID, "no-such-model-xyz"); ok {
		t.Error("Model resolved an unknown model in discovery-only mode")
	}
	if _, ok := b.Model("no-such-provider-xyz", modelID); ok {
		t.Error("Model resolved an unknown provider in discovery-only mode")
	}
	if _, ok := b.Model("", modelID); ok {
		t.Error("Model resolved an empty provider id")
	}
	if _, ok := b.Model(provID, ""); ok {
		t.Error("Model resolved an empty model id")
	}
}

func TestMergeModelIDsUnionSortedDeduped(t *testing.T) {
	got := mergeModelIDs([]string{"b", "a", "b"}, []string{"c", "a"})
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("mergeModelIDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mergeModelIDs = %v, want %v", got, want)
		}
	}
	if got := mergeModelIDs(nil, nil); len(got) != 0 {
		t.Errorf("mergeModelIDs(nil, nil) = %v, want empty", got)
	}
}

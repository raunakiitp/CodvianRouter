package degrade

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// Pins for the cache-hit ledger row and the semantic provenance
// bound: the recorded split must say whether the usage split is
// known, negative usage clamps to zero, and provenance pruning
// starts only past the cap.

func ledgerRowFor(t *testing.T, prompt, completion, total int, kind string) (splitKnown bool, saved, p, c, tot int, model string) {
	t.Helper()
	se := &StaleEngine{now: time.Now, semProvenance: map[semProvenanceKey]map[string]time.Time{}}
	rec := &b451FakeLedgerRecorder{}
	se.SetLedgerRecorder(rec)
	req := provider.ChatRequest{Model: "req-model", CallerID: "gk-1"}
	cached := cache.CachedResponse{
		Model: "cached-model",
		Usage: cache.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total},
	}
	se.recordCacheHitLedger(req, cached, kind, 7)
	rows := rec.snapshot()
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(rows))
	}
	r := rows[0]
	return r.SplitKnown, r.CacheTokensSaved, r.PromptTokens, r.CompletionTokens, r.TotalTokens, r.Model
}

func TestRecordCacheHitLedgerSplitKnown(t *testing.T) {
	// Split known when EITHER side of the split is non-zero.
	if sk, _, _, _, _, _ := ledgerRowFor(t, 5, 0, 5, "exact"); !sk {
		t.Error("prompt=5 completion=0: SplitKnown=false, want true")
	}
	if sk, _, _, _, _, _ := ledgerRowFor(t, 0, 5, 5, "exact"); !sk {
		t.Error("prompt=0 completion=5: SplitKnown=false, want true")
	}
	if sk, _, _, _, _, _ := ledgerRowFor(t, 0, 0, 0, "exact"); sk {
		t.Error("prompt=0 completion=0: SplitKnown=true, want false (no split was reported)")
	}
}

func TestRecordCacheHitLedgerClampsNegativeUsage(t *testing.T) {
	_, saved, p, c, tot, model := ledgerRowFor(t, -3, -2, -5, "exact")
	if p != 0 || c != 0 || tot != 0 {
		t.Errorf("negative usage recorded as %d/%d/%d, want clamped to 0/0/0", p, c, tot)
	}
	if saved != 0 {
		t.Errorf("saved = %d for clamped usage, want 0", saved)
	}
	if model != "cached-model" {
		t.Errorf("model = %q, want cached-model", model)
	}
}

func TestRecordCacheHitLedgerSavedByKind(t *testing.T) {
	// Exact hit saves prompt+completion; a semantic hit saves the
	// prompt only (the completion was regenerated upstream).
	if _, saved, _, _, _, _ := ledgerRowFor(t, 10, 4, 14, "exact"); saved != 14 {
		t.Errorf("exact saved = %d, want 14", saved)
	}
	if _, saved, _, _, _, _ := ledgerRowFor(t, 10, 4, 14, "semantic"); saved != 10 {
		t.Errorf("semantic saved = %d, want 10", saved)
	}
}

func TestRecordCacheHitLedgerModelFallsBackToRequest(t *testing.T) {
	se := &StaleEngine{now: time.Now, semProvenance: map[semProvenanceKey]map[string]time.Time{}}
	rec := &b451FakeLedgerRecorder{}
	se.SetLedgerRecorder(rec)
	se.recordCacheHitLedger(provider.ChatRequest{Model: "req-model"}, cache.CachedResponse{Usage: cache.Usage{PromptTokens: 1}}, "exact", 1)
	rows := rec.snapshot()
	if len(rows) != 1 || rows[0].Model != "req-model" {
		t.Errorf("model fallback rows = %v, want one row with req-model", rows)
	}
}

func TestRecordCacheHitLedgerNoRecorderNoPanic(t *testing.T) {
	se := &StaleEngine{now: time.Now, semProvenance: map[semProvenanceKey]map[string]time.Time{}}
	se.recordCacheHitLedger(provider.ChatRequest{}, cache.CachedResponse{}, "exact", 0)
}

func TestNoteSemanticStorePrunesOnlyPastCap(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	se := &StaleEngine{
		now:           func() time.Time { return now },
		semProvenance: map[semProvenanceKey]map[string]time.Time{},
	}
	// Fill exactly to the cap: one expired entry plus fresh filler.
	expiredKey := semProvenanceKey{model: "m", text: "expired"}
	se.semProvenance[expiredKey] = map[string]time.Time{"tenant-a": now.Add(-2 * DefaultStoreTTL)}
	for i := 1; i < semProvenanceCap; i++ {
		k := semProvenanceKey{model: "m", text: fmt.Sprintf("filler-%d", i)}
		se.semProvenance[k] = map[string]time.Time{"tenant-a": now}
	}
	if len(se.semProvenance) != semProvenanceCap {
		t.Fatalf("provenance size = %d, want cap %d", len(se.semProvenance), semProvenanceCap)
	}
	// At exactly the cap, a new store must NOT prune: the expired
	// entry survives (pruning starts only PAST the cap).
	se.noteSemanticStore("tenant-b", "m", "fresh")
	if _, ok := se.semProvenance[expiredKey]; !ok {
		t.Error("expired provenance pruned at exactly the cap; pruning must start only past it")
	}
	// One more store crosses the cap: now the expired entry is pruned.
	se.noteSemanticStore("tenant-b", "m", "fresh-2")
	if _, ok := se.semProvenance[expiredKey]; ok {
		t.Error("expired provenance survived past the cap; pruning did not run")
	}
	// Fresh entries survive pruning.
	if _, ok := se.semProvenance[semProvenanceKey{model: "m", text: "fresh"}]; !ok {
		t.Error("fresh provenance entry was pruned")
	}
}

func TestNoteSemanticStoreIgnoresEmptyModelOrText(t *testing.T) {
	se := &StaleEngine{now: time.Now, semProvenance: map[semProvenanceKey]map[string]time.Time{}}
	se.noteSemanticStore("tenant", "", "text")
	se.noteSemanticStore("tenant", "model", "")
	if len(se.semProvenance) != 0 {
		t.Errorf("provenance recorded for empty model/text: %v", se.semProvenance)
	}
	se.noteSemanticStore("tenant", "model", "text")
	if len(se.semProvenance) != 1 {
		t.Errorf("provenance = %d entries, want 1", len(se.semProvenance))
	}
}

func TestFlushTenantKeepsSharedProvenanceForRemainingTenant(t *testing.T) {
	// Two tenants stored the same text. Flushing one removes only
	// its ownership: the provenance entry stays (the remaining
	// tenant still owns the text, so the gate still blocks the
	// flushed tenant), and it disappears only when the last owner
	// is flushed.
	f := &fakeEngine{chatResp: freshResp()}
	se, _, _, _ := wrapSemanticTest(f, serveCachePolicy())
	ctx := context.Background()
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		req := testReq()
		req.CallerID = tenant
		if _, err := se.Chat(ctx, req); err != nil {
			t.Fatalf("Chat(%s): %v", tenant, err)
		}
	}
	if len(se.semProvenance) == 0 {
		t.Fatal("no semantic provenance recorded after two stores")
	}
	se.FlushTenant(ctx, "tenant-a")
	remaining := 0
	for _, tenants := range se.semProvenance {
		if _, ok := tenants["tenant-a"]; ok {
			t.Error("flushed tenant still owns provenance")
		}
		if _, ok := tenants["tenant-b"]; ok {
			remaining++
		}
	}
	if remaining == 0 {
		t.Error("shared provenance entry deleted while tenant-b still owns the text")
	}
	se.FlushTenant(ctx, "tenant-b")
	if len(se.semProvenance) != 0 {
		t.Errorf("provenance = %v after flushing the last owner, want empty", se.semProvenance)
	}
}

func TestEffectiveSemanticThresholdFloorRules(t *testing.T) {
	req := provider.ChatRequest{Model: "m"}
	cases := []struct {
		name   string
		policy float32
		header *float32
		want   float32
	}{
		{"unset policy uses the 0.85 floor", 0, nil, 0.85},
		{"policy below the floor behaves as the floor", 0.5, nil, 0.85},
		{"policy above the floor raises it", 0.9, nil, 0.9},
		{"policy at exactly 1 raises it to 1", 1.0, nil, 1.0},
		{"policy above 1 is ignored", 1.5, nil, 0.85},
		{"header floor above raises it", 0, ptr32(0.95), 0.95},
		{"header floor below cannot lower it", 0, ptr32(0.5), 0.85},
		{"header floor above policy wins", 0.9, ptr32(0.95), 0.95},
	}
	for _, tc := range cases {
		se := &StaleEngine{policy: Policy{SemanticThreshold: tc.policy}}
		r := req
		if tc.header != nil {
			r.CacheControls = &provider.CacheControls{Threshold: tc.header}
		}
		if got := se.effectiveSemanticThreshold(r); got != tc.want {
			t.Errorf("%s: effectiveSemanticThreshold = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func ptr32(v float32) *float32 { return &v }

type fakeLegacySemanticStore struct {
	entry cache.SemanticEntry
	found bool
}

func (f *fakeLegacySemanticStore) GetTextForModel(ctx context.Context, model, text string) (cache.SemanticEntry, bool) {
	return f.entry, f.found
}
func (f *fakeLegacySemanticStore) SetTextForModel(ctx context.Context, model, text string, entry cache.SemanticEntry, ttl time.Duration) {
}
func (f *fakeLegacySemanticStore) Stats() (int, int) { return 0, 0 }

func TestSemanticLookupLegacyPostFilterBoundary(t *testing.T) {
	// The legacy lookup post-filters at the same floor: a hit at
	// EXACTLY the threshold serves; one just below does not.
	se := &StaleEngine{}
	req := provider.ChatRequest{Model: "m"}
	se.semantic = &fakeLegacySemanticStore{entry: cache.SemanticEntry{Similarity: 0.9}, found: true}
	if _, ok := se.semanticLookup(context.Background(), req, "text", 0.9); !ok {
		t.Error("similarity exactly at the threshold was rejected")
	}
	se.semantic = &fakeLegacySemanticStore{entry: cache.SemanticEntry{Similarity: 0.899}, found: true}
	if _, ok := se.semanticLookup(context.Background(), req, "text", 0.9); ok {
		t.Error("similarity below the threshold was served")
	}
	se.semantic = &fakeLegacySemanticStore{found: false}
	if _, ok := se.semanticLookup(context.Background(), req, "text", 0.9); ok {
		t.Error("a missing entry was served")
	}
}

type fakeRefusalMetrics struct{ refused []string }

func (f *fakeRefusalMetrics) IncCacheHit(layer string)  {}
func (f *fakeRefusalMetrics) IncCacheMiss(layer string) {}
func (f *fakeRefusalMetrics) IncCacheStoreRefused(reason string) {
	f.refused = append(f.refused, reason)
}

func TestReportStoreRefusedOnlyForRealReasons(t *testing.T) {
	se := &StaleEngine{}
	m := &fakeRefusalMetrics{}
	se.cacheMetrics = m
	se.reportStoreRefused(cache.StorePoisonNone)
	if len(m.refused) != 0 {
		t.Errorf("StorePoisonNone reported as a refusal: %v", m.refused)
	}
	se.reportStoreRefused(cache.StorePoisonTruncated)
	if len(m.refused) != 1 || m.refused[0] != cache.StorePoisonTruncated.String() {
		t.Errorf("refusals = %v, want [truncated]", m.refused)
	}
	// A sink without the refusal extension is silently fine.
	se.cacheMetrics = &stubCacheMetrics{}
	se.reportStoreRefused(cache.StorePoisonRefusal)
}

type fakeVectorMetrics struct{ sources []string }

func (f *fakeVectorMetrics) IncCacheHit(layer string)  {}
func (f *fakeVectorMetrics) IncCacheMiss(layer string) {}
func (f *fakeVectorMetrics) IncSemanticVectorSource(source string) {
	f.sources = append(f.sources, source)
}

func TestReportVectorSourceOnlyForNamedSources(t *testing.T) {
	se := &StaleEngine{}
	m := &fakeVectorMetrics{}
	se.cacheMetrics = m
	se.reportVectorSource("")
	if len(m.sources) != 0 {
		t.Errorf("empty vector source reported: %v", m.sources)
	}
	se.reportVectorSource("local")
	if len(m.sources) != 1 || m.sources[0] != "local" {
		t.Errorf("vector sources = %v, want [local]", m.sources)
	}
}

func TestReasoningToolCallRefsMapping(t *testing.T) {
	if got := reasoningToolCallRefs(nil); got != nil {
		t.Errorf("reasoningToolCallRefs(nil) = %v, want nil", got)
	}
	got := reasoningToolCallRefs([]provider.ToolCall{
		{ID: "call_1", Function: provider.ToolCallFunction{Name: "calc", Arguments: "{}"}},
		{ID: "call_2", Function: provider.ToolCallFunction{Name: "fetch", Arguments: "{\"u\":1}"}},
	})
	if len(got) != 2 {
		t.Fatalf("refs = %v, want 2 entries", got)
	}
	if got[0].ID != "call_1" || got[0].Name != "calc" || got[0].Arguments != "{}" {
		t.Errorf("ref[0] = %+v, want call_1/calc/{}", got[0])
	}
	if got[1].ID != "call_2" || got[1].Name != "fetch" || got[1].Arguments != "{\"u\":1}" {
		t.Errorf("ref[1] = %+v, want call_2/fetch", got[1])
	}
}

func TestStoreReasoningNeedsMessagesForConversationKey(t *testing.T) {
	// With no request messages there is no conversation to key the
	// state under: only the tool-call key is stored. With messages,
	// the conversation key is stored as well.
	se := &StaleEngine{}
	rc := cache.NewReasoningCache()
	se.SetReasoningCache(rc)
	resp := m66ThinkingResp()
	req := provider.ChatRequest{CallerID: "tenant-a", Model: "deepseek-chat"}
	se.storeReasoning(context.Background(), req, resp)
	if got := rc.Stats().Entries; got != 1 {
		t.Errorf("entries after message-less store = %d, want 1 (tool-call key only)", got)
	}
	req.Messages = []provider.Message{{Role: "user", Content: "what is 2+2?"}}
	se.storeReasoning(context.Background(), req, resp)
	if got := rc.Stats().Entries; got != 2 {
		t.Errorf("entries after store with messages = %d, want 2 (tool-call + conversation keys)", got)
	}
}

func TestToChatResponseModelPrecedence(t *testing.T) {
	req := provider.ChatRequest{Model: "req-model"}
	got := toChatResponse(req, cache.CachedResponse{Model: "cached-model", Content: "hi"})
	if got.Model != "cached-model" {
		t.Errorf("model = %q, want cached-model (the cached entry's model wins)", got.Model)
	}
	got = toChatResponse(req, cache.CachedResponse{Content: "hi"})
	if got.Model != "req-model" {
		t.Errorf("model = %q, want req-model (fallback when the entry has none)", got.Model)
	}
	if got.Content != "hi" {
		t.Errorf("content = %q, want hi unchanged", got.Content)
	}
}

func TestStaleForAgeBoundary(t *testing.T) {
	// An entry exactly MaxStaleAge old still serves; one nanosecond
	// older does not.
	f := &fakeEngine{chatResp: freshResp()}
	policy := serveCachePolicy()
	policy.MaxStaleAge = time.Hour
	se, _, _, _ := wrapSemanticTest(f, policy)
	t0 := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	now := t0
	se.now = func() time.Time { return now }
	ctx := context.Background()
	req := testReq()
	if _, err := se.Chat(ctx, req); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	now = t0.Add(time.Hour)
	if _, age, ok := se.staleFor(ctx, req); !ok || age != time.Hour {
		t.Errorf("staleFor at exactly MaxStaleAge = (age %v, ok %v), want (1h, true)", age, ok)
	}
	now = t0.Add(time.Hour + time.Nanosecond)
	if _, _, ok := se.staleFor(ctx, req); ok {
		t.Error("staleFor served an entry older than MaxStaleAge")
	}
}

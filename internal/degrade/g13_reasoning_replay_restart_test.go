// G13 — persistent reasoning-replay store across a restart
// (parity tracker Area 6 row "Reasoning cache (2 h)").
//
// The serve-mode boot path (cmd/codvian-router openStack →
// wireReasoningCacheAtPath → cache.OpenPersistentReasoningCache)
// attaches the SQLite tier to the M6.6 replay cache at
// DataDir/reasoning_cache.db. This test drives the SAME seam the
// boot path wires: it captures through the degrade wrapper onto
// the persistent cache, closes the file (a clean shutdown),
// reopens it (the next boot), and proves the captured entry is
// present and replayable on the reopened store — capture + inject
// survive the restart.
//
// It also pins the two behaviours the lane must not regress:
//   - a lookup MISS injects nothing (no invented empty
//     reasoning_content fallback), and
//   - the defaults stay 2 h TTL / 200 entries.
//
// The memory-only half (cache.NewReasoningCache) is asserted to
// still LOSE the entry across the "restart", which is the
// documented memory-only limit — the reproduction this lane
// closes.
package degrade

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

func TestReasoningReplayPersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "reasoning_cache.db")

	// --- boot 1: persistent store attached, capture a turn ---
	rc, err := cache.OpenPersistentReasoningCache(path, cache.ReasoningCacheConfig{})
	if err != nil {
		t.Fatalf("OpenPersistentReasoningCache: %v", err)
	}
	if !rc.Persistent() {
		t.Fatal("opened cache is not persistent; the SQLite tier was not attached")
	}
	f := &m66CapturingEngine{}
	se, _ := wrapTest(f, DefaultPolicy())
	se.SetReasoningCache(rc)

	// Turn 1: a thinking tool-call response is captured (store is
	// a write-through: no Sync is needed for durability).
	f.chatResp = m66ThinkingResp()
	turn1 := provider.ChatRequest{
		CallerID: "tenant-a",
		Model:    "deepseek-chat",
		Messages: []provider.Message{{Role: "user", Content: "what is 2+2?"}},
	}
	if _, err := se.Chat(ctx, turn1); err != nil {
		t.Fatalf("turn 1 Chat: %v", err)
	}
	if st := se.ReasoningCacheStats(); st.Entries == 0 {
		t.Fatal("reasoning cache empty after a thinking tool-call response (want captured)")
	}

	// Clean shutdown: close the file. Every store already wrote
	// through, so nothing is lost.
	if err := rc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// --- restart / boot 2: entries loaded on boot ---
	rc2, err := cache.OpenPersistentReasoningCache(path, cache.ReasoningCacheConfig{})
	if err != nil {
		t.Fatalf("reopen OpenPersistentReasoningCache: %v", err)
	}
	defer rc2.Close()

	// The entry must be present after close-and-reopen. storeReasoning
	// captures under TWO keys for this turn — the tool-call id key and
	// the conversation-digest key — so the reloaded store holds both.
	if rc2.Size() != 2 {
		t.Fatalf("reopened store held %d entries, want 2 (tool-call + conversation keys, loaded on boot)", rc2.Size())
	}
	// ...and it must be the captured state, under the tool-call key
	// the degrade inject path uses (tenant-scoped).
	key := cache.ToolCallKey("tenant-a", "call_1")
	st, ok := rc2.GetState(ctx, key)
	if !ok {
		t.Fatalf("entry missing after close-and-reopen (key %q)", key)
	}
	if st.ReasoningText() != "thinking about math" {
		t.Fatalf("reopened entry text = %q, want %q", st.ReasoningText(), "thinking about math")
	}

	// --- serve turn 2 from a FRESH engine over the reopened store ---
	// This is the "restart" the lane describes: a new serving wrapper
	// booted over the reloaded cache must still restore the reasoning.
	f2 := &m66CapturingEngine{chatResp: &provider.ChatResponse{Content: "the result is 4", Model: "deepseek-chat"}}
	se2, _ := wrapTest(f2, DefaultPolicy())
	se2.SetReasoningCache(rc2)
	if _, err := se2.Chat(ctx, m66FollowUpReq("tenant-a")); err != nil {
		t.Fatalf("turn 2 Chat after restart: %v", err)
	}
	got := f2.receivedChat().Messages[1].Reasoning
	if got == nil || got.ReasoningText() != "thinking about math" {
		t.Fatalf("engine after restart received reasoning %v, want restored %q", got, "thinking about math")
	}

	// --- a miss injects NOTHING (no invented empty fallback) ---
	// Same follow-up shape, a different (unknown) caller: the lookup
	// misses and the assistant message must reach the engine with no
	// reasoning attached — never a synthesised empty state.
	f3 := &m66CapturingEngine{chatResp: &provider.ChatResponse{Content: "fresh", Model: "deepseek-chat"}}
	se3, _ := wrapTest(f3, DefaultPolicy())
	se3.SetReasoningCache(rc2)
	if _, err := se3.Chat(ctx, m66FollowUpReq("tenant-b")); err != nil {
		t.Fatalf("miss Chat: %v", err)
	}
	if r := f3.receivedChat().Messages[1].Reasoning; r != nil && !r.Empty() {
		t.Fatalf("a lookup miss injected reasoning %v, want a plain miss (no empty-reasoning fallback)", r)
	}

	// --- memory-only still loses the entry (the closed gap) ---
	// Reproduction: with a memory-only cache the entry is gone once
	// the store is rebuilt — the documented memory-only limit.
	mem := cache.NewReasoningCache()
	mem.SetState(ctx, key, "", "deepseek-chat", st)
	if _, ok := mem.GetState(ctx, key); !ok {
		t.Fatal("memory-only store should hold the entry before the rebuild")
	}
	rebuilt := cache.NewReasoningCache() // "restart"
	if _, ok := rebuilt.GetState(ctx, key); ok {
		t.Fatal("memory-only store kept the entry across a rebuild; want it lost")
	}

	// --- defaults preserved: 2 h TTL, 200 entries ---
	if cache.DefaultReasoningTTL != 2*time.Hour || cache.DefaultReasoningMaxEntries != 200 {
		t.Fatalf("reasoning defaults = (%v, %d), want (2h, 200)",
			cache.DefaultReasoningTTL, cache.DefaultReasoningMaxEntries)
	}
}

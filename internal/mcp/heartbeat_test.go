package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// heartbeatDoc decodes the on-disk artifact; numbers arrive as
// float64 through map[string]any.
func heartbeatDoc(t *testing.T, path string) (map[string]any, error) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func heartbeatSeq(doc map[string]any) (int, bool) {
	seq, ok := doc["sequence"].(float64)
	return int(seq), ok
}

// waitForSeq polls the artifact until it holds at least `want`
// writes, failing after a deadline far beyond two 5 s intervals.
func waitForSeq(t *testing.T, w *HeartbeatWriter, want int) map[string]any {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		doc, err := heartbeatDoc(t, w.path)
		if err == nil {
			if seq, ok := heartbeatSeq(doc); ok && seq >= want {
				return doc
			}
		} else {
			lastErr = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("heartbeat artifact %s: %v", w.path, lastErr)
	}
	t.Fatalf("heartbeat artifact %s did not reach sequence %d within 45 s", w.path, want)
	return nil
}

func TestHeartbeatWriterAdvancesAcrossTwoIntervals(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "heartbeat.json")
	src := &fakeSource{
		providers: []ProviderInfo{
			{ID: "p1", Name: "One", WireFormat: "openai", Enabled: true, Models: []string{"m1"}},
		},
		models: []ModelInfo{{ID: "m1", ProviderID: "p1", ProviderName: "One"}},
	}
	w := NewHeartbeatWriter(src, path, 5*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	w.Start(ctx)
	defer w.Stop()

	first := waitForSeq(t, w, 1)
	firstSeq, _ := heartbeatSeq(first)
	if firstSeq < 1 {
		t.Fatalf("first heartbeat sequence = %d, want >= 1", firstSeq)
	}
	for _, field := range []string{"utc", "uptime_seconds", "transport", "protocol_version", "providers", "models", "path"} {
		if _, ok := first[field]; !ok {
			t.Errorf("heartbeat artifact missing field %q: %v", field, first)
		}
	}
	if first["transport"] != "stdio" {
		t.Errorf("heartbeat transport = %q, want stdio", first["transport"])
	}
	if first["protocol_version"] != ProtocolVersion {
		t.Errorf("heartbeat protocol_version = %v, want %q", first["protocol_version"], ProtocolVersion)
	}
	if first["path"] != path {
		t.Errorf("heartbeat path = %v, want %q", first["path"], path)
	}

	fiFirst, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat heartbeat artifact: %v", err)
	}

	second := waitForSeq(t, w, 2)
	if seq, _ := heartbeatSeq(second); seq < 2 {
		t.Fatalf("heartbeat sequence = %d, want >= 2 after two intervals", seq)
	}
	if second["utc"] == first["utc"] {
		t.Errorf("heartbeat utc did not advance between intervals: %v", second["utc"])
	}
	if up2, ok := second["uptime_seconds"].(float64); !ok || up2 < 0 {
		t.Errorf("heartbeat uptime_seconds = %v, want >= 0", second["uptime_seconds"])
	}

	fiSecond, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat heartbeat artifact after second interval: %v", err)
	}
	if !fiSecond.ModTime().After(fiFirst.ModTime()) {
		t.Errorf("heartbeat mtime did not advance: %v -> %v", fiFirst.ModTime(), fiSecond.ModTime())
	}

	stopSeq, _ := heartbeatSeq(second)
	w.Stop()
	time.Sleep(7 * time.Second)
	final, _ := heartbeatDoc(t, w.path)
	if seq, _ := heartbeatSeq(final); seq != stopSeq {
		t.Errorf("heartbeat kept writing after Stop: sequence %d -> %d", stopSeq, seq)
	}
}

func TestHeartbeatWriterStartStopIdempotent(t *testing.T) {
	dir := t.TempDir()
	w := NewHeartbeatWriter(&fakeSource{}, filepath.Join(dir, "hb.json"), 5*time.Second)
	if w.Sequence() != 0 {
		t.Errorf("fresh writer sequence = %d, want 0", w.Sequence())
	}
	w.Start(context.Background())
	w.Start(context.Background())
	time.Sleep(120 * time.Millisecond)
	if w.Sequence() != 1 {
		t.Errorf("writer sequence after immediate write = %d, want 1", w.Sequence())
	}
	w.Stop()
	w.Stop()
	seqBefore := w.Sequence()
	time.Sleep(6 * time.Second)
	if seqAfter := w.Sequence(); seqAfter != seqBefore {
		t.Errorf("writer sequence changed after Stop: %d -> %d", seqBefore, seqAfter)
	}
}

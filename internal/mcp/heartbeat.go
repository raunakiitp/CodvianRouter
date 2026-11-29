// Package mcp — heartbeat artifact.
//
// The heartbeat tool (tools_search.go) is a read-only snapshot:
// uptime, announced tool count, protocol version, audit state.
// It is explicitly not a writer, because stdio was request-driven
// and had no serving loop to tick from.
//
// This file adds the sector-typical 5 s background writer the
// docs point at: runtime/mcp-heartbeat.json (or
// <data-dir>/mcp/heartbeat.json when a data dir is configured),
// rewritten atomically every 5 s with a strictly rising sequence
// and a wall-clock stamp, so an external watcher can prove the
// stdio transport is alive without speaking JSON-RPC. Serve starts
// the writer before entering the stdio loop when a heartbeat path
// is configured via WithHeartbeatPath, and stops it when the loop
// returns, so the artifact lives exactly as long as the server.

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// HeartbeatInterval is the sector-typical period: the artifact is
// rewritten every 5 s so a watcher can observe it advancing.
const HeartbeatInterval = 5 * time.Second

// DefaultHeartbeatPath is the artifact path when the server has no
// data dir (the plain stdio case): runtime/mcp-heartbeat.json
// relative to the working directory.
const DefaultHeartbeatPath = "runtime/mcp-heartbeat.json"

// HeartbeatWriter writes a liveness artifact to path every
// interval. Each write is atomic (temp file + rename) and carries
// a strictly rising sequence, so an external watcher can tell the
// writer is alive by seeing sequence and mtime advance across
// reads.
type HeartbeatWriter struct {
	src      Source
	path     string
	interval time.Duration
	started  time.Time

	mu     sync.Mutex
	seq    int
	cancel context.CancelFunc
	done   chan struct{}
}

// NewHeartbeatWriter returns a writer for src that refreshes path
// every interval. The writer writes nothing until Start is called.
func NewHeartbeatWriter(src Source, path string, interval time.Duration) *HeartbeatWriter {
	if interval <= 0 {
		interval = HeartbeatInterval
	}
	return &HeartbeatWriter{
		src:      src,
		path:     path,
		interval: interval,
		started:  time.Now(),
	}
}

// Start launches the write loop and performs one immediate write so
// the artifact exists within milliseconds of Start. It is idempotent:
// calling Start while already running is a no-op. ctx is the parent
// context; cancellation stops the loop (see Stop).
func (w *HeartbeatWriter) Start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		return
	}
	ctx, w.cancel = context.WithCancel(ctx)
	w.done = make(chan struct{})
	go w.run(ctx)
}

// run writes one artifact immediately, then once per tick until ctx
// is cancelled.
func (w *HeartbeatWriter) run(ctx context.Context) {
	defer close(w.done)
	_ = w.writeOnce(ctx)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = w.writeOnce(ctx)
		}
	}
}

// Stop cancels the loop and waits for the in-flight write, if any,
// to finish. It is idempotent and safe to call on a writer that was
// never started.
func (w *HeartbeatWriter) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel == nil {
		return
	}
	w.cancel()
	w.cancel = nil
	<-w.done
	w.done = nil
}

// writeOnce renders one artifact and replaces path atomically.
func (w *HeartbeatWriter) writeOnce(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	w.mu.Lock()
	w.seq++
	beat := artifact{
		Sequence:        w.seq,
		UTC:             time.Now().UTC().Format(time.RFC3339Nano),
		UptimeSeconds:   time.Since(w.started).Seconds(),
		Transport:       "stdio",
		ProtocolVersion: ProtocolVersion,
		Providers:       len(w.src.Providers()),
		Models:          len(w.src.Models()),
		Path:            w.path,
	}
	w.mu.Unlock()

	raw, err := json.MarshalIndent(beat, "", "  ")
	if err != nil {
		return fmt.Errorf("mcp: marshal heartbeat artifact: %w", err)
	}
	raw = append(raw, 0x0a)

	dir := filepath.Dir(w.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mcp: heartbeat dir %q: %w", dir, err)
	}
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return fmt.Errorf("mcp: write heartbeat temp file: %w", err)
	}
	if err := os.Rename(tmp, w.path); err != nil {
		return fmt.Errorf("mcp: rename heartbeat artifact: %w", err)
	}
	return nil
}

// Sequence returns the sequence of the most recent write (0 if none).
func (w *HeartbeatWriter) Sequence() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.seq
}

// artifact is the on-disk heartbeat document. A watcher compares
// sequence and UTC across reads to prove the writer is advancing.
type artifact struct {
	Sequence        int     `json:"sequence"`
	UTC             string  `json:"utc"`
	UptimeSeconds   float64 `json:"uptime_seconds"`
	Transport       string  `json:"transport"`
	ProtocolVersion string  `json:"protocol_version"`
	Providers       int     `json:"providers"`
	Models          int     `json:"models"`
	Path            string  `json:"path"`
}

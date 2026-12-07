package server

import (
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// The access log is written on EVERY request, and a synchronous write
// put a per-line file syscall (plus the log.Logger mutex) in front of
// every response. Measured on this host (2026-12-07, 32-way, the Go
// load generator in the bench harness):
//
//	with the access log:  4,212 req/s, p50 6.243 ms for /healthz
//	without it:          15,276 req/s, p50 1.124 ms for /healthz
//
// A handler that does nothing was slower than the whole mock upstream
// because of that one write. So the access line's FILE write is
// batched by a background goroutine; the API-log ring (the dashboard's
// live view) still receives every line synchronously, and no line is
// ever dropped: a full queue falls back to a synchronous write.
const (
	// accessLogFlushInterval bounds how long a queued access line can
	// wait before it reaches the file.
	accessLogFlushInterval = 20 * time.Millisecond
	// accessLogBatchBytes is the size at which a batch is written out
	// without waiting for the interval.
	accessLogBatchBytes = 64 * 1024
	// accessLogQueueDepth bounds the queue; past it the write goes
	// straight through (no line is dropped).
	accessLogQueueDepth = 4096
)

// asyncLogWriter is an io.Writer that hands writes to a background
// goroutine which batches them into as few destination writes as
// possible. It is safe for concurrent use.
type asyncLogWriter struct {
	dst      io.Writer
	queue    chan []byte
	flushReq chan chan struct{}
	stop     chan struct{}
	wg       sync.WaitGroup
	closed   atomic.Bool
}

// newAsyncLogWriter starts the batching goroutine for dst.
func newAsyncLogWriter(dst io.Writer) *asyncLogWriter {
	w := &asyncLogWriter{
		dst:      dst,
		queue:    make(chan []byte, accessLogQueueDepth),
		flushReq: make(chan chan struct{}),
		stop:     make(chan struct{}),
	}
	w.wg.Add(1)
	go w.run()
	return w
}

// Write queues the bytes for the batching goroutine. It never blocks on
// a full queue: the write goes straight to the destination instead, so
// the log loses no line under load.
func (w *asyncLogWriter) Write(p []byte) (int, error) {
	if w == nil || w.dst == nil {
		return len(p), nil
	}
	if w.closed.Load() {
		return w.dst.Write(p)
	}
	buf := make([]byte, len(p))
	copy(buf, p)
	select {
	case w.queue <- buf:
		return len(p), nil
	default:
		return w.dst.Write(buf)
	}
}

// run drains the queue into batches and writes them out.
func (w *asyncLogWriter) run() {
	defer w.wg.Done()
	ticker := time.NewTicker(accessLogFlushInterval)
	defer ticker.Stop()
	batch := make([]byte, 0, accessLogBatchBytes)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		_, _ = w.dst.Write(batch)
		batch = batch[:0]
	}
	for {
		select {
		case line := <-w.queue:
			batch = append(batch, line...)
			if len(batch) >= accessLogBatchBytes {
				flush()
			}
		case <-ticker.C:
			flush()
		case done := <-w.flushReq:
			// Drain what is queued first, then write it out: the
			// flush must cover every line queued before it.
			for {
				select {
				case line := <-w.queue:
					batch = append(batch, line...)
					if len(batch) >= accessLogBatchBytes {
						flush()
					}
					continue
				default:
				}
				break
			}
			flush()
			close(done)
		case <-w.stop:
			// Drain whatever is still queued, write it, and stop.
			for {
				select {
				case line := <-w.queue:
					batch = append(batch, line...)
					if len(batch) >= accessLogBatchBytes {
						flush()
					}
					continue
				default:
				}
				break
			}
			flush()
			return
		}
	}
}

// Flush writes everything queued to the destination and waits for it.
// A caller that needs the log to be complete at that instant (a test
// reading the log, an administrative caller) uses it; the request path
// never does.
func (w *asyncLogWriter) Flush() error {
	if w == nil || w.dst == nil {
		return nil
	}
	if w.closed.Load() {
		return nil
	}
	done := make(chan struct{})
	w.flushReq <- done
	<-done
	return nil
}

// Close stops the batching goroutine after everything queued has been
// written. Writes after Close go straight to the destination.
func (w *asyncLogWriter) Close() error {
	if w == nil || w.closed.Swap(true) {
		return nil
	}
	close(w.stop)
	w.wg.Wait()
	return nil
}

// lockedWriter serializes every write to the log destination. The
// general server logger writes from request goroutines while the
// batched access and telemetry lines are written by the batching
// goroutine; without one lock they race on the destination (the race
// detector caught exactly that on the access line's batch write).
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

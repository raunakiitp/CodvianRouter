package translate

import (
	"errors"
	"fmt"
)

// Message-thread gate (A6-D6).
//
// A request may carry an explicit conversation thread ID. The hub only
// translates a threaded request into a target wire format that declares
// thread support. No format supports threads at this baseline: thread
// support is a depth feature, and each format opts in later, so any
// presented thread is refused here rather than silently dropped on
// translation. The server maps ErrThreadUnsupported to HTTP 400 with
// error code thread_unsupported_request.

// threadUnsupportedError is the message-thread gate error.
type threadUnsupportedError struct {
	Thread   string
	From, To Format
}

func (e *threadUnsupportedError) Error() string {
	return fmt.Sprintf("translate: thread %q unsupported for %s -> %s", e.Thread, e.From, e.To)
}

// Code is the stable machine-readable error code: thread_unsupported_request.
func (e *threadUnsupportedError) Code() string { return "thread_unsupported_request" }

// ErrThreadUnsupported builds the gate error for a thread ID the target
// format cannot carry.
func ErrThreadUnsupported(threadID string, from, to Format) error {
	return &threadUnsupportedError{Thread: threadID, From: from, To: to}
}

// IsThreadUnsupported reports whether err is (or wraps) a gate error.
func IsThreadUnsupported(err error) bool {
	var t *threadUnsupportedError
	return errors.As(err, &t)
}

// ThreadCode returns the gate error code when err is a gate error.
func ThreadCode(err error) (string, bool) {
	if t, ok := err.(*threadUnsupportedError); ok {
		return t.Code(), true
	}
	var wrapped *threadUnsupportedError
	if errors.As(err, &wrapped) {
		return wrapped.Code(), true
	}
	return "", false
}

// SupportsThread reports whether a format can carry a message thread.
// No format supports threads at this baseline; formats opt in by setting
// SupportsThread in their FormatInfo as thread support lands.
func SupportsThread(to Format) bool {
	info, ok := FormatInfoOf(to)
	return ok && info.SupportsThread
}

// GateThread refuses threadID when the target format cannot carry a
// message thread. An empty threadID (no thread presented) always passes.
// At this baseline every non-empty thread is refused; formats opt in by
// setting SupportsThread in their FormatInfo as thread support lands.
func GateThread(from, to Format, threadID string) error {
	if threadID == "" {
		return nil
	}
	if !SupportsThread(to) {
		return ErrThreadUnsupported(threadID, from, to)
	}
	return nil
}

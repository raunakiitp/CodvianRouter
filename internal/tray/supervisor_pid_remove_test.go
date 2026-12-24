package tray

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakePIDFileFS replays a scripted sequence of remove/stat outcomes
// so the Windows PID-file removal transients can be tested on any
// platform: a scanner holding the file makes remove fail with
// "Access is denied" (fs.ErrPermission), and a delete-pending file
// (deleted, but a handle is still open) makes stat fail the same
// way until the last handle closes and the name disappears.
type fakePIDFileFS struct {
	removeErrs []error // returned in order; nil once exhausted
	statErrs   []error // returned in order; NotExist once exhausted
	statInfo   os.FileInfo

	removeCalls int
	statCalls   int
	sleeps      []time.Duration
}

func (f *fakePIDFileFS) remove(path string) error {
	f.removeCalls++
	if len(f.removeErrs) == 0 {
		return nil
	}
	err := f.removeErrs[0]
	f.removeErrs = f.removeErrs[1:]
	return err
}

func (f *fakePIDFileFS) stat(path string) (os.FileInfo, error) {
	f.statCalls++
	if len(f.statErrs) == 0 {
		return nil, &os.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
	}
	err := f.statErrs[0]
	f.statErrs = f.statErrs[1:]
	if err == nil {
		return f.statInfo, nil
	}
	return nil, err
}

func (f *fakePIDFileFS) sleep(d time.Duration) {
	f.sleeps = append(f.sleeps, d)
}

func accessDenied(op, path string) error {
	return &os.PathError{Op: op, Path: path, Err: fs.ErrPermission}
}

func notExist(op, path string) error {
	return &os.PathError{Op: op, Path: path, Err: fs.ErrNotExist}
}

const (
	fakeDeadline = 100 * time.Millisecond
	fakePoll     = 25 * time.Millisecond
)

// TestRemoveFileUntilGoneRetriesAccessDenied proves removal keeps
// retrying while a scanner holds the file (remove fails with
// "Access is denied") and succeeds once the hold clears. The old
// single-attempt removal ignored that failure and left a stale
// PID file behind.
func TestRemoveFileUntilGoneRetriesAccessDenied(t *testing.T) {
	path := filepath.Join("cfg", "router.pid")
	f := &fakePIDFileFS{removeErrs: []error{
		accessDenied("remove", path),
		accessDenied("remove", path),
	}}
	if err := removeFileUntilGone(path, f.remove, f.stat, f.sleep, fakeDeadline, fakePoll); err != nil {
		t.Fatalf("removeFileUntilGone() error: %v", err)
	}
	if f.removeCalls != 3 {
		t.Fatalf("remove calls = %d, want 3 (2 denied + 1 success)", f.removeCalls)
	}
	if f.statCalls != 1 {
		t.Fatalf("stat calls = %d, want 1 (only after the successful remove)", f.statCalls)
	}
	if len(f.sleeps) != 2 {
		t.Fatalf("sleeps = %v, want 2 pauses between the 3 attempts", f.sleeps)
	}
	for _, d := range f.sleeps {
		if d != fakePoll {
			t.Fatalf("sleep = %v, want the poll interval %v", d, fakePoll)
		}
	}
}

// TestRemoveFileUntilGoneDeletePending replays the exact CI
// failure shape: remove succeeds (the file is marked
// delete-pending) but stat still fails with "Access is denied"
// while a handle remains open. Removal is only complete once
// stat reports the name as not existing; the old code returned
// after the single remove and the caller's Stat saw "Access is
// denied" and reported the PID file as still existing.
func TestRemoveFileUntilGoneDeletePending(t *testing.T) {
	path := filepath.Join("cfg", "router.pid")
	f := &fakePIDFileFS{statErrs: []error{
		accessDenied("stat", path),
		accessDenied("stat", path),
	}}
	if err := removeFileUntilGone(path, f.remove, f.stat, f.sleep, fakeDeadline, fakePoll); err != nil {
		t.Fatalf("removeFileUntilGone() error: %v", err)
	}
	if f.statCalls != 3 {
		t.Fatalf("stat calls = %d, want 3 (2 delete-pending + 1 gone)", f.statCalls)
	}
	if f.removeCalls != 3 {
		t.Fatalf("remove calls = %d, want 3 (one per confirmation attempt)", f.removeCalls)
	}
	if len(f.sleeps) != 2 {
		t.Fatalf("sleeps = %v, want 2 pauses while delete-pending", f.sleeps)
	}
}

// TestRemoveFileUntilGoneStillVisible proves a remove that
// reports success while stat still sees the file is retried, not
// trusted.
func TestRemoveFileUntilGoneStillVisible(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "router.pid")
	if err := os.WriteFile(real, []byte("{}"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	info, err := os.Stat(real)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	f := &fakePIDFileFS{statErrs: []error{nil}, statInfo: info}
	if err := removeFileUntilGone(real, f.remove, f.stat, f.sleep, fakeDeadline, fakePoll); err != nil {
		t.Fatalf("removeFileUntilGone() error: %v", err)
	}
	if f.statCalls != 2 {
		t.Fatalf("stat calls = %d, want 2 (still visible, then gone)", f.statCalls)
	}
	if len(f.sleeps) != 1 {
		t.Fatalf("sleeps = %v, want 1 pause", f.sleeps)
	}
}

// TestRemoveFileUntilGoneAlreadyGone proves the happy path costs
// exactly one remove and one confirming stat, with no sleeping.
func TestRemoveFileUntilGoneAlreadyGone(t *testing.T) {
	path := filepath.Join("cfg", "router.pid")
	f := &fakePIDFileFS{removeErrs: []error{notExist("remove", path)}}
	if err := removeFileUntilGone(path, f.remove, f.stat, f.sleep, fakeDeadline, fakePoll); err != nil {
		t.Fatalf("removeFileUntilGone() error: %v", err)
	}
	if f.removeCalls != 1 || f.statCalls != 1 {
		t.Fatalf("remove/stat calls = %d/%d, want 1/1", f.removeCalls, f.statCalls)
	}
	if len(f.sleeps) != 0 {
		t.Fatalf("sleeps = %v, want none on the happy path", f.sleeps)
	}
}

// TestRemoveFileUntilGoneDeadline proves a file that never
// becomes removable gives up at the deadline and returns the
// last removal error instead of looping forever or silently
// succeeding: with a 100ms deadline and a 25ms poll, exactly 5
// attempts and 4 pauses happen.
func TestRemoveFileUntilGoneDeadline(t *testing.T) {
	path := filepath.Join("cfg", "router.pid")
	denied := accessDenied("remove", path)
	f := &fakePIDFileFS{removeErrs: []error{denied, denied, denied, denied, denied, denied}}
	err := removeFileUntilGone(path, f.remove, f.stat, f.sleep, fakeDeadline, fakePoll)
	if err == nil {
		t.Fatal("removeFileUntilGone() = nil, want the access-denied error at the deadline")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("removeFileUntilGone() error = %v, want it to wrap fs.ErrPermission", err)
	}
	if f.removeCalls != 5 {
		t.Fatalf("remove calls = %d, want 5 (deadline 100ms / poll 25ms + first attempt)", f.removeCalls)
	}
	if len(f.sleeps) != 4 {
		t.Fatalf("sleeps = %v, want 4 pauses (100ms of waiting)", f.sleeps)
	}
	if f.statCalls != 0 {
		t.Fatalf("stat calls = %d, want 0 (removal never succeeded)", f.statCalls)
	}
}

// TestSupervisorRemovePIDFileRealFile proves the production
// wiring on a real filesystem: a written PID file is gone after
// removePIDFile returns, and removing an already-gone file is a
// no-op.
func TestSupervisorRemovePIDFileRealFile(t *testing.T) {
	dir := t.TempDir()
	sup := NewWithConfig(filepath.Join(dir, "config.json"), 0)
	if err := sup.writePIDFile(4242); err != nil {
		t.Fatalf("writePIDFile() error: %v", err)
	}
	pidPath := PIDFilePath(sup.configPath)
	if _, err := os.Stat(pidPath); err != nil {
		t.Fatalf("PID file missing after writePIDFile: %v", err)
	}
	sup.removePIDFile()
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("PID file %s still exists after removePIDFile (err = %v)", pidPath, err)
	}
	sup.removePIDFile()
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("PID file %s reappeared after second removePIDFile (err = %v)", pidPath, err)
	}
}

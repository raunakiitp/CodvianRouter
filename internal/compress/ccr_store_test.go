package compress

import (
	"path/filepath"
	"testing"
)

// TestCCRStoreUsesWALJournalMode is a fail-when-removed test: the CCR
// store must open in WAL journal mode so that per-request wire writes
// (applyCompressionPrePass -> ApplyCCR -> store.Put) do not create +
// delete a rollback-journal temp file on every request. If the
// `PRAGMA journal_mode=WAL` line in OpenCCRStore is removed, the store
// opens in DELETE mode and this test fails.
func TestCCRStoreUsesWALJournalMode(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenCCRStore(filepath.Join(dir, "ccr.db"))
	if err != nil {
		t.Fatalf("OpenCCRStore: %v", err)
	}
	defer store.Close()
	var mode string
	if err := store.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("CCR store journal_mode = %q, want wal (WAL eliminates per-request temp rollback journals)", mode)
	}
}

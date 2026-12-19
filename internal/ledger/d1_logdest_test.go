// Lane D1 log-export-destination ledger tests (CHECKLIST 218): destinations
// are CRUD-only records in the ledger; create returns the raw secret exactly
// once and list/get never return it.

package ledger

import (
	"database/sql"
	"testing"
	"time"
)

func TestD1LogExportDestinationCRUD(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	d := LogExportDestination{
		ID:        "dest-1",
		Name:      "remote-logs",
		URL:       "https://logs.example.com/ingest",
		Secret:    "s3cr3t",
		Scopes:    []string{"audit", "traffic"},
		CreatedAt: time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339),
	}
	if err := l.SetLogExportDestination(ctx, d); err != nil {
		t.Fatalf("SetLogExportDestination: %v", err)
	}

	// Get returns everything including the secret.
	got, err := l.GetLogExportDestination(ctx, "dest-1")
	if err != nil {
		t.Fatalf("GetLogExportDestination: %v", err)
	}
	if got.ID != "dest-1" || got.Name != "remote-logs" || got.URL != "https://logs.example.com/ingest" || got.Secret != "s3cr3t" {
		t.Errorf("get = %+v, want dest-1 remote-logs with secret", got)
	}
	if len(got.Scopes) != 2 || got.Scopes[0] != "audit" || got.Scopes[1] != "traffic" {
		t.Errorf("scopes = %v, want [audit traffic]", got.Scopes)
	}

	// List strips secrets.
	list, err := l.ListLogExportDestinations(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListLogExportDestinations = %d, err %v, want 1", len(list), err)
	}
	if list[0].ID != "dest-1" || list[0].Secret != "" {
		t.Errorf("list = %+v, want secret stripped", list[0])
	}

	// Upsert replaces wholesale.
	d2 := LogExportDestination{ID: "dest-1", Name: "remote-logs-v2", URL: "https://logs.example.com/v2", Secret: "new-secret", Scopes: []string{"audit"}, CreatedAt: d.CreatedAt}
	if err := l.SetLogExportDestination(ctx, d2); err != nil {
		t.Fatalf("SetLogExportDestination replace: %v", err)
	}
	got, err = l.GetLogExportDestination(ctx, "dest-1")
	if err != nil || got.Name != "remote-logs-v2" || got.Secret != "new-secret" {
		t.Errorf("after replace: %+v err %v, want name remote-logs-v2 secret new-secret", got, err)
	}

	// Delete.
	if err := l.DeleteLogExportDestination(ctx, "dest-1"); err != nil {
		t.Fatalf("DeleteLogExportDestination: %v", err)
	}
	if _, err := l.GetLogExportDestination(ctx, "dest-1"); err != sql.ErrNoRows {
		t.Errorf("Get after delete = %v, want sql.ErrNoRows", err)
	}
}

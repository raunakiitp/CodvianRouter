// Lane D1 management-token ledger tests (CHECKLIST 216): tokens are named,
// revocable, SHA-256-hashed credentials that authenticate against the
// management tier; the raw token is returned exactly once at issue time
// and never stored.

package ledger

import (
	"database/sql"
	"testing"
	"time"
)

func d1MTNow() time.Time { return time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC) }

func TestD1ManagementTokenCRUD(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	tok := ManagementToken{
		ID:        "mt-1",
		Name:      "ops-token",
		TokenHash: HashToken("sk-live-abcdef0123456789"),
		Scopes:    []string{"admin", "chat"},
		CreatedAt: d1MTNow(),
		LastUsed:  d1MTNow(),
	}
	if err := l.SetManagementToken(ctx, tok); err != nil {
		t.Fatalf("SetManagementToken: %v", err)
	}

	// Get
	got, err := l.GetManagementToken(ctx, "mt-1")
	if err != nil {
		t.Fatalf("GetManagementToken: %v", err)
	}
	if got.ID != "mt-1" || got.Name != "ops-token" || got.TokenHash != HashToken("sk-live-abcdef0123456789") {
		t.Errorf("get = %+v, want id mt-1 name ops-token hash of raw", got)
	}
	if len(got.Scopes) != 2 || got.Scopes[0] != "admin" || got.Scopes[1] != "chat" {
		t.Errorf("scopes = %v, want [admin chat]", got.Scopes)
	}
	if !got.CreatedAt.Equal(d1MTNow()) || !got.LastUsed.Equal(d1MTNow()) {
		t.Errorf("timestamps = %v %v, want %v", got.CreatedAt, got.LastUsed, d1MTNow())
	}

	// List (token_hash stripped)
	list, err := l.ListManagementTokens(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListManagementTokens = %d, err %v, want 1", len(list), err)
	}
	if list[0].TokenHash != "" {
		t.Errorf("list returns token_hash %q, want empty", list[0].TokenHash)
	}

	// Upsert replaces.
	tok2 := ManagementToken{ID: "mt-1", Name: "ops-token-v2", TokenHash: HashToken("new"), Scopes: []string{"chat"}, CreatedAt: d1MTNow()}
	if err := l.SetManagementToken(ctx, tok2); err != nil {
		t.Fatalf("SetManagementToken replace: %v", err)
	}
	got, err = l.GetManagementToken(ctx, "mt-1")
	if err != nil || got.Name != "ops-token-v2" || got.TokenHash != HashToken("new") {
		t.Errorf("after replace: %+v err %v, want name ops-token-v2 hash new", got, err)
	}

	// Delete.
	if err := l.DeleteManagementToken(ctx, "mt-1"); err != nil {
		t.Fatalf("DeleteManagementToken: %v", err)
	}
	if _, err := l.GetManagementToken(ctx, "mt-1"); err != sql.ErrNoRows {
		t.Errorf("Get after delete = %v, want sql.ErrNoRows", err)
	}
}

func TestD1ManagementTokenVerify(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	tok := ManagementToken{ID: "mt-2", Name: "verify-me", TokenHash: HashToken("raw-secret-1"), Scopes: []string{"admin"}, CreatedAt: d1MTNow()}
	if err := l.SetManagementToken(ctx, tok); err != nil {
		t.Fatal(err)
	}

	// Correct raw → verifies, last_used untouched here (VerifyManagementToken
	// returns the token without stamping; stamping is UpdateManagementTokenLastUsed).
	got, ok := l.VerifyManagementToken(ctx, "raw-secret-1")
	if !ok || got.ID != "mt-2" || got.Name != "verify-me" || got.TokenHash != HashToken("raw-secret-1") {
		t.Errorf("verify ok=%v got=%+v, want true token mt-2 with hash", ok, got)
	}

	// Wrong raw → false.
	if _, ok := l.VerifyManagementToken(ctx, "wrong-secret"); ok {
		t.Error("wrong raw should not verify")
	}
	// Empty raw → false.
	if _, ok := l.VerifyManagementToken(ctx, ""); ok {
		t.Error("empty raw should not verify")
	}

	// Revoked token never verifies.
	if err := l.DeleteManagementToken(ctx, "mt-2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.VerifyManagementToken(ctx, "raw-secret-1"); ok {
		t.Error("deleted token should not verify")
	}
}

func TestD1ManagementTokenLastUsed(t *testing.T) {
	ctx := d1PoolCtx()
	l := openTestLedger(t)

	if err := l.SetManagementToken(ctx, ManagementToken{ID: "mt-3", Name: "last", TokenHash: HashToken("raw-3"), Scopes: []string{"chat"}, CreatedAt: d1MTNow()}); err != nil {
		t.Fatal(err)
	}
	now := d1MTNow().Add(time.Hour)
	if err := l.UpdateManagementTokenLastUsed(ctx, "mt-3", now); err != nil {
		t.Fatalf("UpdateManagementTokenLastUsed: %v", err)
	}
	got, err := l.GetManagementToken(ctx, "mt-3")
	if err != nil || !got.LastUsed.Equal(now) {
		t.Errorf("get = %+v err %v, want last_used %v", got, err, now)
	}

	// Missing token is a no-op (no error).
	if err := l.UpdateManagementTokenLastUsed(ctx, "does-not-exist", now); err != nil {
		t.Errorf("UpdateManagementTokenLastUsed missing = %v, want nil", err)
	}
}

func TestD1HashToken(t *testing.T) {
	if HashToken("same") != HashToken("same") {
		t.Error("HashToken must be deterministic")
	}
	if HashToken("a") == HashToken("b") {
		t.Error("HashToken must differ for different inputs")
	}
	if len(HashToken("x")) != 64 {
		t.Errorf("hash length = %d, want 64 hex chars", len(HashToken("x")))
	}
}

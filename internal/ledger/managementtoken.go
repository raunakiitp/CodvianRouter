// Management tokens (Lane D1): named, revocable tokens for management
// access. Issued tokens carry the admin scope and authenticate against
// the management tier. Stored durably in the ledger; the raw token is
// returned exactly once at issue time.
package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"
)

// ManagementToken is one revocable management token.
type ManagementToken struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenHash string    `json:"-"` // never returned
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used,omitempty"`
}

// SetManagementToken inserts or replaces a management token by id.
func (l *Ledger) SetManagementToken(ctx context.Context, tok ManagementToken) error {
	_, err := l.db.ExecContext(ctx,
		`INSERT INTO management_tokens (id, name, token_hash, scopes, created_at, last_used)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name = excluded.name, token_hash = excluded.token_hash, scopes = excluded.scopes, created_at = excluded.created_at, last_used = excluded.last_used`,
		tok.ID, tok.Name, tok.TokenHash, scopesToJSON(tok.Scopes), tok.CreatedAt.UnixMilli(), tok.LastUsed.UnixMilli())
	if err != nil {
		return fmt.Errorf("ledger: set management token: %w", err)
	}
	return nil
}

// GetManagementToken reads one management token by id.
// sql.ErrNoRows when the token does not exist.
func (l *Ledger) GetManagementToken(ctx context.Context, id string) (ManagementToken, error) {
	var tok ManagementToken
	var scopesJSON string
	var createdAt, lastUsed int64
	err := l.rdb.QueryRowContext(ctx,
		`SELECT id, name, token_hash, scopes, created_at, last_used FROM management_tokens WHERE id = ?`, id).
		Scan(&tok.ID, &tok.Name, &tok.TokenHash, &scopesJSON, &createdAt, &lastUsed)
	if err != nil {
		return ManagementToken{}, err
	}
	tok.Scopes = scopesFromJSON(scopesJSON)
	tok.CreatedAt = time.UnixMilli(createdAt).UTC()
	tok.LastUsed = time.UnixMilli(lastUsed).UTC()
	return tok, nil
}

// ListManagementTokens reads every management token (without token_hash).
func (l *Ledger) ListManagementTokens(ctx context.Context) ([]ManagementToken, error) {
	rows, err := l.rdb.QueryContext(ctx,
		`SELECT id, name, scopes, created_at, last_used FROM management_tokens ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("ledger: list management tokens: %w", err)
	}
	defer rows.Close()
	tokens := []ManagementToken{}
	for rows.Next() {
		var tok ManagementToken
		var scopesJSON string
		var createdAt, lastUsed int64
		if err := rows.Scan(&tok.ID, &tok.Name, &scopesJSON, &createdAt, &lastUsed); err != nil {
			return nil, fmt.Errorf("ledger: list management tokens: %w", err)
		}
		tok.Scopes = scopesFromJSON(scopesJSON)
		tok.CreatedAt = time.UnixMilli(createdAt).UTC()
		tok.LastUsed = time.UnixMilli(lastUsed).UTC()
		tokens = append(tokens, tok)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: list management tokens: %w", err)
	}
	return tokens, nil
}

// DeleteManagementToken removes one management token by id.
func (l *Ledger) DeleteManagementToken(ctx context.Context, id string) error {
	_, err := l.db.ExecContext(ctx, `DELETE FROM management_tokens WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("ledger: delete management token: %w", err)
	}
	return nil
}

// HashToken returns a SHA-256 hex digest of a raw token for storage.
// The raw token is never stored.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// VerifyManagementToken checks raw against the stored management-token
// hashes (Lane D1). A revoked (deleted) token never verifies. The
// returned token carries its id, name and scopes; token_hash is not
// returned.
func (l *Ledger) VerifyManagementToken(ctx context.Context, raw string) (ManagementToken, bool) {
	if raw == "" {
		return ManagementToken{}, false
	}
	var tok ManagementToken
	var scopesJSON string
	var createdAt, lastUsed int64
	err := l.rdb.QueryRowContext(ctx,
		`SELECT id, name, token_hash, scopes, created_at, last_used FROM management_tokens WHERE token_hash = ?`,
		HashToken(raw),
	).Scan(&tok.ID, &tok.Name, &tok.TokenHash, &scopesJSON, &createdAt, &lastUsed)
	if err != nil {
		return ManagementToken{}, false
	}
	tok.Scopes = scopesFromJSON(scopesJSON)
	tok.CreatedAt = time.UnixMilli(createdAt).UTC()
	tok.LastUsed = time.UnixMilli(lastUsed).UTC()
	return tok, true
}

// UpdateManagementTokenLastUsed stamps a management token's last_used
// at now (Lane D1). A missing token is a no-op.
func (l *Ledger) UpdateManagementTokenLastUsed(ctx context.Context, id string, now time.Time) error {
	if _, err := l.db.ExecContext(ctx,
		`UPDATE management_tokens SET last_used = ? WHERE id = ?`,
		now.UnixMilli(), id); err != nil {
		return fmt.Errorf("ledger: update management token last used: %w", err)
	}
	return nil
}

// scopesToJSON serializes a scope slice as a comma-separated string.
func scopesToJSON(scopes []string) string {
	out := ""
	for i, s := range scopes {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}

// scopesFromJSON parses a comma-separated scope string.
func scopesFromJSON(s string) []string {
	if s == "" {
		return nil
	}
	out := []string{}
	for _, part := range splitComma(s) {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func splitComma(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

var _ = sql.ErrNoRows

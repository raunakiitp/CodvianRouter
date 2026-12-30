// Log export destinations (Lane D1, B8-127): durable destination records
// stored in the ledger instead of a process-global map. The raw secret is
// stored so a shipper can use it, but it is never returned in any API list
// or get response — create returns it exactly once. Destinations are CRUD
// only: no shipper exports logs to them yet.
package ledger

import (
	"context"
	"database/sql"
	"fmt"
)

// LogExportDestination is one configured log export destination.
type LogExportDestination struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Secret    string   `json:"-"` // never returned
	Scopes    []string `json:"scopes"`
	CreatedAt string   `json:"created_at"`
}

// SetLogExportDestination upserts one destination.
func (l *Ledger) SetLogExportDestination(ctx context.Context, d LogExportDestination) error {
	_, err := l.db.ExecContext(ctx,
		`INSERT INTO log_export_destinations (id, name, url, secret, scopes, created_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name = excluded.name, url = excluded.url, secret = excluded.secret, scopes = excluded.scopes, created_at = excluded.created_at`,
		d.ID, d.Name, d.URL, d.Secret, scopesToJSON(d.Scopes), d.CreatedAt)
	if err != nil {
		return fmt.Errorf("ledger: set log export destination: %w", err)
	}
	return nil
}

// GetLogExportDestination reads one destination by id, including its secret.
// sql.ErrNoRows when the destination does not exist.
func (l *Ledger) GetLogExportDestination(ctx context.Context, id string) (LogExportDestination, error) {
	var d LogExportDestination
	var scopesJSON string
	err := l.rdb.QueryRowContext(ctx,
		`SELECT id, name, url, secret, scopes, created_at FROM log_export_destinations WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.URL, &d.Secret, &scopesJSON, &d.CreatedAt)
	if err != nil {
		return LogExportDestination{}, err
	}
	d.Scopes = scopesFromJSON(scopesJSON)
	return d, nil
}

// ListLogExportDestinations reads every destination, secrets stripped.
func (l *Ledger) ListLogExportDestinations(ctx context.Context) ([]LogExportDestination, error) {
	rows, err := l.rdb.QueryContext(ctx, `SELECT id, name, url, scopes, created_at FROM log_export_destinations ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("ledger: list log export destinations: %w", err)
	}
	defer rows.Close()
	out := []LogExportDestination{}
	for rows.Next() {
		var d LogExportDestination
		var scopesJSON string
		if err := rows.Scan(&d.ID, &d.Name, &d.URL, &scopesJSON, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("ledger: list log export destinations: %w", err)
		}
		d.Scopes = scopesFromJSON(scopesJSON)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: list log export destinations: %w", err)
	}
	return out, nil
}

// DeleteLogExportDestination removes one destination by id.
// Returns sql.ErrNoRows if the destination does not exist.
func (l *Ledger) DeleteLogExportDestination(ctx context.Context, id string) error {
	res, err := l.db.ExecContext(ctx, `DELETE FROM log_export_destinations WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("ledger: delete log export destination: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("ledger: delete log export destination: %w", err)
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

var _ = sql.ErrNoRows

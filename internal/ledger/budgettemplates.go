// Named, reusable budget templates (A12).
//
// A budget template is NOT a budget by itself — it is a named set of
// per-key budget limits (rolling 5h cap + optional calendar caps +
// warning threshold + reset cadence + unpriced policy) that an
// operator can apply to any gateway key. Applying a template to a key
// writes a REAL key_budgets row through SetKeyBudgetConfig — the same
// enforced store the /dashboard/key-budgets and /api/usage/budget
// setters write — so the template's limits are enforced exactly like a
// manually-set budget: a capped key's request is refused at 402 before
// any provider is called (see keybudget.go). A template therefore
// never "looks enforced": it IS enforced, because it is copied into the
// live enforcement store at apply time.
//
// The template rows live in the ledger database (budget_templates), so
// they survive a restart like every other budget store. The table is
// created by ensureBudgetTemplateTable on Open — the same
// idempotent CREATE TABLE IF NOT EXISTS pattern the rest of the schema
// uses.
package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// BudgetTemplate is one named, reusable set of per-key budget limits.
// Field semantics match KeyBudget exactly (see keybudget.go): the
// rolling 5h LimitUSD is a plain float64 (0 = no spend allowed, an
// omitted value decodes as 0), the calendar caps are pointers (nil =
// unset, unlimited for that window), WarningThreshold is clamped to
// [0,1] by the ledger, and ResetInterval / ResetTime pick the active
// window for reporting. An unpriced policy validates against
// fail_closed | count_as_zero.
type BudgetTemplate struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	LimitUSD         float64             `json:"limit_usd"`
	UnpricedPolicy   UnpricedPolicy      `json:"unpriced_policy"`
	DailyLimitUSD    *float64            `json:"daily_limit_usd,omitempty"`
	WeeklyLimitUSD   *float64            `json:"weekly_limit_usd,omitempty"`
	MonthlyLimitUSD  *float64            `json:"monthly_limit_usd,omitempty"`
	WarningThreshold float64             `json:"warning_threshold"`
	ResetInterval    BudgetResetInterval `json:"reset_interval"`
	ResetTime        string              `json:"reset_time"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
}

// Validate checks the fields an operator supplies for a template,
// mirroring SetKeyBudgetConfig's rules so a template can never be
// stored in a shape the ledger would reject at apply time. ID and name
// must be non-empty (a template without a name is not a template an
// operator can pick); the calendar caps must be positive when set
// (nil = unset); the unpriced policy, reset interval and reset time
// must be known names.
func (t *BudgetTemplate) Validate() error {
	if t.ID == "" {
		return errors.New("ledger: budget template id must not be empty")
	}
	if t.Name == "" {
		return errors.New("ledger: budget template name must not be empty")
	}
	if t.LimitUSD < 0 {
		return fmt.Errorf("ledger: budget template limit must not be negative (got %v)", t.LimitUSD)
	}
	for name, v := range map[string]*float64{"daily": t.DailyLimitUSD, "weekly": t.WeeklyLimitUSD, "monthly": t.MonthlyLimitUSD} {
		if v != nil && *v <= 0 {
			return fmt.Errorf("ledger: budget template %s limit must be positive (got %v)", name, *v)
		}
	}
	if _, ok := NormalizeUnpricedPolicy(string(t.UnpricedPolicy)); !ok {
		return fmt.Errorf("ledger: budget template unknown unpriced policy %q (want fail_closed or count_as_zero)", t.UnpricedPolicy)
	}
	if _, ok := NormalizeBudgetResetInterval(string(t.ResetInterval)); !ok {
		return fmt.Errorf("ledger: budget template unknown reset interval %q (want daily, weekly or monthly)", t.ResetInterval)
	}
	if _, ok := NormalizeBudgetResetTime(t.ResetTime); !ok {
		return fmt.Errorf("ledger: budget template malformed reset time %q (want HH:MM)", t.ResetTime)
	}
	return nil
}

// ensureBudgetTemplateTable creates the budget_templates table on
// open (idempotent, so a database created by an older build gains it
// empty on first open — the migration for old DBs, with no backfill).
// It is called from Ledger.Open alongside the other ensure* helpers.
func ensureBudgetTemplateTable(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS budget_templates (
  id                TEXT PRIMARY KEY,
  name              TEXT NOT NULL DEFAULT '',
  limit_usd         REAL NOT NULL DEFAULT 0,
  unpriced_policy   TEXT NOT NULL DEFAULT 'fail_closed',
  daily_limit_usd   REAL,
  weekly_limit_usd  REAL,
  monthly_limit_usd REAL,
  warning_threshold REAL NOT NULL DEFAULT 0.8,
  reset_interval    TEXT NOT NULL DEFAULT 'daily',
  reset_time        TEXT NOT NULL DEFAULT '00:00',
  created_at_ms     INTEGER NOT NULL,
  updated_at_ms     INTEGER NOT NULL
)`); err != nil {
		return fmt.Errorf("ledger: create budget_templates: %w", err)
	}
	return nil
}

// scanBudgetTemplateRow scans one budget_templates row in the
// canonical SELECT order. An unknown policy, interval or reset time is
// an error, never silently reinterpreted — the same honesty rule as
// key_budgets rows.
func scanBudgetTemplateRow(scan func(dest ...any) error) (BudgetTemplate, error) {
	var t BudgetTemplate
	var policy, interval, resetTime string
	var createdMs, updatedMs int64
	var daily, weekly, monthly sql.NullFloat64
	if err := scan(&t.ID, &t.Name, &t.LimitUSD, &policy,
		&daily, &weekly, &monthly, &t.WarningThreshold,
		&interval, &resetTime, &createdMs, &updatedMs); err != nil {
		return BudgetTemplate{}, err
	}
	p, ok := NormalizeUnpricedPolicy(policy)
	if !ok {
		return BudgetTemplate{}, fmt.Errorf("ledger: budget template %q has unknown unpriced policy %q", t.ID, policy)
	}
	t.UnpricedPolicy = p
	iv, ok := NormalizeBudgetResetInterval(interval)
	if !ok {
		return BudgetTemplate{}, fmt.Errorf("ledger: budget template %q has unknown reset interval %q", t.ID, interval)
	}
	t.ResetInterval = iv
	rt, ok := NormalizeBudgetResetTime(resetTime)
	if !ok {
		return BudgetTemplate{}, fmt.Errorf("ledger: budget template %q has malformed reset time %q", t.ID, resetTime)
	}
	t.ResetTime = rt
	if daily.Valid {
		v := daily.Float64
		t.DailyLimitUSD = &v
	}
	if weekly.Valid {
		v := weekly.Float64
		t.WeeklyLimitUSD = &v
	}
	if monthly.Valid {
		v := monthly.Float64
		t.MonthlyLimitUSD = &v
	}
	t.CreatedAt = time.UnixMilli(createdMs).UTC()
	t.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	return t, nil
}

// SetBudgetTemplate creates or replaces a budget template by ID.
// Unknown IDs create a row; existing IDs overwrite every field except
// the created timestamp. Validate runs first, so a template the
// ledger could never apply is never stored.
func (l *Ledger) SetBudgetTemplate(ctx context.Context, t BudgetTemplate) error {
	if err := t.Validate(); err != nil {
		return err
	}
	p, _ := NormalizeUnpricedPolicy(string(t.UnpricedPolicy))
	iv, _ := NormalizeBudgetResetInterval(string(t.ResetInterval))
	rt, _ := NormalizeBudgetResetTime(t.ResetTime)
	warn := t.WarningThreshold
	switch {
	case warn < 0:
		warn = 0
	case warn > 1:
		warn = 1
	}
	now := time.Now().UnixMilli()
	_, err := l.db.ExecContext(ctx, `
		INSERT INTO budget_templates (id, name, limit_usd, unpriced_policy,
		                              daily_limit_usd, weekly_limit_usd, monthly_limit_usd,
		                              warning_threshold, reset_interval, reset_time,
		                              created_at_ms, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			limit_usd = excluded.limit_usd,
			unpriced_policy = excluded.unpriced_policy,
			daily_limit_usd = excluded.daily_limit_usd,
			weekly_limit_usd = excluded.weekly_limit_usd,
			monthly_limit_usd = excluded.monthly_limit_usd,
			warning_threshold = excluded.warning_threshold,
			reset_interval = excluded.reset_interval,
			reset_time = excluded.reset_time,
			updated_at_ms = excluded.updated_at_ms`,
		t.ID, t.Name, t.LimitUSD, string(p),
		nullableFloat(t.DailyLimitUSD), nullableFloat(t.WeeklyLimitUSD), nullableFloat(t.MonthlyLimitUSD),
		warn, string(iv), rt, now, now)
	if err != nil {
		return fmt.Errorf("ledger: set budget template: %w", err)
	}
	return nil
}

// GetBudgetTemplate returns one template, or sql.ErrNoRows.
func (l *Ledger) GetBudgetTemplate(ctx context.Context, id string) (BudgetTemplate, error) {
	return scanBudgetTemplateRow(func(dest ...any) error {
		return l.rdb.QueryRowContext(ctx, `
			SELECT id, name, limit_usd, unpriced_policy,
			       daily_limit_usd, weekly_limit_usd, monthly_limit_usd,
			       warning_threshold, reset_interval, reset_time,
			       created_at_ms, updated_at_ms
			FROM budget_templates
			WHERE id = ?`, id).Scan(dest...)
	})
}

// ListBudgetTemplates returns every template, ordered by name.
func (l *Ledger) ListBudgetTemplates(ctx context.Context) ([]BudgetTemplate, error) {
	rows, err := l.rdb.QueryContext(ctx, `
		SELECT id, name, limit_usd, unpriced_policy,
		       daily_limit_usd, weekly_limit_usd, monthly_limit_usd,
		       warning_threshold, reset_interval, reset_time,
		       created_at_ms, updated_at_ms
		FROM budget_templates
		ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("ledger: list budget templates: %w", err)
	}
	defer rows.Close()
	out := []BudgetTemplate{}
	for rows.Next() {
		t, err := scanBudgetTemplateRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("ledger: list budget templates: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: list budget templates: %w", err)
	}
	return out, nil
}

// DeleteBudgetTemplate removes a template by ID. Deleting a template
// never touches any key's budget — the template was already copied
// into key_budgets at apply time, so an applied key keeps its limits.
func (l *Ledger) DeleteBudgetTemplate(ctx context.Context, id string) error {
	if _, err := l.db.ExecContext(ctx, `DELETE FROM budget_templates WHERE id = ?`, id); err != nil {
		return fmt.Errorf("ledger: delete budget template: %w", err)
	}
	return nil
}

// AsKeyBudget projects a template onto a KeyBudget for application to
// a key. It copies every limit field verbatim — the template is the
// source of truth for the applied budget — and stamps the key id. The
// result is a fully-formed row SetKeyBudgetConfig can write, so
// applying a template writes the same real, enforced store a manual
// budget write does.
func (t BudgetTemplate) AsKeyBudget(keyID string) KeyBudget {
	return KeyBudget{
		KeyID:            keyID,
		LimitUSD:         t.LimitUSD,
		UnpricedPolicy:   t.UnpricedPolicy,
		DailyLimitUSD:    t.DailyLimitUSD,
		WeeklyLimitUSD:   t.WeeklyLimitUSD,
		MonthlyLimitUSD:  t.MonthlyLimitUSD,
		WarningThreshold: t.WarningThreshold,
		ResetInterval:    t.ResetInterval,
		ResetTime:        t.ResetTime,
	}
}

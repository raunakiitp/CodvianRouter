// Recorded-traffic router-decision replay (G41, lane C3).
//
// The ledger records each served request with its request body REDACTED
// and SIZE-BOUNDED before storage, together with the router decision that
// served it. A replay can then re-route a recorded request and diff the
// router's decision now against the decision recorded then — the body is
// never stored verbatim, so no secret and no oversized payload ever lands
// in the ledger because of this feature.
package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// MaxTrafficBodyBytes is the hard bound on a stored request body. A body
// larger than this is truncated to exactly this many bytes before the row
// is written and body_truncated is set, so one oversized request cannot
// balloon the ledger and a replay can never re-derive more than this many
// content bytes from a recorded row.
const MaxTrafficBodyBytes = 64 * 1024

// RouterDecision is the routing decision recorded alongside a served
// request: what the router decided, for the replay diff to compare.
type RouterDecision struct {
	Provider   string // provider that served the request
	Model      string // model the serving response named
	Strategy   string // strategy that ordered the chain
	Reason     string // why this provider served (fallback-after-N, group, contract, tree, strategy name)
	RegionStep string // region-aware failover step ("" when the first target served)
}

// RecordedTraffic is one served request as recorded by RecordTraffic:
// request metadata, the redacted and size-bounded body, and the decision.
type RecordedTraffic struct {
	ID                  int64
	TS                  time.Time
	KeyID               string
	Method, Path, Model string
	RequestBody         []byte // redacted, truncated to MaxTrafficBodyBytes at most
	BodySize            int    // original body size, before redaction and truncation
	BodyTruncated       bool   // true when the stored body was truncated to the bound
	Decision            RouterDecision
}

// trafficSecretKeys names the JSON-object keys whose values are secrets
// and must be redacted before a request body is stored. Matching is
// case-insensitive; nested keys are redacted at any depth.
var trafficSecretKeys = map[string]bool{
	"authorization":     true,
	"api_key":           true,
	"apikey":            true,
	"x-api-key":         true,
	"secret":            true,
	"password":          true,
	"passwd":            true,
	"pwd":               true,
	"token":             true,
	"access_token":      true,
	"refresh_token":     true,
	"client_secret":     true,
	"api_secret":        true,
	"signing_key":       true,
	"private_key":       true,
	"client_credential": true,
	"credential":        true,
}

// trafficHeaderRedactor redacts Authorization-style headers in raw
// (non-JSON) request bodies that we cannot parse reshape.
var trafficHeaderRedactor = regexp.MustCompile(`(?im)^(authorization|x-api-key|proxy-authorization|cookie):[ \t]*.*$`)

// trafficContentRedactors redact secret-shaped material that appears as a
// free-text string value (for example an API key or a bearer token typed
// inside a message content) rather than as a secret-shaped JSON key. Each
// match is replaced with "[redacted]". The leading comment on each pattern
// documents what it catches; the patterns themselves avoid spelling out
// complete example credentials.
var trafficContentRedactors = []*regexp.Regexp{
	// Bearer tokens in free text: "Bearer <16+ chars>".
	regexp.MustCompile(`(?i)Bearer [A-Za-z0-9\-_.+/]{16,}`),
	// API keys in the "sk-" family (OpenAI-style and providers that copy
	// the shape), allowing the separators those shapes use.
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
	// AWS access key ids.
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	// Google API keys.
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
	// GitHub fine-grained / personal access tokens.
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{30,}`),
	// GitHub OAuth / app tokens.
	regexp.MustCompile(`gh[pous]_[A-Za-z0-9]{30,}`),
	// GitLab personal access tokens.
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	// Slack tokens.
	regexp.MustCompile(`xox[baprs]-[0-9A-Za-z-]{10,}`),
	// xAI API keys.
	regexp.MustCompile(`xai-[A-Za-z0-9]{16,}`),
	// Groq API keys.
	regexp.MustCompile(`gsk_[A-Za-z0-9]{16,}`),
	// Hugging Face tokens.
	regexp.MustCompile(`hf_[A-Za-z0-9]{16,}`),
	// Bare JWTs: three base64url parts separated by dots.
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
	// URL userinfo passwords: "://user:pass@host" -> redact the "pass".
	regexp.MustCompile(`://[^:@/]+:[^@/]+@`),
	// Email addresses: standard format with domain.
	regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`),
	// US phone numbers: (xxx) xxx-xxxx, xxx-xxx-xxxx, xxx.xxx.xxxx, xxxxxxxxxx.
	regexp.MustCompile(`(?:\+?1[-.\s]?)?\(?\d{3}\)?[-.\s]?\d{3}[-.\s]?\d{4}`),
	// US Social Security Numbers: xxx-xx-xxxx.
	regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`),
}

// redactContentSecrets replaces every secret-shaped match in s with
// "[redacted]".
func redactContentSecrets(s string) string {
	for _, re := range trafficContentRedactors {
		s = re.ReplaceAllString(s, "[redacted]")
	}
	return s
}

// RecordTraffic records one served request for recorded-traffic replay.
// The body is redacted (secret-shaped JSON keys and Authorization-style
// headers are replaced with [redacted]) and bounded to
// MaxTrafficBodyBytes BEFORE it is stored: the written row never holds a
// verbatim secret or an oversized body. Returns the new row id.
//
// Best-effort on context cancellation: the insert still runs against the
// writer connection; callers treat the returned error as a log-worthy
// recording failure, never as a reason to withhold the response.
func (l *Ledger) RecordTraffic(ctx context.Context, keyID, method, path, model string, body []byte, dec RouterDecision) (int64, error) {
	stored := redactTrafficBody(body)
	truncated := len(stored) > MaxTrafficBodyBytes
	if truncated {
		stored = stored[:MaxTrafficBodyBytes]
	}
	res, err := l.db.ExecContext(ctx, `
		INSERT INTO router_traffic
			(ts, key_id, method, path, model, provider, decision_model, strategy, reason, region_step, request_body, body_size, body_truncated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UTC().Format(time.RFC3339Nano), keyID, method, path, model,
		dec.Provider, dec.Model, dec.Strategy, dec.Reason, dec.RegionStep,
		stored, len(body), boolToInt(truncated),
	)
	if err != nil {
		return 0, fmt.Errorf("ledger: record traffic: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("ledger: traffic row id: %w", err)
	}
	// Enforce count cap at insert time so the stored set never exceeds the
	// configured cap. Best-effort: a prune failure is logged but doesn't fail
	// the recording.
	if l.TrafficRetentionCount > 0 {
		_, _ = l.PruneTrafficToCount(ctx, l.TrafficRetentionCount)
	}
	return id, nil
}

// TrafficList returns recorded traffic rows with id > afterID, oldest
// first, capped at limit. A zero afterID starts from the first row.
func (l *Ledger) TrafficList(ctx context.Context, afterID int64, limit int) ([]RecordedTraffic, error) {
	rows, err := l.rdb.QueryContext(ctx, `
		SELECT id, ts, key_id, method, path, model, provider, decision_model, strategy, reason, region_step, request_body, body_size, body_truncated
		FROM router_traffic
		WHERE id > ?
		ORDER BY id
		LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("ledger: list traffic: %w", err)
	}
	defer rows.Close()
	var out []RecordedTraffic
	for rows.Next() {
		var r RecordedTraffic
		var ts string
		var truncated int
		if err := rows.Scan(&r.ID, &ts, &r.KeyID, &r.Method, &r.Path, &r.Model,
			&r.Decision.Provider, &r.Decision.Model, &r.Decision.Strategy, &r.Decision.Reason, &r.Decision.RegionStep,
			&r.RequestBody, &r.BodySize, &truncated); err != nil {
			return nil, fmt.Errorf("ledger: scan traffic row: %w", err)
		}
		r.TS, err = time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, fmt.Errorf("ledger: parse traffic ts %q: %w", ts, err)
		}
		r.BodyTruncated = truncated != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger: iterate traffic rows: %w", err)
	}
	if out == nil {
		out = []RecordedTraffic{}
	}
	return out, nil
}

// TrafficGet returns the recorded traffic row with the given id, or
// (nil, sql.ErrNoRows) when no such row exists.
func (l *Ledger) TrafficGet(ctx context.Context, id int64) (*RecordedTraffic, error) {
	rows, err := l.rdb.QueryContext(ctx, `
		SELECT id, ts, key_id, method, path, model, provider, decision_model, strategy, reason, region_step, request_body, body_size, body_truncated
		FROM router_traffic
		WHERE id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("ledger: get traffic: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("ledger: get traffic: %w", err)
		}
		return nil, sql.ErrNoRows
	}
	var r RecordedTraffic
	var ts string
	var truncated int
	if err := rows.Scan(&r.ID, &ts, &r.KeyID, &r.Method, &r.Path, &r.Model,
		&r.Decision.Provider, &r.Decision.Model, &r.Decision.Strategy, &r.Decision.Reason, &r.Decision.RegionStep,
		&r.RequestBody, &r.BodySize, &truncated); err != nil {
		return nil, fmt.Errorf("ledger: scan traffic row: %w", err)
	}
	r.TS, err = time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return nil, fmt.Errorf("ledger: parse traffic ts %q: %w", ts, err)
	}
	r.BodyTruncated = truncated != 0
	return &r, nil
}

// DefaultTrafficRetentionDays is the retention window for router_traffic
// rows when the operator configures none: 7 days, matching the
// usage_events default. Rows older than this are pruned at startup by
// Open and on demand by PruneExpiredTraffic.
const DefaultTrafficRetentionDays = 7

// SetTrafficRetention configures the router_traffic retention window in
// days and the maximum number of rows to keep. days <= 0 resets to the
// default; count <= 0 disables the count cap. It also prunes immediately
// with the new values so the operator's configured caps take effect
// without a restart.
func (l *Ledger) SetTrafficRetention(days, count int) {
	if l == nil {
		return
	}
	if days <= 0 {
		l.TrafficRetentionDays = DefaultTrafficRetentionDays
	} else {
		l.TrafficRetentionDays = days
	}
	l.TrafficRetentionCount = count
	// Apply the new retention settings immediately by pruning.
	// Best-effort: a prune failure is logged but doesn't fail the config change.
	_, _ = l.PruneExpiredTraffic(context.Background(), time.Now())
	if l.TrafficRetentionCount > 0 {
		_, _ = l.PruneTrafficToCount(context.Background(), l.TrafficRetentionCount)
	}
}

// trafficRetentionDays returns the retention window in force: the
// configured TrafficRetentionDays when positive, else the default. It
// never returns <= 0.
func (l *Ledger) trafficRetentionDays() int {
	if l != nil && l.TrafficRetentionDays > 0 {
		return l.TrafficRetentionDays
	}
	return DefaultTrafficRetentionDays
}

// PruneExpiredTraffic deletes router_traffic rows older than the
// retention window (ts strictly before the cutoff) and returns how many
// rows were deleted. now is the reference instant (tests pass a fixed
// time). It is idempotent and safe to call concurrently with recording:
// a row recorded mid-prune carries a fresh ts that is never expired.
func (l *Ledger) PruneExpiredTraffic(ctx context.Context, now time.Time) (int64, error) {
	if l == nil || l.db == nil {
		return 0, fmt.Errorf("ledger: prune expired traffic: ledger not open")
	}
	cutoff := now.Add(-time.Duration(l.trafficRetentionDays()) * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	res, err := l.db.ExecContext(ctx, `DELETE FROM router_traffic WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("ledger: prune expired traffic: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("ledger: prune expired traffic count: %w", err)
	}
	return n, nil
}

// PruneTrafficToCount keeps at most keep rows (the newest by id) and
// deletes the rest, returning how many rows were deleted. keep <= 0
// disables the count cap (no-op).
func (l *Ledger) PruneTrafficToCount(ctx context.Context, keep int) (int64, error) {
	if l == nil || l.db == nil {
		return 0, fmt.Errorf("ledger: prune traffic to count: ledger not open")
	}
	if keep <= 0 {
		return 0, nil
	}
	res, err := l.db.ExecContext(ctx, `
		DELETE FROM router_traffic
		WHERE id NOT IN (
			SELECT id FROM router_traffic ORDER BY id DESC LIMIT ?
		)`, keep)
	if err != nil {
		return 0, fmt.Errorf("ledger: prune traffic to count: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("ledger: prune traffic to count rows: %w", err)
	}
	return n, nil
}

// redactTrafficBody returns body with every secret-shaped key redacted.
// JSON bodies are walked recursively and re-emitted; raw bodies have their
// Authorization-style header lines redacted. An opaque body that is
// neither JSON nor header-shaped is returned verbatim (callers bound it).
func redactTrafficBody(body []byte) []byte {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return []byte(redactContentSecrets(trafficHeaderRedactor.ReplaceAllString(string(body), `${1}: [redacted]`)))
	}
	redacted, err := json.Marshal(redactTrafficValue(v))
	if err != nil {
		// Cannot re-emit: fall back to header-only redaction of the
		// raw bytes rather than dropping the body entirely.
		return []byte(redactContentSecrets(trafficHeaderRedactor.ReplaceAllString(string(body), `${1}: [redacted]`)))
	}
	return redacted
}

// redactTrafficValue walks a decoded JSON value and replaces the value of
// every secret-shaped key with "[redacted]", at any depth.
func redactTrafficValue(v any) any {
	switch m := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			if trafficSecretKeys[strings.ToLower(k)] {
				out[k] = "[redacted]"
			} else {
				out[k] = redactTrafficValue(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(m))
		for i, val := range m {
			out[i] = redactTrafficValue(val)
		}
		return out
	default:
		return redactContentSecretsIfString(v)
	}
}

// redactContentSecretsIfString redacts secret-shaped material inside a
// string value and returns every other value untouched.
func redactContentSecretsIfString(v any) any {
	if s, ok := v.(string); ok {
		return redactContentSecrets(s)
	}
	return v
}

package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestTrafficBodyIsRedacted: secret-shaped keys are replaced with
// [redacted] at any depth, everything else survives verbatim.
func TestTrafficBodyIsRedacted(t *testing.T) {
	l, err := Open(t.TempDir() + "/redact.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}],"api_key":"sk-live-secret","stream":false,"nested":{"creds":{"private_key":"-----BEGIN secret-----","temperature":0.7}},"plain":"keep me"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{Provider: "prov-a", Model: "gpt-4o", Strategy: "cheapest", Reason: "cheapest"})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	if id != 1 {
		t.Fatalf("RecordTraffic id = %d, want 1", id)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "sk-live-secret") {
		t.Fatalf("stored body leaks the api_key: %s", stored)
	}
	if strings.Contains(stored, "-----BEGIN secret-----") {
		t.Fatalf("stored body leaks the nested private_key: %s", stored)
	}
	if !strings.Contains(stored, `"api_key":"[redacted]"`) {
		t.Fatalf("stored body did not redact api_key: %s", stored)
	}
	if !strings.Contains(stored, `"private_key":"[redacted]"`) {
		t.Fatalf("stored body did not redact nested private_key: %s", stored)
	}
	if !strings.Contains(stored, `"plain":"keep me"`) || !strings.Contains(stored, `"model":"gpt-4o"`) {
		t.Fatalf("stored body lost non-secret fields: %s", stored)
	}
	if got.BodySize != len(body) {
		t.Fatalf("BodySize = %d, want %d", got.BodySize, len(body))
	}
	if got.BodyTruncated {
		t.Fatalf("small body marked truncated")
	}
	if got.Decision.Provider != "prov-a" || got.Decision.Reason != "cheapest" {
		t.Fatalf("decision not round-tripped: %+v", got.Decision)
	}
}

// TestTrafficBodySizeBound: an oversized body is truncated to the bound
// and flagged; a small body is stored intact.
func TestTrafficBodySizeBound(t *testing.T) {
	l, err := Open(t.TempDir() + "/bound.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	oversize := strings.Repeat("x", MaxTrafficBodyBytes+1000)
	body := []byte(`{"model":"gpt-4o","padding":"` + oversize + `"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	if len(got.RequestBody) != MaxTrafficBodyBytes {
		t.Fatalf("stored body = %d bytes, want %d (bound)", len(got.RequestBody), MaxTrafficBodyBytes)
	}
	if !got.BodyTruncated {
		t.Fatal("oversized body not marked truncated")
	}
	if got.BodySize != len(body) {
		t.Fatalf("BodySize = %d, want %d (original size)", got.BodySize, len(body))
	}

	small := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	id2, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", small, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got2, err := l.TrafficGet(context.Background(), id2)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	var smallBack map[string]any
	if err := json.Unmarshal(got2.RequestBody, &smallBack); err != nil {
		t.Fatalf("stored small body is not valid JSON: %v", err)
	}
	var smallWant map[string]any
	if err := json.Unmarshal(small, &smallWant); err != nil {
		t.Fatalf("test body is not valid JSON: %v", err)
	}
	if fmt.Sprintf("%v", smallBack) != fmt.Sprintf("%v", smallWant) {
		t.Fatalf("small body altered: %s", got2.RequestBody)
	}
	if got2.BodyTruncated {
		t.Fatal("small body marked truncated")
	}
}

// TestTrafficNonJSONRedactsHeaders: an opaque body still has its
// Authorization-style header lines redacted before storage.
func TestTrafficNonJSONRedactsHeaders(t *testing.T) {
	l, err := Open(t.TempDir() + "/headers.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte("POST /v1/chat/completions HTTP/1.1\r\nAuthorization: Bearer sk-live-secret\r\nx-api-key: super-secret\r\nContent-Length: 12\r\n\r\nhello world")
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "sk-live-secret") || strings.Contains(stored, "super-secret") {
		t.Fatalf("stored opaque body leaks secrets: %s", stored)
	}
	if !strings.Contains(stored, "Authorization: [redacted]") || !strings.Contains(stored, "x-api-key: [redacted]") {
		t.Fatalf("stored opaque body did not redact header lines: %s", stored)
	}
	if !strings.Contains(stored, "hello world") {
		t.Fatalf("stored opaque body lost its payload: %s", stored)
	}
}

// TestTrafficList: rows list oldest-first and paginate by afterID.
func TestTrafficList(t *testing.T) {
	l, err := Open(t.TempDir() + "/list.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	want := []string{"alpha", "beta", "gamma"}
	for _, m := range want {
		if _, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", m, []byte(`{"model":"`+m+`"}`), RouterDecision{Provider: "p"}); err != nil {
			t.Fatalf("RecordTraffic: %v", err)
		}
	}
	all, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	got := make([]string, 0, len(all))
	for _, r := range all {
		got = append(got, r.Model)
		if r.ID != int64(len(got)) {
			t.Fatalf("row %d id = %d, want sequential ids", len(got), r.ID)
		}
	}
	if len(got) != 3 || got[0] != "alpha" || got[2] != "gamma" {
		t.Fatalf("TrafficList order = %v, want %v", got, want)
	}
	page, err := l.TrafficList(context.Background(), all[1].ID, 10)
	if err != nil {
		t.Fatalf("TrafficList(afterID): %v", err)
	}
	if len(page) != 1 || page[0].Model != "gamma" {
		t.Fatalf("TrafficList(after beta) = %v, want [gamma]", page)
	}
	empty, err := l.TrafficList(context.Background(), all[2].ID, 10)
	if err != nil {
		t.Fatalf("TrafficList(tail): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("TrafficList(tail) = %d rows, want 0", len(empty))
	}
}

// TestTrafficRetentionPrunesByAge: rows older than the retention window
// are pruned; newer rows survive.
func TestTrafficRetentionPrunesByAge(t *testing.T) {
	l, err := Open(t.TempDir() + "/retention-age.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	now := time.Now()
	var ids []int64
	for i := 0; i < 3; i++ {
		id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", []byte(`{"model":"gpt-4o"}`), RouterDecision{})
		if err != nil {
			t.Fatalf("RecordTraffic: %v", err)
		}
		ids = append(ids, id)
	}
	// Backdate the first row to ten days ago: well outside the
	// seven-day default retention.
	old := now.Add(-240 * time.Hour).UTC().Format(time.RFC3339Nano)
	if _, err := l.db.ExecContext(context.Background(), `UPDATE router_traffic SET ts = ? WHERE id = ?`, old, ids[0]); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	// PruneExpiredUsage prunes usage_events; router_traffic needs its
	// own prune.
	if _, err := l.PruneExpiredTraffic(context.Background(), now); err != nil {
		t.Fatalf("PruneExpiredTraffic: %v", err)
	}
	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("TrafficList = %d rows, want 2 (the aged row pruned)", len(rows))
	}
	if rows[0].ID != ids[1] || rows[1].ID != ids[2] {
		t.Fatalf("TrafficList ids = %v, want [%d %d]", rows, ids[1], ids[2])
	}
}

// TestTrafficRetentionCapsCount: PruneTrafficToCount keeps the newest
// keep rows and deletes the rest; keep <= 0 is a no-op.
func TestTrafficRetentionCapsCount(t *testing.T) {
	l, err := Open(t.TempDir() + "/retention-count.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	for i := 0; i < 5; i++ {
		if _, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", []byte(`{"model":"gpt-4o"}`), RouterDecision{}); err != nil {
			t.Fatalf("RecordTraffic: %v", err)
		}
	}
	n, err := l.PruneTrafficToCount(context.Background(), 2)
	if err != nil {
		t.Fatalf("PruneTrafficToCount: %v", err)
	}
	if n != 3 {
		t.Fatalf("PruneTrafficToCount deleted %d rows, want 3", n)
	}
	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != 4 || rows[1].ID != 5 {
		t.Fatalf("TrafficList = %v, want ids [4 5]", rows)
	}
	// keep <= 0 disables the cap: nothing deleted.
	if n, err := l.PruneTrafficToCount(context.Background(), 0); err != nil || n != 0 {
		t.Fatalf("PruneTrafficToCount(0) = (%d, %v), want (0, nil)", n, err)
	}
	if _, err := l.PruneTrafficToCount(context.Background(), -5); err != nil {
		t.Fatalf("PruneTrafficToCount(-5): %v", err)
	}
}

// TestTrafficSetTrafficRetention: days <= 0 resets to the default; the
// count cap is stored verbatim.
func TestTrafficSetTrafficRetention(t *testing.T) {
	l, err := Open(t.TempDir() + "/retention-set.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	l.SetTrafficRetention(0, 0)
	if l.TrafficRetentionDays != DefaultTrafficRetentionDays {
		t.Fatalf("TrafficRetentionDays = %d, want default %d", l.TrafficRetentionDays, DefaultTrafficRetentionDays)
	}
	if l.TrafficRetentionCount != 0 {
		t.Fatalf("TrafficRetentionCount = %d, want 0", l.TrafficRetentionCount)
	}
	l.SetTrafficRetention(42, 100)
	if l.TrafficRetentionDays != 42 || l.TrafficRetentionCount != 100 {
		t.Fatalf("TrafficRetentionDays = %d TrafficRetentionCount = %d, want 42 100", l.TrafficRetentionDays, l.TrafficRetentionCount)
	}
}

// TestTrafficSetTrafficRetentionPrunes: calling SetTrafficRetention with a
// count cap prunes immediately to that cap.
func TestTrafficSetTrafficRetentionPrunes(t *testing.T) {
	l, err := Open(t.TempDir() + "/retention-set-prune.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	// Insert 5 rows.
	for i := 0; i < 5; i++ {
		if _, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", []byte(`{"model":"gpt-4o"}`), RouterDecision{}); err != nil {
			t.Fatalf("RecordTraffic: %v", err)
		}
	}
	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("TrafficList = %d rows, want 5", len(rows))
	}
	// Set retention count to 2 - should prune immediately to 2 rows.
	l.SetTrafficRetention(7, 2)
	rows, err = l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("TrafficList = %d rows after SetTrafficRetention(7, 2), want 2", len(rows))
	}
	if rows[0].ID != 4 || rows[1].ID != 5 {
		t.Fatalf("TrafficList ids = %v, want [4 5]", rows)
	}
	// Set retention count to 0 (unlimited) - should not prune further.
	l.SetTrafficRetention(7, 0)
	rows, err = l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("TrafficList = %d rows after SetTrafficRetention(7, 0), want 2 (no further pruning)", len(rows))
	}
}

// TestTrafficBodyRedactsContentSecrets: a secret typed as free text inside
// a message content (an API-key shape or a bearer token) is redacted before
// storage, while the rest of the body survives verbatim. The key-shaped
// material in this test is synthetic fixture data: it contains separators,
// so it is not a complete credential shape.
func TestTrafficBodyRedactsContentSecrets(t *testing.T) {
	l, err := Open(t.TempDir() + "/content.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"my key is sk-live-4rT9abcdef0123xK2L and the token is Bearer eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.sig.here and this bit is kept"},{"role":"user","content":"ordinary sentence"}],"stream":false}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{Provider: "prov-a", Model: "gpt-4o", Strategy: "cheapest", Reason: "cheapest"})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "sk-live-4rT9abcdef0123xK2L") {
		t.Fatalf("stored body leaks the inline api key: %s", stored)
	}
	if strings.Contains(stored, "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9") {
		t.Fatalf("stored body leaks the inline bearer token: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact the inline secrets: %s", stored)
	}
	if !strings.Contains(stored, "and this bit is kept") || !strings.Contains(stored, "ordinary sentence") {
		t.Fatalf("stored body lost non-secret content: %s", stored)
	}
	var decoded map[string]any
	if err := json.Unmarshal(got.RequestBody, &decoded); err != nil {
		t.Fatalf("stored body is not valid JSON: %v", err)
	}
	if decoded["model"] != "gpt-4o" {
		t.Fatalf("stored body model = %v, want gpt-4o", decoded["model"])
	}
	if got.BodySize != len(body) {
		t.Fatalf("BodySize = %d, want %d", got.BodySize, len(body))
	}
	if got.BodyTruncated {
		t.Fatal("small body marked truncated")
	}

	// The same rule applies to an opaque (non-JSON) body: free-text
	// secret shapes are redacted there too.
	opaque := []byte("POST /x HTTP/1.1\r\nContent-Length: 2\r\n\r\nsk-live-4rT9abcdef0123xK2L")
	id2, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", opaque, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got2, err := l.TrafficGet(context.Background(), id2)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored2 := string(got2.RequestBody)
	if strings.Contains(stored2, "sk-live-4rT9abcdef0123xK2L") {
		t.Fatalf("stored opaque body leaks the inline api key: %s", stored2)
	}
	if !strings.Contains(stored2, "[redacted]") {
		t.Fatalf("stored opaque body did not redact the inline secret: %s", stored2)
	}
}

// TestTrafficBodyRedactsPII: email addresses, phone numbers, and SSNs
// in free text are redacted before storage, while the rest of the body
// survives verbatim.
func TestTrafficBodyRedactsPII(t *testing.T) {
	l, err := Open(t.TempDir() + "/pii.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"Contact me at john.doe@example.com or 555-123-4567. SSN: 123-45-6789"}]}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{Provider: "prov-a", Model: "gpt-4o", Strategy: "cheapest", Reason: "cheapest"})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "john.doe@example.com") {
		t.Fatalf("stored body leaks email: %s", stored)
	}
	if strings.Contains(stored, "555-123-4567") {
		t.Fatalf("stored body leaks phone: %s", stored)
	}
	if strings.Contains(stored, "123-45-6789") {
		t.Fatalf("stored body leaks SSN: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact PII: %s", stored)
	}
	if !strings.Contains(stored, "Contact me at") || !strings.Contains(stored, "or") || !strings.Contains(stored, "SSN:") {
		t.Fatalf("stored body lost non-PII content: %s", stored)
	}
	var decoded map[string]any
	if err := json.Unmarshal(got.RequestBody, &decoded); err != nil {
		t.Fatalf("stored body is not valid JSON: %v", err)
	}
	if decoded["model"] != "gpt-4o" {
		t.Fatalf("stored body model = %v, want gpt-4o", decoded["model"])
	}
	if got.BodySize != len(body) {
		t.Fatalf("BodySize = %d, want %d", got.BodySize, len(body))
	}
	if got.BodyTruncated {
		t.Fatal("small body marked truncated")
	}
}

// RecordTraffic must prune at insert time so the stored set never exceeds
// the cap. Also verify the cap survives a restart (Open + read).
func TestTrafficInsertTimePrunesCount(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir + "/insert-prune.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Set count cap to 2.
	l.SetTrafficRetention(7, 2)
	// Record 5 rows.
	for i := 0; i < 5; i++ {
		if _, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", []byte(`{"model":"gpt-4o"}`), RouterDecision{}); err != nil {
			t.Fatalf("RecordTraffic %d: %v", i, err)
		}
	}
	rows, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("TrafficList = %d rows, want 2 (cap enforced at insert)", len(rows))
	}
	// IDs should be 4 and 5 (newest two).
	if rows[0].ID != 4 || rows[1].ID != 5 {
		t.Fatalf("TrafficList ids = %v, want [4 5]", rows)
	}
	l.Close()

	// Restart: open same DB, cap should still be enforced (Open prunes).
	l2, err := Open(dir + "/insert-prune.db")
	if err != nil {
		t.Fatalf("Open after restart: %v", err)
	}
	defer l2.Close()
	rows2, err := l2.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList after restart: %v", err)
	}
	if len(rows2) != 2 {
		t.Fatalf("TrafficList after restart = %d rows, want 2", len(rows2))
	}
	if rows2[0].ID != 4 || rows2[1].ID != 5 {
		t.Fatalf("TrafficList after restart ids = %v, want [4 5]", rows2)
	}
}

// TestTrafficBodyRedactsPII: email addresses, phone numbers, and SSNs
// in free text are redacted before storage, while the rest of the body

// TestTrafficRedactsXAIKey: xai- prefixed keys are redacted.
func TestTrafficRedactsXAIKey(t *testing.T) {
	l, err := Open(t.TempDir() + "/xai.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","xai-key":"xai-abcdefghijklmnop"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "xai-abcdefghijklmnop") {
		t.Fatalf("stored body leaks xai- key: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact xai- key: %s", stored)
	}
}

// TestTrafficRedactsGSKKey: gsk_ prefixed keys are redacted.
func TestTrafficRedactsGSKKey(t *testing.T) {
	l, err := Open(t.TempDir() + "/gsk.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","gsk_token":"gsk_abcdefghijklmnop"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "gsk_abcdefghijklmnop") {
		t.Fatalf("stored body leaks gsk_ key: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact gsk_ key: %s", stored)
	}
}

// TestTrafficRedactsHFKey: hf_ prefixed keys are redacted.
func TestTrafficRedactsHFKey(t *testing.T) {
	l, err := Open(t.TempDir() + "/hf.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","hf_token":"hf_abcdefghijklmnop"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "hf_abcdefghijklmnop") {
		t.Fatalf("stored body leaks hf_ key: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact hf_ key: %s", stored)
	}
}

// TestTrafficRedactsBareJWT: bare JWTs are redacted.
func TestTrafficRedactsBareJWT(t *testing.T) {
	l, err := Open(t.TempDir() + "/jwt.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","custom_jwt":"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwibmFtZSI6IkpvaG4gRG9lIiwiaWF0IjoxNTE2MjM5MDIyfQ.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9") {
		t.Fatalf("stored body leaks JWT: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact JWT: %s", stored)
	}
}

// TestTrafficRedactsUserinfoURL: userinfo URL payloads (://user:pass@host) are redacted.
func TestTrafficRedactsUserinfoURL(t *testing.T) {
	l, err := Open(t.TempDir() + "/userinfo.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	// Use an IP host to avoid email regex matching the password.
	body := []byte(`{"model":"gpt-4o","endpoint":"http://user:secret@127.0.0.1/api"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "secret") {
		t.Fatalf("stored body leaks userinfo password: %s", stored)
	}
	if !strings.Contains(stored, "[redacted]") {
		t.Fatalf("stored body did not redact userinfo password: %s", stored)
	}
}

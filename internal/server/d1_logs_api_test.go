// Lane D1 logs API: e2e through the real Server.
// Proves the simple log feeds return honest data and the destinations
// CRUD works through the live handlers. Includes call-site guard tests.
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

func d1lgCall(t *testing.T, srv *Server, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func d1lgDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v (body: %s)", err, rec.Body.String())
	}
}

func TestD1LogsFeeds(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))

	// Proxy: no proxy log is recorded -> honest 501.
	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/proxy", "", "test-key-123")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("proxy status = %d, want 501: %s", rec.Code, rec.Body.String())
	}

	// Console: no capture ring -> captured:false, 200.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/console", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("console status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var console struct {
		Captured bool `json:"captured"`
	}
	d1lgDecode(t, rec, &console)
	if console.Captured {
		t.Errorf("console captured = %v, want false (no ring attached)", console.Captured)
	}

	// Timeline: timelines are not recorded -> honest 404.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/timeline/req-123", "", "test-key-123")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("timeline status = %d, want 404: %s", rec.Code, rec.Body.String())
	}

	// Activity: no activity feed is recorded -> honest 501.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/activity", "", "test-key-123")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("activity status = %d, want 501: %s", rec.Code, rec.Body.String())
	}

	// Conversations: transcripts live in the Responses API -> honest 501.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/conversations", "", "test-key-123")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("conversations status = %d, want 501: %s", rec.Code, rec.Body.String())
	}

	// Compression: no per-request compression log -> honest 501.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/compression", "", "test-key-123")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("compression status = %d, want 501: %s", rec.Code, rec.Body.String())
	}

	// Audit: this audit feed was never written -> honest 501.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/audit", "", "test-key-123")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("audit status = %d, want 501: %s", rec.Code, rec.Body.String())
	}
}

func TestD1LogsDestinationsCRUD(t *testing.T) {
	led, err := ledger.Open(filepath.Join(t.TempDir(), "dest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithLedger(led))

	// Create a destination (create returns the raw secret exactly once).
	rec := d1lgCall(t, srv, http.MethodPost, "/api/logs/destinations",
		`{"name":"remote-logs","url":"https://logs.example.com/ingest","secret":"s3cr3t","scopes":["audit","traffic"]}`, "test-key-123")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		URL    string `json:"url"`
		Secret string `json:"secret"`
	}
	d1lgDecode(t, rec, &created)
	if created.ID == "" || created.Name != "remote-logs" || created.URL != "https://logs.example.com/ingest" || created.Secret != "s3cr3t" {
		t.Fatalf("created = %+v, want id, name remote-logs, url, secret s3cr3t", created)
	}
	destID := created.ID

	// List destinations: the raw secret must never appear in the list body.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/destinations", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "s3cr3t") {
		t.Fatalf("list body contains the raw secret: %s", rec.Body.String())
	}
	var list struct {
		Destinations []struct {
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			URL    string   `json:"url"`
			Scopes []string `json:"scopes"`
			Secret string   `json:"secret"`
		} `json:"destinations"`
	}
	d1lgDecode(t, rec, &list)
	if len(list.Destinations) != 1 || list.Destinations[0].ID != destID {
		t.Fatalf("list destinations = %+v, want one destination %q", list.Destinations, destID)
	}
	if list.Destinations[0].Secret != "" {
		t.Errorf("list destination returns secret %q, want empty", list.Destinations[0].Secret)
	}

	// Get one destination (no secret).
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/destinations/"+destID, "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		URL    string `json:"url"`
		Secret string `json:"secret"`
	}
	d1lgDecode(t, rec, &got)
	if got.ID != destID || got.Name != "remote-logs" {
		t.Fatalf("got = %+v, want id %q", got, destID)
	}
	if got.Secret != "" {
		t.Errorf("get should not return secret, got %q", got.Secret)
	}

	// Patch the destination.
	rec = d1lgCall(t, srv, http.MethodPatch, "/api/logs/destinations/"+destID,
		`{"name":"remote-logs-v2","url":"https://logs.example.com/v2"}`, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	d1lgDecode(t, rec, &got)
	if got.Name != "remote-logs-v2" || got.URL != "https://logs.example.com/v2" {
		t.Fatalf("patched = %+v, want name remote-logs-v2", got)
	}
	if got.Secret != "" {
		t.Errorf("patch response returns secret %q, want empty", got.Secret)
	}

	// Delete the destination.
	rec = d1lgCall(t, srv, http.MethodDelete, "/api/logs/destinations/"+destID, "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Confirm it's gone.
	rec = d1lgCall(t, srv, http.MethodGet, "/api/logs/destinations/"+destID, "", "test-key-123")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestD1LogsRequiresAuth(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})

	// No key: 401.
	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/proxy", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key on GET /api/logs/proxy: status = %d, want 401", rec.Code)
	}

	rec = d1lgCall(t, srv, http.MethodPost, "/api/logs/destinations", "{}", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key on POST /api/logs/destinations: status = %d, want 401", rec.Code)
	}
}

// TestD1LogsDestinationsBadRequests proves invalid bodies are refused
// before the ledger is touched.
func TestD1LogsDestinationsBadRequests(t *testing.T) {
	led, err := ledger.Open(filepath.Join(t.TempDir(), "dest-bad.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithLedger(led))

	// Invalid JSON → 400.
	rec := d1lgCall(t, srv, http.MethodPost, "/api/logs/destinations", "{not json", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// Missing name → 400.
	rec = d1lgCall(t, srv, http.MethodPost, "/api/logs/destinations", `{"url":"https://x"}`, "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing name: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// Missing url → 400.
	rec = d1lgCall(t, srv, http.MethodPost, "/api/logs/destinations", `{"name":"n"}`, "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing url: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// PUT on the collection → 405.
	rec = d1lgCall(t, srv, http.MethodPut, "/api/logs/destinations", "", "test-key-123")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT collection: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
}

// TestD1LogsDestinationsUnknown proves GET/PATCH/DELETE on an unknown id.
func TestD1LogsDestinationsUnknown(t *testing.T) {
	led, err := ledger.Open(filepath.Join(t.TempDir(), "dest-unk.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithLedger(led))

	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/destinations/no-such-dest-xyz", "", "test-key-123")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get unknown: status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	rec = d1lgCall(t, srv, http.MethodPatch, "/api/logs/destinations/no-such-dest-xyz", `{"name":"n"}`, "test-key-123")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("patch unknown: status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	// DELETE of an unknown id is a no-op 200 (no row existed to remove).
	rec = d1lgCall(t, srv, http.MethodDelete, "/api/logs/destinations/no-such-dest-xyz", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete unknown: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestD1LogsDestinationsNoLedger proves the destinations handlers answer
// 503 with no ledger wired.
func TestD1LogsDestinationsNoLedger(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))
	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/destinations", "", "test-key-123")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger list: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	rec = d1lgCall(t, srv, http.MethodPost, "/api/logs/destinations", `{"name":"n","url":"https://x"}`, "test-key-123")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger create: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	rec = d1lgCall(t, srv, http.MethodDelete, "/api/logs/destinations/x", "", "test-key-123")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger delete: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
}

// TestD1LogsExportJSONBadFormat proves the export endpoint only serves json.
func TestD1LogsExportJSONBadFormat(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))
	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/export?format=xml", "", "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("format=xml: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	rec = d1lgCall(t, srv, http.MethodPost, "/api/logs/export", "", "test-key-123")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST export: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
}

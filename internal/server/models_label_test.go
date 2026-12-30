package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestModelProviderLabelOptIn: the provider label is omitted by default
// and included (equal to each row's provider id) only when the operator
// opts in with WithModelProviderLabel.
func TestModelProviderLabelOptIn(t *testing.T) {
	reg := modelsTestRegistry(t)

	// Default off: no provider field on any row.
	srvOff := newTestServer(t, &fakeEngine{}, WithProviderRegistry(reg))
	gotOff := modelsList(t, srvOff, "/v1/models")
	for _, row := range gotOff {
		if row["provider"] != nil {
			t.Errorf("row %q carries provider label with opt-out: %v", row["id"], row)
		}
	}

	// Opted in: every row carries its provider id.
	srvOn := newTestServer(t, &fakeEngine{}, WithProviderRegistry(reg), WithModelProviderLabel())
	gotOn := modelsList(t, srvOn, "/v1/models")
	want := map[string]string{
		"cheap-model":         "prov-a",
		"pricey-model":        "prov-a",
		"unknown-price-model": "prov-a",
		"no-window-model":     "prov-a",
		"b-model":             "prov-b",
	}
	if len(gotOn) != len(want) {
		t.Fatalf("got %d rows, want %d: %v", len(gotOn), len(want), gotOn)
	}
	for _, row := range gotOn {
		id := row["id"].(string)
		gotProv, _ := row["provider"].(string)
		if gotProv != want[id] {
			t.Errorf("row %q provider = %q, want %q", id, gotProv, want[id])
		}
	}
}

// modelsList GETs one models list endpoint and returns the data rows.
func modelsList(t *testing.T, srv *Server, path string) []map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer test-key-123")
	rec := httptest.NewRecorder()
	srv.handleModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Object string           `json:"object"`
		Data   []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return raw.Data
}

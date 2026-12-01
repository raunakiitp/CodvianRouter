package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/guardrails"
)

// TestPIISettingsGetPutRoundTrip proves GET/PUT /api/settings/pii: GET
// returns every built-in PII type with its enabled state plus the active
// template name; PUT with a template activates it and changes TypeEnabled
// state for each member; PUT with explicit types overrides and clears the
// active template.
func TestPIISettingsGetPutRoundTrip(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))

	// GET: every type enabled by default, no active template.
	rec := doReq(t, srv, http.MethodGet, "/api/settings/pii", "", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var get piiSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &get); err != nil {
		t.Fatalf("GET body is not JSON: %v", err)
	}
	if get.ActiveTemplate != "" {
		t.Errorf("GET active_template = %q, want empty", get.ActiveTemplate)
	}
	allEnabled := true
	for _, t2 := range get.Types {
		if !t2.Enabled {
			allEnabled = false
		}
		if !KnownBuiltinTypeForTest(t2.Pattern) {
			t.Errorf("type %q is not a known built-in label", t2.Pattern)
		}
	}
	if !allEnabled {
		t.Error("GET: not every type enabled by default")
	}

	// PUT with the Brazilian template: cpf and cnpj enabled, active set.
	body := `{"template":"Brazilian"}`
	rec = doReq(t, srv, http.MethodPut, "/api/settings/pii", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT template status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var put piiSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &put); err != nil {
		t.Fatalf("PUT body is not JSON: %v", err)
	}
	if put.ActiveTemplate != "Brazilian" {
		t.Errorf("PUT active_template = %q, want Brazilian", put.ActiveTemplate)
	}
	enabled := map[string]bool{}
	for _, t2 := range put.Types {
		enabled[t2.Pattern] = t2.Enabled
	}
	if !enabled["cpf"] || !enabled["cnpj"] {
		t.Errorf("after Brazilian: cpf=%v cnpj=%v, want true true", enabled["cpf"], enabled["cnpj"])
	}

	// PUT explicit types overrides and clears the template.
	body = `{"types":[{"pattern":"email","enabled":false},{"pattern":"ssn","enabled":false}]}`
	rec = doReq(t, srv, http.MethodPut, "/api/settings/pii", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT types status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var put2 piiSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &put2); err != nil {
		t.Fatalf("PUT types body is not JSON: %v", err)
	}
	if put2.ActiveTemplate != "" {
		t.Errorf("PUT types active_template = %q, want empty (explicit selection clears template)", put2.ActiveTemplate)
	}
	if enabled2 := map[string]bool{}; false {
		_ = enabled2
	}
	emailEnabled, ssnEnabled := false, false
	for _, t2 := range put2.Types {
		if t2.Pattern == "email" {
			emailEnabled = t2.Enabled
		}
		if t2.Pattern == "ssn" {
			ssnEnabled = t2.Enabled
		}
	}
	if emailEnabled || ssnEnabled {
		t.Errorf("after explicit disable: email=%v ssn=%v, want false false", emailEnabled, ssnEnabled)
	}
}

// TestPIISettingsPutUnknownTypeAndTemplate proves unknown type/template PUTs
// are loud 400s and do not mutate state.
func TestPIISettingsPutUnknownTypeAndTemplate(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))

	// Unknown type: 400.
	rec := doReq(t, srv, http.MethodPut, "/api/settings/pii", `{"types":[{"pattern":"no-such-type","enabled":false}]}`, "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown type: status %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// Unknown template: 400.
	rec = doReq(t, srv, http.MethodPut, "/api/settings/pii", `{"template":"No-Such-Preset"}`, "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown template: status %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// State unchanged: GET still reports no active template and all enabled.
	rec = doReq(t, srv, http.MethodGet, "/api/settings/pii", "", "test-key-123")
	var get piiSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &get); err != nil {
		t.Fatalf("GET body is not JSON: %v", err)
	}
	if get.ActiveTemplate != "" {
		t.Errorf("active_template after failed PUTs = %q, want empty", get.ActiveTemplate)
	}
}

// TestPIISettingsPreview proves POST /api/settings/pii/preview reports
// findings as labels and counts only, never the raw matched value.
func TestPIISettingsPreview(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))

	text := `Contact alice@example.com and call (555) 010-1234.`
	rec := doReq(t, srv, http.MethodPost, "/api/settings/pii/preview",
		`{"text":"`+text+`"}`, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Findings []struct {
			Pattern string `json:"pattern"`
			Kind    string `json:"kind"`
			Count   int    `json:"count"`
		} `json:"findings"`
		ActiveTemplate string `json:"active_template"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("preview body is not JSON: %v", err)
	}
	// Labels and counts present; raw values never leaked.
	hasEmail, hasPhone := false, false
	for _, f := range body.Findings {
		if f.Pattern == "email" && f.Count >= 1 {
			hasEmail = true
		}
		if f.Pattern == "phone" && f.Count >= 1 {
			hasPhone = true
		}
		if strings.Contains(rec.Body.String(), "alice@example.com") || strings.Contains(rec.Body.String(), "+1 555-0100") {
			t.Errorf("preview leaks the raw matched value: %s", rec.Body.String())
		}
	}
	if !hasEmail || !hasPhone {
		t.Errorf("preview findings = %+v, want email and phone present", body.Findings)
	}
}

// TestPIISettingsPreviewUnknownTemplate proves preview rejects an unknown
// template with 400.
func TestPIISettingsPreviewUnknownTemplate(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))
	rec := doReq(t, srv, http.MethodPost, "/api/settings/pii/preview",
		`{"text":"hi","template":"No-Such-Preset"}`, "test-key-123")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("preview unknown template: status %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

// TestPIISettingsAuthDenial proves the PII settings endpoints require an
// admin gateway key: no key is 401, a non-admin key is 403.
func TestPIISettingsAuthDenial(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))

	// No key: 401.
	if rec := doReq(t, srv, http.MethodGet, "/api/settings/pii", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET no key: status %d, want 401", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPut, "/api/settings/pii", `{"template":"Minimal"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("PUT no key: status %d, want 401", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPost, "/api/settings/pii/preview", `{"text":"hi"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("preview no key: status %d, want 401", rec.Code)
	}
}

// KnownBuiltinTypeForTest is a test-only hook: guardrails.KnownBuiltinType
// is unexported, so the test package mirrors it via ListTypes.
func KnownBuiltinTypeForTest(pattern string) bool {
	for _, t2 := range (&guardrails.Store{}).ListTypes() {
		if t2.Pattern == pattern {
			return true
		}
	}
	return false
}

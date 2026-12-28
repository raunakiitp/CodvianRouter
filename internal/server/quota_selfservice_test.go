package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// staticQuotaFetcher is a scripted live fetcher for the self-service
// surface test.
type staticQuotaFetcher struct {
	provider string
	reading  quota.Reading
	err      error
}

func (f staticQuotaFetcher) Provider() string { return f.provider }

func (f staticQuotaFetcher) Fetch(ctx context.Context) (quota.Reading, error) {
	if f.err != nil {
		return quota.Reading{}, f.err
	}
	r := f.reading
	r.Provider = f.provider
	if r.Source == "" {
		r.Source = "static://" + f.provider
	}
	if r.FetchedAt.IsZero() {
		r.FetchedAt = time.Now()
	}
	return r, nil
}

// TestSelfServiceQuotaSurface proves the G6 surface reads LIVE values
// from the quota service — never a static table — and that consent is
// explicit (off by default, recorded only by the admin PATCH).
func TestSelfServiceQuotaSurface(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	_, raw := issueScopedKey(t, cfg, "quota-operator", []string{"admin"})

	svc := quota.NewService(nil, map[string]quota.Fetcher{
		"moonshot": staticQuotaFetcher{provider: "moonshot", reading: quota.Reading{Unit: quota.UnitUSD, Remaining: 42.5}},
		"zai":      staticQuotaFetcher{provider: "zai", reading: quota.Reading{Unit: quota.UnitNone, Remaining: 70, Limit: 100}},
	}, quota.NewCache(time.Minute, 5*time.Minute), nil)

	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithQuotaService(svc))

	// 1. One provider's live reading.
	rec := doReq(t, srv, http.MethodGet, "/v1/me/quota/moonshot", "", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/me/quota/moonshot: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var one meQuotaResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatalf("decode quota response: %v: %s", err, rec.Body.String())
	}
	if one.Provider != "moonshot" || one.Reading.Remaining != 42.5 || one.Reading.Unit != "usd" {
		t.Fatalf("reading = %+v, want the live moonshot reading (USD 42.5)", one.Reading)
	}
	if one.Consent.Lend {
		t.Fatal("lending consent defaults to on; it must default OFF")
	}

	// 2. A provider with no live endpoint is 404, never a fabricated 0.
	rec = doReq(t, srv, http.MethodGet, "/v1/me/quota/not-a-provider", "", raw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider: status = %d, want 404: %s", rec.Code, rec.Body.String())
	}

	// 3. The usage rollup lists the live set.
	rec = doReq(t, srv, http.MethodGet, "/v1/me/usage", "", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/me/usage: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var usage meUsageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
		t.Fatalf("decode usage: %v: %s", err, rec.Body.String())
	}
	if usage.Summary.Providers != 2 || usage.Summary.Live != 2 {
		t.Fatalf("usage summary = %+v, want 2 providers / 2 live", usage.Summary)
	}
	found := false
	for _, row := range usage.Providers {
		if row.Provider == "zai" {
			found = true
			if row.Status != "live" || row.Reading == nil || row.Reading.Remaining != 70 || row.Reading.Limit != 100 {
				t.Fatalf("zai row = %+v, want live 70/100", row)
			}
		}
	}
	if !found {
		t.Fatal("usage rollup does not list zai")
	}

	// 4. PATCH records consented lending and echoes the live reading.
	rec = doReq(t, srv, http.MethodPatch, "/api/v1/me/quota/moonshot", `{"lend":true,"reserve":5}`, raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH consent: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var consented meQuotaResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &consented); err != nil {
		t.Fatalf("decode consent response: %v: %s", err, rec.Body.String())
	}
	if !consented.Consent.Lend || consented.Consent.Reserve != 5 {
		t.Fatalf("consent = %+v, want lend=true reserve=5", consented.Consent)
	}
	if consented.Consent.UpdatedBy == "" || consented.Consent.UpdatedAt.IsZero() {
		t.Fatalf("consent = %+v, want the caller and timestamp recorded", consented.Consent)
	}
	if consented.Reading.Remaining != 42.5 {
		t.Fatalf("consent response reading = %+v, want the live value", consented.Reading)
	}

	// 5. The consent is readable back on the GET.
	rec = doReq(t, srv, http.MethodGet, "/v1/me/quota/moonshot", "", raw)
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if !one.Consent.Lend || one.Consent.Reserve != 5 {
		t.Fatalf("consent did not persist: %+v", one.Consent)
	}

	// 6. Invalid input fails closed.
	rec = doReq(t, srv, http.MethodPatch, "/api/v1/me/quota/moonshot", `{"reserve":-1}`, raw)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("negative reserve: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodPatch, "/api/v1/me/quota/not-a-provider", `{"lend":true}`, raw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("consent for unknown provider: status = %d, want 404", rec.Code)
	}

	// 7. The dashboard page renders the live value.
	rec = doReq(t, srv, http.MethodGet, "/dashboard/quota/moonshot", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/quota/moonshot: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "42.5") || !strings.Contains(body, "Codvian") {
		t.Fatalf("dashboard page does not render the live value: %s", body)
	}
}

// TestSelfServiceQuotaSurfaceUnavailable proves a failed live fetch is
// reported as an error, never as a zero balance.
func TestSelfServiceQuotaSurfaceUnavailable(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	_, raw := issueScopedKey(t, cfg, "quota-operator", []string{"admin"})
	svc := quota.NewService(nil, map[string]quota.Fetcher{
		"broken": staticQuotaFetcher{provider: "broken", err: context.DeadlineExceeded},
	}, quota.NewCache(time.Minute, 0), nil)
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithQuotaService(svc))

	rec := doReq(t, srv, http.MethodGet, "/v1/me/quota/broken", "", raw)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failed fetch: status = %d, want 502: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodGet, "/v1/me/usage", "", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage with a failed provider: status = %d, want 200", rec.Code)
	}
	var usage meUsageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	if usage.Summary.Unavailable != 1 || usage.Summary.Live != 0 {
		t.Fatalf("summary = %+v, want 1 unavailable / 0 live", usage.Summary)
	}
}

// TestQuotaSelfServiceMethodNotAllowed proves that unsupported methods
// on the quota self-service routes answer 405 (Method Not Allowed),
// not 404/500. This exercises the method guard on the production routes.
func TestQuotaSelfServiceMethodNotAllowed(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	_, raw := issueScopedKey(t, cfg, "quota-operator", []string{"admin"})
	svc := quota.NewService(nil, map[string]quota.Fetcher{
		"moonshot": staticQuotaFetcher{provider: "moonshot", reading: quota.Reading{Unit: quota.UnitUSD, Remaining: 42.5}},
	}, quota.NewCache(time.Minute, 5*time.Minute), nil)
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithQuotaService(svc))

	// POST to GET-only /v1/me/quota/{provider}
	rec := doReq(t, srv, http.MethodPost, "/v1/me/quota/moonshot", "{}", raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /v1/me/quota/moonshot = %d, want 405", rec.Code)
	}
	// DELETE to GET-only /v1/me/quota/{provider}
	rec = doReq(t, srv, http.MethodDelete, "/v1/me/quota/moonshot", "", raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE /v1/me/quota/moonshot = %d, want 405", rec.Code)
	}
	// GET to PATCH-only /api/v1/me/quota/{provider}
	rec = doReq(t, srv, http.MethodGet, "/api/v1/me/quota/moonshot", "", raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/v1/me/quota/moonshot = %d, want 405", rec.Code)
	}
	// POST to PATCH-only /api/v1/me/quota/{provider}
	rec = doReq(t, srv, http.MethodPost, "/api/v1/me/quota/moonshot", "{}", raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/v1/me/quota/moonshot = %d, want 405", rec.Code)
	}
	// PUT to both routes
	rec = doReq(t, srv, http.MethodPut, "/v1/me/quota/moonshot", "{}", raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT /v1/me/quota/moonshot = %d, want 405", rec.Code)
	}
	rec = doReq(t, srv, http.MethodPut, "/api/v1/me/quota/moonshot", "{}", raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT /api/v1/me/quota/moonshot = %d, want 405", rec.Code)
	}
}

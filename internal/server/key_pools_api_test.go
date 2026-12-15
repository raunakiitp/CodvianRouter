// Lane D1 key-pools: e2e through the real Server + real ledger.
// Proves CRUD through the live handlers and the guard (auth + scope).
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// keyPoolSetup builds a real Server with a real ledger, a config,
// and an admin-scoped gateway key.
type keyPoolSetup struct {
	cfg *config.Config
	led *ledger.Ledger
	raw string
	id  string
}

func newKeyPoolSetup(t *testing.T) *keyPoolSetup {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatal(err)
	}
	led, err := ledger.Open(filepath.Join(t.TempDir(), "keypool.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	return &keyPoolSetup{cfg: cfg, led: led, raw: raw, id: key.ID}
}

func (s *keyPoolSetup) server(t *testing.T) *Server {
	t.Helper()
	srv := newTestServer(t, &fakeEngine{}, WithConfig(s.cfg), WithLedger(s.led))
	return srv
}

func kpCall(t *testing.T, srv *Server, method, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func kpDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v (body: %s)", err, rec.Body.String())
	}
}

func TestD1KeyPoolCRUD(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)

	// Create a pool.
	rec := kpCall(t, srv, http.MethodPost, "/admin/key-pools",
		`{"id":"pool-alpha","name":"Alpha pool","saturation_threshold":0.7,"account_count":2,"dimensions":[{"unit":"requests","window":"5h","limit":1000}],"allocations":[{"key_id":"key-1","weight":50,"cap_value":500,"policy":"hard"}]}`, s.raw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	kpDecode(t, rec, &created)
	if created.ID != "pool-alpha" {
		t.Fatalf("created id = %q, want pool-alpha", created.ID)
	}

	// List pools.
	rec = kpCall(t, srv, http.MethodGet, "/admin/key-pools", "", s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Pools []struct {
			ID string `json:"id"`
		} `json:"pools"`
	}
	kpDecode(t, rec, &list)
	if len(list.Pools) != 1 || list.Pools[0].ID != "pool-alpha" {
		t.Fatalf("list pools = %+v, want one pool named pool-alpha", list.Pools)
	}

	// Get one pool.
	rec = kpCall(t, srv, http.MethodGet, "/admin/key-pools/pool-alpha", "", s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		ID                  string  `json:"id"`
		Name                string  `json:"name"`
		SaturationThreshold float64 `json:"saturation_threshold"`
		Allocations         []struct {
			KeyID  string  `json:"key_id"`
			Weight float64 `json:"weight"`
		} `json:"allocations"`
	}
	kpDecode(t, rec, &got)
	if got.ID != "pool-alpha" || got.Name != "Alpha pool" {
		t.Fatalf("got = %+v, want pool-alpha / Alpha pool", got)
	}
	if len(got.Allocations) != 1 || got.Allocations[0].KeyID != "key-1" {
		t.Fatalf("allocations = %+v, want one allocation for key-1", got.Allocations)
	}

	// Patch the pool.
	rec = kpCall(t, srv, http.MethodPatch, "/admin/key-pools/pool-alpha",
		`{"name":"Alpha pool v2","saturation_threshold":0.8}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	kpDecode(t, rec, &got)
	if got.Name != "Alpha pool v2" || got.SaturationThreshold != 0.8 {
		t.Fatalf("patched = %+v, want name Alpha pool v2, threshold 0.8", got)
	}

	// Delete the pool.
	rec = kpCall(t, srv, http.MethodDelete, "/admin/key-pools/pool-alpha", "", s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Confirm it's gone.
	rec = kpCall(t, srv, http.MethodGet, "/admin/key-pools/pool-alpha", "", s.raw)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestD1KeyPoolRequiresAdminScope(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)

	// A chat-only key (no admin scope) must be refused 403.
	chatKey, chatRaw, err := config.IssueKey("chat-user", []string{"chat"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cfg.AddGatewayKey(chatKey); err != nil {
		t.Fatal(err)
	}

	rec := kpCall(t, srv, http.MethodGet, "/admin/key-pools", "", chatRaw)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("chat key on GET /admin/key-pools: status = %d, want 403", rec.Code)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "scope") {
		t.Errorf("403 body %q must name the missing scope", rec.Body.String())
	}

	// No key: 401.
	rec = kpCall(t, srv, http.MethodGet, "/admin/key-pools", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key on GET /admin/key-pools: status = %d, want 401", rec.Code)
	}
}

// TestD1KeyPoolGateBlocksChat proves a D1 key pool is ENFORCED pre-call:
// a pool at fair share refuses chat with 429 key_pool_limit before any
// provider is called (a D1 pool at fair share used to answer 200 because
// the gate only ever read quota_pools).
func TestD1KeyPoolGateBlocksChat(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)
	// Pool: 2 requests/day, s.id weight 50 → fair share 1, hard.
	// One prior request today puts total at 1/2 = 50% (strict) with
	// s.id at its fair share → the next chat is refused.
	if err := s.led.SetKeyPool(context.Background(), ledger.KeyPool{
		ID: "pool1", Name: "team",
		Dimensions:  []ledger.KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 2}},
		Allocations: []ledger.KeyPoolAllocation{{KeyID: s.id, Weight: 50, Policy: "hard"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: s.id, Provider: "p", Model: "unpriced-model",
		PromptTokens: 1, CompletionTokens: 1, OK: true,
	}, ledger.Prices{}); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
	body := `{"model":"unpriced-model","messages":[{"role":"user","content":"hello"}]}`
	rec := kpCall(t, srv, http.MethodPost, "/v1/chat/completions", body, s.raw)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("chat status = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "key_pool_limit") {
		t.Errorf("429 body = %s, want error type key_pool_limit", rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 must carry a Retry-After header")
	}
}

// TestD1KeyPoolStatusReportsConsumption proves KeyPoolDimensionStatus
// computes real usage from usage_events instead of returning a constant 0.
func TestD1KeyPoolStatusReportsConsumption(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)
	if err := s.led.SetKeyPool(context.Background(), ledger.KeyPool{
		ID: "pool1", Name: "team",
		Dimensions:  []ledger.KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations: []ledger.KeyPoolAllocation{{KeyID: s.id, Weight: 50, Policy: "hard"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.led.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID: s.id, Provider: "p", Model: "unpriced-model",
		PromptTokens: 1, CompletionTokens: 1, OK: true,
	}, ledger.Prices{}); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
	rec := kpCall(t, srv, http.MethodGet, "/admin/key-pools", "", s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Pools []struct {
			ID         string `json:"id"`
			Dimensions []struct {
				Unit     string  `json:"unit"`
				Consumed float64 `json:"consumed"`
			} `json:"dimensions"`
		} `json:"pools"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v (body: %s)", err, rec.Body.String())
	}
	if len(list.Pools) != 1 || list.Pools[0].ID != "pool1" {
		t.Fatalf("pools = %+v, want one pool pool1", list.Pools)
	}
	if len(list.Pools[0].Dimensions) != 1 || list.Pools[0].Dimensions[0].Unit != "requests" {
		t.Fatalf("dimensions = %+v, want requests", list.Pools[0].Dimensions)
	}
	if got := list.Pools[0].Dimensions[0].Consumed; got != 1 {
		t.Errorf("consumed = %v, want 1 (seeded usage is real, not a constant 0)", got)
	}
}

// TestD1KeyPoolLeaseExclusivity proves the lease flag is a real admission
// consumer (config/gatewaykey.go:106): a leased key's pool is exclusive to
// its lessee — every other member key is refused while the lease is held.
func TestD1KeyPoolLeaseExclusivity(t *testing.T) {
	s := newKeyPoolSetup(t) // s.id/s.raw: admin key, the lessee
	otherKey, otherRaw, err := config.IssueKey("other", []string{"chat"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cfg.AddGatewayKey(otherKey); err != nil {
		t.Fatal(err)
	}
	srv := s.server(t)
	if err := s.led.SetKeyPool(context.Background(), ledger.KeyPool{
		ID: "pool1", Name: "team",
		Dimensions: []ledger.KeyPoolDimension{{Unit: "requests", Window: "daily", Limit: 100}},
		Allocations: []ledger.KeyPoolAllocation{
			{KeyID: s.id, Weight: 50, Policy: "hard"},
			{KeyID: otherKey.ID, Weight: 50, Policy: "hard"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Lease s.id.
	rec := kpCall(t, srv, http.MethodPost, "/admin/keys/"+s.id+"/lease",
		`{"lease":true}`, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("lease status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := `{"model":"unpriced-model","messages":[{"role":"user","content":"hello"}]}`
	// The lessee is still served.
	rec = kpCall(t, srv, http.MethodPost, "/v1/chat/completions", body, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("lessee chat status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Every other member key is refused while the lease is held.
	rec = kpCall(t, srv, http.MethodPost, "/v1/chat/completions", body, otherRaw)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("non-lessee chat status = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "key_pool_limit") {
		t.Errorf("429 body = %s, want error type key_pool_limit", rec.Body.String())
	}
}

// TestD1KeyPoolValidateRejects malformed pools before they reach the ledger.
func TestD1KeyPoolValidateRejects(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)
	bad := []struct {
		name string
		body string
		want string
	}{
		{"invalid json", `{oops`, "invalid key pool"},
		{"empty name", `{"name":"","dimensions":[{"unit":"requests","window":"daily","limit":10}]}`, "name must not be empty"},
		{"threshold above 1", `{"name":"n","saturation_threshold":1.5,"dimensions":[{"unit":"requests","window":"daily","limit":10}]}`, "saturation_threshold must be between 0 and 1"},
		{"negative account count", `{"name":"n","account_count":-1,"dimensions":[{"unit":"requests","window":"daily","limit":10}]}`, "account_count must not be negative"},
		{"no dimensions", `{"name":"n","dimensions":[]}`, "must have at least one dimension"},
		{"duplicate dimension", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10},{"unit":"requests","window":"daily","limit":10}]}`, "duplicate dimension"},
		{"unknown unit", `{"name":"n","dimensions":[{"unit":"ops","window":"daily","limit":10}]}`, "unknown dimension unit"},
		{"unknown window", `{"name":"n","dimensions":[{"unit":"requests","window":"yearly","limit":10}]}`, "unknown dimension window"},
		{"non-positive limit", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":0}]}`, "limit must be positive"},
		{"empty key_id", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}],"allocations":[{"key_id":"","weight":50}]}`, "allocation must name a key_id"},
		{"weight above 100", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}],"allocations":[{"key_id":"k","weight":101}]}`, "must be 0-100"},
		{"unknown policy", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}],"allocations":[{"key_id":"k","weight":50,"policy":"rogue"}]}`, "unknown policy"},
		{"non-positive cap", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}],"allocations":[{"key_id":"k","weight":50,"cap_value":0,"cap_unit":"requests"}]}`, "must be positive"},
		{"weights sum to zero", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}],"allocations":[{"key_id":"k","weight":0}]}`, "all shares are zero"},
		{"weights sum above 100", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}],"allocations":[{"key_id":"a","weight":60},{"key_id":"b","weight":60}]}`, "weights sum to"},
	}
	for _, tc := range bad {
		rec := kpCall(t, srv, http.MethodPost, "/admin/key-pools", tc.body, s.raw)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400: %s", tc.name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: body %q does not contain %q", tc.name, rec.Body.String(), tc.want)
		}
	}
}

// TestD1KeyPoolNoLedger proves the key-pools handlers answer 503 with no
// ledger wired instead of inventing pools.
func TestD1KeyPoolNoLedger(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	key, raw, err := config.IssueKey("test", []string{"admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg))
	rec := kpCall(t, srv, http.MethodGet, "/admin/key-pools", "", raw)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger list: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	rec = kpCall(t, srv, http.MethodPost, "/admin/key-pools", `{"name":"n","dimensions":[{"unit":"requests","window":"daily","limit":10}]}`, raw)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no ledger create: status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
}

// TestD1KeyPoolMethodNotAllowed proves wrong HTTP methods are refused.
func TestD1KeyPoolMethodNotAllowed(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)
	rec := kpCall(t, srv, http.MethodPut, "/admin/key-pools", "", s.raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT collection: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	rec = kpCall(t, srv, http.MethodPost, "/admin/key-pools/pool-x", "", s.raw)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST item: status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
}

// TestD1KeyPoolUnknownItem proves GET/PATCH/DELETE on an unknown pool are 404.
func TestD1KeyPoolUnknownItem(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)
	for _, m := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		body := ""
		if m == http.MethodPatch {
			body = "{}"
		}
		rec := kpCall(t, srv, m, "/admin/key-pools/no-such-pool-xyz", body, s.raw)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s unknown pool: status = %d, want 404: %s", m, rec.Code, rec.Body.String())
		}
	}
}

// TestD1KeyPoolCreateConflict proves creating a pool that already exists is 409.
func TestD1KeyPoolCreateConflict(t *testing.T) {
	s := newKeyPoolSetup(t)
	srv := s.server(t)
	body := `{"id":"pool-dup","name":"first","dimensions":[{"unit":"requests","window":"daily","limit":10}]}`
	if rec := kpCall(t, srv, http.MethodPost, "/admin/key-pools", body, s.raw); rec.Code != http.StatusCreated {
		t.Fatalf("first create: status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	rec := kpCall(t, srv, http.MethodPost, "/admin/key-pools", `{"id":"pool-dup","name":"second","dimensions":[{"unit":"requests","window":"daily","limit":10}]}`, s.raw)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second create: status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
}

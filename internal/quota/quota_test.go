package quota

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fakeFetcher is a scripted live quota fetcher.
type fakeFetcher struct {
	provider string
	mu       sync.Mutex
	calls    int
	reading  Reading
	err      error
	release  chan struct{}
}

func (f *fakeFetcher) Provider() string { return f.provider }

func (f *fakeFetcher) Fetch(ctx context.Context) (Reading, error) {
	f.mu.Lock()
	f.calls++
	rel := f.release
	f.mu.Unlock()
	if rel != nil {
		select {
		case <-rel:
		case <-ctx.Done():
			return Reading{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return Reading{}, f.err
	}
	r := f.reading
	if r.Provider == "" {
		r.Provider = f.provider
	}
	if r.Source == "" {
		r.Source = "fake://" + f.provider
	}
	return r, nil
}

func (f *fakeFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestCacheServesFreshReadingWithinTTL(t *testing.T) {
	now := time.Now()
	c := NewCache(time.Minute, 5*time.Minute)
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitRequests, Remaining: 7, Limit: 10}}
	got, err := c.Get(context.Background(), f)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Remaining != 7 || got.Limit != 10 {
		t.Fatalf("reading = %+v, want remaining 7 limit 10", got)
	}
	if got.Fraction != 0.7 {
		t.Fatalf("fraction = %v, want 0.7", got.Fraction)
	}
	// A second read inside the TTL must not hit the provider again.
	if _, err := c.Get(context.Background(), f); err != nil {
		t.Fatalf("second Get: %v", err)
	}
	if n := f.callCount(); n != 1 {
		t.Fatalf("provider calls = %d, want 1 (the fresh reading must be served from the cache)", n)
	}
	_ = now
}

func TestCacheStaleReadingIsServedWhileRevalidating(t *testing.T) {
	base := time.Now()
	clock := base
	c := NewCache(time.Minute, 5*time.Minute)
	c.SetClock(func() time.Time { return clock })
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitRequests, Remaining: 7, Limit: 10}}
	if _, err := c.Get(context.Background(), f); err != nil {
		t.Fatalf("first Get: %v", err)
	}
	// Move past the TTL but inside the freshness window.
	clock = base.Add(2 * time.Minute)
	f.mu.Lock()
	f.reading = Reading{Unit: UnitRequests, Remaining: 3, Limit: 10}
	f.mu.Unlock()
	got, err := c.Get(context.Background(), f)
	if err != nil {
		t.Fatalf("stale Get: %v", err)
	}
	if got.Remaining != 7 {
		t.Fatalf("stale reading remaining = %v, want 7 (the stale reading must be served immediately)", got.Remaining)
	}
	// The background refresh must run and replace the cached reading.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if f.callCount() >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := f.callCount(); n < 2 {
		t.Fatalf("provider calls = %d, want >= 2 (the stale reading must be revalidated in the background)", n)
	}
}

func TestCacheDedupesConcurrentFetches(t *testing.T) {
	c := NewCache(time.Minute, 5*time.Minute)
	release := make(chan struct{})
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitRequests, Remaining: 5, Limit: 10}, release: release}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Get(context.Background(), f); err != nil {
				t.Errorf("Get: %v", err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := f.callCount(); n != 1 {
		t.Fatalf("provider calls = %d, want 1 (concurrent readers must share one fetch)", n)
	}
}

func TestCacheRefusesReadingOlderThanFreshnessWindow(t *testing.T) {
	base := time.Now()
	clock := base
	c := NewCache(time.Minute, time.Minute)
	c.SetClock(func() time.Time { return clock })
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitRequests, Remaining: 7, Limit: 10}}
	if _, err := c.Get(context.Background(), f); err != nil {
		t.Fatalf("first Get: %v", err)
	}
	clock = base.Add(10 * time.Minute)
	f.mu.Lock()
	f.reading = Reading{Unit: UnitRequests, Remaining: 1, Limit: 10}
	f.mu.Unlock()
	got, err := c.Get(context.Background(), f)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Remaining != 1 {
		t.Fatalf("reading remaining = %v, want 1 (a reading older than the freshness window must be refetched)", got.Remaining)
	}
	if n := f.callCount(); n != 2 {
		t.Fatalf("provider calls = %d, want 2", n)
	}
}

func TestCacheFetchErrorIsNotAReading(t *testing.T) {
	c := NewCache(time.Minute, 5*time.Minute)
	f := &fakeFetcher{provider: "p", err: errors.New("boom")}
	got, err := c.Get(context.Background(), f)
	if err == nil {
		t.Fatalf("Get returned no error, reading %+v (a failed check must not look like a reading)", got)
	}
	if got.Remaining != 0 || got.Limit != 0 {
		t.Fatalf("failed fetch produced a reading %+v, want the zero reading", got)
	}
}

func TestUnknownQuotaIsNeverFull(t *testing.T) {
	c := NewCache(time.Minute, 5*time.Minute)
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitUSD, Remaining: 12}}
	got, err := c.Get(context.Background(), f)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Fraction != UnknownFraction {
		t.Fatalf("fraction = %v, want UnknownFraction (%v) — an unknown quota is never 100%%", got.Fraction, UnknownFraction)
	}
	if got.Fraction == 1 {
		t.Fatalf("fraction = 1 for a provider that publishes no limit")
	}
}

func TestBankedResetRedeemsRolloverRemainder(t *testing.T) {
	base := time.Now()
	clock := base
	c := NewCache(time.Minute, 0)
	c.SetClock(func() time.Time { return clock })
	first := base.Add(30 * time.Minute)
	second := base.Add(90 * time.Minute)
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitRequests, Remaining: 8, Limit: 10, ResetAt: first, Rollover: true}}
	if _, err := c.Get(context.Background(), f); err != nil {
		t.Fatalf("first Get: %v", err)
	}
	clock = base.Add(2 * time.Minute)
	f.mu.Lock()
	f.reading = Reading{Unit: UnitRequests, Remaining: 1, Limit: 10, ResetAt: second, Rollover: true}
	f.mu.Unlock()
	got, err := c.Get(context.Background(), f)
	if err != nil {
		t.Fatalf("second Get: %v", err)
	}
	if got.Banked != 8 {
		t.Fatalf("banked = %v, want 8 (the old window's remainder must be reported)", got.Banked)
	}
	if got.Remaining != 9 {
		t.Fatalf("remaining = %v, want 9 (the banked remainder must be redeemed into the new window)", got.Remaining)
	}
	if got.Fraction != 0.9 {
		t.Fatalf("fraction = %v, want 0.9", got.Fraction)
	}
}

func TestBankedResetDoesNotCarryWithoutDocumentedRollover(t *testing.T) {
	base := time.Now()
	clock := base
	c := NewCache(time.Minute, 0)
	c.SetClock(func() time.Time { return clock })
	first := base.Add(30 * time.Minute)
	second := base.Add(90 * time.Minute)
	f := &fakeFetcher{provider: "p", reading: Reading{Unit: UnitRequests, Remaining: 8, Limit: 10, ResetAt: first}}
	if _, err := c.Get(context.Background(), f); err != nil {
		t.Fatalf("first Get: %v", err)
	}
	clock = base.Add(2 * time.Minute)
	f.mu.Lock()
	f.reading = Reading{Unit: UnitRequests, Remaining: 1, Limit: 10, ResetAt: second}
	f.mu.Unlock()
	got, err := c.Get(context.Background(), f)
	if err != nil {
		t.Fatalf("second Get: %v", err)
	}
	if got.Remaining != 1 {
		t.Fatalf("remaining = %v, want 1 (without a documented rollover the new window stands alone)", got.Remaining)
	}
	if got.Banked != 8 {
		t.Fatalf("banked = %v, want 8 (the amount that was not carried must still be reported)", got.Banked)
	}
}

func TestOpenRouterKeyPayloadReadsFreeCounter(t *testing.T) {
	body := []byte(`{"data":{"is_free_tier":true,"limit":null,"limit_remaining":null,"free_model_daily_requests":{"used":12,"limit":50,"remaining":38}}}`)
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	r, err := parseOpenRouterKey(body, now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Remaining != 38 || r.Limit != 50 {
		t.Fatalf("reading = %+v, want remaining 38 limit 50", r)
	}
	if r.Fraction != 0.76 {
		t.Fatalf("fraction = %v, want 0.76", r.Fraction)
	}
	if !r.Free {
		t.Fatal("free = false, want true (the account publishes a free-model allowance)")
	}
	want := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	if !r.ResetAt.Equal(want) {
		t.Fatalf("reset at = %v, want %v (the free counter resets at 00:00 UTC)", r.ResetAt, want)
	}
}

func TestOpenRouterKeyPayloadWithoutCounterIsUnknown(t *testing.T) {
	body := []byte(`{"data":{"is_free_tier":false}}`)
	r, err := parseOpenRouterKey(body, time.Now())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Limit != 0 || r.Fraction != UnknownFraction {
		t.Fatalf("reading = %+v, want no limit and an unknown fraction", r)
	}
	if r.Free {
		t.Fatal("free = true for a payload with no free-model allowance")
	}
}

func TestOpenRouterFetcherReadsLiveEndpoint(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"free_model_daily_requests": map[string]any{"used": 1, "limit": 50, "remaining": 49},
			},
		})
	}))
	defer srv.Close()
	f := NewFetcher("openrouter", srv.URL+"/api/v1", "sk-or-test", srv.Client())
	if f == nil {
		t.Fatal("NewFetcher returned nil for openrouter")
	}
	r, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotPath != "/api/v1/key" {
		t.Fatalf("path = %q, want /api/v1/key", gotPath)
	}
	if gotAuth != "Bearer sk-or-test" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if r.Remaining != 49 || r.Limit != 50 || !r.Free {
		t.Fatalf("reading = %+v, want remaining 49 limit 50 free", r)
	}
	if r.Source == "" {
		t.Fatal("source is empty; the reading must name the endpoint it came from")
	}
}

func TestFetcherErrorIsNotAZeroReading(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	f := NewFetcher("openrouter", srv.URL+"/api/v1", "k", srv.Client())
	got, err := f.Fetch(context.Background())
	if err == nil {
		t.Fatalf("Fetch returned no error, reading %+v", got)
	}
	if got.Remaining != 0 || got.Limit != 0 {
		t.Fatalf("failed fetch produced a reading %+v", got)
	}
}

func TestNewFetcherIsNilForProviderWithoutLiveEndpoint(t *testing.T) {
	if f := NewFetcher("some-provider", "https://example.test/v1", "k", nil); f != nil {
		t.Fatalf("NewFetcher returned a fetcher for a provider with no live usage endpoint: %v", f)
	}
}

func TestUnitPagesFraction(t *testing.T) {
	// A page counter reads like any other unit: remaining/limit clamped
	// to [0,1], unknown (limit 0) is never headroom.
	r := Reading{Unit: UnitPages, Remaining: 7, Limit: 10}.withFraction()
	if r.Unit != UnitPages || r.Remaining != 7 || r.Limit != 10 || r.Fraction != 0.7 {
		t.Fatalf("reading = %+v, want unit pages 7/10 fraction 0.7", r)
	}
	// Spent.
	r = Reading{Unit: UnitPages, Remaining: 0, Limit: 10}.withFraction()
	if r.Fraction != 0 {
		t.Fatalf("fraction = %f, want 0", r.Fraction)
	}
	// Unknown limit: fraction is UnknownFraction, never 1.
	r = Reading{Unit: UnitPages, Remaining: 5}.withFraction()
	if r.Fraction != UnknownFraction {
		t.Fatalf("fraction = %f, want UnknownFraction", r.Fraction)
	}
	// Over-limit clamps to 1.
	r = Reading{Unit: UnitPages, Remaining: 12, Limit: 10}.withFraction()
	if r.Fraction != 1 {
		t.Fatalf("fraction = %f, want 1", r.Fraction)
	}
}

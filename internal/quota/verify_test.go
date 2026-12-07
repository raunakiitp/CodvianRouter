package quota

import (
	"context"
	"errors"
	"testing"
	"time"
)

// newTestService builds a service over one scripted fetcher.
func newTestService(f Fetcher, facts []FreeFact) *Service {
	fetchers := map[string]Fetcher{}
	if f != nil {
		fetchers[f.Provider()] = f
	}
	return NewService(facts, fetchers, NewCache(time.Minute, 5*time.Minute), nil)
}

func TestVerifyExcludesCandidateWithoutCuratedFreeFact(t *testing.T) {
	f := &fakeFetcher{provider: "openrouter", reading: Reading{Unit: UnitRequests, Remaining: 10, Limit: 10, Free: true}}
	s := newTestService(f, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "some-paid-model")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if v.Free {
		t.Fatal("a model with no curated free fact was verified free")
	}
	if v.HasQuota {
		t.Fatal("HasQuota = true for an excluded candidate")
	}
	if f.callCount() != 0 {
		t.Fatalf("provider calls = %d, want 0 (a candidate with no free fact must not be dialled or checked)", f.callCount())
	}
}

func TestVerifyExcludesCandidateWhenLiveCheckFails(t *testing.T) {
	f := &fakeFetcher{provider: "openrouter", err: errors.New("endpoint down")}
	s := newTestService(f, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "model:free")
	if err == nil {
		t.Fatal("Verify returned no error for a failed live check")
	}
	if v.Free {
		t.Fatal("a candidate whose live check failed was verified free")
	}
}

func TestVerifyExcludesCandidateWithUnknownQuota(t *testing.T) {
	f := &fakeFetcher{provider: "openrouter", reading: Reading{Unit: UnitRequests, Remaining: 10, Free: true}}
	s := newTestService(f, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "model:free")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if v.Free {
		t.Fatal("a candidate with an unknown remaining quota was verified free")
	}
	if v.HasQuota {
		t.Fatal("HasQuota = true for an unknown quota")
	}
}

func TestVerifyExcludesCandidateWithSpentAllowance(t *testing.T) {
	f := &fakeFetcher{provider: "openrouter", reading: Reading{Unit: UnitRequests, Remaining: 0, Limit: 50, Free: true}}
	s := newTestService(f, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "model:free")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if v.Free {
		t.Fatal("a candidate with a spent free allowance was verified free")
	}
	if !v.HasQuota || v.Remaining != 0 {
		t.Fatalf("verdict = %+v, want a known zero remainder", v)
	}
}

func TestVerifyExcludesCandidateWithoutFreeAllowance(t *testing.T) {
	f := &fakeFetcher{provider: "openrouter", reading: Reading{Unit: UnitUSD, Remaining: 25, Limit: 100}}
	s := newTestService(f, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "model:free")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if v.Free {
		t.Fatal("a candidate whose live endpoint reports no free allowance was verified free")
	}
}

func TestVerifyAcceptsCandidateWithVerifiedFreeAllowance(t *testing.T) {
	f := &fakeFetcher{provider: "openrouter", reading: Reading{Unit: UnitRequests, Remaining: 38, Limit: 50, Free: true}}
	s := newTestService(f, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "meta-llama/llama-3.3-70b-instruct:free")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !v.Free {
		t.Fatalf("verdict = %+v, want free", v)
	}
	if !v.HasQuota {
		t.Fatalf("verdict = %+v, want a known quota", v)
	}
	if v.Remaining != 0.76 {
		t.Fatalf("remaining = %v, want 0.76", v.Remaining)
	}
	if v.Source == "" {
		t.Fatal("source is empty; the verdict must name where it came from")
	}
}

func TestVerifyExcludesProviderWithoutLiveEndpoint(t *testing.T) {
	s := newTestService(nil, CuratedFacts())
	v, err := s.Verify(context.Background(), "openrouter", "model:free")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if v.Free {
		t.Fatal("a provider with no live usage endpoint was verified free")
	}
}

func TestVerifyLocalProviderIsVerifiedStructurally(t *testing.T) {
	s := NewService(CuratedFacts(), nil, NewCache(time.Minute, 5*time.Minute), func(id string) string {
		if id == "local-llm" {
			return "http://127.0.0.1:8080/v1"
		}
		return "https://api.example.test/v1"
	})
	v, err := s.Verify(context.Background(), "local-llm", "any-model")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !v.Free {
		t.Fatalf("verdict = %+v, want a loopback provider verified free", v)
	}
	if v.Source != "local-base-url" {
		t.Fatalf("source = %q, want local-base-url", v.Source)
	}
}

func TestVerifyRemoteProviderIsNotLocal(t *testing.T) {
	s := NewService(CuratedFacts(), nil, NewCache(time.Minute, 5*time.Minute), func(id string) string {
		return "https://api.example.test/v1"
	})
	v, err := s.Verify(context.Background(), "remote", "any-model")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if v.Free {
		t.Fatal("a remote provider was verified free without a free fact")
	}
}

func TestIsLoopbackURL(t *testing.T) {
	cases := map[string]bool{
		"http://127.0.0.1:8080/v1":    true,
		"http://localhost:1234/v1":    true,
		"https://api.example.test/v1": false,
		"":                            false,
		"not a url":                   false,
	}
	for raw, want := range cases {
		if got := IsLoopbackURL(raw); got != want {
			t.Errorf("IsLoopbackURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

package quota

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// FactKind names what a curated free fact asserts.
type FactKind string

const (
	// FactFreeModel asserts that the provider documents models with
	// the fact's model-id suffix as costing nothing — the request
	// cannot bill the operator.
	FactFreeModel FactKind = "free-model"
	// FactLocal asserts that the provider is inference running on
	// this machine, so a request to it never leaves the host.
	FactLocal FactKind = "local"
)

// FreeFact is one curated hard-stop fact: the (provider, model) pair
// cannot bill the operator.
//
// The set is deliberately tiny and every entry cites the provider's own
// published rule in its Note. It is NOT a price table and NOT a
// ranking: it says only "this candidate cannot cost money", never
// "this candidate is the best one" — the ranker stays the ranker's
// job.
type FreeFact struct {
	// Provider is the provider the fact is about.
	Provider string
	// ModelSuffix matches the model's id suffix. An empty suffix
	// matches every model of the provider.
	ModelSuffix string
	// Kind is what the fact asserts.
	Kind FactKind
	// Note says why, in one line, for the trace and the dashboard.
	Note string
}

// CuratedFacts returns the shipped hard-stop facts.
//
// Every entry is a provider's OWN published rule about a free model
// variant — the suffix is part of the model id, so the fact applies to
// the exact models the provider documents as free and to no other.
func CuratedFacts() []FreeFact {
	return []FreeFact{
		{
			Provider:    "openrouter",
			ModelSuffix: ":free",
			Kind:        FactFreeModel,
			Note:        "OpenRouter's :free model variants are priced at $0/token and do not debit the balance.",
		},
	}
}

// factFor returns the curated fact that covers one (provider, model)
// pair, and whether one exists.
func factFor(facts []FreeFact, providerID, model string) (FreeFact, bool) {
	for _, f := range facts {
		if !strings.EqualFold(f.Provider, providerID) {
			continue
		}
		if f.ModelSuffix == "" {
			return f, true
		}
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(model)), strings.ToLower(f.ModelSuffix)) {
			return f, true
		}
	}
	return FreeFact{}, false
}

// Verified is the verdict for one candidate: may this request go to
// this provider without spending money?
type Verified struct {
	// Free reports that the candidate cannot bill the operator.
	Free bool
	// HasQuota reports that the remaining quota is KNOWN. It is false
	// when the provider publishes no limit: an unknown quota is never
	// read as full.
	HasQuota bool
	// Remaining is the known remaining fraction (0..1). It is
	// meaningful only when HasQuota is true.
	Remaining float64
	// CheckedAt is when the live check ran.
	CheckedAt time.Time
	// Source names where the verdict came from (the endpoint read, or
	// the structural check).
	Source string
	// Reason explains a negative verdict; the route trace shows it so
	// an operator can see WHY a candidate was excluded.
	Reason string
}

// Verifier answers "may this candidate serve the request without
// spending money?".
type Verifier interface {
	// Verify returns the live verdict for one (provider, model).
	Verify(ctx context.Context, providerID, model string) (Verified, error)
}

// Service is the verification service: curated hard-stop facts plus
// LIVE quota checks, with the fail-closed exclusion rule.
//
// The rule, exactly:
//
//   - A candidate with no curated free fact is NOT free. It is
//     excluded, whatever its price or its provider's plan.
//   - A candidate whose provider publishes no live usage endpoint has
//     no live check: it is excluded (unknown quota is unknown, never
//     100).
//   - A candidate whose live check failed, timed out or returned an
//     unreadable payload is excluded: the check is not evidence.
//   - A candidate whose live check reports no free allowance is
//     excluded.
//   - A candidate whose live check reports a free allowance with NO
//     known remaining quota is excluded (the fraction is unknown).
//   - A candidate whose live check reports a free allowance whose
//     remaining quota is zero is excluded (the allowance is spent).
//
// Only a candidate that passes every one of those is free.
type Service struct {
	facts      []FreeFact
	cache      *Cache
	fetchers   map[string]Fetcher
	baseURLFor func(providerID string) string
	now        func() time.Time

	// pagesMu/pagesConsumed meter native-unit (pages) consumption:
	// pages_processed from completed OCR jobs is charged against the
	// provider's live UnitPages allowance so the pre-call gate refuses
	// once the allowance is spent. The live reading stays the allowance;
	// consumption is local and exact.
	pagesMu       sync.Mutex
	pagesConsumed map[string]float64
}

// NewService returns a verification service.
//
// facts are the curated hard-stop facts, fetchers are the live quota
// fetchers keyed by provider id, cache holds the readings, and
// baseURLFor resolves a provider's base URL (used for the structural
// local-provider check). A nil baseURLFor disables that check.
func NewService(facts []FreeFact, fetchers map[string]Fetcher, cache *Cache, baseURLFor func(providerID string) string) *Service {
	if facts == nil {
		facts = CuratedFacts()
	}
	if cache == nil {
		cache = NewCache(BalanceTTL, BalanceStaleTTL)
	}
	if fetchers == nil {
		fetchers = map[string]Fetcher{}
	}
	return &Service{
		facts:      facts,
		cache:      cache,
		fetchers:   fetchers,
		baseURLFor: baseURLFor,
		now:        time.Now,
	}
}

// SetClock replaces the service's clock (tests).
func (s *Service) SetClock(now func() time.Time) {
	if now == nil {
		return
	}
	s.now = now
	if s.cache != nil {
		s.cache.SetClock(now)
	}
}

// Verify returns the live verdict for one (provider, model) pair.
func (s *Service) Verify(ctx context.Context, providerID, model string) (Verified, error) {
	checked := s.now()
	fact, ok := factFor(s.facts, providerID, model)
	if !ok {
		// A local provider is verified structurally instead: the
		// request never leaves the machine, so there is no upstream
		// to bill. The base URL is read live, on every check.
		if s.isLocal(providerID) {
			return Verified{
				Free:      true,
				HasQuota:  true,
				Remaining: 1,
				CheckedAt: checked,
				Source:    "local-base-url",
				Reason:    "self-hosted inference: the request cannot reach a billed upstream",
			}, nil
		}
		return Verified{
			CheckedAt: checked,
			Reason:    "no curated free fact for this provider/model",
		}, nil
	}
	fetcher, ok := s.fetchers[providerID]
	if !ok {
		return Verified{
			CheckedAt: checked,
			Reason:    "provider publishes no live usage endpoint, so the remaining quota is unknown",
		}, nil
	}
	reading, err := s.cache.Get(ctx, fetcher)
	if err != nil {
		return Verified{
			CheckedAt: checked,
			Source:    reading.Source,
			Reason:    "live quota check failed: " + err.Error(),
		}, err
	}
	v := Verified{
		HasQuota:  reading.Fraction != UnknownFraction,
		Remaining: reading.Fraction,
		CheckedAt: checked,
		Source:    reading.Source,
	}
	switch {
	case !reading.Free:
		v.Reason = "the live endpoint reports no free allowance for this account"
	case !v.HasQuota:
		v.Reason = "the live endpoint reports no limit, so the remaining quota is unknown"
	case reading.Remaining <= 0:
		v.Remaining = 0
		v.Reason = "the free allowance is spent"
	default:
		v.Free = true
		v.Reason = "free allowance verified live: " + fact.Note
	}
	return v, nil
}

// isLocal reports whether the provider's base URL points at this
// machine (a loopback address or localhost). The base URL is read on
// every check — it is a live structural check, not a cached one.
func (s *Service) isLocal(providerID string) bool {
	if s.baseURLFor == nil {
		return false
	}
	return IsLoopbackURL(s.baseURLFor(providerID))
}

// IsLoopbackURL reports whether raw is an http(s) URL whose host is
// this machine. An empty or unparsable URL is not loopback.
func IsLoopbackURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}

// FetcherFor builds the live quota fetcher for one registered
// provider, or nil when the provider has no live usage endpoint.
func FetcherFor(providerID, baseURL, apiKey string, client *http.Client) Fetcher {
	return NewFetcher(providerID, baseURL, apiKey, client)
}

// ReadingFor returns the LIVE cached reading for one provider.
//
// It returns ErrNoFetcher when the provider publishes no live usage
// endpoint, and the fetcher's own error when the last fetch failed —
// never a fabricated zero reading. A reading is served from the cache
// under the same TTL / stale-while-revalidate rules the verification
// path uses, so the self-service surface and the zero-spend gate read
// the ONE live observation.
func (s *Service) ReadingFor(ctx context.Context, providerID string) (Reading, error) {
	if s == nil {
		return Reading{}, ErrNoFetcher
	}
	f, ok := s.fetchers[providerID]
	if !ok {
		return Reading{}, ErrNoFetcher
	}
	return s.cache.Get(ctx, f)
}

// HasFetcher reports whether the provider has a live usage endpoint in
// the shipped set.
func (s *Service) HasFetcher(providerID string) bool {
	if s == nil {
		return false
	}
	_, ok := s.fetchers[providerID]
	return ok
}

// RecordPages charges pages to a provider's native UnitPages allowance,
// using the pages_processed the upstream actually reported. A
// non-positive count is a no-op (no pages_processed reported — never
// invent a charge). Consumption is local to the gateway; the live
// reading remains the allowance it started from.
func (s *Service) RecordPages(ctx context.Context, providerID string, pages int) error {
	if pages <= 0 {
		return nil
	}
	s.pagesMu.Lock()
	defer s.pagesMu.Unlock()
	if s.pagesConsumed == nil {
		s.pagesConsumed = map[string]float64{}
	}
	s.pagesConsumed[providerID] += float64(pages)
	return nil
}

// PagesRemaining returns the provider's live UnitPages allowance minus
// the pages already consumed by completed OCR jobs, floored at zero.
// ok is false when the provider publishes no pages reading (or the
// fetch failed): unknown is never read as full, and never as spent.
func (s *Service) PagesRemaining(ctx context.Context, providerID string) (float64, bool) {
	reading, err := s.ReadingFor(ctx, providerID)
	if err != nil || reading.Unit != UnitPages {
		return 0, false
	}
	s.pagesMu.Lock()
	consumed := s.pagesConsumed[providerID]
	s.pagesMu.Unlock()
	remaining := reading.Remaining - consumed
	if remaining < 0 {
		remaining = 0
	}
	return remaining, true
}

// ProviderIDs returns the ids with a live fetcher, sorted. The bridge
// the self-service surface walks to enumerate every measurable
// provider — always the live set, never a hard-coded list.
func (s *Service) ProviderIDs() []string {
	if s == nil {
		return nil
	}
	ids := make([]string, 0, len(s.fetchers))
	for id := range s.fetchers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

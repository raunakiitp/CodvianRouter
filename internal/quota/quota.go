// Package quota reads a provider's LIVE remaining quota from the
// provider's own usage / billing endpoint, caches the reading, and
// turns it into the "verified free" verdict the zero-spend guarantee
// mode needs (A15 Phase 4).
//
// What this package deliberately does NOT do:
//
//   - It never invents a quota figure. A provider with no live usage
//     endpoint in the shipped set has NO fetcher, so its quota stays
//     unknown — and unknown is never read as "full" (see
//     UnknownFraction).
//   - It never turns a positive balance into "free". A paid credit
//     balance is spendable money, not a free allowance; only a
//     provider's own free allowance (a request counter the provider
//     publishes for free-tier models) is Free.
//   - It never caches a failure as a reading. A failed fetch keeps
//     the last good reading alive for the stale-while-revalidate
//     window only; after that the quota is unknown again.
//
// The cache is a small TTL cache with three extra properties the cost
// story needs:
//
//   - Stale-while-revalidate: a reading older than its TTL is still
//     served while ONE refresh runs in the background, so a routing
//     decision never blocks on a provider's usage endpoint.
//   - Deduplication: concurrent readers of the same provider share
//     ONE fetch (single-flight), so a burst of requests does not
//     hammer the provider's endpoint.
//   - Banked-reset redemption: when a provider's quota window rolls
//     over, the remainder observed in the old window is BANKED (kept,
//     not discarded) and REDEEMED into the new window's reading when
//     the provider documents that the unused remainder carries over.
//     A provider whose allowance does NOT roll over is never
//     over-reported: without a documented rollover the new window's
//     reading stands alone, and the amount that was not carried is
//     still reported (Reading.Banked) so nothing is hidden.
//
// Freshness: a reading is FRESH for its TTL and usable for the
// freshness window TTL+StaleTTL. The zero-spend guarantee requires a
// reading inside that window — a candidate with no reading, or a
// reading older than the window, is unverified and is excluded.
package quota

import (
	"context"
	"math"
	"sync"
	"time"
)

// Unit names what a reading measures.
type Unit string

const (
	// UnitNone means the reading carries no measurable quota.
	UnitNone Unit = ""
	// UnitRequests is a request-count allowance (a provider's
	// free-model daily counter).
	UnitRequests Unit = "requests"
	// UnitUSD is a spendable-credit allowance in US dollars.
	UnitUSD Unit = "usd"
	// UnitCNY is a spendable-credit allowance in Chinese yuan.
	UnitCNY Unit = "cny"
	// UnitTokens is a token-count allowance (a provider's free-tier
	// token allowance).
	UnitTokens Unit = "tokens"
	// UnitPoints is a point-budget allowance (a provider's rate-limit
	// point budget).
	UnitPoints Unit = "points"
	// UnitPages is a native media-unit allowance: the number of pages a
	// media surface (OCR first) may process. Providers that publish a
	// page counter report it here; unknown stays UnitNone, never
	// invented.
	UnitPages Unit = "pages"
)

// UnknownFraction is the fraction value for "the remaining quota is not
// known". It is deliberately NOT 1 (full) and NOT 0 (empty): a
// provider that publishes no limit has an unknown fraction, and an
// unknown fraction must never be read as headroom.
const UnknownFraction = -1.0

// Reading is one live quota observation for one provider.
//
// The zero values are honest: an empty Reading carries no quota, no
// plan statement and no source. A Reading is only ever produced by a
// fetcher that actually reached the provider's endpoint.
type Reading struct {
	// Provider is the provider the reading belongs to.
	Provider string
	// Unit is what Remaining and Limit are measured in.
	Unit Unit
	// Remaining is the amount left in Unit (requests, or currency).
	Remaining float64
	// Limit is the allowance's total in Unit. Zero means the provider
	// publishes no limit for this allowance — the fraction is then
	// unknown, never 1.
	Limit float64
	// Fraction is Remaining/Limit clamped to [0,1], or UnknownFraction
	// when Limit is zero (or not finite).
	Fraction float64
	// Free reports that the provider's own endpoint says this
	// account/key has a FREE allowance (a free-model request
	// allowance). It is false when the endpoint says nothing about the
	// plan — a paid credit balance is not a free allowance.
	Free bool
	// ResetAt is when the measured window next resets. The zero time
	// means the provider publishes no reset instant — never a guessed
	// one.
	ResetAt time.Time
	// FetchedAt is when the reading was taken.
	FetchedAt time.Time
	// Source names the endpoint the reading came from, for the trace
	// and the dashboard.
	Source string
	// Banked is the amount this reading reclaimed from a banked
	// reset (the remainder observed in the previous window). It is
	// zero when no reset was redeemed.
	Banked float64
	// Rollover reports that the provider documents the unused
	// remainder of a window as carrying into the next one. Only then
	// does the cache redeem a banked remainder into the new window.
	Rollover bool
}

// fraction computes the remaining fraction of a limit, or
// UnknownFraction when the limit is unusable. A non-finite or
// negative remaining is treated as zero (spent), never as headroom.
func fraction(remaining, limit float64) float64 {
	if limit <= 0 || math.IsNaN(limit) || math.IsInf(limit, 0) {
		return UnknownFraction
	}
	if remaining < 0 || math.IsNaN(remaining) || math.IsInf(remaining, 0) {
		remaining = 0
	}
	f := remaining / limit
	if f > 1 {
		f = 1
	}
	return f
}

// withFraction returns a copy of r with its fraction recomputed from
// its remaining and limit.
func (r Reading) withFraction() Reading {
	r.Fraction = fraction(r.Remaining, r.Limit)
	return r
}

// Fetcher reads one provider's live remaining quota.
//
// A Fetcher must return an error when it could NOT reach the
// provider's endpoint or could not read the response: a failed fetch
// is never reported as a reading with a zero quota.
type Fetcher interface {
	// Provider is the provider id this fetcher reads.
	Provider() string
	// Fetch reads the live quota. The returned Reading carries the
	// time the reading was taken.
	Fetch(ctx context.Context) (Reading, error)
}

// Cache holds one reading per provider and serves it for a stated TTL.
//
// The TTL, the stale-while-revalidate window and the banked-reset
// redemption are the three properties the cost story depends on; see
// the package note. The cache is safe for concurrent use.
type Cache struct {
	mu       sync.Mutex
	entries  map[string]*cacheEntry
	inflight map[string]*cacheCall
	ttl      time.Duration
	staleTTL time.Duration
	now      func() time.Time
}

// cacheEntry is one provider's cached reading.
type cacheEntry struct {
	reading Reading
	// storedAt is when the reading was stored.
	storedAt time.Time
	// err is the error of the last fetch attempt, kept so a failed
	// refresh does not hide the previous good reading.
	err error
}

// cacheCall is one in-flight fetch, shared by every concurrent reader
// of the same provider (the dedupe).
type cacheCall struct {
	done    chan struct{}
	reading Reading
	err     error
}

// NewCache returns a cache with the given TTL and stale-while-
// revalidate window. A non-positive TTL means "always stale": every
// read revalidates. A non-positive stale window means a stale reading
// is never served (the caller gets an error instead).
func NewCache(ttl, staleTTL time.Duration) *Cache {
	return &Cache{
		entries:  map[string]*cacheEntry{},
		inflight: map[string]*cacheCall{},
		ttl:      ttl,
		staleTTL: staleTTL,
		now:      time.Now,
	}
}

// TTL returns the cache's fresh lifetime.
func (c *Cache) TTL() time.Duration { return c.ttl }

// StaleTTL returns the extra window a stale reading may still be
// served in (the freshness window is TTL+StaleTTL).
func (c *Cache) StaleTTL() time.Duration { return c.staleTTL }

// SetClock replaces the cache's clock (tests).
func (c *Cache) SetClock(now func() time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now != nil {
		c.now = now
	}
}

// Get returns the cached reading for f's provider.
//
// The reading is FRESH when it was stored within the TTL; it is STALE
// when it is older than the TTL but within the freshness window
// (TTL+StaleTTL) — a stale reading is returned immediately and ONE
// background refresh is started. A reading older than the freshness
// window is never returned: the call blocks on a fresh fetch.
//
// Concurrent callers share one fetch: the first caller performs it and
// the others wait for its result (the dedupe). The background refresh
// of a stale reading is likewise shared.
//
// The banked-reset redemption runs when the fresh reading is stored:
// the remainder of the previous window is banked, and redeemed into the
// new reading when the provider documents a rollover.
func (c *Cache) Get(ctx context.Context, f Fetcher) (Reading, error) {
	if f == nil {
		return Reading{}, ErrNoFetcher
	}
	provider := f.Provider()
	now := c.nowTime()

	c.mu.Lock()
	entry := c.entries[provider]
	c.mu.Unlock()

	if entry != nil {
		age := now.Sub(entry.storedAt)
		switch {
		case age < c.ttl:
			// Fresh: serve it.
			return entry.reading, nil
		case age < c.ttl+c.staleTTL:
			// Stale but inside the freshness window: serve it and
			// revalidate in the background (one shared refresh).
			c.startRefresh(f)
			return entry.reading, nil
		}
	}

	// No usable cached reading: fetch (or join the in-flight fetch).
	return c.fetch(ctx, f, entry)
}

// fetch performs the fetch for a provider, joining an in-flight one
// when there is one.
func (c *Cache) fetch(ctx context.Context, f Fetcher, prev *cacheEntry) (Reading, error) {
	provider := f.Provider()
	c.mu.Lock()
	if call, ok := c.inflight[provider]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.reading, call.err
		case <-ctx.Done():
			return Reading{}, ctx.Err()
		}
	}
	call := &cacheCall{done: make(chan struct{})}
	c.inflight[provider] = call
	c.mu.Unlock()

	reading, err := f.Fetch(ctx)
	if err == nil {
		reading = reading.withFraction()
		if reading.FetchedAt.IsZero() {
			reading.FetchedAt = c.nowTime()
		}
		reading = c.redeemBank(provider, prev, reading)
	}
	stamp := c.nowTime()
	c.mu.Lock()
	if err == nil {
		c.entries[provider] = &cacheEntry{reading: reading, storedAt: stamp}
	} else if prev != nil {
		// Keep the last good reading alive (it may still be inside
		// the freshness window) but remember the failure.
		prev.err = err
	}
	delete(c.inflight, provider)
	c.mu.Unlock()

	call.reading = reading
	call.err = err
	close(call.done)
	return reading, err
}

// startRefresh kicks off one background refresh for a stale reading.
// The refresh is shared: a second reader of the same stale entry does
// not start a second fetch.
func (c *Cache) startRefresh(f Fetcher) {
	provider := f.Provider()
	c.mu.Lock()
	if _, ok := c.inflight[provider]; ok {
		c.mu.Unlock()
		return
	}
	call := &cacheCall{done: make(chan struct{})}
	c.inflight[provider] = call
	prev := c.entries[provider]
	c.mu.Unlock()

	go func() {
		reading, err := f.Fetch(context.Background())
		if err == nil {
			reading = reading.withFraction()
			if reading.FetchedAt.IsZero() {
				reading.FetchedAt = c.nowTime()
			}
			reading = c.redeemBank(provider, prev, reading)
		}
		stamp := c.nowTime()
		c.mu.Lock()
		if err == nil {
			c.entries[provider] = &cacheEntry{reading: reading, storedAt: stamp}
		}
		delete(c.inflight, provider)
		c.mu.Unlock()
		call.reading = reading
		call.err = err
		close(call.done)
	}()
}

// redeemBank applies the banked-reset redemption to a fresh reading.
//
// The previous window's remainder is banked when the window rolled
// over (the new reading's reset instant is later than the previous
// one's). When the provider documents a rollover, the banked remainder
// is redeemed into the new reading (added to its remaining, capped at
// its limit) and reported in Reading.Banked. Without a documented
// rollover the bank is closed unredeemed — the new window's reading
// stands alone — and the amount that was not carried is still
// reported, so nothing is hidden.
func (c *Cache) redeemBank(provider string, prev *cacheEntry, next Reading) Reading {
	if prev == nil {
		return next
	}
	old := prev.reading
	if old.Remaining <= 0 || old.ResetAt.IsZero() || next.ResetAt.IsZero() {
		return next
	}
	if !next.ResetAt.After(old.ResetAt) {
		// The window did not roll over: nothing to bank.
		return next
	}
	banked := old.Remaining
	next.Banked = banked
	if next.Rollover && old.Rollover {
		next.Remaining += banked
		if next.Limit > 0 && next.Remaining > next.Limit {
			next.Remaining = next.Limit
		}
		next = next.withFraction()
	}
	return next
}

// nowTime returns the cache's current time.
func (c *Cache) nowTime() time.Time {
	c.mu.Lock()
	now := c.now
	c.mu.Unlock()
	if now == nil {
		return time.Now()
	}
	return now()
}

// ErrNoFetcher is returned when a cache read is asked for without a
// fetcher.
var ErrNoFetcher = errNoFetcher{}

type errNoFetcher struct{}

func (errNoFetcher) Error() string { return "quota: no fetcher for this provider" }

package main

// The live quota service's fetcher wiring.
//
// The quota service reads one provider's LIVE remaining quota from
// that provider's OWN documented usage / quota / balance endpoint
// (internal/quota). The fetcher set is therefore built from the
// registered providers: a provider that publishes no documented
// endpoint gets NO fetcher, so its quota stays unknown — unknown is
// never read as headroom.
//
// The build lives in its own function (not inline in openStack) so
// the call site is TESTABLE: the guard test in quota_fetchers_test.go
// asserts that every provider this lane added really does get a
// fetcher here. Toggle evidence (the guard's bite): with the
// quota.NewFetcherInstance call inside buildQuotaFetchers removed,
// TestBuildQuotaFetchersWiresEveryDocumentedProvider fails (no
// fetcher is built) and the zero-spend gate loses every provider.

import (
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// buildQuotaFetchers builds one live quota fetcher per enabled
// provider that publishes a documented usage endpoint.
//
// The spec lookup is keyed by the provider's CatalogID, falling
// back to its instance ID: a registered provider's ID is
// operator-chosen ("my-kie") while the spec set is keyed by catalog
// id ("kie"), so looking the spec up by p.ID alone silently built
// no fetcher for every renamed provider. The fetcher map stays
// keyed by the instance ID (the id the quota service is queried
// with), and the fetcher reports the instance ID, so two instances
// of one catalog provider never share a reading.
//
// keyFor resolves the credential the provider's usage endpoint is
// read with (the operator's own key, unsealed by the caller); a nil
// keyFor builds key-less fetchers, which is what a provider whose
// endpoint needs no credential gets.
func buildQuotaFetchers(providers []*provider.Provider, keyFor func(*provider.Provider) string) map[string]quota.Fetcher {
	out := make(map[string]quota.Fetcher)
	for _, p := range providers {
		if p == nil || !p.Enabled {
			continue
		}
		key := ""
		if keyFor != nil {
			key = keyFor(p)
		}
		specID := p.CatalogID
		if specID == "" {
			specID = p.ID
		}
		if f := quota.NewFetcherInstance(p.ID, specID, p.BaseURL, key, nil); f != nil {
			out[p.ID] = f
		}
	}
	return out
}

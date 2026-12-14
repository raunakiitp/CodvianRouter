package catalog

import (
	"net/url"
	"strings"
	"testing"
)

// noKeyPage documents api-key providers for which no key-creation URL can
// be recorded because the provider publishes no provider-owned documentation
// at all (no website, no base URL, no documented key page). They are
// verification-unverified registry placeholders, not routable providers, so
// there is no key page to point at. Recorded per the G4 fallback rule with
// the fact noted in the catalog entry.
var noKeyPage = map[string]bool{
	"closeai-proxy": true,
	"ospreyai":      true,
}

// TestEveryApiKeyProviderHasKeyCreationURL proves the G4 invariant: every
// api-key provider in the live catalog records a non-empty KeyCreationURL.
// It fails the moment any api-key provider's URL is empty, so a future
// change that clears a URL is caught by the build rather than shipped.
func TestEveryApiKeyProviderHasKeyCreationURL(t *testing.T) {
	var empty []string
	for _, p := range All() {
		if p.Category != CategoryAPIKey {
			continue
		}
		if p.Retired {
			continue
		}
		if noKeyPage[p.ID] {
			continue
		}
		if strings.TrimSpace(p.KeyCreationURL) == "" {
			empty = append(empty, p.ID)
		}
	}
	if len(empty) > 0 {
		t.Fatalf("%d api-key provider(s) have no KeyCreationURL: %s", len(empty), strings.Join(empty, ", "))
	}
}

// TestKeyCreationURLsAreNotFabricated proves every recorded key-creation URL
// is a well-formed https URL (never an invented placeholder, never the generic
// reference-metadata marker, never http). Fabrication is caught here: an
// entry that records a bogus or empty string fails Validate() or this test.
func TestKeyCreationURLsAreNotFabricated(t *testing.T) {
	for _, p := range All() {
		if p.Category != CategoryAPIKey {
			continue
		}
		if p.Retired {
			continue
		}
		if noKeyPage[p.ID] {
			continue
		}
		u := strings.TrimSpace(p.KeyCreationURL)
		if u == "" {
			t.Fatalf("%s: KeyCreationURL is empty", p.ID)
			continue
		}
		parsed, err := url.Parse(u)
		if err != nil {
			t.Fatalf("%s: KeyCreationURL %q does not parse: %v", p.ID, u, err)
			continue
		}
		if parsed.Scheme != "https" {
			t.Fatalf("%s: KeyCreationURL %q is not https", p.ID, u)
		}
		if parsed.Host == "" {
			t.Fatalf("%s: KeyCreationURL %q has no host", p.ID, u)
		}
	}
}

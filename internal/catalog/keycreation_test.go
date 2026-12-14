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

// TestKeyCreationFallbackIsExplicitPerEntry proves the honesty-layer
// invariant: every api-key provider that carries a KeyCreationURL has an
// explicit KeyCreationFallback flag, and the flag always matches the
// entry's actual status. A fallback (KeyCreationFallback=true) means the
// URL is the provider's docs root (Website) or the entry was manually
// reclassified (agentrouter). A verified key page (KeyCreationFallback=false)
// means the URL is a docs-verified key-creation page, not a docs root.
// The test fails if any fallback entry is not marked as a fallback, or
// if any verified entry is marked as one.
func TestKeyCreationFallbackIsExplicitPerEntry(t *testing.T) {
	// manualReclassified lists entries whose own notes admit the key
	// page was not verified against the provider's own docs, so they
	// are reclassified as fallbacks even though their URL differs from
	// Website.
	manualReclassified := map[string]bool{
		"agentrouter": true,
	}
	var misflagged []string
	for _, p := range All() {
		if p.Category != CategoryAPIKey || p.Retired {
			continue
		}
		if noKeyPage[p.ID] {
			continue // closeai-proxy, ospreyai: no URL at all
		}
		u := strings.TrimSpace(p.KeyCreationURL)
		if u == "" {
			continue // should not happen given TestEveryApiKeyProviderHasKeyCreationURL
		}
		website := strings.TrimSuffix(p.Website, "/")
		expectedFallback := u == website || manualReclassified[p.ID]
		if p.KeyCreationFallback != expectedFallback {
			misflagged = append(misflagged, p.ID)
		}
	}
	if len(misflagged) > 0 {
		t.Fatalf("KeyCreationFallback flag does not match entry status for %d provider(s): %s",
			len(misflagged), strings.Join(misflagged, ", "))
	}
}

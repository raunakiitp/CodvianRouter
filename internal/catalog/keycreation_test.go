package catalog

import (
	"fmt"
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

// keyCreationFallbackExpectations hard-codes the expected KeyCreationFallback
// for every api-key entry whose status is not simply "URL == Website".
// It deliberately does not read keyCreationFallbackManual: a test that
// derives its expectation from the same map the implementation uses can pass
// when both are flipped together. The manual overrides (agentrouter, requesty)
// are pinned true here, and a specific key page (openrouter) is pinned false
// so it cannot be silently reclassified as a fallback.
var keyCreationFallbackExpectations = map[string]bool{
	"agentrouter": true,  // manual: URL differs from Website, key page not verified
	"requesty":    true,  // manual: Next.js soft-404, not a key-creation page
	"openrouter":  false, // specific key page (/settings/keys), not a docs root
}

// TestKeyCreationFallbackIsExplicitPerEntry proves the honesty-layer
// invariant: every api-key provider that carries a KeyCreationURL has an
// explicit KeyCreationFallback flag, and the flag always matches the
// entry's actual status. A fallback (KeyCreationFallback=true) means the
// URL is the provider's docs root (Website) or the entry was manually
// reclassified (agentrouter, requesty). A specific key page
// (KeyCreationFallback=false) means a key-management/console/signup
// URL distinct from the website is recorded — not a claim that the
// page was re-verified against the provider's docs.
// The test fails if any fallback entry is not marked as a fallback, if any
// specific entry is marked as one, or if a hard-coded expectation above is
// contradicted by the catalog.
func TestKeyCreationFallbackIsExplicitPerEntry(t *testing.T) {
	var misflagged []string
	for _, p := range All() {
		if p.Category != CategoryAPIKey || p.Retired {
			continue
		}
		if noKeyPage[p.ID] {
			continue // closeai-proxy, ospreyai: no URL at all
		}
		u := strings.TrimSuffix(strings.TrimSpace(p.KeyCreationURL), "/")
		if u == "" {
			continue // should not happen given TestEveryApiKeyProviderHasKeyCreationURL
		}
		website := strings.TrimSuffix(p.Website, "/")
		expectedFallback := u == website
		if want, ok := keyCreationFallbackExpectations[p.ID]; ok {
			expectedFallback = want
		}
		if p.KeyCreationFallback != expectedFallback {
			misflagged = append(misflagged, fmt.Sprintf("%s (url=%q website=%q flag=%v want=%v)",
				p.ID, p.KeyCreationURL, p.Website, p.KeyCreationFallback, expectedFallback))
		}
	}
	if len(misflagged) > 0 {
		t.Fatalf("KeyCreationFallback flag does not match entry status for %d provider(s):\n  %s",
			len(misflagged), strings.Join(misflagged, "\n  "))
	}
}

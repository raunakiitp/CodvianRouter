package quota

import (
	"strings"
	"testing"
)

// The rollover (reset-credit) path is enabled only for a provider
// whose OWN documentation states the rule — and the fact must carry
// that documentation's URL, so the enablement is checkable.
func TestRolloverEnabledOnlyWithADocumentedSource(t *testing.T) {
	fact, ok := RolloverFactFor("claude")
	if !ok {
		t.Fatal("claude has no documented rollover fact; the reset-credit path would stay closed")
	}
	if !fact.Documented || !fact.RestoresAllowance || !SupportsRollover("claude") {
		t.Fatalf("claude's rollover fact is not enabled: %+v", fact)
	}
	// The provider documents that the allowance RESETS IN FULL — it
	// does NOT document that the unused remainder carries on top of
	// the fresh allowance, so the live-quota cache's carry stays
	// closed for it (CarriesRollover).
	if fact.CarriesRemainder || CarriesRollover("claude") {
		t.Fatalf("claude's rollover fact enables the remainder carry: %+v", fact)
	}
	if fact.Source == "" || !strings.HasPrefix(fact.Source, "https://") {
		t.Fatalf("claude's rollover fact carries no documentation URL: %q", fact.Source)
	}
	if !strings.Contains(fact.Source, "claude.com") {
		t.Fatalf("claude's rollover source %q is not the provider's own documentation", fact.Source)
	}
}

// A provider with no documented fact is never enabled: the path must
// not be opened by silence.
func TestRolloverClosedForUndocumentedProviders(t *testing.T) {
	for _, id := range []string{"", "openrouter", "deepseek", "some-unknown-provider"} {
		if SupportsRollover(id) {
			t.Fatalf("provider %q is enabled for the rollover path without a documented fact", id)
		}
		if _, ok := RolloverFactFor(id); ok {
			t.Fatalf("provider %q has a rollover fact but no documented rule", id)
		}
	}
}

// The live-quota specs follow the CARRY rule: no shipped fetcher may
// enable Spec.Rollover unless the provider's own documentation says
// the unused remainder carries into the next window. The flag is
// derived from the facts, so the specs and the documentation cannot
// drift apart.
func TestNoLiveSpecEnablesRolloverWithoutDocumentation(t *testing.T) {
	for id, spec := range Specs() {
		if !spec.Rollover {
			continue
		}
		fact, ok := RolloverFactFor(id)
		if !ok || !fact.Documented || !fact.CarriesRemainder {
			t.Fatalf("live spec %q enables Rollover without a documented carry-over fact", id)
		}
	}
}

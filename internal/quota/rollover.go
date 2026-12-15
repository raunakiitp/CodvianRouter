package quota

// Documented rollover rules — the provider facts the banked-reset
// redemption path is allowed to act on.
//
// The banked-reset path banks the unused remainder of a window and
// redeems it into the next one. That is only honest for a provider
// whose OWN documentation states the rule: the provider must restore
// the window's allowance when the window resets (the unused allowance
// is not lost), and it must say so in its own words.
//
// Every entry below cites the provider's own documentation. A provider
// with no entry is NOT enabled: the path stays closed for it, and
// nothing is inferred from a provider's silence.
//
// The live-quota specs follow the same rule (see Spec.Rollover): a
// shipped fetcher only redeems a banked remainder into a new window
// when the provider documents that the unused remainder of its window
// carries into the next one. No shipped live provider documents that
// today, so no live spec enables it.

import "strings"

// RolloverFact is one provider's DOCUMENTED rollover rule.
type RolloverFact struct {
	// Provider is the provider id the fact is about.
	Provider string
	// Documented reports that the provider's own documentation states
	// a rollover rule for its windows. A fact without documentation is
	// never acted on.
	Documented bool
	// RestoresAllowance reports that the provider's documentation says
	// the window's allowance is RESTORED IN FULL when the window
	// resets: the spend the old window had charged stops counting and
	// the account starts the new window with the full cap again.
	//
	// This is the rule the router's banked-reset redemption acts on
	// (internal/router): a redeemed banked reset gives the account
	// back what the old window had charged, so the account's rolling
	// 5-hour budget starts the new window fresh.
	RestoresAllowance bool
	// CarriesRemainder reports that the provider's documentation says
	// the UNUSED remainder of a window carries into the next one, ON
	// TOP of the new window's own allowance.
	//
	// This is the rule the live-quota cache's banked-remainder
	// redemption acts on (internal/quota): a banked remainder is added
	// to the new reading's remaining. It is a DIFFERENT rule from
	// RestoresAllowance — a provider can document one without the
	// other — so the two paths never share a flag.
	CarriesRemainder bool
	// Source is the provider's OWN documentation URL.
	Source string
	// Note says what the documentation states.
	Note string
}

// rolloverFacts holds the documented rollover rules, keyed by provider
// id. It is deliberately tiny: a provider is added only with its own
// documentation in hand.
var rolloverFacts = map[string]RolloverFact{
	"claude": {
		Provider:   "claude",
		Documented: true,
		// The provider documents that the five-hour session limit
		// RESETS IN FULL: the account starts the new window with the
		// full allowance again, so the spend the old window had
		// charged stops counting. It does NOT document that the
		// unused remainder carries on top of the fresh allowance, so
		// the live-quota cache's carry stays closed for it.
		RestoresAllowance: true,
		CarriesRemainder:  false,
		Source:            "https://support.claude.com/en/articles/11647753-how-do-usage-and-length-limits-work",
		Note: "Anthropic states that the five-hour session limit \"resets in full\" when the window ends, " +
			"so the window's allowance is restored at the reset and the unused allowance is not lost. " +
			"Anthropic also grants banked limit resets that restore the limit early " +
			"(https://support.claude.com/en/articles/17007452-what-is-a-limit-reset).",
	},
}

// RolloverFactFor returns the documented rollover fact for one
// provider id. The second result is false when the provider has no
// documented fact — the banked-reset path stays closed for it.
func RolloverFactFor(providerID string) (RolloverFact, bool) {
	f, ok := rolloverFacts[strings.ToLower(strings.TrimSpace(providerID))]
	return f, ok
}

// SupportsRollover reports whether the provider's own documentation
// supports the banked-reset redemption path for it: the window's
// allowance is restored in full when the window resets. A provider
// with no documented fact never gets one.
//
// This is the ROUTER's gate (internal/router): a redeemed banked
// reset gives the account back what the old window had charged. The
// live-quota cache's carry is gated separately (see CarriesRollover),
// because "the allowance is restored" and "the remainder carries on
// top" are different rules.
func SupportsRollover(providerID string) bool {
	f, ok := RolloverFactFor(providerID)
	return ok && f.Documented && f.RestoresAllowance
}

// CarriesRollover reports whether the provider's own documentation says
// the UNUSED remainder of a window carries into the next one, on top
// of the new window's own allowance.
//
// This is the LIVE-QUOTA cache's gate (internal/quota): a banked
// remainder is added to the new reading's remaining. No shipped
// live-quota provider documents that rule today, so no live spec
// enables the carry — the flag is DERIVED from the facts, never set
// by hand, so the specs and the documentation cannot drift apart.
func CarriesRollover(providerID string) bool {
	f, ok := RolloverFactFor(providerID)
	return ok && f.Documented && f.CarriesRemainder
}

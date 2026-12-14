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
	// the rule: the window's allowance is restored when the window
	// resets, so the unused remainder is banked and redeemed into the
	// new window instead of being dropped.
	Documented bool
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
		Source:     "https://support.claude.com/en/articles/11647753-how-do-usage-and-length-limits-work",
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
// supports the banked-reset redemption path for it. A provider with no
// documented fact never gets one.
func SupportsRollover(providerID string) bool {
	f, ok := RolloverFactFor(providerID)
	return ok && f.Documented
}

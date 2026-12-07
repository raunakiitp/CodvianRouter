// A15 Phase 4 — the zero-spend guarantee mode.
//
// The mode has one job: a request that names the "zero-spend"
// strategy must not spend money. It reaches that guarantee with two
// INDEPENDENT conditions, and both must hold before a candidate is
// dialled:
//
//  1. A CURATED HARD-STOP FACT says the candidate cannot bill the
//     operator. The fact is about the MODEL (a provider documents a
//     model variant as costing nothing), never about the price: it
//     never ranks, and it never says which candidate is best.
//
//  2. A LIVE quota check confirms, right now, that the provider's
//     free allowance still has capacity. The check reads the
//     provider's own usage / billing endpoint (internal/quota), is
//     cached for a stated TTL, and is served stale-while-revalidate.
//
// The exclusion rule is FAIL-CLOSED:
//
//   - No curated fact for the candidate -> excluded.
//   - The provider publishes no live usage endpoint -> excluded: the
//     remaining quota is unknown, and unknown is never full.
//   - The live check failed, timed out or returned an unreadable
//     payload -> excluded: a failed check is not evidence.
//   - The live check reports no free allowance -> excluded.
//   - The live check reports a free allowance with NO known limit ->
//     excluded: the remaining quota is unknown.
//   - The live check reports a free allowance whose remaining quota
//     is zero -> excluded: the allowance is spent.
//
// When no candidate survives, the request FAILS with a typed error
// (ZeroSpendNoVerifiedCandidateError). It never falls back to a paid
// candidate — that is the guarantee.
package router

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ZeroSpendStrategy is the strategy name of the zero-spend guarantee
// mode. It is selectable wherever a strategy name is (the global
// strategy, a per-chain strategy, a per-request strategy, the
// "auto:<axis>" alias) — no new flag and no new config field.
const ZeroSpendStrategy = "zero-spend"

// ZeroSpendNoVerifiedCandidateError is the typed failure of the
// zero-spend guarantee mode: no candidate in the chain could be
// verified free by a live quota check, so the request was REFUSED
// instead of spending.
//
// It is a policy refusal, not an upstream failure: the server maps it
// to HTTP 402 (Payment Required) like the other money refusals.
type ZeroSpendNoVerifiedCandidateError struct {
	// Candidates is how many candidates were considered.
	Candidates int
	// Reasons names each candidate's exclusion reason, so the route
	// trace and the error text say WHY each candidate was dropped.
	Reasons []string
}

func (e *ZeroSpendNoVerifiedCandidateError) Error() string {
	return fmt.Sprintf(
		"zero-spend guarantee: no candidate could be verified free by a live quota check (%d candidate(s) excluded: %s); the request was refused instead of spending",
		e.Candidates, strings.Join(e.Reasons, "; "))
}

// IsZeroSpendNoVerifiedCandidate reports whether err is (or wraps) a
// ZeroSpendNoVerifiedCandidateError.
func IsZeroSpendNoVerifiedCandidate(err error) bool {
	var ze *ZeroSpendNoVerifiedCandidateError
	return errors.As(err, &ze)
}

// filterZeroSpend keeps only the candidates the verifier confirms are
// free right now, and reports why every other candidate was dropped.
//
// The verifier is Config.ZeroSpendVerifier. With no verifier installed
// EVERY candidate is excluded: the mode cannot prove anything, so it
// proves nothing and spends nothing.
func (e *Engine) filterZeroSpend(ctx context.Context, chain []Attempt) (eligible []Attempt, excluded []Attempt, reasons []string) {
	for _, att := range chain {
		if e.cfg.ZeroSpendVerifier == nil {
			excluded = append(excluded, att)
			reasons = append(reasons, "no zero-spend verifier is installed, so no candidate can be verified free")
			continue
		}
		v, err := e.cfg.ZeroSpendVerifier(ctx, att.ProviderID, att.Model)
		if err != nil {
			excluded = append(excluded, att)
			reasons = append(reasons, "live quota check failed: "+err.Error())
			continue
		}
		if !v.Free || !v.HasQuota || v.Remaining <= 0 {
			excluded = append(excluded, att)
			reason := strings.TrimSpace(v.Reason)
			if reason == "" {
				reason = "the candidate was not verified free by a live quota check"
			}
			reasons = append(reasons, reason)
			continue
		}
		eligible = append(eligible, att)
	}
	return eligible, excluded, reasons
}

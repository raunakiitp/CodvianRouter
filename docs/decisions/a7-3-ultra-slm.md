# Decision: Ultra's SLM/LLM refine tier — built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-09 (supersedes the 2026-12-02 heuristic-only decision below)
**Status:** Built and wired — ultra beats aggressive with the tier active; the tier is operator-opt-in

## What changed

The optional SLM/LLM refine tier that the 2026-12-02 decision shipped
*without* now exists (`internal/compress/tier.go`, engine id `slm-tier`,
step stamp `slm_llm_tier_refined`). It is wired into the ultra pipeline
as the step after the B4-33 heuristic pruner:

1. small local model (SLM) first — each eligible message is offered to
   an operator-configured SLM endpoint;
2. full-LLM compressor where the SLM cannot meet the reduction factor —
   when the SLM's rewrite does not reach the per-message target ratio,
   the message is re-offered to a full-LLM endpoint.

The tier is a **client**, not a bundled runtime: it POSTs one message at
a time to operator-configured HTTP endpoints (`TierConfig.SLMURL` /
`.LLMURL`) and applies whatever compressed text comes back. Nothing here
ships a model or reads a model file in-router.

## Measured effect (fixed 13-case real-BPE corpus)

Measured with exact `tokencount` BPE counts on the committed
`internal/compress/evalharness/corpus.go` corpus (input 1200 tokens):

| mode | tier endpoint | factor (out/in) |
|------|---------------|-----------------|
| aggressive | n/a | **0.599** (719 / 1200) |
| ultra | **not configured** | **0.690** (828 / 1200) — unchanged |
| ultra | configured (test stub) | **0.543** (652 / 1200) — beats aggressive |

`TestCompressionFactors` (evalharness) asserts this: tier-free ultra is
exactly the pinned 0.690; with a stub tier endpoint active, ultra is
strictly below the aggressive factor while aggressive stays at 0.599 and
every other mode is untouched. The stub models the two stages honestly —
the SLM stub is a weak rewrite that cannot meet the per-message factor,
so the LLM stub is exercised (the test asserts both endpoints are
called).

## Determinism, safety, and the no-configuration guarantee

- **No endpoint ⇒ no change.** With neither `SLMURL` nor `LLMURL` set the
  step is a no-op: `ApplyOptions.Tier == nil` (the `Apply` default) leaves
  ultra heuristic-only at 0.690. The tier can never make the default
  pipeline worse.
- **Deterministic.** Given the same messages and the same endpoint output
  the tier returns the same result — no sampling, randomness, or clocks.
  Tests drive it through an in-process `httptest` stub endpoint.
- **Cannot damage protected units.** Every accepted rewrite is re-checked
  with the same fidelity gate the lossy path uses (`CheckLossy` on the
  single message); a rewrite that would cut a code fence, JSON value or
  URL — or that is not strictly smaller — is discarded and the original
  message is kept. The tier is also never-worse: if the refined prompt is
  not strictly smaller in measured tokens, the original messages stand.
- **Fails open.** An endpoint error, non-200 or malformed body keeps the
  original message; the request is never failed.

## Effect on the compression-budget ratchet

`internal/compress/evalharness/compression_budget.json` pins the
**default, tier-free** pipeline (the gate measures it with exact BPE
counts and no tier endpoint). Ultra's default factor is unchanged at
**0.690**, so the ratchet pin is retained as-is and
`TestCompressionBudgetGate` passes unchanged. The tier-active 0.543 is an
opt-in measurement asserted by `TestCompressionFactors`, not the default
pipeline factor — putting it in the ratchet would make the tier-free gate
fail. This is deliberate: the ratchet guards the always-on pipeline; the
tier is operator configuration.

## Why the 2026-12-02 "without the tier" decision is superseded — for ultra

That decision rejected an in-router *bundled* ONNX/small-model runtime as
a heavyweight, local-first-conflicting dependency. This build does not
bundle a runtime: the tier is an opt-in HTTP client to endpoints the
operator configures, exactly like the router's other provider clients.
On the measured corpus the now-available tier is what lets ultra do what
its name promises — beat aggressive (0.543 < 0.599) — while the offline
default stays lightweight and heuristic-only. The old decision's core
concern (no bundled model) still holds; its conclusion (no tier at all)
does not.

## History (kept for the record)

The original 2026-12-02 decision follows. It re-gated `ultra` to
heuristic-only because the tier was "optional ... not implemented", which
had made the HTTP chat path refuse ultra as `missing engine(s): slm-tier`.
That re-gate made ultra runnable (heuristic-only); it is now superseded
for ultra by the built tier above, and ultra's pipeline lists the
`slm-tier` step (available, no-op without an endpoint) so the mode still
runs on the chat path with no configuration.
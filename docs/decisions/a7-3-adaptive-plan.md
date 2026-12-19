# Decision: Adaptive plan (auto-pick squeeze target) stays unwired

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against wiring to a live path (not built, with reason)

## What was decided

The adaptive-plan helpers `PickCheapestFitting` and `AutoTrigger` exist in
`internal/compress/modes.go` and are unit-tested, but they are NOT wired into
a live request path, and the request carries no auto-trigger field. The
old dial/ladder alternatives were removed in the B16 lane (guard-table
invariant fix) in favour of `PickCheapestFitting`. Honest reachability:
`PickCheapestFitting` has a library call site behind
`ApplyWithOptions` opts.UseBudgetDial, but no production request or
config path enables that option today (no schema field, no config
field, neither serving compression path sets it), so the dial is not
reachable from any live request. Keeping both dials for one concern
violated the one-implementation rule, and the removed dial had zero
production callers. Whether this recorded decision closes the B16
escalation-budget item, or the dial must still be wired to a
request/config surface, is the maintainer's open call — not decided
here.

## Why

The HTTP request schema deliberately has no auto-trigger/auto-plan knob:
a caller that wants a squeeze target picks it explicitly via
`compression.mode` + `lossy_max_prompt_tokens` (all seven modes are live
on the HTTP path — A7.1). Auto-selecting a lossy mode without the caller
opting in would silently rewrite their prompt, violating the product's
lossy-opt-in rule. The helpers remain available as a library for a future
operator feature; wiring them now would require a schema change and a
clear opt-in contract that no caller has asked for.

## Effect

`PickCheapestFitting`/`AutoTrigger` are exercised by `compress.Apply` when a
caller opts into the budget dial/auto-trigger (opt-in only via
`ApplyWithOptions`), but no HTTP request can set that option today (no schema
field). The old dial/ladder is gone — removed in the B16 lane. Recorded here,
not silently unwired.

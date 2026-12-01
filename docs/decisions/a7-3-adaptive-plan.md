# Decision: Adaptive plan (auto-pick squeeze target) stays unwired

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against wiring to a live path (not built, with reason)

## What was decided

The adaptive-plan helpers `PickCheapestFitting`, `EscalateFrom` and
`AutoTrigger` exist in `internal/compress/modes.go` and are unit-tested,
but they are NOT wired into a live request path, and the request carries
no auto-trigger field.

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

`PickCheapestFitting`/`EscalateFrom`/`AutoTrigger` are exercised by
`compress.Apply` when a caller opts into the budget dial/auto-trigger, but no
HTTP request can set that option today (no schema field). Recorded here, not
silently unwired.

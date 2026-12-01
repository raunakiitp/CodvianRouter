# Decision: Combo-override plan resolution is not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

The combo-override plan resolution (a catalogue entry that lets a caller
override a combo/fusion/pipeline plan's per-stage compression choice) is
NOT built.

## Why

Combo modes (fusion/pipeline/jev) execute panels through the same
`maybeCompress`/`applyCompression` path as every other request, so a
caller already controls their compression per request via the standard
`compression` body object. A separate combo-override resolution layer
would add a second, parallel way to set the same per-stage options with no
new capability. Zero hits repo-wide for a distinct combo-override resolver
is accurate; the shared per-request compression object is the single,
sufficient control.

## Effect

Combo execution is unchanged; compression control stays on the shared
request object.

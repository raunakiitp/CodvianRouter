# Decision: Stale-read collapsing, live-zone handling and repeated-tool-output collapsing are not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

Three related filters from the sector-typical catalogue are NOT built:

- stale-read collapsing (collapse old read results into a reference),
- live-zone handling (a dedicated recency zone for live/streamed context),
- repeated-tool-output collapsing (collapse repeated identical tool
  outputs into one reference).

## Why

All three collapse *repeated or aged content into a reference marker* —
exactly the job the B4-24 CCR (contextual-compression-retrieval) engine
already does, and the B4-30 session-dedup store does for cross-turn
repeats. Building three more marker engines would duplicate the same
marker discipline with different names for zero measured gain. The CCR
engine and session store are live and wired; the A7.2 factors already
reflect their savings. A dedicated "live-zone" recency carve-out is
likewise redundant with the aging recency window (B4-31) and the
heuristic pruner's pinning, which already protect the recent context.

## Effect

Zero hits repo-wide for each is accurate and deliberate: the markers those
filters would emit are already served by the CCR/session-dedup engines.

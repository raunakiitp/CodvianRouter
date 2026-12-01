# Decision: measured per-mode compression factors replace published planning factors

**Area:** A7 compression (A7.2 measurement)
**Date:** 2026-12-02
**Status:** Decided — all seven named-mode factors are now MEASURED

## What was decided

The `estimatedFactor` values in `internal/compress/modes.go` no longer use
reference-published planning numbers. Every mode's factor is now measured
on the fixed A7.2 corpus (`internal/compress/evalharness/corpus.go`, 13
cases) with real `tokencount` BPE counts. Measured output/input token
ratios (gpt-4o counts):

| mode       | measured factor | input  | output | saved  |
|------------|-----------------|--------|--------|--------|
| off        | 1.000           | 1200   | 1200   | 0      |
| lite       | 0.902           | 1200   | 1082   | 118    |
| standard   | 0.631           | 1200   | 757    | 443    |
| aggressive | 0.599           | 1200   | 719    | 481    |
| ultra      | 0.690           | 1200   | 828    | 372    |
| rtk        | 0.680           | 1200   | 816    | 384    |
| stacked    | 0.677           | 1200   | 812    | 388    |

## Why

The A7.2 requirement is explicit: a ratio without a measurement must be
deleted from docs and code, and the old `estimatedFactor` carried
published-planning values (standard 0.70, aggressive 0.55, ultra 0.40,
rtk 0.85, stacked 0.595) that were never measured. Since the pipeline now
actually runs every mode, each factor is replaceable by a real
measurement, so the planning numbers are deleted and the measured ratios
are published instead.

## How the numbers stay honest

`TestMeasureModeTotalsPinned` (evalharness) re-runs `MeasureMode` over the
committed corpus and fails if any factor drifts by more than 0.0005 — a
pipeline change forces a re-measurement, never a silent keep. The
measurement is deterministic (pure function of model + corpus) and the
harness refuses inflated or estimated counts. `EstimateAfterTokens` is
still labelled a planning estimate (the real fit is proven by running
Apply) but its factor is now measured, not guessed.

## Effect on dial / escalation expectations

Because the measured factors differ from the published ones, the dial and
escalation tests in modes_test.go were updated to the measured behavior
(standard now 6310, aggressive 5990, ultra 6899, rtk 6800, stacked 6770
for a 10000-token prompt). Every assertion was re-derived from a live
probe of the updated estimator, not guessed.

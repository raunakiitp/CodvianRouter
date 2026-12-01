# Decision: Risk gate is not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

The risk gate (a separate check that blocks a request whose compressed
prompt would lose content a caller did not authorise to lose) is NOT built
as a distinct engine.

## Why

The product already enforces this in two existing gates that cover the
same surface: the inflation guard (`internal/compress/inflation.go`)
refuses any transform that does not shrink a prompt, and the fidelity gate
(`internal/compress/fidelity.go`) refuses a transform that amputates a
system prompt or a pinned message. A third standalone "risk gate" would
duplicate the pinning and budget logic those two already owncars. The A7.2
harness also fails loudly on any inflation, so the measured factors
cannot hide a risk-bearing transform.

## Effect

Zero hits for a distinct risk gate is accurate: its job is owned by the
inflation + fidelity gates already wired into Apply.

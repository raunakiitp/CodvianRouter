# Decision: Ultra ships without the optional SLM refine tier

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided — ultra re-gated to heuristic-only

## What was decided

The `ultra` compression mode is shipped **without** its optional
small-local-model (SLM) refine tier. `ModeUltra` is re-gated to
heuristic-only: the lite prefix, the extractive lossy pair, the lossy
headroom tabular engines (Ionizer + Relevance), then the B4-33
heuristic pruner. This makes ultra genuinely runnable on the HTTP chat
path (previously the validator refused it as `missing engine(s): slm-tier`).

## Why

The SLM tier was an optional post-refine step in the sector-typical
design: after heuristic pruning, a small local model rewrites the kept
text toward the budget. Running such a tier in-router means bundling an
ONNX/small-model runtime and shipping a model — a heavyweight dependency
that conflicts with the product's lightweight, local-first stance and
adds a second, opaque lossy step on top of the heuristic cut. The
heuristic pruner is the defining step of ultra and stands alone.

This is a real decision, not a silent omission: `EngineAvailability.SLMTier`
stays `false`, `ResolveMode(ModeUltra)` lists no SLM step, and the
availability table documents the re-gatement. The old code marked the
step "optional ... not implemented" but still listed it in the ultra
pipeline, which made the mode refuse at the HTTP boundary with a
`missing engine(s)` error while the README claimed ultra worked. That
mismatch is closed here: ultra runs for real.

## Effect on user-facing claims

`README` "prompt compression (lite → ultra)" is now true: every named
mode (off/lite/standard/aggressive/ultra/rtk/stacked) runs on the chat
path. Aggressive was made runnable by building the B4-34 extractive
summariser (see `summarizer.go`); ultra by this re-gate.

## Fail-when-removed proof

`TestChatCompletionsEveryModeRunnable` (internal/server) sends an HTTP
chat request with `mode: ultra` and asserts a 200. Reverting the
re-gate (adding the SLM step back) makes the validator refuse ultra as
unavailable and the test fails.

# Decision: Small-model text compressor (ONNX backend) is not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

The small-model text compressor (a small local model, ONNX backend) is
NOT built.

## Why

A small-model refine tier means bundling an ONNX runtime plus a model
artifact into the router — a heavyweight dependency that conflicts with
the product's lightweight, local-first stance consequituity and would add a
second opaque lossy step. The worker pool's fail-open contract
(workerpool.go) was the only place an ONNX worker was ever contemplated;
it documents that no such engine exists in this repo. The
extractive engines (lossless + lossy + caveman + aging + summariser +
heuristic pruning) already cover the compression surface without a model
dependency.

## Effect

`EngineAvailability.SLMTier` stays false; ultra ships re-gated to
heuristic-only (decision a7-3-ultra-slm.md); the worker pool carries the
fail-open contract only.

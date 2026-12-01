# Decision: Vision-image context encoding is not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

The vision-image context encoding engine (turn context into an image for
vision models, with fail-closed safety gates) is NOT built.

## Why

The product targets text-token compression over a corpus of text prompts
(the A7.2 corpus has no image cases, and none of the seven named modes
ever produced an image). Encoding prompt text as an image would require a
rasteriser, an image token budget, and a vision-model round-trip to be
verified — none of which the router ships, and adding them would change
every mode's measured ratio for zero textual win. The modality bridges
(A8.3) already carry real image content when a client sends it; they do
not need a text-to-image compressor.

## Effect

`ResolveMode` and `headroomEngines` list no vision-image step; the mode
pipelines are unchanged; the A7.2 measured factors stand.

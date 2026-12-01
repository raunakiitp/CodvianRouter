# Decision: Image-transport policy, media detection and language detection are not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

Three detection/transport helpers are NOT built in the compress package:

- image-transport policy (a policy for how image content is moved/encoded
  during compression),
- media detection (a detector that classifies a message's media type),
- language detection (a detector that classifies a message's language).

## Why

Compression operates on text tokens; it never rewrites media or images (A7.3
vision-image decision), so an image-transport policy has nothing to govern
inside the compress pipeline. Media content is handled by the modality
bridges (A8.3), which carry real parts end-to-end. Language detection
would only feed a per-language tuning knob; the router's compressors are
language-agnostic (Terse CJK is the only language-specific step, selected
by the caller, not auto-detected), so no auto-detection is needed.

## Effect

Zero equivalents exist and none are added; media transport belongs to the
modality layer, language handling to the caller-selected style.

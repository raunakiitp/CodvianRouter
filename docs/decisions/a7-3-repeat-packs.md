# Decision: Repeat-pattern packs stay at 18 of the sector-typical 56

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided — keep 18 implemented, no further packs now

## What was decided

The RTK repeat-pattern pack library implements **18** packs, not the
sector-typical 56. The count in `internal/compress/rtk.go` is honest and
pinned by `rtk_test.go` (`RTKPackCount() == 18`). The remaining 38 packs
are NOT implemented.

## Why

The 18 implemented packs cover the command outputs a local gateway most
commonly sees (git, docker, node, python, make, and similar). The other 38
(aws, gcloud, kubectl, gradle, turbo, nx, systemctl, terraform, and the
rest) target platform-specific toolsets that are neither measurable on the
A7.2 corpus (which contains none) nor worth 38 hand-tuned pack matchers
until a caller demonstrates a need. Adding packs blindly would bloat the
binary for no measured gain. This decision fixes the target: 18.

## Effect

`RTKPackCount` stays 18 and the honest count stays in sync with the code.
When a concrete caller needs a specific missing pack, that single pack can
be added with its own detection test — the mechanism is already proven.

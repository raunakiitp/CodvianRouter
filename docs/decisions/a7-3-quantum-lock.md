# Decision: Quantum lock (opt-in prefix stabilisation) is not built

**Area:** A7 compression (A7.3 build-or-decide)
**Date:** 2026-12-02
**Status:** Decided against (not built, with reason)

## What was decided

The QuantumLock engine (an opt-in prefix-stabilisation step that keeps a
frozen prefix byte-identical across compressed turns) is NOT built.

## Why

The code in `internal/degrade/cache_aware.go:83-85` already records this
honestly: "QuantumLock ... is NOT built here: no equivalent exists in
this repo." The product's cache-protection is instead owned by the
prefix-freeze observer (`PrefixFreezeChecker`/`FrozenPrefix`, wired into
Apply on both the server and engine paths) which achieves the same
goal — a stable cacheable prefix — without a separate opt-in engine. This
decision record turns the in-code comment into the required formal
decision record.

## Effect

`ResolveMode` and `headroomEngines` list no QuantumLock step; prefix
stabilisation is served by the prefix-freeze seam.

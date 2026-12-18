# F4 duplicate-logic guards: bite evidence

The five consolidated pairs each ship a guard that fails when the duplicate
implementation is reintroduced — including when the reintroduced copy is
byte-identical to the removed body and therefore behaviourally
indistinguishable.

The structural half of each guard lives beside the existing behavioural test:

| Pair | Guard test | What the structural check pins |
|---|---|---|
| DRR | `internal/drr` `TestDRRSingleImplementationGuard` | `quotaShareDRR` / `applyDRR` call `drr.Round`, carry no `unweighted`/`quantum` inline body, no second `Round`-bodied function, no `normalizeShare`/`normalizeQuotaShare` helper outside `internal/drr`. |
| Handoff | `internal/strategy` `TestHandoffRenderingSingleImplementationGuard` | `BuildHandoffText` is a one-line `handoff.Render` delegate; the router adapter calls `handoffpkg.Render` and carries no renderer literals; no other function has the renderer's `NewReplacer` + block markers. |
| Chain-weights | `internal/config` `TestChainWeightsSingleImplementationGuard` | `Config.Validate` delegates to `chainweights.ValidateWeights`; no `allZero` inline block or `chain_weights[...]` error texts outside `internal/chainweights`; strategy side is a one-line delegate. |
| Truncation | `internal/compress` `TestTruncateMiddleSingleBodyGuard` | Both entry points are one-line `truncateMiddleMarker` delegates; no old head/keep body with either marker constant survives. |
| Cache marker | `internal/strategy` `TestCacheAffinityMarkerSingleImplementationGuard` | Strategy delegates to `cache.SupportsPromptCacheMarker`; the old `promptCacheMarkerProviders` map / `normalizeCacheProvider` are gone (including a renamed map copy). |

## Bite procedure and result

For each pair the old inline body was copied back in (or the local map and
normalizer re-added), the guard was run, then the tree was restored and the
guard was run again. Exit codes were taken directly from `go test`, not
through a pipe.

| Pair | duplicate reintroduced | restored |
|---|---|---|
| DRR | exit 1 | exit 0 |
| Handoff | exit 1 | exit 0 |
| Chain-weights | exit 1 | exit 0 |
| Truncation | exit 1 | exit 0 |
| Cache marker | exit 1 | exit 0 |

The bites are reproducible by re-adding the removed body: the guard fails
with a message naming the offending function and pattern. Restoring the
single delegation returns exit 0.

The README package figure (`76` of `79` packages with tests, `6,413`
standard-signature test functions + `1` `TestMain`) is re-measured by
`TestReadmeFigurePin` in `internal/growth`; a stale number fails CI.

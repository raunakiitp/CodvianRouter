# A13 decision records: N2, N4 — and why T2 was never an A13 gap

Status: scoped out (decision records, not implemented).

## D-A13-N2 — Redis tier wraps BoW for durability; no ANN index, no vector search

**Decision.** The Redis tier wraps the existing BoW (bag-of-words) cache for
durability: entries persist across restarts and share the store with the
in-memory tier. It is NOT a vector store, and A13 adds NO ANN (approximate
nearest neighbor) index. Semantic lookup stays BoW-derived (the
recall/precision probe justifying the 0.85 floor vs 0.8 is recorded in
A13-STATE.md, PR #157 row); Redis adds durability only.

**Why not ANN/vector search in Redis.** No Redis search/vector index exists
in the router: no `FT.CREATE`, no vector field, no k-NN query path. Adding
one would be a new storage subsystem with its own capacity, failover, and
consistency story; A13's §7 criteria (a)-(g) do not require it.

**Recorded in code / CI.** `internal/cache/` (Redis tier wiring)
and the live Redis CI job at
`.github/workflows/ci.yml:113-147` (`redis:7.4.2` service,
`CODVIAN_TEST_REDIS_ADDR`, fail-on-skip — see T2 note below).

**Alternatives rejected.** Redis-backed ANN index: out of scope for A13,
unproven durability benefit for a cache layer, and it would change the
store's query contract.

## D-A13-N4 — No cache-warming, pre-computation, or admin backfill in A13

**Decision.** A13 does NOT warm the cache, pre-compute entries, or expose an
admin backfill path. Entries enter the cache only through real request /
relay traffic: the symmetric relay write passively assembles streamed
responses and stores them via `storeMessagesCache`, and truncated /
unknown / error streams are never stored (A13-STATE.md, PR #154 row).
Cache-Control `no-cache` on the relay read path is already live.

**Why.** Warming or backfill would write entries no caller requested —
invented hit potential with no measured savings, and a write path with no
read correlate. An admin backfill endpoint would be a new administration
surface (auth, audit, quota) outside A13 scope. Honest decision: record the
absence rather than ship a no-op warmer that looks like a capability.

## T2 — not an A13 gap (removed from scope-outs)

**Decision.** T2 ("Redis live test in CI") is NOT an A13 scope-out and never
was an A13 gap. The live Redis CI job already exists at
`.github/workflows/ci.yml:113-147` (job `redis`, `redis:7.4.2` service,
`CODVIAN_TEST_REDIS_ADDR: 127.0.0.1:6379`, requires `--- PASS: TestB2RedisLive`
— a skip fails the job, P2-TEST-04). It runs on every PR push. The
`skip-unless-CODVIAN_TEST_REDIS_ADDR` guard applies to local / full-suite
runs only; the live CI job is the gate. T2 is removed from the A13
scope-outs and recorded here honestly.

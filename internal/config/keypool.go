// Key pools (Lane D1): fair-share key pools for exclusive key leasing.
// Administered through /admin/key-pools; stored in the config file and
// synced to the ledger at startup.
//
// A key pool has exactly the quota-pool shape (dimensions, allocations,
// saturation threshold, account count) and the same fair-share
// decision; the families differ in purpose (key leasing vs routing),
// config key, ledger tables and API routes, not in structure. The
// config types are therefore aliases of the quota-pool types so the
// two families share one validation/conversion implementation and
// cannot drift apart.
package config

// KeyPoolDimensionConfig is one (unit x window) axis of a key pool:
// the global pool limit for that unit inside that window. Unit is
// requests | tokens | usd. Window is 5h | hourly | daily | weekly | monthly.
type KeyPoolDimensionConfig = QuotaPoolDimensionConfig

// KeyPoolAllocationConfig is one member key's share of a key pool:
// Weight 0-100 (its share of the pool), an optional absolute Cap
// (CapValue in CapUnit — the cap fires only on dimensions of that unit),
// and Policy hard | soft | burst ("" = hard).
type KeyPoolAllocationConfig = QuotaPoolAllocationConfig

// KeyPoolConfig is one fair-share key pool. SaturationThreshold 0-1
// (0 = the 0.5 default) flips generous mode into strict mode once the
// pool's global usage reaches that fraction of the limit. AccountCount
// is the number of upstream accounts backing the pool.
type KeyPoolConfig = QuotaPoolConfig

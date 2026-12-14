// Key pools (Lane D1): fair-share key pools for exclusive key leasing.
// Administered through /admin/key-pools; stored in the config file and
// synced to the ledger at startup.
package config

// KeyPoolDimensionConfig is one (unit x window) axis of a key pool:
// the global pool limit for that unit inside that window. Unit is
// requests | tokens | usd. Window is 5h | hourly | daily | weekly | monthly.
type KeyPoolDimensionConfig struct {
	Unit   string  `json:"unit"`
	Window string  `json:"window"`
	Limit  float64 `json:"limit"`
}

// KeyPoolAllocationConfig is one member key's share of a key pool:
// Weight 0-100 (its share of the pool), an optional absolute Cap
// (CapValue in CapUnit — the cap fires only on dimensions of that unit),
// and Policy hard | soft | burst ("" = hard).
type KeyPoolAllocationConfig struct {
	KeyID    string   `json:"key_id"`
	Weight   float64  `json:"weight"`
	CapValue *float64 `json:"cap_value,omitempty"`
	CapUnit  string   `json:"cap_unit,omitempty"`
	Policy   string   `json:"policy,omitempty"`
}

// KeyPoolConfig is one fair-share key pool. SaturationThreshold 0-1
// (0 = the 0.5 default) flips generous mode into strict mode once the
// pool's global usage reaches that fraction of the limit. AccountCount
// is the number of upstream accounts backing the pool.
type KeyPoolConfig struct {
	ID                  string                    `json:"id"`
	Name                string                    `json:"name"`
	SaturationThreshold float64                   `json:"saturation_threshold,omitempty"`
	AccountCount        int                       `json:"account_count,omitempty"`
	Dimensions          []KeyPoolDimensionConfig  `json:"dimensions"`
	Allocations         []KeyPoolAllocationConfig `json:"allocations"`
}

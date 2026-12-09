// Key-creation links (parity tracker Area 3, "Key-creation links").
//
// All KeyCreationURL values are per-entry literals on the catalog
// entries themselves (Lane G4). This seed map is retired: every
// provider whose key page was known from the sector baseline
// reference hints has been converted to a per-entry literal, and
// the remaining providers are researched per-provider against
// their own docs.
//
// Source: the sector baseline reference registry authHint fields
// (src/shared/constants/providers/**/*.ts, read 2026-11-19).
// Providers with no key page (local, no-auth, web-cookie) record no
// URL; their IDs and reasons are tracked in the G4 PR.
//
// All() applies this map only where an entry records none; with the
// map empty it is a no-op, kept so the fill site stays in one place.
package catalog

// keyCreationURLs is intentionally empty: every key-creation URL is now
// a per-entry literal on the catalog entry itself.
var keyCreationURLs = map[string]string{}

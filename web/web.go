// Package web embeds the approved Codvian Router dashboard and the
// try-it explorer so the binary serves both with no runtime file
// dependency. The dashboard is the operator UI at GET /dashboard; the
// try-it explorer is a static client at GET /dashboard/tryit that sends
// its requests back to the router it was served from.
//
// Both pages read live feeds (GET /api/providers, GET /dashboard/*); the
// dashboard holds no sample or demo data — every section renders live
// values or an honest empty state. Design source of truth: the dashboard's
// own design tokens in web/index.html (pure black / pure white themes,
// lime palette, borderless curved cards, smooth section transitions, no
// Playground section).
package web

import _ "embed"

// IndexHTML is the dashboard page served at GET /dashboard.
var (
	//go:embed index.html
	IndexHTML []byte

	// TryItHTML is the standalone try-it explorer page served at
	// GET /dashboard/tryit. It is generated from the guard route table
	// (scripts/gen-api-docs.py) and sends its requests only to the
	// router it was served from.
	//go:embed tryit.html
	TryItHTML []byte

	// CatalogAuditJSON is the last committed catalog freshness
	// audit (docs/catalog-audit-<date>.json, produced by
	// `codvian-router catalog audit`), served verbatim by
	// GET /dashboard/catalog-audit. Empty until an audit is run.
	//go:embed catalog-audit.json
	CatalogAuditJSON []byte

	// ReleaseVerifyJSON is the last recorded `release verify`
	// run (docs/release-verify-<date>-snapshot.json, the
	// 267-268 snapshot proof re-run by 289-290), served
	// verbatim by GET /dashboard/release-verify. It records
	// the verified tag, archive/SBOM counts and bundle status
	// of that run only — never a prediction about the next
	// release, and never an invented pass. Empty until a run
	// is recorded.
	//go:embed release-verify.json
	ReleaseVerifyJSON []byte
)

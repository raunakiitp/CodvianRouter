// Tests for the embedded dashboard/try-it assets. The binary serves
// these bytes verbatim (GET /dashboard, GET /dashboard/tryit and the
// two embedded audit/verify snapshots), so the embed must always be a
// real, non-empty asset: an empty embed would serve a blank operator
// UI with a 200 status.
package web

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestIndexHTMLDashboardAsset pins the embedded dashboard page: a real
// HTML document that names the product and references the live
// provider feed the page renders (no sample data, per the package
// contract).
func TestIndexHTMLDashboardAsset(t *testing.T) {
	if len(IndexHTML) == 0 {
		t.Fatal("IndexHTML embed is empty — the dashboard asset is missing")
	}
	if !bytes.Contains(IndexHTML, []byte("Codvian Router")) {
		t.Error("IndexHTML does not name Codvian Router")
	}
	if !bytes.Contains(IndexHTML, []byte("/api/providers")) {
		t.Error("IndexHTML does not reference the live /api/providers feed")
	}
	lower := strings.ToLower(string(IndexHTML))
	if !strings.Contains(lower, "<!doctype html") && !strings.Contains(lower, "<html") {
		t.Errorf("IndexHTML is not an HTML document; head = %q", IndexHTML[:min(80, len(IndexHTML))])
	}
	if len(IndexHTML) < 1024 {
		t.Errorf("IndexHTML is only %d bytes — a stub, not the dashboard", len(IndexHTML))
	}
}

// TestTryItHTMLAsset pins the embedded try-it explorer page: a
// distinct, real HTML document (not a copy of the dashboard and not a
// stub).
func TestTryItHTMLAsset(t *testing.T) {
	if len(TryItHTML) == 0 {
		t.Fatal("TryItHTML embed is empty — the try-it asset is missing")
	}
	lower := strings.ToLower(string(TryItHTML))
	if !strings.Contains(lower, "<!doctype html") && !strings.Contains(lower, "<html") {
		t.Errorf("TryItHTML is not an HTML document; head = %q", TryItHTML[:min(80, len(TryItHTML))])
	}
	if len(TryItHTML) < 1024 {
		t.Errorf("TryItHTML is only %d bytes — a stub, not the explorer", len(TryItHTML))
	}
	if bytes.Equal(IndexHTML, TryItHTML) {
		t.Error("TryItHTML is identical to IndexHTML — the two served pages collapsed into one asset")
	}
}

// TestCatalogAuditJSONEmbedWellFormed: the catalog-freshness snapshot
// served at GET /dashboard/catalog-audit must be valid JSON — a
// malformed embed would send broken bytes to the operator UI. The
// exact audit contents are regenerateable, so only well-formedness
// and object shape are pinned here.
func TestCatalogAuditJSONEmbedWellFormed(t *testing.T) {
	if len(CatalogAuditJSON) == 0 {
		t.Fatal("CatalogAuditJSON embed is empty — no committed catalog audit")
	}
	var doc map[string]any
	if err := json.Unmarshal(CatalogAuditJSON, &doc); err != nil {
		t.Fatalf("CatalogAuditJSON is not valid JSON: %v", err)
	}
	if doc == nil {
		t.Fatal("CatalogAuditJSON unmarshalled to nil — not a JSON object")
	}
}

// TestReleaseVerifyJSONEmbedWellFormed: the release-verify snapshot
// served at GET /dashboard/release-verify must be valid JSON — it is
// the honest record of one release-verify run.
func TestReleaseVerifyJSONEmbedWellFormed(t *testing.T) {
	if len(ReleaseVerifyJSON) == 0 {
		t.Fatal("ReleaseVerifyJSON embed is empty — no committed release-verify record")
	}
	var doc map[string]any
	if err := json.Unmarshal(ReleaseVerifyJSON, &doc); err != nil {
		t.Fatalf("ReleaseVerifyJSON is not valid JSON: %v", err)
	}
	if doc == nil {
		t.Fatal("ReleaseVerifyJSON unmarshalled to nil — not a JSON object")
	}
}

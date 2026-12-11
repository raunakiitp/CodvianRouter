// Package providerref renders the generated provider reference
// (docs/PROVIDERS.md) from the live catalog registry (internal/catalog).
//
// The file is GENERATED, never hand-written: every row comes from
// catalog.All() at generation time — one row per live provider with its
// ID, category, default-surface auth kind, first recorded base URL (or
// an em-dash when the catalog records none), static-models status, and
// the verification label stating how the entry's facts were
// established. Nothing is invented here: an unknown base URL is the
// em-dash cell, never a guessed URL, and a base URL taken from
// reference metadata is shown with its reference label, never promoted
// to verified.
//
// scripts/gen-provider-reference.go is the thin CLI over Write, and
// TestProviderReferenceInSync keeps the committed file in lock-step
// with the catalog: any catalog change that is not regenerated fails
// the test. Write refuses to report success when the on-disk table row
// count differs from the live provider count — the same count the
// release checklist greps for (`grep -c '^| ' docs/PROVIDERS.md`).
package providerref

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/catalog"
)

// DefaultPath is where the generated provider reference lives,
// relative to the repository root.
const DefaultPath = "docs/PROVIDERS.md"

// unknownCell marks a fact the catalog does not record. The honesty
// rule: an unknown value is this dash, never an invented URL.
const unknownCell = "—"

// rowPrefix is what every table data row starts with. The release
// checklist counts rows with `grep -c '^| '` — the header and the
// separator are written WITHOUT the pipe-space prefix on purpose so
// the grep count equals the live provider count exactly.
const rowPrefix = "| "

// Render builds the full docs/PROVIDERS.md content from the given live
// catalog entries. Rows are sorted by provider ID so repeated runs over
// an unchanged catalog produce byte-identical output. It errors if the
// rendered row count does not match the given live catalog.
func Render(all []catalog.Provider) (string, error) {
	provs := make([]catalog.Provider, len(all))
	copy(provs, all)
	sort.Slice(provs, func(i, j int) bool { return provs[i].ID < provs[j].ID })

	byVerif := map[catalog.VerificationStatus]int{}
	for _, p := range provs {
		byVerif[p.Verification]++
	}

	var b strings.Builder
	writePreamble(&b, provs, byVerif)
	b.WriteString("|ID|Category|Auth (default surface)|Base URL|Models|Verification|\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	for _, p := range provs {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
			p.ID, p.Category, authLabel(p), baseURLCell(p), modelsCell(p), p.Verification)
	}

	out := b.String()
	if got := countRows(out); got != len(provs) {
		return "", fmt.Errorf("providerref: rendered %d table rows but the live catalog has %d providers — refusing to produce a reference that disagrees with the catalog", got, len(provs))
	}
	return out, nil
}

// Write renders the reference and writes it to path, then re-reads the
// file and verifies the on-disk row count equals the live provider
// count. It returns the row count. A half-generated or truncated file
// can never pass this check.
func Write(path string, all []catalog.Provider) (int, error) {
	content, err := Render(all)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return 0, fmt.Errorf("providerref: writing %s: %w", path, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("providerref: re-reading %s after write: %w", path, err)
	}
	got := countRows(string(raw))
	if got != len(all) {
		return 0, fmt.Errorf("providerref: %s has %d table rows but the live catalog has %d providers — the generated reference is out of sync with the catalog, refusing to report success", path, got, len(all))
	}
	return got, nil
}

// writePreamble writes the generated-file banner and the honesty
// notes. The counts it prints are re-measured from the entries passed
// in — never carried forward from a previous generation.
func writePreamble(b *strings.Builder, provs []catalog.Provider, byVerif map[catalog.VerificationStatus]int) {
	lines := []string{
		"# Codvian Router — provider reference",
		"",
		"<!-- GENERATED FILE — do not edit by hand. Regenerate with:",
		"     go run scripts/gen-provider-reference.go",
		"     (or `bash scripts/refresh-readme.sh` at release time).",
		"     Any hand edit is overwritten and fails TestProviderReferenceInSync. -->",
		"",
		"This reference is generated from the live catalog registry",
		"(`internal/catalog`) at generation time — one row per provider the",
		"catalog currently serves, re-measured on every run. The table below",
		fmt.Sprintf("had **%d rows** when it was generated.", len(provs)),
		"",
		"Every fact in a row comes from the catalog entry itself:",
		"",
		"- **Base URL** is the provider's first recorded base URL. When the",
		"  catalog records none, the cell is an em-dash (`" + unknownCell + "`) — a base",
		"  URL is never invented. Entries whose provider documents the base",
		"  with a placeholder (`{resource}`, `{LOCATION}`) show the template",
		"  exactly as recorded.",
		"- **Auth (default surface)** is the auth kind the catalog resolves",
		"  for the provider's default surface. Auth is resolved per",
		"  (provider, endpoint): a provider can demand a different header on",
		"  another surface than the one shown here.",
		"- **Models** says whether the catalog carries a static model list",
		"  for the provider (`static (N models)`). Without one, models are",
		"  discovered from the live `/v1/models` probe when the provider is",
		"  added — a model list is never guessed.",
		"- **Verification** is the catalog's honesty label, verbatim: how",
		"  the entry's facts were established. Rows are never promoted by a",
		"  rewrite; only a research pass against the provider's own",
		"  documentation is.",
		"",
		"Verification labels in this snapshot (re-measured at generation time):",
		"",
	}
	for _, s := range []struct {
		status catalog.VerificationStatus
		note   string
	}{
		{catalog.VerificationDocs, "base URL, auth scheme and free-tier facts checked against the provider's own official documentation."},
		{catalog.VerificationReference, "taken from reference metadata; base URL and auth are NOT independently verified. Treat these rows as leads, not verified facts."},
		{catalog.VerificationUnverified, "name only — must never be routed to."},
	} {
		lines = append(lines, fmt.Sprintf("- `%s`: **%d** entries — %s", s.status, byVerif[s.status], s.note))
	}
	lines = append(lines,
		"",
		"Notes:",
		"",
		"- Retired providers are excluded by design: the live catalog drops",
		"  entries whose public inference API is discontinued, so this",
		"  reference never lists a dead upstream.",
		"- The catalog is not a coverage ceiling: any provider can be added",
		"  as a custom provider (any base URL + key), so coverage is never",
		"  capped by this list.",
		"- The committed file must stay in lock-step with the catalog:",
		"  `TestProviderReferenceInSync` regenerates it and fails on any",
		"  diff.",
		"",
	)
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\n")
	}
}

// authLabel renders the default surface's auth kind. Exchange and OAuth
// kinds carry the catalog-recorded exchange sub-kind in parentheses —
// also a catalog fact, never a guess.
func authLabel(p catalog.Provider) string {
	ea := p.DefaultEndpointAuth()
	kind := string(ea.AuthKind)
	if kind == "" {
		kind = string(p.DefaultAuthKind())
	}
	if (ea.AuthKind == catalog.AuthExchange || ea.AuthKind == catalog.AuthOAuth) && ea.Exchange != nil && ea.Exchange.Kind != "" {
		return fmt.Sprintf("%s (%s)", kind, ea.Exchange.Kind)
	}
	return kind
}

// baseURLCell renders the provider's first recorded base URL, or the
// em-dash when the catalog records none.
func baseURLCell(p catalog.Provider) string {
	if len(p.BaseURLs) == 0 || strings.TrimSpace(p.BaseURLs[0]) == "" {
		return unknownCell
	}
	return strings.TrimSpace(p.BaseURLs[0])
}

// modelsCell renders the static-models status: the catalog's static
// list size when one is recorded, otherwise the live-discovery note.
func modelsCell(p catalog.Provider) string {
	if n := len(p.Models); n > 0 {
		return fmt.Sprintf("static (%d models)", n)
	}
	return "none (live /v1/models at add)"
}

// countRows counts lines starting with the pipe-space data-row prefix —
// the same count `grep -c '^| '` produces on the written file.
func countRows(content string) int {
	n := 0
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, rowPrefix) {
			n++
		}
	}
	return n
}

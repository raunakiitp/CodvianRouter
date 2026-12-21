package catalog

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestReadmeCatalogSectionMatchesLiveCatalog is a docs-sync gate: every
// number in README.md's "Provider catalog" table, the architecture
// diagram's catalog-entry count, the base-URL split, and the two
// metadata-only prose mentions are re-measured from the live catalog
// (internal/catalog.All()) and the test fails when they drift, so a
// catalog fill that forgets README fails the build instead of
// silently shipping stale counts.
func TestReadmeCatalogSectionMatchesLiveCatalog(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	text := string(raw)

	start := strings.Index(text, "## Provider catalog")
	if start < 0 {
		t.Fatalf("README.md has no Provider catalog section")
	}
	rest := text[start:]
	end := strings.Index(rest, "\n## ")
	if end < 0 {
		end = len(rest)
	}
	section := rest[:end]

	all := All()
	cov := BaseURLCoverageOf(all)
	ver := CountByVerification()[VerificationDocs]

	type check struct {
		row  string
		got  int
		want int
		what string
	}
	var bad []check

	intRow := func(re *regexp.Regexp, name string, want int) {
		m := re.FindStringSubmatch(section)
		if m == nil {
			bad = append(bad, check{row: name, what: "not found in README catalog table"})
			return
		}
		got, err := strconv.Atoi(m[1])
		if err != nil {
			bad = append(bad, check{row: name, what: "unparseable count " + m[1]})
			return
		}
		if got != want {
			bad = append(bad, check{row: name, got: got, want: want})
		}
	}

	intRow(regexp.MustCompile(`(?m)^\| Active catalog entries \| \*\*(\d+)\*\*`), "Active catalog entries", len(all))
	intRow(regexp.MustCompile(`(?m)^\| With a base URL the router can call \| \*\*(\d+)\*\*`), "With a base URL", cov.WithBaseURL)
	intRow(regexp.MustCompile(`(?m)^\| Metadata-only \(no base URL\) \| \*\*(\d+)\*\*`), "Metadata-only", cov.Total-cov.WithBaseURL)
	intRow(regexp.MustCompile(`(?m)^\| Docs-verified \| \*\*(\d+)\*\*`), "Docs-verified", ver)

	// By category row: "api-key 514 · oauth 31 · ...", README order.
	catRe := regexp.MustCompile(`(?m)^\| By category \| (.+) \|`)
	m := catRe.FindStringSubmatch(section)
	order := []string{"api-key", "oauth", "web-cookie", "search", "local", "audio", "no-auth", "cloud-agent", "upstream-proxy"}
	want := map[string]int{}
	for _, p := range all {
		want[string(p.Category)]++
	}
	if m == nil {
		bad = append(bad, check{row: "By category", what: "not found in README catalog table"})
	} else {
		parts := strings.Split(m[1], "·")
		if len(parts) != len(order) {
			bad = append(bad, check{row: "By category", what: fmt.Sprintf("%d category cells, want %d", len(parts), len(order))})
		}
		for i, part := range parts {
			if i >= len(order) {
				break
			}
			kv := strings.TrimSpace(part)
			space := strings.Index(kv, " ")
			if space < 0 {
				bad = append(bad, check{row: fmt.Sprintf("By category %s", order[i]), what: "unparseable cell " + kv})
				continue
			}
			got, err := strconv.Atoi(kv[space+1:])
			if err != nil {
				bad = append(bad, check{row: fmt.Sprintf("By category %s", order[i]), what: "unparseable count " + kv[space+1:]})
				continue
			}
			if got != want[order[i]] {
				bad = append(bad, check{row: fmt.Sprintf("By category %s", order[i]), got: got, want: want[order[i]]})
			}
		}
	}

	// The architecture diagram's P3 node and the base-URL split are
	// separate mentions of the same live numbers; pin them so a
	// diagram-only or split-only edit cannot slip through.
	diagramRe := regexp.MustCompile(`(?m)^\s*R --> P3\[Provider C / (\d[\d,]*) catalog entries\]`)
	if m := diagramRe.FindStringSubmatch(text); m != nil {
		got, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		if err != nil {
			bad = append(bad, check{row: "Architecture diagram", what: "unparseable count " + m[1]})
		} else if got != len(all) {
			bad = append(bad, check{row: "Architecture diagram", got: got, want: len(all)})
		}
	} else {
		bad = append(bad, check{row: "Architecture diagram", what: "P3 catalog-entry count not found"})
	}

	splitRe := regexp.MustCompile(`(?m)^\| With a base URL the router can call \| \*\*(\d[\d,]*)\*\* \((\d[\d,]*) routable \+ (\d[\d,]*) template-only\)`)
	if m := splitRe.FindStringSubmatch(text); m != nil {
		routable, err1 := strconv.Atoi(strings.ReplaceAll(m[2], ",", ""))
		template, err2 := strconv.Atoi(strings.ReplaceAll(m[3], ",", ""))
		if err1 != nil || err2 != nil {
			bad = append(bad, check{row: "With a base URL split", what: "unparseable split"})
		} else if routable != cov.Routable || template != cov.TemplateOnly {
			bad = append(bad, check{row: "With a base URL split", what: fmt.Sprintf("README says %d routable + %d template-only, live catalog has %d + %d", routable, template, cov.Routable, cov.TemplateOnly)})
		}
	} else {
		bad = append(bad, check{row: "With a base URL split", what: "split parenthetical not found"})
	}

	// The two prose mentions of the metadata-only count must agree with
	// the table and the live catalog.
	for _, pattern := range []string{
		`\| Metadata only \| (\d[\d,]*) catalog entries without a base URL`,
		`- (\d[\d,]*) catalog entries are metadata only`,
	} {
		m := regexp.MustCompile(pattern).FindStringSubmatch(text)
		if m == nil {
			bad = append(bad, check{row: "Metadata-only prose", what: "span not found (" + pattern + ")"})
			continue
		}
		got, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		if err != nil {
			bad = append(bad, check{row: "Metadata-only prose", what: "unparseable count " + m[1]})
			continue
		}
		if got != cov.Total-cov.WithBaseURL {
			bad = append(bad, check{row: "Metadata-only prose", got: got, want: cov.Total - cov.WithBaseURL})
		}
	}

	if len(bad) > 0 {
		var b strings.Builder
		fmt.Fprintln(&b, "README.md catalog figures disagree with the live catalog:")
		for _, c := range bad {
			if c.what != "" {
				fmt.Fprintf(&b, "  - %s: %s\n", c.row, c.what)
			} else {
				fmt.Fprintf(&b, "  - %s: README says %d, live catalog has %d\n", c.row, c.got, c.want)
			}
		}
		t.Errorf("%s", b.String())
	}
}

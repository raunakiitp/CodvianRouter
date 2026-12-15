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
// number in README.md's "Provider catalog" table is re-measured from the
// live catalog (internal/catalog.All()) and the test fails when they
// drift, so a catalog fill that forgets README fails the build instead
// of silently shipping stale counts.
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

	if len(bad) > 0 {
		var b strings.Builder
		fmt.Fprintln(&b, "README.md Provider catalog table disagrees with the live catalog:")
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

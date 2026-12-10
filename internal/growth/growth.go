// Package growth measures Codvian Router's growth figures and owns the
// growth table in README.md.
//
// Every number in the table is RE-MEASURED from the live tree at the
// moment the table is written — never copied from prose, docs, or an
// earlier row, and never back-filled with a guess. The providers and
// models counts come from the live catalog registry (internal/catalog,
// the same models.dev-sourced model data the 1,000-request cost
// benchmark prices from), the strategies count from the strategies
// registered in internal/strategy, and the routes count from the guard
// route table in internal/server/guard.go.
//
// When the tree carries no model data at all, the Models cell shows an
// em dash — an honest "none measured", never a zero dressed up as a
// measurement.
package growth

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/catalog"
	"github.com/raunakiitp/codvian-router/internal/strategy"
)

// EmDash is the cell rendered when the live tree has no data for a
// column. It is deliberately not "0": an absent measurement is unknown,
// not a measured zero.
const EmDash = "—"

// SectionHeading is the README heading that owns the growth table.
const SectionHeading = "## Growth by release"

// Row is one release's measured growth figures.
type Row struct {
	// Label is the release label — a git tag, or "main" for untagged main.
	Label string
	// Date is the day the row's figures were measured, YYYY-MM-DD.
	Date string
	// Providers is the number of entries in the live catalog registry.
	Providers int
	// Models is the number of distinct model ids in the catalog's model
	// data. It is only meaningful when HasModels is true.
	Models int
	// HasModels reports whether the tree carries any model data. When
	// false the Models cell is EmDash.
	HasModels bool
	// Strategies is the number of registered routing strategies.
	Strategies int
	// Routes is the number of guard route table entries.
	Routes int
}

// ModelsCell renders the Models column: the measured count, or an em
// dash when the tree carries no model data.
func (r Row) ModelsCell() string {
	if !r.HasModels {
		return EmDash
	}
	return strconv.Itoa(r.Models)
}

// Cells renders the row's table cells in column order.
func (r Row) Cells() []string {
	return []string{
		fmt.Sprintf("%s (%s)", r.Label, r.Date),
		strconv.Itoa(r.Providers),
		r.ModelsCell(),
		strconv.Itoa(r.Strategies),
		strconv.Itoa(r.Routes),
	}
}

// LiveRow measures the current tree and returns a row labelled label,
// dated today.
func LiveRow(label string) (Row, error) {
	routes, err := CountRoutes()
	if err != nil {
		return Row{}, err
	}
	models, hasModels := CountModels()
	return Row{
		Label:      label,
		Date:       time.Now().Format("2006-01-02"),
		Providers:  len(catalog.All()),
		Models:     models,
		HasModels:  hasModels,
		Strategies: len(strategy.All),
		Routes:     routes,
	}, nil
}

// CountModels returns the number of distinct model ids across the live
// catalog's static model lists, and whether the tree carries any model
// data at all.
func CountModels() (int, bool) {
	seen := map[string]struct{}{}
	for _, p := range catalog.All() {
		for _, m := range p.StaticModels() {
			seen[m] = struct{}{}
		}
	}
	return len(seen), len(seen) > 0
}

// CountRoutes counts the route entries in the guard route table — the
// `Method:` rows of internal/server/guard.go, the single source the
// server's guard classification reads.
func CountRoutes() (int, error) {
	b, err := os.ReadFile(sourceFile("..", "server", "guard.go"))
	if err != nil {
		return 0, fmt.Errorf("growth: read guard route table: %w", err)
	}
	return strings.Count(string(b), "Method:"), nil
}

// ReadmePath is the repository README, resolved from this package's own
// source location so it works under both `go test` and `go run`.
func ReadmePath() string {
	return sourceFile("..", "..", "README.md")
}

// sourceFile resolves a path relative to this package's source
// directory. runtime.Caller is used so the path is correct regardless
// of the caller's working directory.
func sourceFile(parts ...string) string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return filepath.Join(parts...)
	}
	all := append([]string{filepath.Dir(file)}, parts...)
	return filepath.Join(all...)
}

// UpdateReadme rewrites README.md's growth table: the row labelled
// label is refreshed in place with freshly measured figures, or
// appended as a new row after the last table row when no row with that
// label exists yet. Other rows are never touched and never back-filled.
func UpdateReadme(label string) error {
	raw, err := os.ReadFile(ReadmePath())
	if err != nil {
		return fmt.Errorf("growth: read README: %w", err)
	}
	row, err := LiveRow(label)
	if err != nil {
		return err
	}
	out, err := rewriteTable(string(raw), row)
	if err != nil {
		return err
	}
	return os.WriteFile(ReadmePath(), []byte(out), 0o644)
}

// rewriteTable returns text with the growth table's row for row.Label
// refreshed, or row appended when the label is new. Line endings are
// preserved.
func rewriteTable(text string, row Row) (string, error) {
	crlf := strings.Contains(text, "\r\n")
	lines := strings.Split(text, "\n")

	sec := -1
	for i, ln := range lines {
		if strings.TrimRight(ln, "\r") == SectionHeading {
			sec = i
			break
		}
	}
	if sec < 0 {
		return "", fmt.Errorf("growth: README has no %q section", SectionHeading)
	}
	end := len(lines)
	for i := sec + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimRight(lines[i], "\r"), "## ") {
			end = i
			break
		}
	}

	header := -1
	for i := sec + 1; i < end; i++ {
		t := strings.TrimRight(lines[i], "\r")
		if isTableRow(t) && strings.Contains(t, "Release") && strings.Contains(t, "Providers") {
			header = i
			break
		}
	}
	if header < 0 {
		return "", fmt.Errorf("growth: README growth section has no table header")
	}

	lastData := -1
	target := -1
	sep := header + 1
	for i := header + 1; i < end; i++ {
		t := strings.TrimRight(lines[i], "\r")
		if !isTableRow(t) {
			continue
		}
		if isTableSeparator(t) {
			sep = i
			continue
		}
		lastData = i
		r, err := parseCells(t)
		if err != nil {
			return "", fmt.Errorf("growth: README growth row %d: %w", i+1, err)
		}
		if r.Label == row.Label {
			target = i
		}
	}

	newLine := formatRow(row)
	if crlf {
		newLine += "\r"
	}
	switch {
	case target >= 0:
		lines[target] = newLine
	case lastData >= 0:
		lines = insertAfter(lines, lastData, newLine)
	default:
		lines = insertAfter(lines, sep, newLine)
	}
	return strings.Join(lines, "\n"), nil
}

func insertAfter(lines []string, i int, line string) []string {
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:i+1]...)
	out = append(out, line)
	out = append(out, lines[i+1:]...)
	return out
}

// ParseTable returns the data rows of README's growth table in file
// order. It fails when the section or its table is absent, so a
// removed section cannot pass silently.
func ParseTable(text string) ([]Row, error) {
	lines := strings.Split(text, "\n")
	sec := -1
	for i, ln := range lines {
		if strings.TrimRight(ln, "\r") == SectionHeading {
			sec = i
			break
		}
	}
	if sec < 0 {
		return nil, fmt.Errorf("growth: README has no %q section", SectionHeading)
	}
	var rows []Row
	headerSeen := false
	for i := sec + 1; i < len(lines); i++ {
		t := strings.TrimRight(lines[i], "\r")
		if strings.HasPrefix(t, "## ") {
			break
		}
		if !isTableRow(t) || isTableSeparator(t) {
			continue
		}
		if !headerSeen {
			if strings.Contains(t, "Release") && strings.Contains(t, "Providers") {
				headerSeen = true
			}
			continue
		}
		r, err := parseCells(t)
		if err != nil {
			return nil, fmt.Errorf("growth: README growth row %d: %w", i+1, err)
		}
		rows = append(rows, r)
	}
	if !headerSeen {
		return nil, fmt.Errorf("growth: README growth section has no table header")
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("growth: README growth table has no data rows")
	}
	return rows, nil
}

func isTableRow(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "|")
}

func isTableSeparator(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "|") {
		return false
	}
	for _, c := range t {
		if c != '|' && c != '-' && c != ':' && c != ' ' {
			return false
		}
	}
	return strings.Contains(t, "-")
}

func formatRow(r Row) string {
	return "| " + strings.Join(r.Cells(), " | ") + " |"
}

func parseCells(line string) (Row, error) {
	parts := strings.Split(strings.TrimSpace(line), "|")
	if len(parts) < 3 {
		return Row{}, fmt.Errorf("row %q has no cells", line)
	}
	cells := make([]string, 0, len(parts)-2)
	for _, p := range parts[1 : len(parts)-1] {
		cells = append(cells, strings.TrimSpace(p))
	}
	if len(cells) != 5 {
		return Row{}, fmt.Errorf("row %q has %d cells, want 5", line, len(cells))
	}
	label, date := splitLabelDate(cells[0])
	providers, err := strconv.Atoi(cells[1])
	if err != nil {
		return Row{}, fmt.Errorf("providers cell %q: %w", cells[1], err)
	}
	r := Row{Label: label, Date: date, Providers: providers}
	if cells[2] == EmDash {
		r.HasModels = false
	} else {
		models, err := strconv.Atoi(cells[2])
		if err != nil {
			return Row{}, fmt.Errorf("models cell %q: %w", cells[2], err)
		}
		r.Models, r.HasModels = models, true
	}
	strategies, err := strconv.Atoi(cells[3])
	if err != nil {
		return Row{}, fmt.Errorf("strategies cell %q: %w", cells[3], err)
	}
	routes, err := strconv.Atoi(cells[4])
	if err != nil {
		return Row{}, fmt.Errorf("routes cell %q: %w", cells[4], err)
	}
	r.Strategies, r.Routes = strategies, routes
	return r, nil
}

// splitLabelDate splits a Release cell like "main (2026-12-11)" into
// its label and date.
func splitLabelDate(cell string) (label, date string) {
	if open := strings.Index(cell, "("); open >= 0 {
		if close := strings.Index(cell[open:], ")"); close >= 0 {
			return strings.TrimSpace(cell[:open]), strings.TrimSpace(cell[open+1 : open+close])
		}
	}
	return strings.TrimSpace(cell), ""
}

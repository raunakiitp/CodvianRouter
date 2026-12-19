package server

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestReadmeRegisteredRouteCountPinned pins the README's API-surface
// figures — total registered routes, the per-method split and the
// per-tier split — to the guard route table, the single source of
// truth for the API surface. The README line rotted once already
// (404 advertised against 436 live routes), so every number in the
// sentence is checked against the live table rather than a
// hardcoded expectation.
func TestReadmeRegisteredRouteCountPinned(t *testing.T) {
	readme := readRepoFile(t, "README.md")

	table := RouteTable()
	if len(table) == 0 {
		t.Fatal("guard route table is empty: the README figure cannot be pinned")
	}
	byMethod := map[string]int{}
	byTier := map[GuardTier]int{}
	for _, r := range table {
		byMethod[r.Method]++
		byTier[r.Tier]++
	}

	re := regexp.MustCompile(`\*\*([0-9][0-9,]*) registered routes\*\* \(([0-9]+) GET · ([0-9]+) POST · ([0-9]+) DELETE · ([0-9]+) PATCH ·\s*([0-9]+) PUT\), tiered as ([0-9]+) local-only, ([0-9]+) always-protected and ([0-9]+) management`)
	m := re.FindStringSubmatch(readme)
	if m == nil {
		t.Fatalf("README.md does not state the route surface as **N registered routes** (G GET · P POST · D DELETE · PA PATCH · PU PUT), tiered as L local-only, A always-protected and M management")
	}
	num := func(s string) int {
		n, err := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
		if err != nil {
			t.Fatalf("README.md route figure %q is not a number", s)
		}
		return n
	}
	if got := num(m[1]); got != len(table) {
		t.Errorf("README.md advertises %d registered routes, but the guard route table has %d", got, len(table))
	}
	methods := []struct {
		name string
		got  int
	}{
		{"GET", num(m[2])},
		{"POST", num(m[3])},
		{"DELETE", num(m[4])},
		{"PATCH", num(m[5])},
		{"PUT", num(m[6])},
	}
	for _, mm := range methods {
		if mm.got != byMethod[mm.name] {
			t.Errorf("README.md says %d %s routes, but the guard route table has %d", mm.got, mm.name, byMethod[mm.name])
		}
	}
	tiers := []struct {
		name string
		tier GuardTier
		got  int
	}{
		{"local-only", TierLocalOnly, num(m[7])},
		{"always-protected", TierAlwaysProtected, num(m[8])},
		{"management", TierManagement, num(m[9])},
	}
	for _, tt := range tiers {
		if tt.got != byTier[tt.tier] {
			t.Errorf("README.md says %d %s routes, but the guard route table has %d", tt.got, tt.name, byTier[tt.tier])
		}
	}
}

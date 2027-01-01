package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestCIShardPackageCoverage pins the unit-shard split in
// .github/workflows/ci.yml to the real package set: every `go list ./...`
// package directory must appear in exactly one unit-shard-N job's package
// list, with no package listed twice and no package missing. Without this
// gate the eight shards could silently drift — a package dropped from the
// split would stop being tested while CI stayed green.
//
// The workflow file is the single source of truth: the test reads the
// package arguments straight out of each shard's `run: go test ...` line.
func TestCIShardPackageCoverage(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("reading .github/workflows/ci.yml: %v", err)
	}

	shards := parseShardPackages(t, string(raw))
	if len(shards) != 8 {
		t.Fatalf("want 8 unit-shard jobs, found %d: %v", len(shards), sortedKeys(shards))
	}
	for i := 1; i <= 8; i++ {
		name := "unit-shard-" + itoa(i)
		if _, ok := shards[name]; !ok {
			t.Errorf("workflow is missing job %s", name)
		}
	}

	// No overlap: every package appears in exactly one shard.
	owner := map[string]string{}
	for name, pkgs := range shards {
		seen := map[string]bool{}
		for _, p := range pkgs {
			if seen[p] {
				t.Errorf("shard %s lists %s more than once", name, p)
			}
			seen[p] = true
			if prev, ok := owner[p]; ok {
				t.Errorf("package %s is in two shards: %s and %s", p, prev, name)
			}
			owner[p] = name
		}
	}

	// Quarantine isolation: every shard must splice in
	// scripts/quarantine-skip.sh so a listed test never runs in a shard
	// (the flaky-quarantine job runs it separately, 10x in isolation).
	commands := shardRunCommands(t, string(raw))
	for i := 1; i <= 8; i++ {
		name := "unit-shard-" + itoa(i)
		cmd, ok := commands[name]
		if !ok {
			t.Errorf("workflow is missing a run line for %s", name)
			continue
		}
		if !strings.Contains(cmd, "scripts/quarantine-skip.sh") {
			t.Errorf("%s does not apply scripts/quarantine-skip.sh: a quarantined test would run in the shard", name)
		}
	}

	// Full coverage: the shards must equal `go list ./...` exactly.
	want := modulePackages(t, root)
	got := make([]string, 0, len(owner))
	for p := range owner {
		got = append(got, p)
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		missing := diff(want, got)
		extra := diff(got, want)
		t.Errorf("shards do not match `go list ./...`:\n missing from shards: %v\n not real packages:  %v", missing, extra)
	}
}

// shardRunCommands returns the `run:` command line for each unit-shard-N
// job, so the coverage test can also pin the quarantine exclusion.
func shardRunCommands(t *testing.T, text string) map[string]string {
	t.Helper()
	jobRe := regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	runRe := regexp.MustCompile(`^\s*run:\s*(.*)$`)
	commands := map[string]string{}
	current := ""
	for _, line := range strings.Split(text, "\n") {
		if m := jobRe.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if !strings.HasPrefix(current, "unit-shard-") {
			continue
		}
		if m := runRe.FindStringSubmatch(line); m != nil {
			// Only the shard's test command counts: a later diagnostic
			// step (failure naming) must not replace it.
			if cmd := strings.TrimSpace(m[1]); strings.HasPrefix(cmd, "go test") {
				commands[current] = cmd
			}
		}
	}
	return commands
}

// parseShardPackages splits ci.yml into job blocks and, for every job whose
// name starts with "unit-shard-", extracts the ./package arguments from its
// `run: go test ...` line.
func parseShardPackages(t *testing.T, text string) map[string][]string {
	t.Helper()
	jobRe := regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	pkgRe := regexp.MustCompile(`\./[A-Za-z0-9_./-]+`)
	shards := map[string][]string{}
	current := ""
	for _, line := range strings.Split(text, "\n") {
		if m := jobRe.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if !strings.HasPrefix(current, "unit-shard-") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "run: go test") {
			continue
		}
		for _, p := range pkgRe.FindAllString(trimmed, -1) {
			shards[current] = append(shards[current], p)
		}
	}
	return shards
}

// modulePackages returns every package directory `go list ./...` reports,
// rewritten to the ./relative form the workflow uses.
func modulePackages(t *testing.T, root string) []string {
	t.Helper()
	modRaw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("reading go.mod: %v", err)
	}
	module := ""
	for _, line := range strings.Split(string(modRaw), "\n") {
		if strings.HasPrefix(line, "module ") {
			module = strings.TrimSpace(strings.TrimPrefix(line, "module "))
			break
		}
	}
	if module == "" {
		t.Fatal("go.mod has no module directive")
	}
	cmd := exec.Command("go", "list", "./...")
	cmd.Dir = root
	// -buildvcs=false keeps `go list` from shelling out to git just to
	// stamp VCS metadata; the package set does not depend on it.
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	// Output() (stdout only), NOT CombinedOutput: on a cold module cache
	// `go list` writes "go: downloading ..." progress lines to stderr,
	// and folding them into the package list made the coverage gate fail
	// in CI while passing on a warm local cache.
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list ./...: %v\n%s", err, out)
	}
	var pkgs []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, module) {
			// Skip anything that is not a package path under the module
			// (download-progress noise, warnings).
			continue
		}
		pkgs = append(pkgs, "./"+strings.TrimPrefix(line, module+"/"))
	}
	return pkgs
}

func diff(a, b []string) []string {
	inB := map[string]bool{}
	for _, x := range b {
		inB[x] = true
	}
	var out []string
	for _, x := range a {
		if !inB[x] {
			out = append(out, x)
		}
	}
	return out
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

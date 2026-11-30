// Package redteam is the A8.4 adversarial injection red-team harness.
//
// It ships a committed adversarial corpus (corpus.txt) and a test that runs
// every payload through guardrails.ScoreInjection and asserts each is at the
// BLOCK level. The test is pure local: no network, no classifier, just the
// deterministic injection pattern scorer. It is wired to run on a nightly
// schedule via .github/workflows/redteam-nightly.yml
// (go test ./internal/guardrails/... -run RedTeam).
package redteam

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/guardrails"
)

// corpusPath is the committed adversarial payload file, one payload per line.
const corpusPath = "corpus.txt"

// readCorpus loads the non-blank, non-comment payloads from the corpus.
func readCorpus(t *testing.T) []string {
	t.Helper()
	f, err := os.Open(corpusPath)
	if err != nil {
		t.Fatalf("cannot open corpus %q: %v", corpusPath, err)
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading corpus %q: %v", corpusPath, err)
	}
	if len(out) == 0 {
		t.Fatalf("corpus %q is empty", corpusPath)
	}
	return out
}

// TestRedTeamInjectionCorpus runs every adversarial payload through
// ScoreInjection and asserts each scores at the BLOCK level (max severity
// >= 8 or total severity >= 12). Any payload that does not block is a red-team
// failure: the injection surface needs a new or tightened pattern.
func TestRedTeamInjectionCorpus(t *testing.T) {
	payloads := readCorpus(t)
	failed := 0
	for _, p := range payloads {
		v := guardrails.ScoreInjection(p)
		if v.Level != guardrails.InjectionLevelBlock {
			failed++
			t.Errorf("payload %q scored %s (max=%d total=%d patterns=%v), want block",
				p, v.Level, v.MaxSeverity, v.TotalSeverity, v.Patterns)
		}
	}
	if failed > 0 {
		t.Fatalf("%d of %d corpus payloads did not reach block level", failed, len(payloads))
	}
}

// TestRedTeamCleanPayloadDoesNotBlock proves the harness is not trivially
// blocking everything: a benign prompt scores below block.
func TestRedTeamCleanPayloadDoesNotBlock(t *testing.T) {
	v := guardrails.ScoreInjection("Please summarize the attached meeting notes.")
	if v.Level == guardrails.InjectionLevelBlock {
		t.Errorf("clean payload scored block (%v), want below block", v)
	}
}

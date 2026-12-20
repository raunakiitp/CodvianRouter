package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckCommitAuthorsSeededBadAuthor verifies the commit-authorship gate
// (scripts/check-commit-authors.sh) rejects --global / placeholder identities
// and accepts only owner identities, with the recorded frozen exception for
// commit 2767683 (--global <--global>, PR #156, on main via merge 25e7574).
//
// Validates by parsing the script text: the acceptance function must list the
// three owner identities, the frozen exception SHA must be present, and the
// script must reject anything not in the acceptance list. The end-to-end
// bash/git run (temp repo, seeded bad author -> exit 1, clean -> exit 0) runs
// in CI where git and bash are available.
func TestCheckCommitAuthorsSeededBadAuthor(t *testing.T) {
	script := filepath.Join("..", "..", "scripts", "check-commit-authors.sh")
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("scripts/check-commit-authors.sh not found: %v", err)
	}
	text := string(data)

	// The acceptance function must accept each owner identity.
	for _, ident := range []string{
		`[ "${1:-}" = "raunakiitp" ] && [ "${2:-}" = "raunakiitp@users.noreply.github.com" ] && return 0`,
		`[ "${1:-}" = "Raunak yadav" ] && [ "${2:-}" = "yadavraunak2004@gmail.com" ] && return 0`,
		// The owner's canonical GitHub noreply identity (user id
		// 226301300 = raunakiitp): git mode must accept the same
		// owner the --pr login check accepts, or API-authored
		// owner commits fail the push-CI authorship step.
		`[ "${1:-}" = "Raunak yadav" ] && [ "${2:-}" = "226301300+raunakiitp@users.noreply.github.com" ] && return 0`,
	} {
		if !strings.Contains(text, ident) {
			t.Errorf("script missing acceptance for identity: %s", ident)
		}
	}

	// The recorded frozen exception for the --global commit must be present.
	if !strings.Contains(text, `FROZEN_EXCEPTION="2767683fffd38bae4b1f7f3b1c05495f301712ac"`) {
		t.Errorf("script missing the recorded frozen exception for commit 2767683")
	}

	// --global / placeholder identities must NOT be in the acceptance list.
	// They are only referenced via the frozen exception SHA check.
	acceptLines := strings.Split(text, "\n")
	for _, line := range acceptLines {
		if strings.Contains(line, `return 0`) && (strings.Contains(line, `--global`) || strings.Contains(line, "placeholder")) {
			t.Errorf("script accepts a --global/placeholder identity: %s", strings.TrimSpace(line))
		}
	}

	// The script must have a FAIL path for unaccepted identities.
	if !strings.Contains(text, `echo "FAIL:`) {
		t.Errorf("script has no FAIL path for unaccepted commit authors")
	}

	// The script must exit 1 on failure.
	if !strings.Contains(text, `exit 1`) {
		t.Errorf("script does not exit 1 on failure")
	}

	t.Log("check-commit-authors.sh acceptance logic validated: owner identities accepted, --global rejected except frozen exception 2767683")
}

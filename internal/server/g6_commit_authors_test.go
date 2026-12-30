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

	// No bot identity may be accepted: the fix for Dependabot PRs whose
	// heads were re-authored by the maintainer is judging the PR's real
	// commits (--pr mode), never accepting dependabot[bot] (that would
	// also accept real bot commits onto main).
	for _, line := range acceptLines {
		if (strings.Contains(line, `return 0`) || strings.Contains(line, `OWNER=`)) &&
			(strings.Contains(line, "dependabot") || strings.Contains(line, "[bot]")) {
			t.Errorf("script accepts a bot identity: %s", strings.TrimSpace(line))
		}
	}

	// --pr mode must fail closed when the API cannot list the PR's
	// commits, and must paginate so every commit is checked.
	for _, needle := range []string{
		`gh api --paginate`,
		`authorship unverified`,
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("script --pr mode missing fail-closed/pagination guard: %s", needle)
		}
	}

	// Wiring (PR #476, ci job 158829370183): on pull_request events the
	// checkout is GitHub's synthetic merge commit authored by the PR
	// author, so scripts/ci.sh must run the gate in --pr mode there and
	// keep git mode for push/local; the ci job must pass the PR number
	// and a token. The behavioral proof is
	// scripts/check-commit-authors.test.sh (run by scripts/ci.sh).
	ciSh, err := os.ReadFile(filepath.Join("..", "..", "scripts", "ci.sh"))
	if err != nil {
		t.Fatalf("scripts/ci.sh not found: %v", err)
	}
	for _, needle := range []string{
		`GITHUB_EVENT_NAME:-}" = "pull_request"`,
		`check-commit-authors.sh --pr "$PR_NUMBER"`,
		`check-commit-authors.test.sh`,
	} {
		if !strings.Contains(string(ciSh), needle) {
			t.Errorf("scripts/ci.sh missing authorship-gate PR wiring: %s", needle)
		}
	}

	ciYml, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf(".github/workflows/ci.yml not found: %v", err)
	}
	// Scope to the ci job block: the pr-evidence job passes the same env
	// and must not satisfy this if the ci job loses it.
	ciJob := ""
	inCIJob := false
	for _, line := range strings.Split(string(ciYml), "\n") {
		if len(line) > 2 && line[:2] == "  " && line[2] != ' ' && line[2] != '-' {
			inCIJob = strings.TrimSpace(line) == "ci:"
		}
		if inCIJob {
			ciJob += line + "\n"
		}
	}
	for _, needle := range []string{
		"PR_NUMBER: ${{ github.event.pull_request.number }}",
		"GH_TOKEN: ${{ github.token }}",
		"pull-requests: read",
	} {
		if !strings.Contains(ciJob, needle) {
			t.Errorf("ci job in .github/workflows/ci.yml missing: %s", needle)
		}
	}

	t.Log("check-commit-authors.sh acceptance logic validated: owner identities accepted, --global rejected except frozen exception 2767683, PR-event --pr wiring present")
}

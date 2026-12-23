#!/usr/bin/env bash
# Print the `go test -skip` argument for every test named in the quarantine
# list, so the unit-shard jobs never execute a quarantined test. The
# flaky-quarantine job runs those tests separately (10x in isolation).
#
# Usage: bash scripts/quarantine-skip.sh [LIST]
# Prints the full `go test -skip <regex>` argument (or nothing when the
# list is empty) so shard commands can splice it in with command
# substitution. Exits non-zero on a malformed list so a shard cannot
# silently skip the wrong tests or drop the exclusion.
set -euo pipefail

list="${1:-.github/quarantine.list}"
[ -f "$list" ] || { echo "quarantine list not found: $list" >&2; exit 1; }

awk -F'|' '
    /^[[:space:]]*(#|$)/ { next }
    {
        if (NF < 3) {
            printf "line %d: want package|test|since|reason\n", NR > "/dev/stderr"
            bad = 1
            next
        }
        pkg = $1; test = $2; since = $3
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", pkg)
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", test)
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", since)
        if (test !~ /^Test[A-Za-z0-9_]+$/) {
            printf "line %d: test name must be a Go test function: %s\n", NR, test > "/dev/stderr"
            bad = 1
            next
        }
        if (since !~ /^[0-9]{4}-[0-9]{2}-[0-9]{2}$/) {
            printf "line %d: since must be YYYY-MM-DD: %s\n", NR, since > "/dev/stderr"
            bad = 1
            next
        }
        names = names (sep == "" ? "" : "|") test
        sep = "|"
    }
    END {
        if (bad) exit 1
        if (sep == "") exit 0
        printf "-skip ^(%s)$", names
    }
' "$list"
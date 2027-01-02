#!/usr/bin/env bash
# full-test-annotations.sh — turn a captured `go test ./...` log into
# GitHub Actions ::error:: annotations for scripts/ci.sh full_test.
#
# Why: the ci job log is not always reachable after the fact (the
# annotations API is), so a failing full-suite run must name what
# failed through annotations alone. The original inline grep in
# ci.sh annotated only ^(--- FAIL|FAIL|panic:) lines, which names
# the package on a per-package timeout ("FAIL .../internal/server
# 600.286s", "panic: test timed out after 10m0s") but never the
# test that was running — the goroutine dump Go prints after the
# timeout panic, which does name it, was dropped.
#
# Behaviour (single pass, log order, bounded output):
#   - up to 20 general failure lines: ^--- FAIL, ^FAIL, ^panic:
#     (the exact set the old inline grep annotated, same cap);
#   - additionally, after a "panic: test timed out" line, up to 30
#     diagnostic lines from the timeout dump that follows it:
#       * the "running tests:" header and its tab-indented
#         "<TestName> (<elapsed>)" entries — the running test(s);
#       * "goroutine N [state]:" headers;
#       * stack frames naming a test function (TestXxx() or a
#         _test.go: location.
#     Diagnostic capture stops at the package FAIL line that ends
#     the dump. Lines are truncated to 500 chars and %-escaped so
#     log text can never break out of the workflow command.
#
# This script only reads the log and prints annotations; it never
# changes the gate verdict (ci.sh keeps go test's exit code).
#
# Usage: bash scripts/full-test-annotations.sh <log-file>
set -uo pipefail

log="${1:-}"
if [ -z "$log" ] || [ ! -f "$log" ]; then
  echo "usage: scripts/full-test-annotations.sh <log-file>" >&2
  exit 2
fi

awk '
  function emit(line) {
    gsub(/%/, "%25", line)
    if (length(line) > 500) line = substr(line, 1, 500)
    print "::error::full_test " line
  }
  # General failure lines (unchanged set/cap from the old inline grep).
  /^(--- FAIL|FAIL|panic:)/ {
    if (general < 20) { emit($0); general++ }
    if ($0 ~ /^panic: test timed out/) { in_dump = 1; next }
    if (in_dump && $0 ~ /^FAIL[ \t]/) in_dump = 0
    next
  }
  in_dump && diag < 30 {
    if ($0 ~ /^running tests:/) { emit($0); diag++; in_running = 1; next }
    if (in_running && $0 ~ /^\t/) { emit($0); diag++; next }
    in_running = 0
    if ($0 ~ /^goroutine [0-9]+ \[/) { emit($0); diag++; next }
    if ($0 ~ /(^|[./])Test[A-Za-z0-9_]+\(/ || $0 ~ /_test\.go:/) {
      emit($0); diag++; next
    }
  }
' "$log"

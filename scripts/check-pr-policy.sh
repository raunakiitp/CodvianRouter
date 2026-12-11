#!/usr/bin/env bash
# G43 PR-policy gate.
#
# Fails when a pull-request body lacks the required sections declared by
# .github/pull_request_template.md. The required sections are READ from
# the template (every `## ` heading), so adding a section to the template
# automatically adds it to the gate; the gate never hard-codes a list that
# can drift from the template.
#
# Extra checks: the `## Description` section must contain at least one
# non-empty, non-heading line, and at least one `- [x]` box must be ticked
# (a body of empty headings is not a filled-in template).
#
# Usage:
#   bash scripts/check-pr-policy.sh <body-file>      # gate a PR body
#   PR_BODY_FILE=<path> bash scripts/check-pr-policy.sh
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

TEMPLATE=""
# GitHub accepts either casing; resolve whichever exists. A
# $(ls a b | head -1) form would abort under set -euo pipefail when one
# of the two names is missing, which is the normal case.
for cand in .github/pull_request_template.md .github/PULL_REQUEST_TEMPLATE.md; do
  if [ -f "$cand" ]; then TEMPLATE=$cand; break; fi
done
BODY="${1:-${PR_BODY_FILE:-}}"

if [ -z "$BODY" ]; then
  echo "usage: scripts/check-pr-policy.sh <pr-body-file>  (or set PR_BODY_FILE)" >&2
  exit 2
fi
if [ ! -f "$BODY" ]; then
  echo "pr-policy: PR body file not found: $BODY" >&2
  exit 2
fi
if [ ! -f "$TEMPLATE" ]; then
  echo "pr-policy: template not found: $TEMPLATE" >&2
  exit 2
fi

python3 - "$TEMPLATE" "$BODY" <<'PY'
import re, sys

template = open(sys.argv[1], encoding="utf-8").read()
body = open(sys.argv[2], encoding="utf-8").read()


def headings(text):
    return [h.strip() for h in re.findall(r"^##\s+(.+?)\s*$", text, re.M)]


required = headings(template)
if not required:
    print("pr-policy: template declares no '## ' sections", file=sys.stderr)
    sys.exit(2)

present = [h.strip().lower() for h in headings(body)]
missing = [h for h in required if h.strip().lower() not in present]
failures = []

if missing:
    failures.append("missing required section(s): " + ", ".join(f"'## {h}'" for h in missing))

# The Description section must have real content.
m = re.search(r"^##\s+Description\s*$(.*?)(?=^##\s|\Z)", body, re.M | re.S)
if m:
    lines = [ln.strip() for ln in m.group(1).splitlines()]
    content = [ln for ln in lines if ln and not ln.startswith("#") and not ln.startswith("- [")]
    if not content:
        failures.append("'## Description' has no description text")
elif "description" not in [h.strip().lower() for h in required]:
    pass
else:
    failures.append("'## Description' section missing")

# At least one checklist box must be ticked.
if required and any("checklist" in h.lower() for h in required):
    if not re.search(r"- \[[xX]\]", body):
        failures.append("no checklist item is ticked ('- [x]')")

if failures:
    print("pr-policy: FAIL", file=sys.stderr)
    for f in failures:
        print("  - " + f, file=sys.stderr)
    print("pr-policy: required sections from " + sys.argv[1] + ": " + ", ".join(required), file=sys.stderr)
    sys.exit(1)

print("pr-policy: PASS — every required section is present and filled in")
PY
echo "pr-policy: PASS"

#!/usr/bin/env bash
# G43 vulnerability ratchet.
#
# Runs govulncheck (the same tool and pin as the supply-chain workflow's
# sbom-and-vuln job), counts the findings, and fails when ANY count rises
# above the recorded baseline in config/quality/quality-baseline.json:
#
#   vuln_total_advisories      distinct advisory IDs affecting the tree
#   vuln_reachable_findings    findings with a code-level call path
#   vuln_import_only_findings  findings whose package is imported but the
#                              vulnerable symbol is never reached
#
# Counts are derived from `govulncheck -format json`, which streams one
# JSON object per line-group (config, osv records, findings); the parser
# reads them all.
#
# Severity: the Go vulnerability database that govulncheck embeds carries
# NO severity field for these advisories (verified: each OSV record's
# `severity` is null and `database_specific` holds only url +
# review_status), and neither does api.osv.dev. Severity buckets are
# therefore recorded in the baseline as an UNMEASURED entry with that
# reason — never an invented number.
#
# Dependency/mode: govulncheck is installed by the job
#   go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
# Set VULN_REPORT=<path> to reuse a saved govulncheck JSON report.
set -euo pipefail
SELF="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
. "$SELF/quality-common.sh"

WORK="$(quality_tmpdir)"
trap 'rm -rf "$WORK"' EXIT
MEASURED="$WORK/measured.json"
REPORT="${VULN_REPORT:-}"

if [ -z "$REPORT" ]; then
  if ! command -v govulncheck >/dev/null 2>&1; then
    echo "vuln: govulncheck not found — install the pinned version with:" >&2
    echo "  go install golang.org/x/vuln/cmd/govulncheck@v1.10.0" >&2
    exit 1
  fi
  REPORT="$WORK/govulncheck.json"
  echo "vuln: running govulncheck -format json ./..."
  set +e
  govulncheck -format json ./... > "$REPORT" 2>"$WORK/govulncheck.err"
  rc=$?
  set -e
  if [ "$rc" -ne 0 ] && [ "$rc" -ne 3 ]; then
    echo "vuln: govulncheck could not complete (exit $rc) — refusing to report this as a clean scan:" >&2
    head -20 "$WORK/govulncheck.err" >&2
    exit 1
  fi
elif [ ! -f "$REPORT" ]; then
  echo "vuln: VULN_REPORT=$REPORT does not exist" >&2
  exit 1
fi

python3 - "$REPORT" "$MEASURED" <<'PY'
import json, sys

raw = open(sys.argv[1], encoding="utf-8").read()
dec = json.JSONDecoder()
i, n, objs = 0, len(raw), []
while i < n:
    while i < n and raw[i] in " \r\n\t":
        i += 1
    if i >= n:
        break
    obj, i = dec.raw_decode(raw, i)
    objs.append(obj)

findings = [o["finding"] for o in objs if isinstance(o, dict) and "finding" in o]
ids = {f.get("osv") for f in findings if f.get("osv")}
reachable = [f for f in findings if any("function" in fr for fr in f.get("trace", []))]
import_only = [f for f in findings if not any("function" in fr for fr in f.get("trace", []))]

print(f"vuln: distinct advisories={len(ids)} reachable_findings={len(reachable)} "
      f"import_only_findings={len(import_only)} (of {len(findings)} findings)")
print("vuln: severity buckets are recorded as unmeasured — the Go vuln DB exposes no severity "
      "for these advisories (see the baseline's vuln_by_severity entry)")
json.dump({"metrics": {
    "vuln_total_advisories": len(ids),
    "vuln_reachable_findings": len(reachable),
    "vuln_import_only_findings": len(import_only),
}}, open(sys.argv[2], "w", encoding="utf-8"))
PY

GOFLAGS=-buildvcs=false go run ./scripts/qualitymetrics compare "$BASELINE" "$MEASURED" \
  vuln_total_advisories vuln_reachable_findings vuln_import_only_findings
echo "vuln: PASS"

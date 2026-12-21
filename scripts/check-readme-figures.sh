#!/usr/bin/env bash
# check-readme-figures.sh — README figures gate.
#
# Recomputes every live-derived README figure with
# scripts/gen-readme-figures.go and exits 1 when README.md drifts:
#
#   - the provider catalog table (active, with-base-URL, routable +
#     template-only split, metadata-only, docs-verified, by category),
#   - the architecture diagram's P3 catalog-entry count,
#   - the two metadata-only prose mentions (the stale "120" is caught),
#   - the testing bullet (packages with tests / total packages /
#     standard-signature test functions / TestMain drivers),
#   - the API-compatibility route tally (per method and per tier).
#
# Usage: bash scripts/check-readme-figures.sh   (run from anywhere)
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/go/bin:$PATH"

if ! go run scripts/gen-readme-figures.go check; then
  echo "check-readme-figures: FAIL — README.md is stale or malformed." >&2
  echo "Regenerate the figures with: go run scripts/gen-readme-figures.go write README.md" >&2
  exit 1
fi
echo "check-readme-figures: PASS — README figures match the live catalog, route table, and test tree"

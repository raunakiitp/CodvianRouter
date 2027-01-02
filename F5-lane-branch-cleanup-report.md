# Lane F5 — Remote Branch Cleanup Inventory

**Repo:** `C:/Users/LOQ/gap-fresh` (remote `origin = https://github.com/raunakiitp/CodvianRouter.git`)
**Worktree:** `C:/Users/LOQ/gapwt-f5`, branch `lane/f5-branch-cleanup`
**Base:** `main @ 6fa51d9` (Merge pull request #409 from raunakiitp/area/g15-compression-tier)
**No merges performed; no remote branches deleted in this lane.**

## Methodology

1. `git fetch origin` — all remote-tracking refs.
2. `git branch -r --merged 6fa51d9` → merged set; `git branch -r --no-merged 6fa51d9` → unmerged set.
3. Each unmerged branch tested with `git cherry -v 6fa51d9 origin/<branch>`:
   - **SUPERSEDED** — every commit on the branch has an equivalent (`-`) already in `main`; its content landed via another PR, nothing unique remains.
   - **UNIQUE-WORK** — at least one commit has no equivalent (`+`) in `main`; the branch carries unlanded work and is listed BY NAME below, retained, not deleted.

Full per-branch evidence: `branch-inventory-f5.tsv` (84 rows: branch, category, detail, unique commit SHAs).

## Branch counts

| Category | Count |
|---|---|
| Remote-tracking branches total | 375 |
| Merged into `main` (incl. `origin/main` + `origin/HEAD` pseudo-entries) | 291 |
|   of which merged feature branches (deletion candidates) | 289 |
| Unmerged | 84 |
|   Superseded — content landed via other PRs | 20 |
|   Unique unlanded work — retain, list by name | 64 |

## Unmerged branches with unique unlanded work — listed by name, NOT deleted (64)

1. area/a5-r4-restart (1 unique commit)
2. area/a5-r6-state (1)
3. area/a6-d7-state-update (1)
4. area/g20-translate-video (4)
5. codvian-delivery-fixes (2)
6. docs/gate-smoke (1)
7. feat/hardening-g0367-infra (4)
8. feat/hardening-g04-playwright (2)
9. feat/p3-a-org-rbac (8)
10. feat/p3-b-engine-wiring (2)
11. feat/p3b-server-wiring (4)
12. feat/p3-b-server-wiring (4)
13. fix/b16-guard-scope (2)
14. fix/browser-smoke-ci (4)
15. fix/mutation-bucket-sizing (9)
16. fix/mutation-timeout-boundary (1)
17. fix/readiness-workflows (2)
18. gap/g19-antigravity-sse-intake (2)
19. gap/g4-key-creation-urls (1)
20. lane/b1-telegram-allowlist (2)
21. lane/b10-proxypool-webhooks (1)
22. lane/b11-conductor (1)
23. lane/b12-pr-evidence (1)
24. lane/b13-banked-reset (1)
25. lane/b14-cursor-followup (1)
26. lane/b15-image-sizes (1)
27. lane/b16-compression-surfaces (1)
28. lane/b17-totp-passkey (1)
29. lane/b18-key-overrides (1)
30. lane/b2-jwt-revoke-errors (1)
31. lane/b20-video-promotion (1)
32. lane/b21-observability (1)
33. lane/b3-engine-cache (1)
34. lane/b4-models-sync (1)
35. lane/b5-webexec (1)
36. lane/b6-sessionlimit-api (1)
37. lane/b8-responses-stream (1)
38. lane/b9-mcp-http (2)
39. lane/c2-g17-clamp (1)
40. lane/c3-g41-replay (1)
41. lane/c4-lean-context-gate (1)
42. lane/c5-g10-rule-based (2)
43. lane/c6-g7-family-tables (1)
44. lane/c7-g43-mutation-scope (10)
45. lane/c8-g39-nightly-breadth (3)
46. lane/c9-g22-dedicated-engines (1)
47. lane/d1-zero-501-stubs (2)
48. lane/d2-g6-quota-fetchers (1)
49. lane/d3-a3-oauth-handlers (1)
50. lane/d4-g4-key-urls (2)
51. lane/d5-g1-base-urls (1)
52. lane/d6-g3-static-models (1)
53. lane/d8-g34-cli-tui (1)
54. lane/d9-g35-dashboard-views (1)
55. lane/f2-false-claims (1)
56. lane/f3-env-vars (1)
57. lane/f4-duplicate-logic (1)
58. lane/g16-context-image-v2 (1)
59. ledger-totals-82 (2)
60. ledger-totals-fix (37)
61. master (2)
62. post-p1-forensic-audit (1)
63. post-p1-remediation (36)
64. temp-branch (4)

`master` and `temp-branch` were included in the review; both carry unique unlanded commits
(`master`: 2; `temp-branch`: 4, including the same two test commits as `master`) and are
therefore retained — neither appears in any deletion list.

## Unmerged branches superseded — content landed via other PRs (20)

| Branch | Equivalent commits already in `main` |
|---|---|
| area/a13-fix-g5-g6-r1 | 1 |
| area/a6-image-depth | 1 |
| area/a6-param-stripping | 1 |
| area/a8-1-enforce | 1 |
| dependabot/github_actions/actions/attest-build-provenance-4.2.2 | 1 |
| docs/p3-status | 2 |
| docs/phase3-gap-and-readiness | 2 |
| docs/post-phase2-forensic-audit | 1 |
| feat/hardening-g02-a11y | 2 |
| feat/hardening-g05-docs-guard | 1 |
| feat/p3-b-scheduled-eval | 1 |
| feat/phase2-t10-verification | 1 |
| feat/phase2-t12-eval | 2 |
| feat/phase2-t14-hardening | 3 |
| feat/phase2-t15-close | 1 |
| feat/phase2-t6 | 1 |
| feat/phase2-t7 | 1 |
| fix/g04-browser-smoke-401 | 1 |
| gap/g23-compression-budget-ci-gate | 2 |
| gap/g65-agent-guard | 1 |

## Proposed deletion list (NOT executed — pending approval)

Candidates: all 289 merged feature branches + the 20 superseded branches above = **309 branches**.

Merged feature branches (289, from `git branch -r --merged 6fa51d9` minus `origin/main`/`origin/HEAD`):
area/a10-l4, area/a10-l5a, area/a10-l5b, area/a10-l5c, area/a10-l5d, area/a10-l5e, area/a10-l6, area/a10-l6b, area/a10-l6b2, area/a10-l6c
area/a10-setup-registry, area/a11-1-role-remove, area/a11-3-4-org-lifecycle, area/a11-5-9-org-dashboard-eval, area/a11-gapclose, area/a11-rbac-operator, area/a11-remainder, area/a12-corrections, area/a12-corrections2, area/a12-corrections2-finalsha
area/a12-dep-bumps, area/a12-s1-engine, area/a12-s2-spend, area/a12-s3-suites, area/a12-s4-dash, area/a12-s5-signal, area/a12-state-doc, area/a13-a-engine-cache, area/a13-b-relay-stream-store, area/a13-c-marker-path
area/a13-d-poison-observability, area/a13-e-exact-metrics, area/a13-fix-g1-g4, area/a13-fix-g2-g3, area/a13-fix-g5-g6-r1-refresh, area/a13-g2-dashboard-split, area/a13-s0-naming-gate, area/a1-batch10-fill, area/a1-batch11-fill, area/a1-batch12-fill
area/a1-batch13-fill, area/a1-batch14-fill, area/a1-batch3-fill, area/a1-batch4-fill, area/a1-batch5-fill, area/a1-batch6-fill, area/a1-batch7-fill, area/a1-batch8-fill, area/a1-batch9-fill, area/a1-cohere-reasoning-emission
area/a1-fills-b15, area/a1-fills-b16, area/a1-fills-b17, area/a1-quirk-dispatch, area/a1-reasoning-replay, area/a1-sweep-test, area/a1-translator-pairs, area/a1-translator-stream-tests, area/a2a4-full-stain-scrub, area/a2a4-stain-scrub
area/a2-auto-combo-variants, area/a2-decision-records, area/a2-fusion-judge, area/a2-fusion-judge-fix, area/a2-fusion-judge-wiring, area/a2-jevilm-judge, area/a2-nested-combo-ref, area/a2-p95-histogram, area/a2-pipeline-knobs, area/a2-pipeline-reflection
area/a2-qtsd-mint, area/a2-request-strategy-field, area/a2-resume-decision, area/a3-cross-cutting-tests, area/a3-disclosure-cleanup, area/a3-fills-1, area/a3-live-proof-fixes, area/a3-noauth-mechanisms, area/a3-oauth-h1-1, area/a3-oauth-h1-2
area/a3-oauth-h1-3, area/a3-oauth-h1-4, area/a3-oauth-handlers-2, area/a3-oauth-handlers-3, area/a3-oauth-handlers-core, area/a3-production-wiring, area/a3-tos-gate, area/a3-webexec-harness, area/a4-chat-integrations, area/a4-delivery-durability
area/a4-event-registry, area/a4-proxy-scope-out, area/a4-reset-redeemed, area/a4-signing-timestamp, area/a5-a2a-expansion-tests, area/a5-a2a-skills-e2e, area/a5-a2a-token-count, area/a5a6-final-state, area/a5a6-state-final, area/a5c1-state
area/a5-c4-desc-compression, area/a5-c8-tool-families, area/a5-dishonest-tools, area/a5-heartbeat, area/a5-management-surface, area/a5-mcp-cardinality, area/a5-r1-heartbeat, area/a5-r1-state, area/a5-r2-meta, area/a5-r3-connect
area/a5-r5-six-skills, area/a5-r6-a2a, area/a5-r7-families, area/a5-r7-state, area/a5-scope-model, area/a6-d7-state-file, area/a6-depth-coercion, area/a6-error-mapping, area/a6-image-depth-v2, area/a6-r1-depth
area/a6-r3-state, area/a6-r4-state, area/a6-r4-threadgate, area/a6-registry-hub, area/a6-streaming, area/a6-thread-gate, area/a6-web-tool-shim, area/a78-corrections, area/a78-corrections2, area/a78-s6-a82-vault
area/a78-s7-a83-bridge, area/a78-s8-a84-guard, area/a7-wire2, area/a8-1-enforce2, area/a8-2-vault, area/a8-3-modality, area/a8-4-surfaces, area/a8-disable, area/a9-dash, area/a9-dash2
area/a9-dash3, area/a9-dash4, area/a9-dash5, area/g11-session-limit-wiring, area/g15-compression-tier, area/g31-proxy-pool-events, area/identity/dep-84, area/identity/dep-85, area/identity/dep-86, area/identity/dep-87
area/sec-go1275, b1-b2-push, b3-continuous-1, b3-continuous-2, b3-verification-tail, b4-features, b5-mcp-a2a, b6-apis-plugins-docs, b7-dashboard-part1, b8-dashboard-part2
b9-packaging-cli-release, chore/catalog-audit-2026-11-21, chore/remove-stray-pr-json, ci-fix-tokencount-crlf, docs/a11-final-sha, docs/a11-remainder-final-sha, docs/a11-state-final-sha, docs/a11-state-final-sha2, docs/a9a10-sec0, docs/a9a10-state
docs/gate-smoke-counts, docs/phase1-completion-ledger, docs/readme-counts, docs/section2-counts, docs/section4-corrections, docs/statefile-counts, feat/g1-streaming-usage, feat/model-capability-and-codevn-integration, feat/p1-08-oauth-refusals, feat/p4-p49-audit-log
feat/p4-p51-totp-2fa, feat/p4-p52-oauth, feat/p4-p53-ip-control, feat/p4-p54-routing-strategies, feat/p4-p56-auto-aliases, feat/p4-p57-combos, feat/p4-p58-webhooks, feat/p4-p59-webhook-events, feat/p4-p60-benchmark-report, feat/p4-p61-release-readiness
feat/parity-backlog-completion, feat/phase1-pooljoin-fix, feat/phase1-provider-auth, feat/phase1-quirks-audit, feat/phase2-start, feat/ws-a-core-correctness, feat/ws-b-burnrate-forecast, feat/ws-b-routing-engine, feat/ws-b-routing-strategies, feat/ws-c-api-streaming
fix/a11-corrections, fix/a11-unbind-hole, fix/catalog-audit-fixture-pin, fix/compat-nightly-roots, fix/g43-gate-reconciliation, fix/ledger-compression-window-boundary, fix/mutation-baseline-measured, fix/mutation-gate-runner-stability, fix/mutation-matrix-per-package, fix/oauth-client-auth-ordering
fix/openapi-schemathesis-compatibility, fix/quota-page-html, fix/readme-cleanup-100, fix/readme-conflict-markers, fix/schemathesis-advisory, fix/schemathesis-ci-findings, fix/vault-prune-test-id-collision, gap/docs-readme-conflict, gap/g10-auto-rules-score, gap/g11-claude-oauth-resets
gap/g12-neural-semantic-cache, gap/g13-persistent-reasoning-replay, gap/g14-reasoning-replay-responses, gap/g15-ultra-slm-llm-tier, gap/g16-context-image-readlifecycle-llm, gap/g17-model-matched-strip-rules, gap/g18-session-dedup-named-modes, gap/g19-antigravity-client-intake, gap/g1-provider-base-urls, gap/g20-translator-depth-helpers
gap/g21-responses-streaming-depth, gap/g22-codex-responses-context-image-modes, gap/g23-fix, gap/g24-passkey-signin, gap/g25-login-lockout, gap/g26-cookie-secure, gap/g27-video-bridge, gap/g28-modality-bridge-page, gap/g29-chat-path-transcribe, gap/g2-webcookie-real-executors
gap/g30-mcp-110-tools, gap/g32-telegram-inbound-bot, gap/g33-a2a-conductor, gap/g34-cli-breadth, gap/g35-dashboard-sections, gap/g36-operator-session-list, gap/g37-quality-floor-scheduler, gap/g38-durable-jwt-revocation, gap/g39-nightly-quality-breadth, gap/g39-schemathesis-env-context
gap/g3-static-model-lists, gap/g40-live-provider-eval-proof, gap/g41-eval-suite-breadth, gap/g42-ci-breadth, gap/g43-quality-gate-system, gap/g44-bug-fix-validation, gap/g45-per-provider-comparison, gap/g46-unwired-gate-scripts, gap/g47-readme-hero-screenshots, gap/g48-animated-demo
gap/g49-community-section, gap/g4-clean, gap/g50-growth-table, gap/g51-promise-section, gap/g52-sponsors-section, gap/g53-whats-new, gap/g54-video-guides, gap/g55-tech-stack-table, gap/g56-openapi-yaml, gap/g57-generated-provider-reference
gap/g58-docs-getting-started-dashboard, gap/g59-desktop-tray-app, gap/g5-oauth-five-providers, gap/g60-test-suite-breadth, gap/g61-route-breadth, gap/g62-catalog-63-new-providers, gap/g63-auto-decide, gap/g64-lean-context-engine, gap/g66-digitalocean-one-click-deploy, gap/g6-live-quota-fetchers
gap/g7-lockout-family, gap/g8-terminal-credential-states, gap/g9-live-output-quality-clean, gap/n1-doc-nits, p1-closure, p2-implementation, phase0/final-security-closure, phase0/honest-cleanup, pre-p2-remediation

(see `git branch -r --merged 6fa51d9` for the authoritative merged listing;
`origin/main` and `origin/HEAD` are never deletion candidates)

## Status of pre-push checks (all green)

- `git config core.autocrlf false` — set in worktree
- `go build ./...` — exit 0
- `python3 C:/Users/LOQ/fix_readme.py` — printed `counts OK` (README.md unchanged)
- No `.go` files changed by this lane, so no gofmt/CR LF normalization was needed
- Files staged explicitly by path (no `git add -A`)

## Verification commands

```
cd /c/Users/LOQ/gapwt-f5
git log --oneline -1                     # 6fa51d9 on lane/f5-branch-cleanup
git branch -r --merged 6fa51d9 | wc -l   # 291
git branch -r --no-merged 6fa51d9 | wc -l # 84
git cherry -v 6fa51d9 origin/<branch>    # per-branch superseded vs unique-work
```

Next steps on approval: delete the 309 proposed branches (`git push origin --delete <branch> ...`) — not executed here; this lane only reports the inventory and proposes the list.

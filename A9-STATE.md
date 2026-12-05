# A9-STATE.md — Dashboard (A9) final state

Run: A9+A10 one-shot (master prompt 2026-12-04 + continuation 2026-12-04 evening).
Baseline: main `dfe4388`. This file lags main by the follow-up docs PR by design.

## What was built (per item, with proof)

### §A9.1 — dead views wired or removed
- Guardrails view WIRED (decision: wire, not delete — `TestDashboardM10_14TopLevelSectionsGone` pins the view must exist): own `go("guardrails")` case, live `GET /dashboard/guardrails` feed, working Load/Refresh/Refresh-config buttons. Proof: `TestA9Dash2GuardrailsViewWired` (served page + real handler).
- Cost Estimation wired to the real backend: `POST /api/cost/estimate` (renders server tokens/cost/cost_known/price source + basis) and `POST /api/cost/reconcile`; the card's false "not implemented GET /api/cost/reconciliation" label replaced with the real route; all three buttons work. Proof: `TestA9Dash2CostEstimateWired`, `TestA9Dash2ReconcileWired`.

### §A9.2 — unreachable view made reachable
- org-actions: nav button `data-view="org-actions"`, `go("org-actions")` case, and a per-org Manage action that opens it pre-selected. Proof: `TestA9Dash2OrgActionsReachable` + extended `TestDashboardOrgViewWired` (reachability, not just markup).

### §A9.3 — credential / selector bugs
- Quota view sends the sidebar operator key (read once, cleared) with an own key card; duplicate `quotaPoolsBody` id renamed so each view owns its element. Proof: `TestA9DashQuotaLoadSendsAdminKey`, `TestA9DashQuotaViewOwnPoolsElement`.
- Every bare-id `$()` selector fixed (whole-file sweep; zero remain). Proof: `TestA9DashBareIdSelectorsFixed` + `TestDashboardA9Dash5NoUnreferencedIds`.
- Eval Schedules double loader collapsed to ONE keyed loader driving schedules+runs+A12 feeds. Proof: `TestA9DashEvalSchedulesSingleLoader`, `TestA9DashEvalSchedulesKeyedFeedsLive`.
- Budget-templates list-load sends the key. Proof: `TestA9DashBudgetTemplatesListSendsKey`.
- Console: the false "not wired" message removed; honest per-instance empty state (the binary wires `WithAPILogCapture(NewAPILogRing(1000))`). Proof: `TestA9DashConsoleEmptyStateHonest`.
- Breadcrumb titles map: org-teams, eval-schedules, guardrails, cost-estimation (+ every new view). Proof: `TestA9DashBreadcrumbTitlesMap` (requires the quoted key form).

### §A9.4 — twelve not-built surfaces, built
1. Org invites UI (create/list-pending/accept/revoke; token shown ONCE + out-of-band note). Proof: `TestA9Dash3*` invites tests.
2. Org select UI (`POST /api/org/select`, `GET /api/org/selected`; selecting filters the org list; empty org_id clears; non-member 403). Proof: served-page + live tests.
3. Org/team edit + delete UI (PATCH/DELETE both; delete-refuses-while-teams-exist surfaced). Proof: live round-trip tests.
4. Role list/remove UI (team + org scopes; `DELETE /api/org/roles/{org_id}/{member}` — note: the spec's `DELETE /api/org/{id}/roles` is NOT registered server-side; the real route is used and named in the markup). Proof: set→list→remove round-trips.
5. Org/team analytics UI (eval spend as its own KPI + column). Proof: live tests asserting `eval_cost_usd`.
6. Operator accounts UI (list/create/disable/enable/reset-password; login overlay names the operator; disable kills that operator's sessions — proven 200→401). Proof: `TestA9Dash4Operators*`.
7. Translators view (live wire formats + derived pairs; counts computed at load, test forbids hardcoded counts; registry recount: 10 formats / 9 pairs in `internal/translate/registry.go`). Proof: `TestA9Dash4Translators*`.
8. Compression analytics view (window totals + per-provider savings table). Proof: `TestA9Dash4Compression*` (seeds real ledger rows, asserts exact totals).
9. A2A task controls (submit/inspect/cancel via the real JSON-RPC endpoint; no invented task-list endpoint). Proof: `TestA9Dash4A2ATaskControls*`.
10. Price book view (rates by model/provider; unknown = dash, never $0; raw-JSON link replaced by the view). Proof: `TestA9Dash4Prices*`.
11. Per-model latency in Benchmark (p50/p95/p99 + samples; honest 503 when the collector is off). Proof: `TestA9Dash4ModelLatency*`.
12. Resilience: REMOVE-AND-RECORD. The three unbacked fields (breaker_threshold, breaker_open_for_seconds, cooldown_seconds) are removed from the dashboard copy; the backend still 501s naming each field (no fake enforcement). Proof: `TestA9Dash4ResilienceUnbackedFieldsRemoved` + `TestA9Dash4ResilienceUnbackedStillRefused`.

### §A9.5 / §A9.6 — explorer, truth, audit
- `web/tryit.html` served at `GET /dashboard/tryit` + nav link; embedded route list proven in sync with the live route table. Proof: `TestA9Dash2TryItServedAndLinked`.
- `web/web.go` stale "Demo data" comment corrected; web/ grepped for stale demo/sample/mock claims.
- README dashboard claims replaced with the exact truth; `scripts/audit-fake.sh` extended to fail the build on (a) a `.view` section with no dispatch case and no nav button and (b) an element id referenced by nothing (six wiring channels incl. wrapper-of-referenced-descendants; degrades to UNRUN, never silent PASS). Proof: `RESULT: PASS — zero UI controls without a live backend … every .view section openable, every element id referenced`; removal runs A/B both exit 1 with the exact finding.
- §A9.6 sweep: 17 unreferenced static ids removed; 1 permanent "Loading live data…" (cache embedding meta) now fed by the live `GET /api/cache/stats`; no hardcoded numbers, no dead buttons, no invented empty states found. Proof: `TestDashboardA9Dash5EveryViewOpenable`, `TestDashboardA9Dash5NoUnreferencedIds`, `TestDashboardA9Dash5CacheEmbeddingMetaLive`, `TestDashboardA9Dash5RemovedDeadIdsStayAbsent`.
- Stale `guard.go` /api/logs comments corrected (comment-only).

## Honest NOT-BUILT (with reasons)
- §A9.4.6 "list dashboard sessions": no HTTP endpoint lists dashboard sessions (only the per-operator account list exists); adding one was outside the lane's file ownership. Session REVOKE is real and proven (disable/password-reset → immediate 401).
- §A9.4.7: the translate registry's full pair set is not exposed over any endpoint; the view surfaces live provider wire formats and the pairs in use (no invented backend work).
- §A9.4.8: per-MODE savings are not rendered because the ledger has no per-mode dimension (`CompressionByProvider` is by provider); the view renders what the endpoint returns.
- §A9.4.9: no per-owner task-list endpoint exists; `GET /api/a2a/status` stays the only task listing (nothing invented).
- §A9.4.12: the three resilience fields stay UNBUILT (router.Config reads them at engine build; no setter; cooldown derives from upstream Retry-After). Removing them from the copy was chosen over faking enforcement.
- tryit route is mounted directly on the mux (not guard-tier-classified, absent from `GET /dashboard/guard`) — deliberate, to avoid regenerating docs/fixtures for a static page; headless still 404s it.
- `audit-fake.sh` is not wired into any CI workflow (pre-existing; no workflow invokes it).
- `logs_api.go:14-15` still cites "wired in main.go:3763" (now main.go:5904) — stale line number, reported not touched; `unavailable_routes.go:68` keeps the 501 body wording (a behavioural change, out of the comment-only scope).
- Headless mode 404s `/dashboard*` by design (the dashboard needs a non-headless server).

## Final counts (recounted on merged main `47371748`, fresh clone; this file lags the follow-up docs PR by one commit by design)
- 63 packages (62 with tests), 5,934 test functions (5,933 standard `func TestX(t *testing.T)` + 1 `TestMain`), 2,074 tracked files, 404 guard-table route rows, naming gate PASS (python3 scripts/check-naming.py over `git ls-files` → exit 0, 2074 tracked files; bash scripts/check-naming.sh prints its header `=== Scanning for prohibited competitor references ===` then hangs with no exit code on this Windows 11/MSYS host (timed out at 150s, at 180s in this run, and again at 300s in an earlier run), recorded as not-completed — NOT as PASS; on the checking machine it passes: exit 0, "PASS: No prohibited references found", 25.5s and 30.6s).
- Fresh clone: `go build ./...` OK, `go vet ./...` OK, full `go test ./...` 62 ok / 0 FAIL (node-backed dashboard tests included, no skips).
- Live binary smoke: /healthz 200, /api/mcp/tools 200, /api/mcp/status 200, dashboard 404 in headless (documented), dashboard-ON server serves all new views' feeds.

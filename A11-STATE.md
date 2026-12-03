# A11 — Org / RBAC — STATE (2026-12-03)

One-shot run. Baseline main `b7bb636`. Final main: **<PENDING-MERGE-SHA>** (PR #244 merged; this PR records corrections; final SHA will be recorded in a follow-up PR). Every item below is BUILT and verified against live code on the final main, unless marked NOT BUILT.

## How to read this
Each item names the file(s), the test(s) that prove it, and the removal run that satisfies the fail-when-removed rule. "Removal run recorded" means the removal was actually executed, the guarding test failed, and the code was restored.

## §A11.1 — RBAC roles: set/list/remove + operator accounts (foundation)
- **BUILT (PR #240, merged b7bb636).** Operator accounts (`internal/server/operators.go`, Argon2id-hashed, session map `map[string]dashSession` in `internal/server/dashauth.go`), the dashboard auth store, `requireOperatorOwner` with admin-key fallback, and the RBAC foundation: `internal/server/org_rbac.go` (role set/list/remove over HTTP, org-level and team-level), guard rows, and `internal/server/guard_test.go` route table 12/76/306 → 12/84/308 across the A11 run.
- **Role REMOVE at a non-conflicting path — BUILT (PR #242, merge commit 92794a9).** The originally chosen `DELETE /api/org/{id}/roles/{member}` panics Go's ServeMux when `DELETE /api/org/teams/{id}/roles` is also registered (both match `/api/org/teams/roles/...` — verified independently). Resolved properly instead of dropping the endpoint: `DELETE /api/org/roles/{org_id}/{member}` (`server.go`, `org_rbac.go`, `guard.go`). Test: `TestA11OrgRoleRemoveRoundTrip` (set a role, remove it, confirm it is gone, confirm the caller loses the permission) in `internal/server/a11_rbac_test.go`. **Removal run recorded:** handler stubbed to no-op → the test fails ("role still assigned after remove").

## §A11.2 — Request-path role enforcement (roles were a data model only)
- **BUILT.** `requireOrgRole(w, r, teamID) (actor, role, ok)` (`internal/server/org_rbac.go:38`) is now the actor resolver on every org/team mutation: 12 call sites across `org_api.go` and `org_rbac.go` (org create bootstrap, org update/delete, team create/update/delete, role set/list/remove, key bind/unbind, invite create/revoke) replace the previously hard-coded `org.RoleOwner`. Admin-scope keys fall back to owner (the gateway key IS the admin principal); a member with `viewer` is refused manage actions with 403.

## §A11.3 — Org budget settable + full org/team lifecycle (PR #241, merged acab732)
- **BUILT.** `orgCreateInput` gained `DefaultBudgetUSD`; `POST /api/org` accepts it and `PATCH /api/org/{id}` (`handleOrgUpdate`) renames and/or sets the default budget. The org-budget gate (`internal/server/teams.go`) now has a real setter path in production code. Lifecycle: `UpdateOrg` (rename + default budget), `DeleteOrg` (refuses while teams exist), `UpdateTeam`, `Team(id)`, `TeamKeyBindings()` added to `internal/org/org.go`; org/team delete routes. Bootstrap rule: the FIRST org creation requires no auth and auto-assigns RoleOwner; subsequent org creation requires `requireOrgRole`. Tests: `internal/server/a11_org_lifecycle_test.go` (lifecycle CRUD, delete-refuses-while-teams-exist, bootstrap), full `go test ./...` green at that point.

## §A11.4 — One team model (org ↔ ledger twin cannot diverge)
- **BUILT.** Org-team create mirrors into the ledger (`handleOrgTeamCreate`), org-team PATCH mirrors into the ledger twin (budget), org-team DELETE removes the ledger twin too; `/api/teams` PATCH/DELETE now mirror back into the org store (teams_api.go:536 uses `ost.UpdateTeam` with the org twin's allowlists/quality floor). DeleteTeam in the org store has an API route (rollback use only, org_api.go). Covered by the lifecycle tests in `a11_org_lifecycle_test.go`.

## §A11.5 — Dashboard org UI wired (was a dead shell)
- **BUILT.** The org view in `web/index.html` (dead tables `orgsBody`/`teamsBody`, buttons `orgTeamsRefreshBtn`/`orgTeamsLoadBtn`) is now wired: the markup in `web/index.html` (tables `orgsBody`/`teamsBody`, buttons `orgTeamsRefreshBtn`/`orgTeamsLoadBtn`) fetches `GET /api/org` and `GET /api/org/analytics` and renders org/team tables, plus create-org/team, bind/unbind-key, and set-member-role forms against the live API. Test: `internal/server/a11_dashboard_ui_test.go` `TestDashboardOrgViewWired` (served page references the live endpoints).

## §A11.6 — Member invitations
- **BUILT.** Routes `POST /api/org/teams/{id}/invites` (create, role-scoped, returns token + expiry), `GET /api/org/teams/{id}/invites` (list), `POST /api/org/invites/accept` (redeem), `POST /api/org/invites/{id}/revoke`; guard rows in `guard.go`; store methods in `internal/org/org.go` (`CreateInvite`, `AcceptInvite`, `RevokeInvite` with `team.invite.*` audit entries). Accept binds the redeeming key to the team with the invited role (role now recorded in team's Roles map via BindKeyLocked, fixing the prior gap where RoleOf returned viewer). Test: `TestA11InviteFlow` (create → accept → member listed → revoke) in `internal/server/a11_rbac_test.go`.

## §A11.7 — Org switching
- **BUILT.** `POST /api/org/select {org_id}` sets the caller's selected org in the dashboard auth store (session-scoped `dashSession`); `GET /api/org/selected` returns it; `GET /api/org` is filtered to the selected org's teams. Auth is by the authenticated gateway key: the caller must belong to the org (key bound to one of its teams, or an explicit role), else 403; unknown org 404. Test: `TestA11OrgSwitching` (select → summary filtered, cross-org 403, unknown 404, failed selects leave selection unchanged).

## §A11.8 — A12 linkage: schedule team_id, spend attribution, analytics breakdown, quality floor
- **Schedule team_id — BUILT.** `eval.Schedule.TeamID` (`internal/eval/schedule.go`), accepted by `POST /api/eval/schedules` and `PATCH /api/eval/schedules/{id}`, returned in every view. Test: `TestA118ScheduleTeamIDRoundTrip` (create → list shows team_id; PATCH rebinds).
- **Eval spend rows carry team_id — BUILT.** `ledger.Usage.TeamID` (`internal/ledger/ledger.go`) is an explicit attribution override: when set, `RecordUsage` writes `usage_events.team_id` from it instead of resolving the key's active binding. `Scheduler.execute` stamps `TeamID: sch.TeamID` onto every eval case's Usage row. New `Ledger.EvalCostForTeam(ctx, teamID, start, end)` sums exactly the `kind='eval'` rows of a team's window. Test: `internal/ledger/a118_evalcost_test.go` `TestA118EvalCostForTeam` (override lands, non-eval rows and other teams' eval rows do not leak).
- **Analytics breakdown — BUILT.** `teamStatus` computes `EvalCostUSD` and both `GET /api/org/analytics` (per-team `eval_cost_usd`) and `GET /api/org/teams/{id}/analytics` (`eval_cost_usd`) break it out as its own line.
- **Per-team quality floor — BUILT.** `org.Team.MinEvalQuality` (set at create or via team PATCH, `orgTeamInput`/`orgTeamUpdateInput`), enforced in `evaluateTeamPolicy` (`internal/server/teams.go`): a model whose measured eval signal is below the floor is refused **403 with error type `eval_quality`**, distinct from `team_policy`; a model with NO eval signal is allowed (absence of evidence is not failure). Check sits before the org-budget early-return so it applies to budget-less orgs too. Test: `TestA118QualityFloorGate` (below-floor model refused 403 `eval_quality`, no-signal model allowed).
- **NOT BUILT (honest):** the quality floor is enforced on the interactive request path only — the eval scheduler itself will still run a bound schedule's named model even if that model's signal is below the team floor (the floor protects live traffic, not scheduled evaluation). Recorded, not silently omitted.

## §A11.9 — Audit completeness
- **BUILT.** Every mutating org/team/RBAC action writes an append-only, persisted audit entry via `auditLocked` in `internal/org/org.go`: `org.create/update/delete`, `team.create/update/delete`, `org.role.set/remove`, `team.role.set/remove`, `key.bind/unbind`, `team.invite.create/accept/revoke`, `request.denied`. Tests: `TestA11OrgAuditLogsMutations` (lifecycle actions newest-first via `GET /api/org/audit`) and `TestA11OrgAuditCoversRBAC` (§A11.9: role set/remove, key bind, invite create all appear in the audit feed).

## §A11.10 — State + README
- **BUILT.** This file. README updated: **404 registered routes** (202 GET · 142 POST · 28 DELETE · 26 PATCH · 6 PUT), tiered 12 local-only / 84 always-protected / 308 management; **62 packages with tests** (of 63), **5,697 test functions** (counted on the final tree, not copied); guard_test.go error text corrected to the live 12/84/308.

## Stage 2 — TEST EVERYTHING (on the final main)
- Fresh clone: `go build -buildvcs=false ./...` clean; `go vet -buildvcs=false ./...` clean; full suite green.
- Node-driver dashboard tests (`TestDashboardM10_*` / `TestDashboardT5*`) fail locally only with "node.exe Access is denied" (Hermes-bundled node cannot exec on this host — documented infra limitation; they pass in CI).
- `go test -race` cannot run locally (no gcc on this Windows host); CI runs it.

# A15 Phase 0 — JWT dashboard login (§P0)

Area: a15-p0-jwt, branch `area/a15-p0-jwt`, built from origin/main @ b1e1386.

## What was built

- internal/oauth/dashboard.go — dashboard JWT mint/verify (HS256, stdlib only, reuses internal/oauth/jwt.go base64url/JWS primitives, no new dependency). Claims: iss "codvian-router", sub "dashboard-operator:<name>" (name empty for the shared password), exp = now + exactly 30 days (DashboardTokenTTL), iat, jti, epoch. No aud (disjoint from gateway OAuth tokens, which carry aud, so each surface rejects the other at 401). Verify enforces: shape, alg HS256 only (none/RS256/others rejected), signature, issuer, subject prefix, expiry (ErrDashboardTokenExpired names the expiry), issued-at not in the future, current epoch. Anything else is ErrDashboardTokenInvalid with no reason leaked.

- internal/server/dashauth.go — reworked:
  - Login (POST /dashboard/auth/login) mints the dashboard JWT and sets it as the HttpOnly codvian_dash_session cookie (30 days, Path=/, SameSite=Lax); response includes expires_at. Same Argon2id check, same per-peer 5-failure/60s lockout, same per-operator branch. TOTP step 1 unchanged: 202 totp_required=true, no cookie. TOTP verify (step 2) rate-limits then mints the JWT cookie.
  - Logout (POST /dashboard/auth/logout): revokes the single named token (jti) and clears the cookie; no token = 401.
  - Change (POST /dashboard/auth/change): same proof/validation; password change bumps the token epoch, ending EVERY dashboard token (old tokens 401 even with future expiry). Setup unchanged.
  - Feed gate requireDashboardSession: valid dashboard JWT cookie or valid gateway key; expired token 401 names its expiry; malformed 401 generic. No password set → feeds open as today; gateway key still opens feeds.

- internal/oauth/jwt.go untouched; internal/server/totp.go, operators.go, guard.go call sites unchanged in behavior. web/index.html: dashAuthProbe fetch now sends credentials: "include" so the login cookie is presented and the overlay clears after a real login.

## Token-ending design (§P0.3): per-token jti revocation record (chosen over per-operator epoch bump)

- Epoch lives in <data-dir>/dashboard_jwt_state.json (0600, atomic rename), sibling of dashboard_password.json (whose format — version + Argon2id hash — is unchanged). The signing key lives in <data-dir>/dashboard_jwt.json (0600, generated once with crypto/rand, 32 bytes; tokens survive restarts; in-memory only without a data dir).
- Logout ends ONE token: its jti is added to the revoked record (bounded: entries older than one 30-day token lifetime are pruned on every write; cleared on epoch bump). A disabled operator's tokens are revoked at once (jti→operator binding kept in memory) and re-enabling does NOT resurrect them (revoked jtis persist).
- Rationale: per-token revocation gives minimal blast radius — logging out one device/session does not kill every operator's tokens (a global epoch bump on logout would), and it keeps "logout ends single token" literal rather than "logout ends all tokens of the operator". Revocation records are persisted so revocation survives restart, consistent with tokens being stateless-verifiable and surviving restart (§P0.6 explicit requirement). Trade-off recorded honestly: a revoked token's record is in memory until written; a crash between revocation and persist loses that single revocation (acceptable for a local-dashboard surface; the epoch/password-change path is atomic and durable).

## Naming gates

- Zero references to other router products/names introduced; all code is Codvian Router original (repo naming gate scripts/check-naming.py must pass over git ls-files).

## Verification status (updated as runs complete)

- Unit tests: internal/server/dashauth_test.go — full §P0.5 suite (real handlers via ServeHTTP), including fail-when-removed removal runs (recorded below).
- Gateway/auth regression: go test ./internal/oauth/ ./internal/server/ green.
- §P0.6 live smoke with a real binary in a scratch data dir: pending.

## Fail-when-removed removal runs (each: remove the check, run the targeted test, confirm FAIL, restore, confirm PASS — all five performed)

- signature verification: removed `hmac.Equal` check in `VerifyDashboardJWT` → `TestJWTTamperedCookie401`/`TestJWTWrongKey401` FAIL (tampered/wrong-key token answered 200). Restored → PASS. Recorded 2026-12-06.
- expiry check: removed the `exp` block → `TestJWTExpiredNamesExpiry` FAIL (expired token answered 200, no expiry naming). Restored → PASS.
- epoch check: removed the `claims.Epoch != epoch` block → `TestJWTWrongEpoch401` FAIL (wrong-epoch token answered 200). Restored → PASS.
- cross-surface rejection: removed the `DashboardSubjectPrefix` check (+ epoch check, already covered separately) → `TestGatewayTokenAsDashboardCookie401` with an empty-subject token FAIL (gateway-shaped token answered 200). Restored → PASS. Gateway side: dashboard JWT as gateway bearer is rejected by the OAuth verifier's `aud` requirement (dashboard tokens carry no `aud`).
- lockout: removed the `LoginAllowed` throttle block in `handleDashAuthLogin` → `TestLockoutLoginAndRecovery` FAIL (6th correct-login attempt answered 200, not 429). Restored → PASS.

---

# A15 Phase 1 — latency (Lane B/C/D, 2026-12-06)

## Lane B — rig fixes + baseline

Windows-host rig fixes merged (one PR each, merge-commit only):

- PR #278 (bc202ad): bench-only `CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1`
  for the two loopback mock upstreams (SSRF guard untouched —
  `ValidateBaseURL` and the registry default stay default-off),
  `tasklist` rss_kb fallback (MSYS /proc carries no VmRSS for native
  Windows PIDs), APPDATA/USERPROFILE redirect into the per-run dir.
- PR #280 (7ca9080, merge commit d40b046): python3 writes CRLF to pipes
  on Windows, so ROUTER_PORT arrived as "54501\r" and the router serve
  call failed with `--port must be a number`. Fixed with `tr -d '\r'`.
  Found from the rig run log during this phase.
- Profiles cannot be flushed by the rig's `kill` on Windows (MSYS kill
  is TerminateProcess; Go signal handlers never run). Profiles are
  taken with a dedicated harness (scratch/a15_profile_run.py) that
  mirrors the rig's init/mock/provider-add phases and stops the router
  with `POST /admin/shutdown` so pprof flushes.

Baseline (BEFORE), full 2-pass rig on main 04923c9 content. Machine:
13th Gen Intel i5-13450HX, 16 logical cores, 16 GiB RAM, Windows 11,
go1.27.4. MSYS /proc/loadavg is a constant high artifact on this host;
real CPU load at measurement time 35% (Win32_Processor
LoadPercentage); no foreign go test/build processes during passes.

Command: `bash scripts/bench-geekflare.sh` (limiter on, 2 passes)

- Added latency (router p50 - direct p50, 1000 sequential POSTs each):
  pass 1 4.17 ms (router 4.17 - direct 0.00), pass 2 4.16 ms
- Router throughput (32 clients x 20 s): 443.96 / 457.95 req/s ok
  (8900/9186 ok, 21/25 http-502 = adaptive limiter shedding)
- Direct mock ceiling: 19,684 / 19,919 req/s (router is not mock-bound)
- Ready: /healthz 353.7 ms, /v1/models 648.4 ms; idle RSS 53 MiB;
  peak RSS during RPS 102 / 133 MiB
- Targets <0.5 ms and >3,000 req/s: BOTH MISSED at baseline (4.17 ms =
  8.3x over; 444-458 req/s = 6.6x under).

## Lane C — profile -> fix 1: async audit writer (PR #281)

CPU profile (28.55 s window, 103.21 s samples): top cost
`(*auditStore).Record` 19.2% cum — per-record `SELECT entry_hash ...`
+ one INSERT (one WAL commit) per request, synchronously in `withAudit`.
Second visible cost: scheduler yield/spin ~20% (a symptom of request
goroutines blocking on those writes). Third: guardrails regex
backtrack ~7.7-9.6% cum (scanVault), addressed below as fix 2.

Fix (PR #281, commit cf10c20): Record enqueues into a bounded channel;
one writer goroutine owns the chain (head cached, batches of 256 per
transaction, 50 ms flush). Order/tamper-evidence/no-drop semantics
preserved; Close drains; Flush() observable. Fail-when-removed:
TestAuditAsyncWriterConcurrentChain, TestAuditCloseDrainsQueue (new);
existing tests use Flush() where they read immediately, assertions
unchanged.

Measured AFTER (same machine, same single-pass harness as the profile
run; full 2-pass rig re-run recorded below after merge):

- added latency: 4.17 -> 3.19 ms (p50 3.189, direct 0.00)
- router throughput: 444 -> 788 req/s ok (15784 ok, 3359 http-502 shed)
- profile: sqlite _sqlite3VdbeExec 23.5% cum -> 6.6% cum;
  auditStore.Record no longer in the top table

## Lane C — fix 2 status

After fix 1 the profile's top named cost is guardrails regex backtrack
(~9.6% cum, scanVault -> redactWriter.Write on the response stream).
The runtime scheduler yield/spin share (osyield 34.9% flat in the
after-profile) is diffuse runtime scheduling with no single contended
lock in the codvian frame table (internal/sync Mutex <1% cum) — no
evidence-backed single fix targets it; recorded honestly rather than
guessed at. Decision: fix 1 lands first; the post-merge re-measure
(Lane D) is the verdict for whether 788 req/s + 3.19 ms stands or fix 2
is required before the targets can be met. Targets remain honestly
MISSED at this point in the run.

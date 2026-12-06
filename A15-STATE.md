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

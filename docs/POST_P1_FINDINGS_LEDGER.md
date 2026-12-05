# Codvian Router — Post-P1 Findings Ledger

**Audited HEAD:** `08cadc03db43c27fe014f47a020134490ed2723e` (main)
**Evidence convention:** every location is `file:line` at that commit; "Repro" is the exact command or `static` (source inspection). Status is one of CONFIRMED, NEEDS MANUAL VERIFICATION, BLOCKED. No finding is asserted without a location and an evidence string.
**Severity:** CRITICAL / HIGH / MEDIUM / LOW / INFO. **Priority:** P0 (before safe production operation) / P1 (before the next milestone) / P2 (planned engineering) / P3 (optional).
**RT** = a regression test is required (yes/no).

Totals: **80 findings — 2 CRITICAL, 6 HIGH, 22 MEDIUM, 41 LOW, 9 INFO** (AUD-SEC-001 is now FIXED; AUD-SEC-010 was added during the hotfix). Statuses: 77 CONFIRMED, 2 NEEDS MANUAL VERIFICATION (AUD-REL-005, AUD-CFG-005); environment-blocked checks are recorded in the audit doc §17, not as findings.

## P1 CLOSURE — 2026-11-25

**Status: P1 COMPLETE.** Closed on merged `main`, not on a feature branch.

| Item | Value |
|---|---|
| PR | #79 `pre-p2-remediation` → `main` |
| Merged head SHA | `a7a671e97fd218d4242f4fa744fbc02b8557bdb9` |
| Merge commit SHA (`main`) | `6e1e8650e70dbc5a297f0cca9127f143aabe3b3c` |
| Merged by / at | `raunakiitp` — 2026-11-25T20:03:57Z |
| Merge method | merge commit (no squash, no force, no check bypass) |

### Branch protection on `main` at closure

Read back from `GET /repos/raunakiitp/CodvianRouter/branches/main/protection` after the update — reported from the response, not from the request.

| Setting | Value |
|---|---|
| Required status checks | `ci`, `client-smoke`, `bench-smoke`, `sbom-and-vuln`, `playwright` |
| Strict (branch must be up to date) | true |
| Required approving reviews | **0** (solo-maintainer repository; the owner is the only reviewer) |
| Dismiss stale reviews | true |
| Enforce admins | true |
| Force pushes | false |
| Branch deletions | false |
| Required linear history / conversation resolution | false / false |

### Post-merge verification, on the merged `main` commit

| Command (local checkout of `main` at the merge commit) | Result |
|---|---|
| `go build ./...` | exit 0 |
| `go vet ./...` | exit 0 |
| `GOOS=linux go vet ./...` | exit 0 |
| `go test ./... -count=1` | **53 packages ok, 0 FAIL** — exit 0 |
| `bash scripts/check-naming.sh` | `PASS: No prohibited references found.` — exit 0 |
| `git ls-files \| python3 scripts/check-naming.py` | `PASS: No prohibited references found.` — exit 0 |

GitHub check-runs on the merge commit `6e1e865`: `ci`, `client-smoke`, `bench-smoke`, `sbom-and-vuln`, `playwright` — all **completed/success**. The `main` push workflows (`ci`, `client-smoke`, `bench-infra-smoke`, `browser-smoke`, `supply-chain`) are all **success** on the same commit.

Targeted P1 regression/security evidence on the merged commit (filtered runs; 109 tests, 0 failures):

| Area | Tests | Result |
|---|---|---|
| SSRF / outbound destination validation / DNS rebinding / redirects | 14 | pass |
| Responses cross-tenant isolation and ownership propagation | 32 | pass |
| Atomic budget reservation, settlement, refund, relay and batch accounting | 17 | pass |
| WebSocket authentication, origin and budget enforcement | 12 | pass |
| Streaming and cancellation paths | 23 | pass |
| Ledger drift, reconciliation and error handling | 11 | pass |

### P1 blocker status at closure

- **Relay atomicity** — `/v1/messages` takes the same atomic budget reservation as the other paths and settles/refunds it on every exit (served, upstream failure, cancellation, partial stream, guardrail block). Concurrent requests cannot exceed the cap; falsified against the pre-fix behaviour (5 concurrent requests admitted all 5 before the fix, exactly 2 after).
- **Responses ownership** — the internal chain walks pass the caller's owner id, so session listing, session detail and input-token resolution work against production-shaped records, and another tenant's session stays invisible.
- **WebSocket** — the logging `statusRecorder` now implements `http.Hijacker`, so `/v1/ws` upgrades instead of answering 500.
- **SSRF policy** — provider base URLs are validated against the egress guard, with an explicit, default-off operator opt-in (`CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS`); no production path hardcodes the bypass, and tests opt in explicitly.
- **AUD-SEC-009 — REMEDIATED.** Local half verified on this host: `remote.origin.url` carries no credential, there is no `url.*.insteadOf` rewrite and no `http.*.extraheader`; credentials come from the credential helper chain. Owner-confirmed: the previously exposed token was revoked and replaced. No token value appears in this file or any other tracked file (a token-shape scan of all tracked files finds only `x-access-token:` scheme text and one synthetic test fixture).
- **Catalog identity restored.** `internal/catalog/providers_reference.go` and the generated catalog-audit artifacts keep the real provider data with coherent `ID`/`Name`/`Alias`/`Website`. This matches the recorded AUD-DOC-001/002 exception ("Kept and disclosed: ... real provider-catalog entries") and the naming gate's own exemption list; the naming gate must not be satisfied by renaming real catalog data.
- **Naming gate self-match fixed.** Both scanners previously failed against an otherwise clean tree because their own comments and the assembled parity regex contained the literals they search for. The patterns are now assembled from fragments, and the assembled regex was verified byte-identical to the original, so matching behaviour and reach are unchanged and every tracked file is still scanned.
- **Open P1 remediation blockers: none.** Remaining ledger rows are P2/P3 engineering work.
- **P2 implementation has NOT started.**

---

> **Review-blocker addendum (this branch, after the PR #76 code review).** Four of the resolutions below were found INSUFFICIENT or UNSAFE by review and were fixed again, on evidence, with the reviewer's defects reproduced by test:
> - **AUD-REL-005** — the first recovery quarantined after ANY open error, so a busy/locked/permission/I-O/disk-full/unsupported-pragma/migration failure would have renamed a VALID ledger and silently started an empty one. Now: quarantine only on positively identified corruption (`PRAGMA quick_check` against a COPY, so the probe cannot mutate sidecars), operational failures leave the database and its sidecars untouched, no-verdict means no quarantine, and a file too large to probe bounded is never quarantined. 13 tests.
> - **AUD-SEC-002** — the first fix recorded a zero-token, zero-cost row when the provider reported no usage, which left the exact budget bypass the review describes open (the gate reads accrued spend from the same ledger). Now: a conservative, rounded-UP local estimate is charged and PRICED, marked per `LocalEstimatePromptTokens`' documented contract as locally measured, and logged; streams are charged for the bytes actually delivered; one row per request means no double charge. Falsified against the pre-fix behaviour with real output. 6 tests.
> - **AUD-SEC-010** — owner scoping leaked nothing, but records written before it deserialise with an empty owner and were silently STRANDED. Now: a versioned index (v2, v1 still loads), an admin-scoped forensic listing and reclaim endpoint (`GET /admin/files/legacy`, `POST /admin/files/reclaim`, both TierAlwaysProtected), a refused empty owner, and no cross-key reassignment. Tested against a hand-written pre-change v1 fixture. 7 tests.
> - **AUD-PERF-001** — the O(1) counter stands; cancellation is now proven, not assumed: a client disconnect cancels the upstream call (the mock records the cancellation), and the relayed path has no retry loop to amplify a non-retryable failure. 2 tests.
>
> Status of the delegated remainder:
> - **AUD-PERF-003 / AUD-PERF-004** — work landed in `3c70aa3` (pooled relay transport keyed by provider + credential fingerprint, reusable nadir transport, request-level token-count memo). Verified on this host: `go build ./...` exit 0, packages provider/tokencount/router `ok`, `TestRelayTargetCarriesPoolKeyFingerprint` and `TestDefaultNadirTransportReusesWarmConnections` pass, and `BenchmarkPoolTransportConcurrentDialReuse` measures **0.0765–0.1000 dials/op** (under one dial per op: connections genuinely reused). The workstream's own before/after narrative had not arrived when this was written and is not asserted.
> - **AUD-TEST-001** — **PARTIAL, NOT VERIFIED; the failures are now CLASSIFIED as driver rot, not router defects.** Harness made hermetic in `0b31682`; when run by hand against a router built from a pristine `git archive HEAD` snapshot the drivers execute and each driver exits 1 on a small number of stale assertions. Cause, evidenced:
>   1. `smoke-client-claude-code.py` K2 asserts that `x-api-key` alone returns 401, but P1.3 deliberately made vendor-header keys authenticate (documented in `docs/client-compatibility-matrix.md` and pinned by `TestP13GatewayKeyXApiKeyAuthenticates`), so K2 fails and K5 then observes 2 upstream hits where it expects 1.
>   2. The trace-recorded checks (claude-code K4, cursor U3, aider A3 — the `attempts=[]` symptom seen here too) fail because `/dashboard/trace` records a success attempt ONLY for tool-call requests; plain chat, `/v1/messages` and streaming legitimately record none.
>   3. The "unauthenticated → 401" checks (K8/X8/L8/A7) intermittently returned a socket error on Windows and are flagged NOT VERIFIED on Linux.
>   One observation is still unexplained and is NOT attributed: in this session's runner invocation the upstream-down negative check returned 200 with a fresh response id (`stop_mock` terminates and reaps the child), which is consistent with a reply served from the router's own cache — reconcile that separately from the three causes above.
>   **Superseded at P1 closure (2026-11-25).** This was written while the CI job could not run: the token then lacked the `workflow` scope, so the workflow file could not be pushed. The credential now carries `workflow`, the workflow landed, and the drivers were reconciled with current server behaviour — `client-smoke` is **SUCCESS** in CI on `main` at the closure merge commit `6e1e865`, and AUD-TEST-001 is FIXED (see the final table). The "expected RED" verdict below is the historical prediction, not the current state.

---

## CRITICAL

### AUD-SEC-001 — Vendor-header authentication bypasses per-key identity, policy, budgets and tenant isolation — **FIXED**
- **Sev/Pri:** CRITICAL / P0 · **Category:** Security / tenant isolation · **RT:** yes
- **Resolution:** fixed on branch `aud-sec-001-identity-hotfix` (see the resolution block at the end of this entry) — identity now resolves through `requestKey`, per-key policy fails closed, `batchVisible` treats an empty owner as visible only to an equally-unowned caller, and the batch routes fail closed on an unresolvable credential.
- **Location:** `internal/server/server.go:2284` (`callerKeyID`) vs `internal/server/server.go:2169` (`requestKey`); consumers `server.go:2078` (`keyPolicyAllows`), `server.go:5154` (`req.CallerID`), `internal/server/batches.go:240` (`batchVisible`)
- **Evidence:** `callerKeyID` parses only the `Authorization` header: `auth := r.Header.Get("Authorization"); ... if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" { return "" }` — while `requestKey` (used by `authorized`/`requireScope`) also returns `X-Api-Key`/`X-Goog-Api-Key`. `keyPolicyAllows` then does `keyID := s.callerKeyID(r); if keyID == "" { return true }`. `batchVisible`: `if callerID == "" || b.OwnerKeyID == "" { return true }`. 60 call sites of `callerKeyID(r)` exist across `internal/server/`.
- **Repro:** static; functional: send a key that has an IP allowlist/budget/limits as `X-Api-Key:` instead of `Authorization: Bearer`, then `GET /v1/batches`.
- **Impact:** any holder of a restricted key authenticating via a vendor header acts as "no key": per-key IP/endpoint policy, per-key USD budget + reservations, per-key RPM/TPM/RPD, per-key guardrail scope and prompt-cache tenancy are all bypassed, and — because `batchVisible` treats the empty owner as all-visible — they can list/read/cancel/delete **other key owners' batches**.
- **Fix:** resolve the identity through `requestKey(r)` in `callerKeyID` (vendor headers accepted), and change `batchVisible` so a missing/empty owner is never treated as visible to others.
- **Deps:** regression from PR #72 (P1.3).

**Resolution (verified):**
- **Commit:** `7b10b4e` · **PR:** #75 (branch `aud-sec-001-identity-hotfix`).
- **Changes:** `internal/server/server.go` — `callerKeyID` resolves the credential through `requestKey` (Bearer / `X-Api-Key` / `X-Goog-Api-Key`) and names a JWT caller only when its client id is non-empty; `keyPolicyAllows` fails closed (403) when a credential was presented, the verifier can name identities, and none resolved; new `credentialPresented` / `identityResolvable` helpers. `internal/server/batches.go` — `batchVisible` returns true for an empty caller id only when the batch is also unowned. `internal/server/batches_api.go` — new `batchCaller` used by all seven batch routes (fail closed on an unresolvable credential).
- **Tests:** `internal/server/p13_security_hotfix_test.go` — `TestAUD_SEC_001_VendorHeaderIdentityResolution` (all three headers resolve to the key ID; no credential → empty; `Basic` is not a credential), `TestAUD_SEC_001_PerKeyPolicyEnforcedViaVendorHeader` (an endpoint-restricted key is 200 on the allowed path and 403 elsewhere under every header), `TestAUD_SEC_001_CrossKeyBatchIsolation` (key B via `X-Api-Key` cannot list/read/cancel/delete key A's batch; key A still reads its own), `TestAUD_SEC_001_EmptyOwnerFailClosed` (empty owner is not a wildcard).
- **Failure-before-fix evidence:** with the source change reverted, all four tests fail and the leak reproduces verbatim — `cross-key leak: key B's list contains key A's batch batch-968d401e8b8cc04f5b193858`; `X-Api-Key: callerKeyID = "" , want the key ID "gk_c1ec98aa7cc2453d"`.
- **Test-helper note:** `waitBatchStatus` in `internal/server/batches_api_test.go` polled the store as `get(id, "")`, which relied on the old wildcard; it now reads the store through a test-only `batchByIDUnscoped` accessor. No production behaviour was relaxed to keep any test green.

### AUD-SEC-009 — GitHub access token embedded in the local git remote URL
- **Sev/Pri:** CRITICAL / P0 · **Category:** Secrets / delivery hygiene · **RT:** no (operational)
- **Location:** local git config `remote.origin.url` (not a tracked file — `git grep x-access-token` over the tree is clean)
- **Evidence:** `git config --get remote.origin.url` → `https://x-access-token:***@github.com/raunakiitp/CodvianRouter.git`; `credential.helper=cache`
- **Repro:** `git config --get remote.origin.url | sed -E 's/(x-access-token:)[^@]*/\1<REDACTED>/'`
- **Impact:** the token is exposed by any `git remote -v`, CI log echo, screen share or paste, and violates the project's own rule ("Do not put tokens in remote URLs"). It is not committed, so the public repository is not exposed.
- **Fix:** rotate the token, set the remote to `https://github.com/raunakiitp/CodvianRouter.git`, and push using `gh auth git-helper` (the workflow this host already documented) instead of a credentialed URL.
- **Deps:** none.

---

## MEDIUM-adjacent to the hotfix (documented, NOT fixed here)

### AUD-SEC-010 — Uploaded files are not owner-scoped: any key can list and download every key's files
- **Sev/Pri:** MEDIUM / P2 · **Category:** Security / tenant isolation · **RT:** yes
- **Location:** `internal/files/store.go` (no owner column) and the Files API routes (`/v1/files`), documented in `internal/server/batches_api.go:23-30`
- **Evidence:** the batch package doc states it plainly: "the Files store records no owner for an uploaded file (M8.7 design — the Files API itself lists every file to any key), so the create handler CANNOT check that the input file belongs to the caller's key"; the same comment notes the upstream project fixed exactly this as a published advisory for null-owner/foreign input files.
- **Repro:** static; functional: key A uploads a file, key B calls `GET /v1/files` / `GET /v1/files/{id}/content` and reads it.
- **Impact:** every gateway key can enumerate and download every other key's uploaded content, and can reference another key's file as a batch input.
- **Fix:** add an owner column to `files.File` (owner = caller key id at upload), scope list/get/content and batch input-file resolution to the owner, and refuse a null/foreign owner (the upstream behaviour).
- **Deps:** the Files store is a separate slice; it needs its own change + migration.
- **Note:** outside the AUD-SEC-001 scope of the hotfix by explicit instruction; recorded here so it is not lost.

---

## HIGH

| ID | Title | Category | Location | Evidence | Repro | Impact | Fix | RT | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AUD-SEC-002 | Verbatim `/v1/messages` relay records no ledger row, so relayed spend is invisible to budgets | Security / accounting | `internal/server/relay.go:266`, `:1059-1061`, `:1160-1161`; pre-check `relay.go:359` | `// No ledger row is recorded here: a verbatim-forwarded request's spend is never recorded in the ledger even on success (standing relay gap)` | static | A key with a rolling/calendar USD budget can spend without limit over verbatim Anthropic relays; the pre-send check reads a stale figure | Record the relayed response's usage as a ledger row (or refuse verbatim relay for budgeted keys) | yes | CONFIRMED |
| AUD-REL-001 | Chat path maps upstream 429/quota/5xx to a generic 502 and drops `Retry-After` | Reliability / API | `internal/server/server.go:7165` (`handleEngineError`); correct patterns at `internal/server/images.go:433,447` and `gemini_native.go:870,874` | `if cls := provider.ClassifyError(err, provider.EndpointChatCompletions); cls.Decision == provider.DecisionStop && cls.Status >= 400 && cls.Status < 500 { ... }` then `s.writeUpstreamFailure(w)` (502); `grep -c RateLimitError internal/server/server.go` = **0** | static | Clients cannot back off honestly; the OpenAI surface is inconsistent with images/Gemini which already answer 429/402 | Add `RateLimitError→429` (+ `Retry-After`) and `QuotaError→Status` branches before the generic 502 | yes | CONFIRMED |
| AUD-PERF-001 | Streaming handler retains the entire response body in a `strings.Builder` that is only ever read for its length | Performance / memory | `internal/server/server.go:7363` (`var sent strings.Builder`); writes `:7549,:7593,:7679`; reads `:7766,:7800,:7877,:7918` | 3× `sent.WriteString(...)`, **0× `sent.String()`**; all reads are `sent.Len() == 0 && !headersSent` and `"stream failed after %d bytes sent"` | `grep -n "sent\.WriteString\|sent\.Len\|sent\.String" internal/server/server.go` | every in-flight stream holds its full completion text in memory to compute a boolean → memory grows with concurrency × response size, uncapped | replace with a `bool headersCommitted` / `int bytesSent` counter | yes | CONFIRMED |
| AUD-PERF-002 | SQLite ledger uses one connection for reads and writes, serialising every budget check behind the async batch writer | Performance | `internal/ledger/ledger.go:1073` (`db.SetMaxOpenConns(1)`) | `SetMaxOpenConns(1)` with the comment "Single writer connection"; measured `BenchmarkGetKeyBudgetMiss 16,057 ns/op`, `BenchmarkCheckBudgetOrErrorMiss 16,972 ns/op`, `BenchmarkCommitBatch256 27,540,165 ns/op` | `go test ./internal/ledger/ -bench='BenchmarkGetBudget\|BenchmarkCheckBudget\|BenchmarkGetKeyBudget' -benchtime=2000x -run='^$'` | per-request budget gates and reservations contend with the batch writer's fsync latency | separate read connection(s) (WAL supports concurrent readers) or serve budget reads from the request memo | no | CONFIRMED |
| AUD-API-001 | `/v1/messages` returns OpenAI-shaped errors non-streaming but Anthropic-shaped errors when streaming | API / protocol | `internal/server/relay.go:196,253,287,307,309,323,327,452` (`writeError`) vs `relay.go:988,999,1601` (`{"type":"error","error":{"type":"api_error",...}}`) | `grep -c "writeAnthropicError\|writeMessageError" internal/server/relay.go` = **0** | static | an Anthropic-native SDK cannot parse validation/upstream failures (no top-level `type`, no `error.type`) on the same endpoint whose stream errors are Anthropic-shaped | add a `writeAnthropicError` helper and use it on every `/v1/messages*` error path | yes | CONFIRMED |
| AUD-CODE-001 | Key disable/enable/revoke swallow the config-persist failure and return 200 | Code quality / security durability | `internal/server/b8_key_extended.go:54` (disable), `:86` (enable), `:118` (revoke), `:279` (persist) | `s.cfg.GatewayKeys[i].Disabled = true` → `if s.configPersist != nil { _ = s.configPersist() }` → `writeJSON(w, http.StatusOK, ...)`; contrast the correct rollback+500 in `internal/server/admin_keys_api.go:656` | `rg -n "configPersist" internal/server/b8_key_extended.go` | a failed write reports success; a **revoked** key becomes valid again after a restart (and an enable silently does not persist) | check the error, roll back the in-memory mutation, return 500 | yes | CONFIRMED |

---

## MEDIUM

| ID | Title | Category | Location | Evidence | Repro | Impact | Fix | RT | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AUD-REL-002 | Async ledger writer drops failed batches with no retry | Reliability / accounting | `internal/ledger/async.go:338` | `fmt.Fprintf(os.Stderr, "ledger: async batch commit failed (%d rows may be lost): %v\n", ...)`; doc: "Failed rows are lost" | static | silent under-counting of spend weakens per-key budget enforcement; bounded window ≤50 ms / ≤8192 rows + crash loss | re-queue failed batches with bounded retry, or fall back to the durable write path | no | CONFIRMED |
| AUD-REL-003 | Eval schedule store is written non-atomically and the scheduler start swallows its error | Reliability / persistence | `internal/eval/schedule.go:197` (`persist`), `internal/server/eval_schedules_api.go:76-78` | `return os.WriteFile(s.path, b, 0o600)` (no temp+rename, no fsync); `if _, err := s.ensureEvalStore(); err != nil { return }` (no log) — contrast `internal/files/store.go:266-289` | static | a torn file after a crash silently disables **all** scheduled evaluations with no operator signal | temp file + rename + fsync; log the start failure loudly | yes | CONFIRMED |
| AUD-REL-004 | Cache SQLite stores open without WAL/busy_timeout | Reliability / persistence | `internal/cache/persist.go:88-95`, `semantic_persist.go:132`, `reasoning_persist.go:90` | `db, err := sql.Open("sqlite", path)` then schema exec; `grep -rn 'busy_timeout\|SetMaxOpenConns' internal/cache/*.go` = empty (the ledger sets both at `ledger.go:1067-1078`) | static | concurrent writes fail with "database is locked"; the entry survives in memory but never persists (durable-cache miss after restart) | open with WAL + busy_timeout (single writer), as the ledger does | yes | CONFIRMED |
| AUD-REL-005 | A corrupt/unreadable `ledger.db` aborts startup with no quarantine | Reliability / ops | `cmd/codvian-router/main.go:2236-2239`, `internal/ledger/ledger.go:1059` | `led, err := ledger.Open(...); if err != nil { return nil, err }` — any schema/PRAGMA error is fatal; the LKGP store by contrast "never fatal" (main.go:2255-2259) | static | a corrupted DB makes the gateway unstartable until an operator moves it by hand | quarantine the file, log loudly, recreate or fall back to memory | no | NEEDS MANUAL VERIFICATION (corruption modes) |
| AUD-PERF-003 | Relay and Nadir HTTP calls bypass the warm pooled transport | Performance | `internal/server/relay.go:1120`, `internal/router/nadir.go:103` | `client := &http.Client{Timeout: s.timeout}` (no Transport → `http.DefaultTransport`, `MaxIdleConnsPerHost=2`) vs the pooled transport in `internal/provider/pool.go:358-398` | `grep -rn "http.Client{Timeout" internal/server internal/router` | bursty relayed traffic to one host re-dials TCP+TLS after 2 idle conns | route relay/Nadir through the pool manager | yes | CONFIRMED |
| AUD-PERF-004 | Prompt is re-joined, re-SHA-256'd and its tools JSON re-marshalled on every gate and every fallback hop | Performance | `internal/tokencount/tokencount.go:301,725,739-747`; callers `server.go:5614`, `requestbudget.go:248`, `keytraffic.go:302`, `router/contextfit.go:217`, `router/requestbudget.go:112` (per attempt at `router.go:5243,5304,6655,6726`) | `CountPromptFull → CountPromptWire → CountPrompt` rebuilds the prompt then `sha256.Sum256([]byte(text))`; measured cold 12,137 ns/op vs memo hit 157.3 ns/op | `go test ./internal/tokencount/ -bench=BenchmarkCount -benchtime=300x -run='^$'` | the memo removes BPE re-encode but not the O(n) join + hash + tools marshal, multiplied per hop | count once per request and reuse the result in the per-hop budget gate | yes | CONFIRMED |
| AUD-PERF-005 | One engine-wide mutex is acquired ~90 times across the router | Performance / contention | `internal/router/router.go:1245` (`mu sync.Mutex`); `ratelimit.go:87,98`; breaker updates | `grep -c "e\.mu\." internal/router/router.go` = 90; `learnRateLimit` takes `e.mu` on every upstream response | `grep -n "e.mu.Lock()" internal/router/router.go \| wc -l` | per-attempt breaker/rate-limit updates serialise across all in-flight requests | split the coarse lock per concern, or use atomics for hot counters | no | CONFIRMED |
| AUD-PERF-006 | Fire-and-forget rate-limit persistence goroutine spawned per upstream response, unbounded | Performance / goroutines | `internal/router/ratelimit.go:71-75`; callers `router.go:4017,6074,6090`, `embeddings.go:279,330`, `images_passthrough.go:142`, `audio_passthrough.go:337` | `go func() { ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second); defer cancel(); _ = store.LearnRateLimit(...) }()` — no semaphore; the store has one DB connection | static | at R req/s with a slow ledger, up to ~R×5 s goroutines pile up on one connection | push the signal onto the bounded async writer queue | no | CONFIRMED |
| AUD-PERF-007 | Provider transports set no `MaxConnsPerHost` | Performance / resources | `internal/provider/pool.go:365-372` | `tr.MaxIdleConnsPerHost = size; tr.MaxIdleConns = size*4; tr.IdleConnTimeout = 90s` — `MaxConnsPerHost` never set (Go default 0 = unlimited) | `sed -n '365,372p' internal/provider/pool.go` | M concurrent requests to one provider can open M sockets → FD/TLS exhaustion under overload | set a derived/operator-tunable `MaxConnsPerHost` | no | CONFIRMED |
| AUD-PROV-002 | A declared Anthropic `messages` surface resolves to the OpenAI wire when the base URL lacks `/anthropic` | Provider / correctness | `internal/catalog/auth.go:90-114`; `internal/catalog/verified.go:344-346`; `internal/catalog/providers_additional.go:89` | `wire = p.WireFormats[0]` then only `case strings.Contains(base, "/anthropic"): wire = WireAnthropic`; OpenRouter's Anthropic endpoint has base `https://openrouter.ai/api/v1` → `res.Wire` stays `openai` | static (route: `POST /api/providers {"catalog_id":"openrouter","endpoint":"anthropic"}`) | the declared surface cannot execute: an OpenAI-wire client sends `x-api-key` to the OpenAI base | derive the wire from the endpoint name before the base-URL heuristic | yes | CONFIRMED |
| AUD-PROV-004 | Tool-capability pre-check runs only on the non-streaming chat path | Provider / correctness | `internal/router/router.go:5268-5274` (absent in `runStream` at `:6307-6428`) | `if len(req.Tools) > 0 { if capable, known := e.modelToolsCapable(...); known && !capable { addTraceAttempt(..., "skipped_no_tool_capability", ...) }` — `grep -n skipped_no_tool_capability` returns exactly one hit | `grep -c modelToolsCapable internal/router/router.go` → 4; one trace site | a tool-bearing **streaming** request can dial a model the registry knows is tool-incapable (an avoidable upstream 400 + fallback) | apply the same pre-check in `runStream`'s attempt loop | yes | CONFIRMED |
| AUD-API-002 | Generated API docs claim one OpenAI error envelope for the Gemini-native and Anthropic surfaces | API / docs | `scripts/gen-api-docs.py:359-361`; rendered at `docs/API_REFERENCE.md:150,165,182`, `docs/llm.txt:15` | generator: `lines.append("  Errors use the OpenAI-shaped envelope ...")` unconditionally, while Gemini emits `{"error":{code,message,status}}` (`gemini_native.go:826-940`) and Anthropic streams emit `{"type":"error",...}` | static (generator not run — it writes the repo) | integrators coding to the docs mis-parse every Gemini/Anthropic error | emit a per-dialect envelope description | yes | CONFIRMED |
| AUD-API-003 | Unknown model returns 502 and is counted as an upstream failure | API / correctness | `internal/router/router.go:5014-5015`; `internal/server/telemetry.go:118-121`; `server.go:7172` | empty chain → `ErrNoAvailableAttempt`; `statusForEngineError` has no case for it → `StatusBadGateway`; `handleEngineError` → `writeUpstreamFailure` (+`IncUpstreamFailure`) | static (`POST /v1/chat/completions {"model":"does-not-exist"}`) | a client typo is reported as a server/upstream failure and pollutes the upstream-failure metric; clients retry a permanent error | map an unknown model to 404/400 before the generic 502 | yes | CONFIRMED |
| AUD-CFG-001 | Container base images are version-tagged but not digest-pinned | Config / supply chain | `Dockerfile:47,101`; `Dockerfile.release:33,74` | `FROM golang:1.27.4-bookworm AS builder`, `FROM gcr.io/distroless/static-debian12:nonroot` — no `@sha256:` | static | a re-tag or a compromised base silently changes the runtime image, against the repo's own pinning policy for actions | pin both `FROM` lines to digests (keep the tag in a comment) | no | CONFIRMED |
| AUD-CODE-002 | Status written before JSON encoding in four handlers (outside `writeJSON`) | Code quality | `internal/server/server.go:3859`, `legacy_completions.go:581`, `legacy_completions.go:684`, `dbexport.go:222` | `w.WriteHeader(status)` immediately followed by `_ = json.NewEncoder(w).Encode(...)` | `rg -n -A2 "w.WriteHeader" internal/server/server.go internal/server/legacy_completions.go internal/server/dbexport.go` | an encode failure yields a committed 2xx/502 status with an empty or truncated body — the exact class the `writeJSON` fix removed elsewhere | marshal to a buffer (or use `writeJSON`) before `WriteHeader` | yes | CONFIRMED |
| AUD-CODE-012 | OAuth refresh-token revocation ignores the persistence error | Code quality / security durability | `internal/oauth/oauth.go:556` | `delete(iss.refresh, hash)` → `_ = iss.saveLocked()` → `return true` | static | a revocation that fails to persist comes back to life after a restart | propagate/log the save error | yes | CONFIRMED |
| AUD-TEST-001 | Client-protocol smoke drivers are not wired into CI (and hardcode a Linux Go path) | Testing / CI | `scripts/smoke-client-{aider,claude-code,cline,codex,cursor,lib}.py`; `.github/workflows/*.yml` | `grep -rln "smoke-client" .github/workflows` → 0; `scripts/smoke-client-lib.py:57` → `GO = "/home/hatch/go/bin/go"` | `grep -rln smoke-client .github/workflows` | P1.3 client compatibility is proven only by Go unit tests; the real protocol drivers can rot unseen (the P1 report's claim that they "run in CI" is unsupported by the repo) | derive the Go path via `shutil.which`; add a CI job running the five drivers against a booted router | yes (CI step) | CONFIRMED |
| AUD-TEST-002 | The `otel` build tag is never built or tested in CI | Testing / CI | `internal/observability/{otlp,trace,trace_otel}.go` (`//go:build otel`); `scripts/ci.sh:61-62,91` | 3 otel-tagged source files; `grep -rn 'tags' .github/workflows scripts/ci.sh` → none. Local `go build -buildvcs=false -tags otel ./...` → exit 0 | `go build -tags otel ./...` | a compile error in the tracing exporter ships green | add tagged build/test to `scripts/ci.sh` | yes (CI step) | CONFIRMED |
| AUD-TEST-003 | `govulncheck` can never fail the supply-chain job | Testing / CI | `.github/workflows/supply-chain.yml:24-36` | `govulncheck ./... > /tmp/govulncheck.txt 2>&1 \|\| true` then `cat` — the step always exits 0; also installs `govulncheck@latest` unpinned | static | a real dependency CVE is printed but never blocks a merge | remove `\|\| true` (or fail on non-zero with a DB-unavailable carve-out) and pin the tool version | yes (CI step) | CONFIRMED |
| AUD-TEST-011 | Wall-clock ratio assertion in `internal/tokencount` is structurally timing-dependent | Testing / flakiness | `internal/tokencount/m7_9_test.go:215-217,235-237` | `if hitNanos*5 >= coldNanos { t.Errorf(...not >=5x faster...) }` — per-op values are integer `Nanoseconds()/N`, which truncates to 0 (log shows `ratio=+Infx`) | `go test ./internal/tokencount/ -run TestMemoAuditMeasured` (alone → PASS 69.3×; under load → PASS 53.9×/+Inf/104.5×; 6-way concurrent → PASS) | on a small CI runner the loops can contend asymmetrically and drop below the 5× line, flaking the package | assert an absolute budget (e.g. hit < 5 µs) or convert to a `Benchmark` | yes | CONFIRMED (latent — not reproduced on this 16-vCPU host) |

---

## LOW and INFO

| ID | Sev | Pri | Title | Location | Evidence (abridged) | Fix | RT | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AUD-SEC-003 | LOW | P2 | Seven handlers decode JSON bodies with no size limit | `org_api.go:112,141,193`, `batches_api.go:160`, `eval_schedules_api.go:176,223`, `fallback_chains_api.go:156`, `mcp.go:258` | `json.NewDecoder(r.Body).Decode(&in)` with no `http.MaxBytesReader` (chat-scope `POST /v1/batches` included) | wrap `r.Body` in `http.MaxBytesReader` as every other handler does | yes | CONFIRMED |
| AUD-SEC-004 | LOW | P3 | `/oauth/authorize` error path redirects to an unvalidated `redirect_uri` | `internal/server/oauth_api.go:166` | `if u, err := url.Parse(redirectURI); err == nil && u.IsAbs() { http.Redirect(w, r, u.String(), 302) }` — registered-URI validation happens only on the success path | validate against the client's registered `redirect_uris` before any redirect | yes | CONFIRMED |
| AUD-SEC-005 | LOW | P3 | OAuth provider token exchange uses `http.DefaultClient` | `internal/server/oauth_conn.go:172` | `resp, err := http.DefaultClient.Do(req)` — bypasses the SSRF-guarded egress client | use `egress.Default().Client(...)` | no | CONFIRMED |
| AUD-SEC-006 | INFO | P3 | File uploads: 512 MiB per file, no aggregate or per-key disk quota (stale doc claims no cap) | `internal/server/files_api.go:109` vs `internal/files/store.go:31-36` | `const filesMaxUploadBytes = 512 << 20`; store doc says "there is no upload-size cap" | add an aggregate/per-key quota (or lower the default) and fix the doc | no | CONFIRMED |
| AUD-SEC-007 | INFO | P3 | `POST /dashboard/auth/totp/verify` is not rate-limited (password login is) | `internal/server/totp.go:614` vs `dashauth.go:557` | handler calls `st.VerifyLoginCode(req.Code)` with no `LoginAllowed`/`RecordLoginFailure` throttle | reuse the per-peer login throttle | no | CONFIRMED |
| AUD-REL-006 | LOW | P3 | Background jobs have no top-level recover; a panic kills the process | `internal/eval/schedule.go:386,432`; `internal/server/eval_schedules_api.go:106`; `internal/webhooks/webhooks.go:156` | `go s.execute(ctx, sch)`, `go d.deliver(...)` carry no `recover()`; the only recover is per-case in `eval.go:171` | wrap each background entry point in a logging recover, as the request path already does | no | CONFIRMED |
| AUD-REL-007 | LOW | P3 | Webhook delivery treats 429 as terminal and has no persistent queue | `internal/webhooks/webhooks.go:169,217` | `if resp.StatusCode < 500 {` — only 5xx/transport retried; doc: "no retry across process restarts" | treat 429 (honouring `Retry-After`) as retryable; add a bounded persistent queue | no | CONFIRMED |
| AUD-REL-008 | LOW | P3 | Same-target stream re-open re-issues a non-idempotent POST with no dedup key | `internal/router/streamrecovery.go`, `transient.go` | comment: "the same target's stream is transparently re-opened, up to 4 times" | send a dedup/Idempotency-Key where the upstream supports one, or document the window | no | NEEDS MANUAL VERIFICATION (double-billing) |
| AUD-PERF-008 | LOW | P3 | Metrics recorder serialises every counter on one global mutex | `internal/metrics/metrics.go:74,246,260,286` | each method is `r.mu.Lock(); defer r.mu.Unlock()` around a map write; several acquisitions per request | shard counters or use atomics | no | CONFIRMED |
| AUD-PERF-009 | LOW | P3 | Metric map cardinality is uncapped | `internal/metrics/metrics.go:26-40,133-148,153` | `requests map[requestKey]uint64` keyed by sanitized provider/model; no eviction | collapse unknown models into an "other" bucket | no | CONFIRMED |
| AUD-PERF-010 | LOW | P3 | Observability collector holds one mutex and sorts under it during scrapes | `internal/observability/collector.go:110-135,156,439,497` | `WritePrometheus` copies+sorts up to 4096 samples per key while holding `c.mu`; latency keys unbounded | snapshot under the lock, format outside; cap keys | no | CONFIRMED |
| AUD-PERF-011 | LOW | P3 | Budget miss path is a serialised SQLite read | `internal/ledger/budget_memo.go:132`; `server.go:5587` | measured `BenchmarkGetBudgetMemoHit 52.40 ns/op` vs `Miss 11,860 ns/op` | bounded-staleness cross-request cache, or one combined read | no | CONFIRMED |
| AUD-PERF-012 | LOW | P3 | Model refresh holds the registry write lock across the disk persist | `internal/provider/refresh.go:118-135`; `registry.go:452` | `r.mu.Lock()` … `saveErr := r.saveLocked()` while `Get/List` take `RLock` | snapshot, release, then persist | no | CONFIRMED |
| AUD-PERF-013 | LOW | P3 | Request body is fully buffered before decode (raw + decoded both resident) | `internal/server/server.go:5071-5091` | `io.ReadAll(r.Body)` then `json.NewDecoder(bytes.NewReader(rawBody)).Decode(&req)`; cap 10 MiB | hash the idempotency key while decoding to drop the raw copy | no | CONFIRMED |
| AUD-PERF-014 | INFO | P3 | Panel/combo fan-out is capped at 5 by a code constant, not configurable | `internal/router/panel.go:86,112-135`; `combo.go:230,257` | `const DefaultPanelMax = 5`; `PanelConfig{}`/`FusionConfig{}` passed empty | wire the cap from config and document it | no | CONFIRMED |
| AUD-PERF-015 | INFO | P3 | **Positive:** per-request goroutines are bounded, cancelled and joined | `coalescing.go:257,287-331`, `panel.go:112-135`, `health.go:506-517`, `compress/workerpool.go:305`, `router.go:5767,5781`, `server.go:7340` | cap 1000 in-flight coalesced calls, `wg.Wait()` after fan-outs, fixed-size buffers, `select` on `ctx.Done()` | none | no | CONFIRMED |
| AUD-PERF-016 | INFO | P3 | **Positive-with-cost:** BPE memo hit still SHA-256s the whole prompt | `internal/tokencount/tokencount.go:301-336,496-528` | measured 157.3 ns/op hit vs 12,137 ns/op cold; hit does `sha256.Sum256([]byte(text))` | cache the count on the request (see AUD-PERF-004) | no | CONFIRMED |
| AUD-PROV-001 | LOW | P3 | 132 catalog entries are advertised but cannot be added or routed | `internal/catalog/providers_reference.go:4488-4490` (+131), `catalog.go:519-529`, `registry.go:846` | `BaseURLs: nil` + `WireFormats: []WireFormat{WireUnknown}`; `All()`/`Count()` include them; `AddCatalog` refuses (`has no known base URL`) | exclude WireUnknown-with-no-base entries from `All()`/`Count()`, or flag them reference-only | yes | CONFIRMED |
| AUD-PROV-003 | LOW | P3 | `WireUnknown` is recorded as Streaming **supported + verified** | `internal/capability/registry.go:262-280` | `streamProv := Provenance{Source: SourceCatalogWireFormat, Verification: VerificationVerified, ...}` then `mc[CapStreaming] = Entry{Support: SupportSupported, ...}` — fires for `WireUnknown` too | set `CapStreaming` only for a known concrete wire | yes | CONFIRMED |
| AUD-PROV-005 | LOW | P3 | Capability builder claims byte-identical output but stamps `time.Now()` per entry | `internal/capability/registry.go:17-18` vs `:208,216,224,233,270,314,329,340,358,370` | `// produces byte-identical ModelCapabilities.` vs `ObservedAt: time.Now()` in every provenance literal | stamp `ObservedAt` from the source datum | yes | CONFIRMED |
| AUD-PROV-006 | LOW | P3 | Catalog executable-matrix self-audit checks only `WireFormats[0]` | `internal/catalog/catalog_executable_test.go:95-98,209-214` | `primaryWire = string(p.WireFormats[0]); hasClient = knownWireFormatsWithClients[primaryWire]` | assert a mapping for every declared wire format | yes | CONFIRMED |
| AUD-API-005 | LOW | P3 | `/v1/ws` rejects `X-Api-Key`/`X-Goog-Api-Key` that the gateway now accepts | `internal/server/server.go:5767-5773` vs `:2169-2181` | handler: `authHeader := r.Header.Get("Authorization"); ... if authHeader == "" && apiKey == "" { 401 }` | reuse `requestKey`/`authorized` in the handler | yes | CONFIRMED |
| AUD-CFG-002 | LOW | P3 | Compose serves on 0.0.0.0 inside the container | `docker-compose.yml:30-32` | `command: ["serve","--listen","0.0.0.0:20128"]` with host publish `127.0.0.1:20128` | prefer `network_mode: host`, or document the required isolation | no | CONFIRMED |
| AUD-CFG-003 | LOW | P3 | 5 s shutdown drain; a timeout exits 1 and skips the final cache sync | `cmd/codvian-router/main.go:5525-5537` | `ctx, cancel := context.WithTimeout(..., 5*time.Second)` … `if err := httpSrv.Shutdown(ctx); err != nil { return 1 }` then `st.syncCachesOnShutdown(ctx)` | separate drain and sync timeouts; always run the sync | yes | CONFIRMED |
| AUD-CFG-004 | LOW | P3 | Liveness only; no readiness probe | `internal/server/server.go:2403-2409`; `guard.go:96` | `handleHealthz` returns 200 unconditionally; there is no `/readyz` in the 347-route table | add `/readyz` checking ledger/engine health and wire it into the healthcheck | yes | CONFIRMED |
| AUD-CFG-005 | LOW | P3 | `bench-run.yml` pins `upload-artifact` to a non-hex-plausible SHA | `.github/workflows/bench-run.yml:33` | `uses: actions/upload-artifact@5d5d22a31266e3d07fbf8d1f8f6f6f6f6f6f6f6f # v4.8.3` | replace with the genuine SHA | no | NEEDS MANUAL VERIFICATION |
| AUD-CODE-006 | LOW | P2 | Eval scheduler swallows the persist error when bumping `LastRun` | `internal/eval/schedule.go:413` | `cur.LastRun = now` then `_ = s.Store.Upsert(cur)` | log it and skip execution when the write fails | yes | CONFIRMED |
| AUD-CODE-007 | LOW | P3 | Dead exported `Engine.FallbackChain` | `internal/router/fallback_chains.go:97` | `rg -n "FallbackChain\(" internal cmd` → definition only | delete, or add a caller/test | no | CONFIRMED |
| AUD-CODE-008 | LOW | P3 | Dead `requestBudgetPrice` whose comment claims test usage | `internal/server/requestbudget.go:400` | `// requestBudgetPrice is the engine's PriceFunc source in tests` — zero references | remove, or wire it as the real `PriceFunc` and test it | no | CONFIRMED |
| AUD-CODE-009 | LOW | P3 | Dead `auditEventFrom` helper | `internal/server/audit_log.go:314` | `rg -n "auditEventFrom" internal cmd` → definition only | remove or use it | no | CONFIRMED |
| AUD-CODE-010 | LOW | P3 | Dead ID helpers; `newShortID` also discards the `crypto/rand` error | `internal/server/b8_key_extended.go:261,263,268` | `_, _ = rand.Read(b)` inside `newShortID()`; both functions unreferenced | delete, or propagate the RNG error | no | CONFIRMED |
| AUD-CODE-011 | LOW | P3 | Dead `ChangeSecret` (TOTP rotation) and `ProvenanceSummary` | `internal/server/totp.go:324`; `internal/capability/capability.go:132` | both referenced only by their definitions | delete, or wire them (rotation endpoint / dashboard) | no | CONFIRMED |
| AUD-CODE-013 | LOW | P3 | Breaker-store atomic-rename error silently dropped | `internal/router/breaker_store.go:126` | `_ = renameBreakerStoreFile(tmp, path)` | capture and log the error; remove the orphan temp file | no | CONFIRMED |
| AUD-CODE-014 | INFO | P3 | Response-guardrail BLOCK is non-streaming only (streams redact) | `server.go:5480` vs the stream redactor at `:7302+` | `if blocked := s.applyResponseGuardrails(...)` only on the non-stream path | document the asymmetry in the guardrail API, or add opt-in buffered blocking | no | CONFIRMED |
| AUD-TEST-004 | LOW | P3 | Live Redis path never executed in CI | `internal/cache/b2_redis_live_test.go:27` | `t.Skip("CODVIAN_TEST_REDIS_ADDR unset — live Redis proof runs on the PC only")` | add a Redis service container to a CI job | no | CONFIRMED |
| AUD-TEST-005 | LOW | P3 | Windows-tagged tests never run while Windows binaries ship | `internal/tray/supervisor_platform_windows_test.go`; all workflows `runs-on: ubuntu-24.04` | no Windows runner in any workflow; release builds Windows archives | add a `windows-latest` job (`go test ./internal/tray/...`) | no | CONFIRMED |
| AUD-TEST-006 | LOW | P3 | No benchmark regression gate | `bench-run.yml:22-30`; `bench-infra-smoke.yml:24-31` | bench-run is dispatch-only and runs `bench.sh ... \|\| echo "BENCH_REFUSED"`; infra smoke only compiles | run benchmarks on a quiet runner and diff a baseline | no | CONFIRMED |
| AUD-TEST-007 | LOW | P3 | Fuzz targets never executed in CI | `internal/guardrails/pem_redact_test.go:150`, `pem_stream_test.go:152` | 2 `func Fuzz*`; no workflow runs `-fuzz` | add a short `-fuzztime` job | no | CONFIRMED |
| AUD-TEST-008 | INFO | P3 | Route-guard script not invoked by CI (its tests run via the suite) | `scripts/check-route-guard.sh` | `grep -rn check-route-guard .github` → no match; manual run → exit 0 | call it from `ci.sh` or delete it | no | CONFIRMED |
| AUD-TEST-009 | LOW | P3 | Two packages with zero test files | `cmd/release-sbom/` (101 LOC), `internal/egress/egress.go` (213 LOC) | per-directory scan → 0 `*_test.go` in each (`internal/egress` only indirectly covered) | add table tests for `egress.Evaluate`; a smoke test for `release-sbom` | no | CONFIRMED |
| AUD-TEST-010 | LOW | P3 | Thin tests relative to size (top offenders) | `internal/catalog` 12,349 src LOC / 73 tests; `internal/relay` 1,091 / 12; `internal/capability` 637 / 7; `internal/org` 488 / 5 | test-to-source LOC ratios 0.19, 0.31, 0.28, 0.44 | prioritise catalog prefix/executable rules and relay rewrite edge cases | no | CONFIRMED |
| AUD-TEST-012 | LOW | P3 | Many upper-bound wall-clock assertions vulnerable to load | `router_test.go:2190,2218` (150 ms), `sse_batch_test.go:305` (200 ms), `hedge_test.go:160,269` (250 ms), `requestbudget_test.go:327`, `strategy_test.go:319` (400 ms), `provider/cancel_test.go` ×6 (2 s) | 155 `time.Sleep` calls across 196 time-referencing test files | widen bounds or assert the semantic outcome | no | CONFIRMED |
| AUD-TEST-013 | LOW | P3 | Weak/status-only assertions (5 examples) | `media_verify_test.go:359-381`, `idempotency_test.go:318`, `logs_api_test.go:131-157`, `cache_stats_test.go:302-318`, `resilience_api_test.go:97-121` | e.g. `idempotencyReplay(httptest.NewRecorder(), claim.Record)` discards the recorder; three tests decode the body without asserting `rec.Code` | assert `rec.Code` (and the error type) | no | CONFIRMED |
| AUD-TEST-014 | LOW | P3 | Missing assertions / discarded results (5 examples) | `idempotency_test.go:318`, `apitest/fixture_test.go:29`, `a2a/a2a_test.go:163-171`, `cache/m6_2b_persist_test.go:195,450`, `a2a_status_test.go:214` | `_, _ = s.Transition(...)`, `_, _ = pc.Sync(ctx)` etc. | check setup errors with `t.Fatalf`; assert status in exact-shape tests | no | CONFIRMED |
| AUD-TEST-015 | LOW | P3 | Dashboard JS regression tests skip silently when node is absent | `internal/server/dashboard_m10_12_test.go:569` + 3 siblings | `t.Skip("node not on PATH ...")` | fail (not skip) when node is a required prerequisite | no | CONFIRMED |
| AUD-TEST-016 | INFO | P3 | **Positive:** testing architecture is broad and deep in the risky areas | repo-wide | tenant isolation (`cache/m6_11_property_test.go`, `degrade/m6_11_property_test.go`, `a2a_test.go:195`, `org_test.go:9`), per-dialect auth (`p13`, `p16`), persistence/restart, concurrency/race, 402 streaming name-matches | keep; the gap is CI execution, not coverage | no | CONFIRMED |
| AUD-TEST-017 | INFO | P3 | The required-check set cannot be verified from the tree | `.github/workflows/*.yml` | branch-protection configuration is a GitHub repo setting, not committed | commit a documented required-check list | no | CONFIRMED |
| AUD-DOC-001 | MED | P1 | Private competitor parity research is committed to the public repository | 2 competitor-named parity documents, `docs/PHASE4_GAP_ROADMAP.md` (30 mentions), + `PHASE1_COMPLETION_LEDGER.md`, `PHASE2_LEDGER.md`, `PHASE3_IMPLEMENTATION_LEDGER.md`, `POST_PHASE2_AUDIT_SUMMARY.md`, `POST_PHASE2_FORENSIC_AUDIT.md` | case-insensitive `git grep` for the competitor name over `docs/` → 6, 2, 30, 2, 3, 1, 1, 8 | remove the parity documents from the public tree (or move them to a private location); keep engineering decisions that do not name the competitor | no | CONFIRMED |
| AUD-DOC-002 | LOW | P2 | Published competitor benchmark comparison table | `docs/BENCHMARK.md:589-600` | a five-row third-party gateway table (version / added latency / RPS / idle memory / ready time) plus the paragraph placing Codvian Router against those numbers | keep own measurements; move third-party comparison numbers out of the public tree | no | CONFIRMED |
| AUD-DOC-003 | LOW | P3 | CLI `usage()` understates `setup` agent support | `cmd/codvian-router/main.go:695+` vs `cmd/codvian-router/setup.go:665` | help lists `codvian; also claude, continue` while `getAgentManager` supports 13 agents | generate the list from the manager | no | CONFIRMED |
| AUD-DOC-004 | LOW | P3 | Files-store doc says "no upload-size cap" while a 512 MiB cap exists | `internal/files/store.go:31-36` vs `internal/server/files_api.go:109` | `OPEN LIMIT (flagged, not invented): there is no upload-size cap.` | correct the comment (see also AUD-SEC-006) | no | CONFIRMED |

---

## Explicitly NOT reported as defects (precision notes)

- **`docs/PARITY.md` absence** — intentional; not a defect.
- **`OpenRouter` mentions** in `docs/API_REFERENCE.md`/`llm.txt` — a *provider integration*, not competitor branding.
- **`LiteLLM` mentions** in `docs/RELEASE-CHECKLIST.md` — a supply-chain incident lesson, legitimate engineering content.
- **68 `501 feature_unavailable` routes** — deliberate, and documented as "Unavailable" in the guard table.
- **`exactCacheFlushStore.FlushTenant` returning 0 always** — semantically correct (an exact store keeps no per-tenant index), documented at `server.go:2018-2023`.
- **`callerKeyIDFromContext`** (flagged for suspicion in the brief) — verified genuinely wired on **every** path, including embeddings/rerank and MCP, via `withLogging` wrapping the whole mux (`server.go:1991,8001`).

---

## Finding → severity/priority roll-up

| Severity | Count | IDs |
| --- | --- | --- |
| CRITICAL | 2 | SEC-001, SEC-009 |
| HIGH | 6 | SEC-002, REL-001, PERF-001, PERF-002, API-001, CODE-001 |
| MEDIUM | 22 | REL-002..005, PERF-003..007, PROV-002, PROV-004, API-002, API-003, CFG-001, CODE-002, CODE-012, TEST-001, TEST-002, TEST-003, TEST-011, DOC-001, SEC-010 |
| LOW | 41 | SEC-003..005, REL-006..008, PERF-008..013, PROV-001, PROV-003, PROV-005, PROV-006, API-005, CFG-002..005, CODE-006..011, CODE-013, TEST-004..007, TEST-009, TEST-010, TEST-012..015, DOC-002..004 |
| INFO | 9 | SEC-006, SEC-007, PERF-014..016, CODE-014, TEST-008, TEST-016, TEST-017 |

**P0:** SEC-001, SEC-009 · **P1:** SEC-002, REL-001, PERF-001, PERF-002, API-001, CODE-001, PERF-003, PERF-004, DOC-001 plus the P1-tagged TEST items · **P2/P3:** as tabulated.

---

## POST-P1 REMEDIATION STATUS (branch `post-p1-remediation`)

Recorded after the authorized remediation pass. Full narrative, falsification evidence and the verification report:
`docs/POST_P1_REMEDIATION_REPORT.md`.

| ID | Sev | Status now | Fix / evidence |
| --- | --- | --- | --- |
| AUD-SEC-001 | CRITICAL | FIXED (PR #75, `e75a669`) | unchanged; regression tests re-verified |
| AUD-SEC-009 | CRITICAL | **BLOCKED EXTERNAL** | token is in the local git remote config, not in the repo; owner-side rotation required |
| AUD-SEC-010 | MEDIUM | **FIXED** | owner column + owner-scoped store/API/batch paths; 7 tests, falsified by neutering the visibility rule (`73c369d`) | → **EXTENDED** after review: legacy (pre-scoping) records needed an explicit, admin-gated migration, not just scoping.
| AUD-SEC-002 | HIGH | **FIXED** | verbatim relay records exactly one honest ledger row; 11 tests; 0 rows → 1 row with per-key spend (`83b0555`) | → **RE-OPENED AND RE-FIXED** after review: the first row for an unreported usage was zero-token/zero-cost, which is the budget bypass. Now a conservative priced estimate.
| AUD-SEC-003 | LOW | **FIXED** | 8 unbounded `json.NewDecoder(r.Body)` sites now use `maxAdminJSONBody`; falsified (`4fa1fc2`) |
| AUD-SEC-004/005/006/007 | LOW/INFO | OPEN | not attempted this pass |
| AUD-REL-001 | HIGH | **FIXED** | upstream 429/quota keep their status + `Retry-After`; internal limits stay distinct; 10 tests (`c218f63`) |
| AUD-REL-002 | MEDIUM | OPEN | async ledger batch retry not attempted |
| AUD-REL-003 | MEDIUM | **FIXED** (both halves) | eval + org stores write temp → fsync → rename → fsync dir (`05618c2`); the scheduler-start store failure is now logged loudly instead of a silent return (`internal/server/eval_schedules_api.go`) |
| AUD-REL-004 | MEDIUM | **FIXED** | cache DSN gets `busy_timeout(5000)` + `journal_mode(WAL)` (`3596f39`) |
| AUD-REL-005 | MEDIUM | **FIXED** | runtime repro confirmed the fatal startup; `OpenWithRecovery` quarantines the unusable file (`<path>.corrupt-<unix>`, preserved byte-for-byte, sidecars too), logs it and opens a fresh ledger; environmental failures stay fatal; 4 tests | → **RE-OPENED AND RE-FIXED** after review: the first recovery quarantined on ANY open error (a valid ledger could be renamed for a transient lock). Now positive corruption only.
| AUD-REL-006 | MEDIUM | **FIXED** (both halves) | eval scheduler + webhook delivery goroutines recover and log (`05618c2`); the server-side scheduler loop goroutine does too (`internal/server/eval_schedules_api.go`) |
| AUD-PERF-001 | HIGH | **FIXED** | O(1) stream counter; live retention 22.4 MB → 68 KiB for an 8 MiB stream (`14c42e6`) | → **EXTENDED**: cancellation (client disconnect) and no-retry-amplification are now proven by test.
| AUD-PERF-002 | HIGH | **FIXED** | separate ledger reader pool (WAL + busy_timeout); `read_pool_test.go` proves `GetBudget`/`CheckBudgetOrError` return while a write transaction is open (they blocked >2s before). An A/B on this host found **no reproducible** single-thread latency regression (GetBudgetMiss a wash, GetKeyBudgetMiss faster with the pool, CheckBudgetOrErrorMiss inside the host's ±50% noise band) — an earlier 16,057→29,030 ns/op note was measured mid-rewrite and is withdrawn. Existing ledger files open in WAL |
| AUD-API-001 | LOW | **FIXED** | Anthropic error envelope on every `/v1/messages*` error path incl. auth; 3 tests, falsified (`c218f63`) |
| AUD-CODE-001 | LOW | **FIXED** | disable/enable/revoke roll back and answer 500 when the config write fails; 5 tests, falsified (`1996cb7`) |
| AUD-CODE-002 | LOW | **FIXED** | 4 handlers encode before committing the status (`14c42e6`) |
| AUD-CODE-012 | MEDIUM | **FIXED** (all sites) | `Revoke` fails closed (`05618c2`); `DeleteClient`, refresh rotation and expired-token removal now fail closed / log too; 5 tests. STILL OPEN in the same class: the JWT `jti` denylist is memory-only, so a revoked access token is accepted again after a restart until expiry |
| AUD-DOC-001 | MEDIUM | **FIXED** | owner-authorized public-document hygiene: the 2 competitor-named parity documents deleted; the 126-row competitor feature-parity matrix, its classification scale and its totals removed from `docs/PHASE4_GAP_ROADMAP.md` (gap lists, Phase 4 roadmap, acceptance criteria, dependency graph and out-of-scope decisions kept); the competitor-named passages in `PHASE1_COMPLETION_LEDGER.md`, `PHASE2_LEDGER.md`, `PHASE3_IMPLEMENTATION_LEDGER.md`, `POST_PHASE2_AUDIT_SUMMARY.md` and `POST_PHASE2_FORENSIC_AUDIT.md` rewritten generically; no competitor name remains under `docs/` |
| AUD-DOC-002 | LOW | **FIXED** | owner-authorized: the third-party gateway comparison table and the competitive placement paragraph were removed from `docs/BENCHMARK.md`; the Geekflare *targets* and our own measurements are kept |
| AUD-DOC-004 | LOW | **FIXED** | stale “no upload-size cap” comment corrected to the real 512 MiB cap + the open quota gap (`4fa1fc2`) |
| AUD-TEST-001 | LOW | **PARTIALLY FIXED** | the hardcoded `/home/hatch/go/bin/go` and `~/workspace/codvian-router` are replaced by discovery (`shutil.which("go")`, repo root, `GO_BIN`/`CODVIA_ROUTER_WORKTREE` overrides); the CI job that runs the drivers is still open (`4a9f397`) |
| AUD-TEST-002/003/011 | LOW | OPEN | CI wiring / flaky-ratio items not attempted this pass |
| all other ledger items | LOW/MED/INFO | OPEN | unchanged, original evidence stands |

Ledger totals after this pass: **15 findings resolved** (14 here + AUD-SEC-001 previously), 1 blocked external,
0 awaiting an authorization decision (AUD-DOC-001 and AUD-DOC-002 were authorized and fixed), 1 partially fixed (AUD-TEST-001: the hardcoded Go path is gone, the CI
wiring is not), 1 new sub-item recorded open (OAuth jti denylist memory-only), 60 still open.

### AUD-SEC-011 — Format-valid gateway keys published in benchmark evidence — **FIXED (values redacted); LIVENESS NEEDS OWNER VERIFICATION**
- **Sev/Pri:** HIGH / P0 · **Category:** Security / secret in published material · **RT:** yes (scan)
- **Location:** `docs/benchmark-2026-11-20-q1.json`, `docs/benchmark-2026-11-20-q2.json` (one distinct value per file, repeated 4x, different between the two files)
- **Evidence:** each value matched the router's own issued-key shape exactly — `internal/config/gatewaykey.go:8` documents the format as `crk_` + 32 characters, and `GatewayKeyPrefix = "crk_"` (`:196`) with `raw := GatewayKeyPrefix + secret` (`:245`). Both bodies were 32 characters with high uniqueness (26 and 24 distinct characters of 32), i.e. issued-looking, not placeholder-looking, and the two files share no value — consistent with a key minted for each benchmark run. Found by scanning every tracked file for credential shapes (gh/OAuth/AWS/`sk-`/`crk_`/Slack/PEM); this was the only class outside `*_test.go` fixtures.
- **Impact:** if either key was minted by a deployment that still has it registered, it is a usable credential for that instance, published in a public repository. The benchmark documents are evidence of measured performance, which is why the values were replaced rather than the files. TEST-*: a scan of tracked files for credential shapes is the regression test (the ledger's own hygiene check below).
- **Resolution:** all 8 occurrences replaced with `crk_REDACTED-IN-PUBLIC-EVIDENCE`; both files re-validated as JSON with their measurements intact (`docs/PHASE4_BENCHMARK_REPORT.md` is the only referring document and cites the numbers, not the key). **Owner action:** if either value was issued by anything other than a throwaway local benchmark boot, revoke it in that instance's key list — this cannot be established from the repository.
- **Left as-is, flagged for confirmation:** several `sk-`/AKIA-shaped strings inside `internal/guardrails/guardrails_test.go`, `internal/guardrails/token_shapes_test.go`, `internal/provider/client_test.go` and `internal/routetrace/routetrace_test.go`. Every one lives in a file whose purpose is credential-shape detection and redaction, and the shapes are fixtures (`EXAMPLE`/`FAKE` markers or repeated characters). They are NOT claimed to be safe: if any was ever a real provider key, it must be revoked. No value was printed.
- **Status:** hygiene fix applied; liveness question is owner-side and open.

**AUD-DOC-001/002 completion note (post-hygiene):** the two competitor-named parity documents are deleted and the
competitor-named feature clusters and behaviour citations are neutralised across `docs/`, `CHECKLIST.md`, `ROADMAP.md`
and code comments. Deliberately KEPT, and disclosed rather than silently left: (1) supply-chain incident citations
(the 2026 gateway compromise and the published-CVE lesson) in `CHECKLIST.md`, `docs/RELEASE-*` and the release
workflow — a security incident cannot be cited without naming the software, and the audit's own precision note treats
these as legitimate engineering content; (2) `docs/GOAL.md`, which self-declares "never edited; copied verbatim from
the master prompt"; (3) internal `parity tracker` references with no competitor name (generic private-tooling
plumbing in ~100 source comments and `scripts/parity.sh`); (4) provider-catalog entries where the name is a real
integrated upstream provider (`internal/catalog`, `internal/modelsync`, `internal/config`), not parity tracking.
`git grep -inE "the earlier router|the retired inference service"` over the tree is empty.

---

# FINAL RECONCILIATION (authoritative — supersedes the status tables above)

Reconciled line by line against the current source on `post-p1-remediation`, not against earlier prose. Where an
earlier table disagrees with this section, **this section is correct**; the disagreements are listed at the end.

**Totals: 82 findings** (the original 80 plus AUD-SEC-011, found by a credential-shape scan, and AUD-SEC-012, found the moment the
vulnerability gate was switched on) — 2 CRITICAL, **8 HIGH**, 22 MEDIUM, 41 LOW, 9 INFO.

## P0 / P1 status, with the evidence that was actually checked

| Finding | Sev | Status | Evidence checked in the current source |
|---|---|---|---|
| AUD-SEC-001 | CRIT | **FIXED** | `callerKeyID` resolves via `requestKey` (Bearer/X-Api-Key/X-Goog-Api-Key); `keyPolicyAllows` fails closed; `batchVisible` matches owner exactly; six batch routes route through `batchCaller`. 4 tests pass. |
| AUD-SEC-002 | HIGH | **FIXED** | one relayed-spend row per request; missing usage charged a conservative priced estimate (`LocalEstimatePromptTokens`); 402/429 once the cap is passed. 6 + 11 tests + falsification. |
| AUD-SEC-009 | CRIT | **REMEDIATED (local verified; revocation owner-confirmed)** | `remote.origin.url` carries no credential and CLI/Git now authenticate with a freshly authorized token (scopes include `workflow`); the old exposed token was revoked by the owner. Re-verified: no credential in the remote, no token-shaped string in tracked files outside test fixtures. |
| AUD-SEC-010 | MED | **FIXED** | owner-scoped store + versioned index + admin-gated `LegacyUnowned`/`ReclaimLegacy`; empty owner refused; no cross-key reassignment. 7 tests on a real v1 fixture. |
| AUD-SEC-011 | HIGH | **FIXED (values redacted); OWNER CONFIRMATION UNRESOLVED — recorded, not claimed closed** | Issued-format gateway keys replaced with `crk_REDACTED-IN-PUBLIC-EVIDENCE` in both benchmark documents, re-validated as JSON. The owner was asked the one precise question (was either value issued by a live instance?) and has not answered; per the acceptance policy this is recorded as an explicit unresolved owner confirmation rather than silently closed. |
| AUD-REL-001 | HIGH | **FIXED** | 429 + upstream `Retry-After` (zero clamps to 1s), quota clamped to 402, upstream 4xx keeps its status. 7 tests. |
| AUD-REL-005 | MED | **FIXED** | quarantine only on positively identified corruption, probed on a copy; operational failures leave DB and sidecars untouched. 13 tests. |
| AUD-PERF-001 | HIGH | **FIXED** | O(1) stream counter + proven client-disconnect cancellation + single-attempt no-retry. 5 tests + benchmark. |
| AUD-PERF-002 | HIGH | **FIXED** | separate reader pool (`l.rdb`) with the single writer on `l.db`; reader-not-blocked tests. Latency-regression claim withdrawn earlier. |
| AUD-PERF-003 | MED | **FIXED** (previously under-recorded as OPEN) | `Registry.PooledTransport` + `RelayTarget.KeyFingerprint`; relay and Nadir reuse the warm pool; benchmark under one dial/op; connection-count tests. |
| AUD-PERF-004 | MED | **FIXED** (previously under-recorded as OPEN) | per-request `RequestMemo`; compute-count tests (1 across 5 calls, 0 on hit); 11013 → 46.87 ns/op. |
| AUD-API-001 | **HIGH** (was mislabelled LOW in two tables) | **FIXED** | all handler error sites use `writeAnthropicError`, and the readiness gate — the residual found in this reconciliation — now does too; envelope asserted for `/v1/messages`. |
| AUD-CODE-001 | **HIGH** (was mislabelled LOW in two tables) | **FIXED** | persist-before-success with in-memory rollback and 500 on failure. 5 tests. |
| AUD-DOC-001/002 | MED | **FIXED** (with documented exceptions) | parity documents deleted; competitor-named clusters and citations neutralised across docs, CHECKLIST, ROADMAP and code comments; `git grep` for the competitor names is empty. Kept and disclosed: supply-chain incident citations, `docs/GOAL.md`, competitor-free parity tooling, real provider-catalog entries. |
| AUD-TEST-001 | MED/P1 | **FIXED — verified in CI** | Drivers run hermetically and execute; the vendor-header auth and trace expectations are corrected and the trace-pollution defect is fixed. `A7` was root-caused rather than relabelled: a router booted from this branch answers an unauthenticated `POST /v1/chat/completions` with **401** and `{"error":{"message":"invalid gateway key"}}`, a bogus key with 401 and a valid key with 502 (no upstream), so the `status=0 WinError 10054` was a Windows socket artefact and the harness now sends `Connection: close`. **`client-smoke` is SUCCESS on Linux CI** (`a6d0ca4`, `72f0c2f`, `c112437`). |
| AUD-TEST-002 | MED/P1 | **FIXED** | `scripts/ci.sh` now builds and tests `-tags otel`; verified locally (build 0, package ok). |
| AUD-TEST-003 | MED/P1 | **FIXED — enforced and green** | `|| true` is gone: the step passes only on a clean exit 0, fails on findings (exit 3) and fails distinctly when the scanner or its DB cannot run, so "could not run" is never reported as "no vulnerabilities". `govulncheck` is pinned to v1.10.0 instead of `@latest`. `supply-chain` is **SUCCESS** on CI (`72f0c2f`, `c112437`) after the vulnerability it immediately exposed (AUD-SEC-012) was fixed. |

## Earlier tables that this section corrects

- AUD-API-001 and AUD-CODE-001 are **HIGH**; two tables labelled them LOW.
- AUD-SEC-010 is **MEDIUM** and must not be counted among the HIGH fixes.
- AUD-PERF-003 and AUD-PERF-004 were listed OPEN by a catch-all row while the code and tests were already in place.
- AUD-SEC-009 is **REMEDIATED**: the local remote-URL half is fixed and verified on merged `main`, and the owner has revoked and replaced the previously exposed token (owner-confirmed).
- AUD-SEC-001's "seven batch routes" is six (`server.go:1917-1922`).

### AUD-SEC-012 — A reachable vulnerable dependency was invisible because the vulnerability gate could never fail — **FIXED**
- **Sev/Pri:** HIGH / P0 · **Category:** Security / supply chain · **RT:** yes (the gate itself, now enforced)
- **Location:** `github.com/gorilla/websocket@v1.5.3` (`go.mod`), reachable at `internal/server/server.go:5848` (`handleWebSocketChat` → `websocket.Upgrader.Upgrade`), `:5853` (`websocket.Conn.Close`), `:6005` (`runWSChatStream` → `websocket.Conn.WriteMessage`).
- **Evidence:** `govulncheck ./...` reported **GO-2026-6278** ("Gorilla WebSocket Uses Cryptographically Weak PRNG for WebSocket Mask Key"), *"Your code is affected by 1 vulnerability from 1 module"*, with four reachability traces through the WebSocket chat path. It surfaced only after AUD-TEST-003 removed `|| true`: the old step exited 0 on a report full of reachable findings, so this had never been seen. `Fixed in: github.com/gorilla/websocket@v1.5.4-0.20240701034025-d67f41855da4`.
- **Impact:** the WebSocket mask key is generated with a weak PRNG; masking is what prevents a proxy from predicting frame contents, so a predictable mask weakens the confidentiality of the WebSocket chat surface.
- **Resolution:** the module is upgraded to the fixed version (`go mod tidy` moves it out of the indirect block, so the direct dependency is now explicit). `go build ./...` exit 0 and the WebSocket/chat tests in `internal/server` pass. The upstream fix is a pseudo-version because no tagged release carries it yet.
- **Status:** FIXED, verified by re-running the pinned scanner (`govulncheck@v1.10.0`) after the upgrade.
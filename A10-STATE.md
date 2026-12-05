# A10-STATE.md — CLI (A10) final state

Run: A9+A10 one-shot (master prompt 2026-12-04 + continuation 2026-12-04 evening). Baseline: main `dfe4388`.

## What was built (per section, with proof)

### §A10.1 — a CLI-level test per untested command (L4, PR #261)
keygen (fresh key each run, provably unstored), validate, eval (mock provider; 3/3→0, fail→1 naming [FAIL] case, no model→2), tray (short-lived child, exactly one auto-restart, RunHeadless blocks until context end, real run(["tray"]) reports child death), provider list/add/remove (mock upstream; dead 403 rejected, stores nothing), provider login (openrouter-only gate; headless PKCE prompt), mcp status/enable/disable/restart (localhost-only asserted, exact toggle body, wrong key 401→1, missing key→2), catalog audit (out-dir now absolute, repo-checkout derived, never the cwd; catalog never edited — tree-hash asserted), verify-release (tamper/missing-manifest/missing-file all fail naming the file), update (hosted URLs pinned exactly; no-release classification proven). Files: `cmd/codvian-router/a10_*_test.go` (12 files). Every command's removal run recorded.

### §A10.2 — setup defects (L5e #254, L4 #261, L6a #257)
- Defect A: codex/aider/goose MERGE instead of overwriting (top-level keys only; sections preserved). Proof: `TestSetupCodexMergePreservesUserSettings`, `TestSetupAiderMergePreservesUserSettings`, `TestSetupGooseMergePreservesUserSettings` (+ CLI-level variant); removal run fails them.
- Defect B: cursor/cline/roo also write model + base_url (they route the tool's model calls, not only MCP). Proof: `TestSetupCursorClineRooRouteModelAndBaseURL`.
- Defect C: usage()/README list every supported agent (43, test-pinned) — see §A10.6.
- Run limitation: buildRunEnv sets the Gemini-native pair (GOOGLE_GEMINI_BASE_URL + GEMINI_API_KEY) beside the Anthropic pair; reuse of a running gateway without a hand-set key prints the exact per-shell command (PowerShell/bash/cmd) + the `stop --config` alternative — chosen behaviour recorded here: a stored gateway key is hash-only, so run cannot self-authenticate (mirrors the dashboard).
- Undocumented flags: every accepted flag is in usage(); drift tests fail if parseArgs accepts a flag usage() omits (L6a #257, extended by L6b1/L6b2 for verbs).

### §A10.3 — setup breadth (L5a #256, L5b #255, L5c #260, L5d #258, L5e #254)
25 unique real tools added after the recount (the master prompt's "26" was wrong; two double-counts removed). Managers through the setup registry seam (#253), each with fresh-write + merge-into-existing tests and a removal run per registration: zcode, forge, jcode, codewhale, droid, smelt, grok-build, crush, openclaude, zed, whycodes, pi-family guards, hermes(+hermes-agent), openclaw, interpreter, omp, prime-agent, copilot(+github-copilot,+copilot-cli), letta, 5dive(+fivedive), plus Group C configured-with-limitations (antigravity, agy paste-import, warp) and Group D refusals. Schemas corrected against installed binaries where available (hermes config.yaml has no inline api_key; keys ride key_env).

### §A10.4 — remote mode + service install (L6a #257)
- `--remote/--host` (validated host or host:port) honoured by status/stop/restart/logs/health and the mcp control commands; the hardcoded 127.0.0.1 is gone (`resolveRemoteTarget`). Credential = `--key` else CODVIAN_ROUTER_GATEWAY_KEY, never stored; remote writes fail closed (exit 2, no request). Proof: recording-gateway tests proving the remote base is hit with --remote and the local base without it.
- Server-side opt-in (coordinator): `CODVIAN_ROUTER_ALLOW_REMOTE_ADMIN` (default OFF) lets a non-loopback peer fall through `requireLocalOnly` to the auth tier — a valid admin key is STILL required. Loopback behaviour and the tier table unchanged. Proof: `TestGuardRemoteAdminOptIn`, `TestGuardRemoteAdminStillRequiresAuth` (opted-in + no key → 401, handler never runs), `TestGuardLoopbackUnaffectedByOptIn`; removal run recorded.
- `service install|uninstall|status`: Linux systemd USER unit + macOS launchd agent, written via an overridable dir, parsed back and asserted; uninstall removes and refuses when absent. **Windows: NOT BUILT** — every op returns "not implemented on windows" and exits 1 (no platform claimed).

### §A10.5 — missing CLI verbs (L6b1 #262, L6b2 #264)
keys (list/add/rotate/revoke; secret shown once, 0600 --key-file), budgets (show/set-calendar/set-rolling through the same enforcement the API uses), models (+health), cache (stats/flush), db export (the export IS the backup — no second verb invented), orgs (list/create/team-create/bind/unbind/role-set/role-list/audit), guardrails (status/enable/disable; `disable injection` refused before any request), webhooks (list/add/remove), strategies (list/set via the same internal parser), provider login (implemented flows per registry: PKCE (claude, codex, chatgpt) via `internal/oauth/providers`, OpenRouter PKCE via `internal/providerlogin/openrouter.go`, device-code, browser-sign-in, paste-import; no `code_pkce` flow exists in code; import-only and unimplemented providers refused honestly, named). All wired to the gateway's own routes — the CLI's parallel in-process openrouter login was REMOVED in favour of them (`internal/providerlogin` retained, used by the server route). Proof: `TestL6b*` / `TestL6b2*` (per-verb happy + honest-failure + usage-drift tests; 6 removal runs).

### §A10.6 — docs, tray, README truth (L6c #266)
- README CLI section: **67 leaf commands** under 36 top-level words — counted from usage() by `TestCLIDocsReadmeCountMatches`, not copied; the non-existent `providers`/`key` claims removed; the fake `provider add --id` example replaced with the real forms; `catalog list` added as a real offline verb (607 entries) so the README's promise is true.
- `docs/CLI.md`: every command/flag/example + a Gateway-facing verbs section; `TestCLIDocsUsageDrift` fails when usage() and the doc disagree (removal run proven).
- Tray: honest-text route — `tray` is documented in usage() as a SUPERVISOR with no tray icon (the earlier systray attempt needed gtk/ayatana headers absent here; `internal/tray/README.md` records it). No tray claimed that was not built.

## Honest NOT-BUILT (with reasons)
- Windows service install (explicit "not implemented on windows", exit 1).
- omp modelRoles file: the manager interface + shared runSetupIO path write exactly one file per manager; a second file would bypass --dry-run/--revert.
- Numeric model limits (context_length/contextWindow/maxTokens) in new managers: no verifiable value exists for the router's served models; inventing numbers is forbidden.
- 5dive: the auth verb's flag surface could not be exercised against a real binary (not installed on this host); argv construction isolated in one function.
- `provider login` happy path is proven at the exact seams `runProviderLogin` composes (it hardcodes the production auth base + os.Stdin, so there is no run()-level injection point); the openrouter rule and headless prompt are run()-level.
- The remote `update` path has never run against a real published release (none exists); URL construction + no-release classification are proven.
- `keys list` does not show "last used": no route exposes a gateway-key last-used timestamp (only provider keys carry one).
- Multi-poll device-login wait path is not unit-tested (tests exercise the first-poll-connected path).
- The `tray` GUI icon is NOT built (honest decision recorded above).
- `eval` leaves the reasoning-cache handle open no longer (#261 fixed it), but the in-process eval test still cannot clean a temp HOME on Windows without the subprocess guard used by the tests.
- `status` for a directly-started (non-supervised) gateway reports the pid-file absence — honest, but it does not describe a running serve process.
- `doctor` MCP check covers Codvian only (`doctor_configure_mcp.go:209-226`); it is NOT extended to all 43 supported agents — extending it would require per-agent config discovery that does not exist, so it is recorded honestly as Codvian-only.

- Operator session listing: NOT BUILT — no endpoint or dashboard view exists; disable/reset only force 401. A session-list endpoint + dashboard view would require session-store listing that is not implemented.
- Translators view: HALF-BUILT — live from /api/providers with real wire formats and derived pairs (10 formats / 9 pairs, test-pinned), but no per-pair status. Wiring to the translate registry with per-pair status is not implemented.
- Compression analytics: HALF-BUILT — live with window totals + per-provider savings table (test-pinned), but no per-mode/time-series breakdown; the ledger has no per-mode dimension (`CompressionByProvider` is by provider). Adding per-mode/time-series requires a ledger dimension that does not exist.

## Final counts (recounted on merged main `b1e1386`, fresh clone; this file lags the follow-up docs PR by one commit by design)
- **67 leaf CLI commands** (36 top-level words) — test-pinned by `TestCLIDocsReadmeCountMatches`.
- **43 supported setup agents** — test-pinned by the same test against `supportedAgentList()`.
- 63 packages (62 with tests), 5,934 test functions (5,933 standard `func TestX(t *testing.T)` + 1 `TestMain`), 2,074 tracked files, naming gate PASS (python3 scripts/check-naming.py over `git ls-files` → exit 0, 2074 tracked files; bash scripts/check-naming.sh prints its header `=== Scanning for prohibited competitor references ===` then hangs with no exit code on this Windows 11/MSYS host (timed out at 150s, at 180s in this run, and again at 300s in an earlier run), recorded as not-completed — NOT as PASS; on the checking machine it passes: exit 0, "PASS: No prohibited references found", 25.5s and 30.6s).
- Fresh clone: build OK, vet OK, full `go test ./...` 62 ok / 0 FAIL; live smoke re-proven against a live gateway started from a throwaway home/config (all throwaway config/key/data deleted after; no key committed):
  - Endpoints: `/healthz` → 200; `/api/mcp/tools` → HTTP 200; `/api/mcp/status` → HTTP 200
  - Verbs (each rc=0 against the live gateway): `provider list`, `keys list`, `cache stats`, `guardrails status`, `orgs list`, `mcp status`, `models`, `strategies list`, `webhooks list`, `db export` (0600 file), `catalog list`
  - Mode note: on a headless gateway, `keys list`, `guardrails status`, `strategies list` return 404 `"dashboard disabled in headless mode"`; they return rc=0 only on a non-headless gateway with the dashboard up.


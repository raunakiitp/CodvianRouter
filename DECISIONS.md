# Codvian Router — Decisions Log

Each entry: date, decision, reason, alternatives rejected.

---

## 2026-11-20 ~17:02 IST — CI fix approach: trim \r in tokencount + .gitattributes

**Decision:** Fix the CRLF CI failure two ways:
1. Trim `\r` from `parts[1]` in `LoadTiktokenBpe` before `strconv.Atoi` — makes the code robust on any checkout.
2. Add `.gitattributes` with `*.tiktoken binary` — prevents git from ever converting line endings in BPE files.

**Reason:** The root cause is `core.autocrlf=true` on Windows converting `\n` → `\r\n` in `*.tiktoken` files on checkout. CI on Linux never saw this. The code fix is a one-liner; the gitattributes fix is the permanent prevention.

**Alternatives rejected:** Forcing `core.autocrlf=false` globally — would change user's git config, not our place. Fixing only the gitattributes without the code fix — would not help the existing checkout.

---

## 2026-11-20 ~17:02 IST — Working directory is d:\CodvianRouterClone (cloned fresh)

**Decision:** Use `d:\CodvianRouterClone` as the working git repo (cloned from GitHub). The `d:\CodvianRouter` dir was empty (no .git).

**Reason:** `d:\CodvianRouter` had no `.git`. Cloned fresh from `https://github.com/raunakiitp/CodvianRouter` to `d:\CodvianRouterClone`.

---

## 2026-11-20 ~17:02 IST — B3 verification runs without race flag on Windows

**Decision:** Run `go test -count=1` without `-race` for Windows local verification. CI runs with `-race` on Linux (ubuntu-24.04 with gcc).

**Reason:** `go test -race` requires CGo which requires gcc. Windows machine has no gcc. Race testing happens on CI.

---

## 2026-11-20 ~17:13 IST — Sync API reference docs and test CRLF normalization

**Decision:**
1. Regenerated `docs/API_REFERENCE.md`, `docs/llm.txt`, `tests/fixtures/v1/m8.21/routes.json`, and `web/tryit.html` via `python scripts/gen-api-docs.py` to sync with updated `/v1/me/sessions` descriptions from commit `7cfc391`.
2. In `internal/server/api_reference_test.go` (`readRepoFile`) and `internal/server/decision_price_display_test.go`, normalize `\r\n` -> `\n` to ensure exact substring/boundary checks pass consistently across platforms.

**Reason:** Guard table descriptions and doc fixtures were out of sync since AK-3; CRLF normalization prevents Windows-specific string index failures.

---

## 2026-11-20 ~17:36 IST — Fix async race condition in TestG21BatchAllowedModelAcceptedAndExecutes

**Decision:** In `TestG21BatchAllowedModelAcceptedAndExecutes`, verify `chatCalls <= 2` instead of `== 0` prior to `waitBatchStatus`.

**Reason:** The background batch worker launches asynchronously upon batch creation. Under race detection scheduling on Linux CI, the 2 batch lines can finish before the subsequent 429 assertion, yielding `chatCalls = 2`. The test's actual invariant is that the 429 request never reaches the engine (which would make `chatCalls` exceed 2 and end at 3).

---

## 2026-12-15 ~20:00 IST — chain_weights validation errors lose the `config:` prefix

**Decision:** `Config.Validate` now delegates `routing.chain_weights` validation to the single implementation in `internal/chainweights` (`chainweights.ValidateWeights`). Chain-weights validation errors therefore surface the shared package's messages — e.g. `chain_weights["m"]["a/m1"] must be finite and >= 0 (got ...)` — instead of the former `config: routing.chain_weights[...]` prefix.

**Reason:** F4 consolidated the duplicated config- and strategy-side weight-validation bodies into `internal/chainweights`. Keeping the `config: routing.` prefix on delegated errors would misattribute the wrong layer and diverge from the single implementation's wording; tests and operators matching on error text must match `chain_weights[...]`, not `config: routing.chain_weights[...]`.

**Alternatives rejected:** Retaining the `config: routing.` prefix on the delegated errors — names the wrong layer and diverges from the shared implementation; suppressing the prefix only in config while strategy keeps none — inconsistent wording for the same rule.

---


# The mutation scope, the measured census, and how to widen it

The mutation gate measures ONE set of packages, and that set grows. This
document records what the set currently is, what every package in it
measured, and the exact procedure for adding the next package without
moving a recorded number.

Everything here is a MEASUREMENT. There is no estimate, no projection and
no placeholder anywhere in the scope, the census or the floors.

## 1. Why the ratchet is population-scoped

The recorded baseline is `74.73%` (`config/quality/quality-baseline.json`,
metric `mutation_killed_rate_percent`; mirrored in
`docs/mutation-baseline.json`). It was measured over ONE population:

```
./internal/router  ./internal/strategy  ./internal/compress/evalharness
```

That baseline stays exactly where it is. A widening adds packages to the
**measured scope**, and the grand total of a wider scope is a **different
population** — comparing it with the baseline compares two different sets
of mutants and measures nothing. Two of the packages added below kill
under half of their mutants, so the widened grand total sits *below*
`74.73%` even though nothing regressed.

So the ratchet compares like with like:

* the **baseline population's** aggregate rate against the recorded
  baseline — unchanged by any widening, because the population is
  unchanged;
* every **package a widening added** against its own measured floor,
  recorded in `config/quality/mutation-scope.json`.

Both live in `scripts/mutation-scope-ratchet.sh`. It also fails when the
scope names a package the run did not measure (a missing package is a
scope hole, not a pass) and when the scope file's baseline floor drifts
from `config/quality/quality-baseline.json` (the baseline file is the
authority and stays untouched).

The floors themselves are checked against the **anchor commit** — the
base of the change — and not against the file the change edits. See
[section 5](#5-the-floors-are-anchored-to-the-base-commit): a floor read
out of the file the change also writes is self-referential, and the
anchor is what makes a lowered floor, a removed package and a shrunken
baseline population fail.

## 2. The measured scope

`config/quality/mutation-scope.json` is the single source of truth. The
planner (`scripts/mutation-plan.sh`), the combine
(`scripts/mutation-combine.sh`) and both ratchets (`scripts/check-mutation.sh`
for the PR gate, `scripts/mutation.sh` for the nightly) read it, so the
measured scope and the recorded census cannot drift apart.

### 2.1 The baseline population (measured)

Source: CI run `49303626107` (head `71eedcb`), its 34 bucket reports,
plus the `internal/compress/evalharness` bucket that run **lost** (its
`mutation-gate` job failed, so the run's ratchet was skipped), measured
locally on the real tree with the same command and the same bucket.

| package | mutants | killed | lived | timed out | not covered | killed rate |
|---|---:|---:|---:|---:|---:|---:|
| `internal/compress/evalharness` | 192 | 93 | 72 | 5 | 7 | 56.36% |
| `internal/router` | 2565 | 1644 | 514 | 143 | 187 | 76.18% |
| `internal/strategy` | 507 | 306 | 103 | 0 | 80 | 74.82% |
| **baseline population** | **3264** | **2043** | **689** | **148** | **274** | **74.78%** |

The recorded baseline stays `2020 / 683 = 74.73%`; the census above is
the measurement of the same population on the tree named in the file.

### 2.2 The packages a widening added (measured)

Measured with `scripts/mutation-package.sh` on the real tree: `gremlins
v0.8.0 unleash --test-selection=true --timeout-max 60s --workers 2`,
`GOMAXPROCS=2` — the definition the CI matrix uses.

| step | package | mutants | killed | lived | timed out | not covered | not viable | killed rate | floor |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | `internal/strategytree` | 27 | 26 | 1 | 0 | 0 | 0 | 96.30% | 96.30% |
| 2 | `internal/prebudget` | 106 | 43 | 49 | 3 | 10 | 1 | 46.74% | 46.74% |
| 3 | `internal/capability` | 62 | 17 | 20 | 0 | 17 | 8 | 45.95% | 45.95% |
| 4 | `internal/coalescing` | 26 | 23 | 0 | 0 | 1 | 2 | 100.00% | 100.00% |
| 5 | `internal/degrade` | 227 | 159 | 38 | 0 | 25 | 5 | 80.71% | 80.71% |
| | **added** | **448** | **268** | **108** | **3** | **53** | **16** | **71.28%** | |

`killed_rate_percent = 100 * killed / (killed + lived)`. A `TIMED OUT`
mutant is neither killed nor lived — the same denominator the recorded
baseline used.

### 2.3 The widening ledger

Each step's own delta, as recorded in the `widening` array of
`config/quality/mutation-scope.json`:

| step | package | added killed / lived / timed out | whole scope after | baseline population after | ratchet |
|---|---|---|---|---|---|
| 1 | `internal/strategytree` | 26 / 1 / 0 | 2069 / 690 = 74.99% | 2043 / 689 = 74.78% | PASS |
| 2 | `internal/prebudget` | 43 / 49 / 3 | 2112 / 739 = 74.08% | 2043 / 689 = 74.78% | PASS |
| 3 | `internal/capability` | 17 / 20 / 0 | 2129 / 759 = 73.72% | 2043 / 689 = 74.78% | PASS |
| 4 | `internal/coalescing` | 23 / 0 / 0 | 2152 / 759 = 73.93% | 2043 / 689 = 74.78% | PASS |
| 5 | `internal/degrade` | 159 / 38 / 0 | 2311 / 797 = 74.36% | 2043 / 689 = 74.78% | PASS |

The baseline population's rate is identical at every step: the widening
adds packages, it does not change the population the baseline was
measured over. The whole scope's aggregate rate moves down at steps 2
and 3 because the two packages added there kill fewer than half of
their mutants — that is a fact about the code, recorded, not a
regression hidden by the gate.

## 3. How to widen the scope (reproducible procedure)

Every step below is one package, one measurement, one recorded delta.

### Step 1 — size the candidate

```bash
gremlins unleash --dry-run=true --test-selection=true --timeout-max 60s \
  --workers 2 -o /tmp/<pkg>.json ./internal/<pkg>
```

The dry run reports `Runnable: N, Not covered: N` in seconds. Use it to
pick a package whose measurement fits the time you have; a package with
several hundred runnable mutants and heavy tests takes an hour.

### Step 2 — measure the candidate on the real tree

Use the repo's own bounded measurement definition, never a raw
`gremlins` invocation, so the measurement matches the CI one:

```bash
GREMLINS_BIN=C:/Users/LOQ/go/bin/gremlins \
MUTATION_WORKERS=2 MUTATION_TIMEOUT_MAX=60s MUTATION_BUDGET_SECONDS=5400 \
GOMAXPROCS=2 MUTATION_TEST_PARALLEL=2 \
bash scripts/mutation-package.sh /tmp/mutation-report-<pkg>.json ./internal/<pkg>
```

The report holds the per-mutant status, so the per-file counts come out
of it; the log's `Mutation testing completed in ...` is the measured
cost of that bucket.

On Windows the report path must be NATIVE (`C:/...`, not `/c/...`):
gremlins is a native binary and cannot resolve an MSYS path.

### Step 3 — record the measured delta

Add the package to `config/quality/mutation-scope.json`:

* `packages["./internal/<pkg>"]` — the measured counts (`mutants`,
  `killed`, `lived`, `timed_out`, `not_covered`, `not_viable`),
  `killed_rate_percent`, the per-file counts, and `floor_percent`.
  **The floor is the FIRST measured rate** and is never rewritten
  afterwards — it ratchets from then on, and it may never be *lowered*:
  the anchor guard compares it with the base commit's floor and fails
  the change when it dropped (section 5).
* `baseline.census` — leave it alone; it describes the baseline
  population.
* `widening` — one entry for the step: what the package added, the whole
  scope's rate after the step, the baseline population's rate after the
  step, and the ratchet verdict.

Then extend the planner's inputs:

* `config/quality/mutation-density.json` — the measured mutant count of
  every file of the package, keyed by `<package path>/<file>.go` (the
  shape the table already uses).
* `config/quality/mutation-cost.json` — the measured cost of every file
  of the package, in the new `files_by_path` section, keyed the same
  way. The baseline scope's rows are keyed by bare file name (that is
  what the CI log parser produced); the path-keyed rows exist because two
  packages can hold a file with the same name
  (`internal/router/tree.go` and `internal/strategytree/tree.go`) and a
  basename-only lookup would charge one package the other package's
  measured cost. The path key wins.

### Step 4 — verify the census and the ratchet

```bash
# the plan now contains the package
bash scripts/mutation-plan.sh /tmp/plan.json > /dev/null

# the recorded census must equal the measured census
python3 scripts/mutation-scope-census.py /tmp/plan.json <reports-dir>

# the ratchet must pass
MUTATION_REPORT=<combined-report> bash scripts/check-mutation.sh
```

`scripts/mutation-scope-census.py` recomputes the per-package census
from the measured reports and fails when it differs from the recorded
one, so a recorded number that is not the measured number cannot ship.
It also fails when the packages the plan measures are not exactly the
packages the scope file declares.

### Step 5 — widen the baseline population separately (rare)

Changing the baseline population is a different, deliberate act: it
re-measures the baseline over the new population and rewrites
`config/quality/quality-baseline.json` and `docs/mutation-baseline.json`
together. That is NOT what a widening does — a widening never edits
either file, and `scripts/mutation-scope-ratchet.sh` fails if the scope
file's baseline floor drifts from the quality baseline. The population is
also **pinned by the anchor commit**: dropping a package from it (or
adding one) fails the change, because the recorded `74.73%` was measured
over exactly that population (section 5).

## 4. The commands the gates run

| step | command |
|---|---|
| plan | `bash scripts/mutation-plan.sh plan.json gh` |
| measure one bucket | `bash scripts/mutation-package.sh <report> <package> <exclude>` |
| combine | `bash scripts/mutation-combine.sh <reports-dir> <plan.json> <combined.json>` |
| ratchet (PR) | `MUTATION_REPORT=<combined> bash scripts/check-mutation.sh` |
| ratchet (nightly) | `MUTATION_REPORT=<combined> bash scripts/mutation.sh` |
| per-package ratchet | `bash scripts/mutation-scope-ratchet.sh <combined>` |
| anchor guard | `python3 scripts/mutation-scope-anchor.py` |
| census | `python3 scripts/mutation-scope-census.py <plan.json> <reports-dir>` |
| the proofs | `bash scripts/mutation-scope-anchor-test.sh` |

The combined report carries the per-package census under `packages`, so
the ratchets read the counts per package from it. The attribution is per
JOB — a gremlins report carries the bare file name, not the package
path, so only the plan knows which package a report measured.

## 5. The floors are anchored to the base commit

The floors live in `config/quality/mutation-scope.json` — the file the
change also writes. A gate that reads a floor out of that file is
**self-referential**: lower the floor in the same change that regresses
the package and the gate compares the regression with the floor that was
lowered with it. The gate would pass, and the record would say the
package is fine.

So the floors the gate enforces are compared with an **independent
source**: the **anchor commit**, the base of the change, whose version
of the same files is *not* part of the change
(`git show <anchor>:config/quality/mutation-scope.json`).

### What the anchor is, and how it is found

`scripts/mutation-scope-anchor.py` resolves the anchor in this order:

1. `--anchor <rev>`;
2. `MUTATION_SCOPE_ANCHOR_COMMIT` — the CI workflows set it to the base
   commit of the pull request (`github.event.pull_request.base.sha`);
3. `MUTATION_SCOPE_ANCHOR_REF` — the base *branch* of the pull request
   (`github.event.pull_request.base.ref`);
4. `GITHUB_BASE_REF` — the base branch, when the workflow sets it;
5. the merge-base with the default branch.

The CI jobs that run the gate check out with `fetch-depth: 0`, so the
base commit is in the job — a shallow copy of the head does not hold it.

### What the anchor enforces

| change | verdict |
|---|---|
| a package's floor is **lowered** | **FAIL** — a floor may be raised, never lowered |
| a package is **removed** from the measured scope | **FAIL** — the scope may widen, it may not shrink |
| the scope file's **baseline floor** is lowered | **FAIL** — the recorded baseline may not be lowered |
| the scope floor **and** `config/quality/quality-baseline.json`'s value are lowered together | **FAIL** — the anchor still holds `74.73%` |
| the **baseline population** loses (or gains) a package | **FAIL** — the population is pinned by the anchor |
| a **new** package with its own first measured floor | **PASS** — widening is legitimate |
| a package's measurement falls below its floor | **FAIL** — the ordinary ratchet |

When the anchor does not carry a scope file at all (the change that
*introduces* the scope file), every floor in the change is a first
measured one and the per-package rules have nothing to compare against;
the baseline floor and the baseline population are still checked against
the anchor's `docs/mutation-baseline.json` and
`config/quality/quality-baseline.json`, which carry `74.73%` and the
three packages the baseline was measured over.

A floor can therefore only be lowered by changing the **base** — the
anchor moves with it. That is a deliberate, reviewed act on the base
branch, never something a pull request can do to itself. The guard fails
loudly (exit 2) when no anchor can be resolved at all: a gate with no
independent source proves nothing, so it does not pass.

### The proofs

`scripts/mutation-scope-anchor-test.sh` runs every case above in a
throwaway repository whose anchor commit holds the real floors, and
prints the gate's exit code for each:

```
=== case 1: the honest scope ===
exit=0 (expected 0)
=== case 2: a package's floor lowered (80.71% -> 10.00%) ===
exit=1 (expected 1)
=== case 3: the scope file's baseline floor lowered (74.73% -> 10.00%) ===
exit=1 (expected 1)
=== case 4: the scope floor AND quality-baseline.json's value lowered together ===
exit=1 (expected 1)
=== case 5: a package removed from the scope file ===
exit=1 (expected 1)
=== case 6: a new package added with its own floor ===
exit=0 (expected 0)
=== case 7: a genuine per-package regression below the floor ===
exit=1 (expected 1)
```

The harness itself fails when a case does not behave as it must.

### The census is re-derived in CI

The recorded census is not only enforced by hand. The `mutation-ratchet`
job of `.github/workflows/ci.yml` (and the same job of
`.github/workflows/nightly-mutation.yml`) re-derives the per-package
census from **that run's raw bucket reports** on every run and compares
it with the record:

```bash
python3 scripts/mutation-scope-census.py combined/plan.json combined \
  --scope=config/quality/mutation-scope.json
```

A recorded count that is not the measured count fails the job, and so
does a plan whose packages are not exactly the packages the scope file
declares. When a count legitimately moved, the record is refreshed
deliberately:

```bash
python3 scripts/mutation-scope-census.py combined/plan.json combined \
  --scope=config/quality/mutation-scope.json --update
```

The refresh keeps every floor that was already recorded — only the
measured counts are rewritten — and it is a reviewed commit like any
other.

### The recorded baseline is untouched

`config/quality/quality-baseline.json` and `docs/mutation-baseline.json`
still record **74.73%** and are byte-identical to `main`: no widening
edits them, and the anchor guard fails any change that lowers the
recorded baseline — in the scope file, in the quality baseline file, or
in both at once.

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
  afterwards — it ratchets from then on.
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

### Step 5 — widen the baseline population separately (rare)

Changing the baseline population is a different, deliberate act: it
re-measures the baseline over the new population and rewrites
`config/quality/quality-baseline.json` and `docs/mutation-baseline.json`
together. That is NOT what a widening does — a widening never edits
either file, and `scripts/mutation-scope-ratchet.sh` fails if the scope
file's baseline floor drifts from the quality baseline.

## 4. The commands the gates run

| step | command |
|---|---|
| plan | `bash scripts/mutation-plan.sh plan.json gh` |
| measure one bucket | `bash scripts/mutation-package.sh <report> <package> <exclude>` |
| combine | `bash scripts/mutation-combine.sh <reports-dir> <plan.json> <combined.json>` |
| ratchet (PR) | `MUTATION_REPORT=<combined> bash scripts/check-mutation.sh` |
| ratchet (nightly) | `MUTATION_REPORT=<combined> bash scripts/mutation.sh` |
| per-package ratchet | `bash scripts/mutation-scope-ratchet.sh <combined>` |
| census | `python3 scripts/mutation-scope-census.py <plan.json> <reports-dir>` |

The combined report carries the per-package census under `packages`, so
the ratchets read the counts per package from it. The attribution is per
JOB — a gremlins report carries the bare file name, not the package
path, so only the plan knows which package a report measured.

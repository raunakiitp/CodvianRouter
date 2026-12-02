# A12-S3 removal proofs — named suites, scoring strategies, comparison, trends

Every behaviour this run added was proven by REMOVAL: the code that makes
it work is deleted, the named test is run, the test is observed to FAIL,
and the file is restored byte-for-byte (sha256 verified). A test that still
passes with the code gone would prove nothing, so the script reports that
as a problem and exits non-zero.

Reproduce with:

```
python3 scripts/a12-s3-removal-proofs.py
```

Last recorded run (this branch, 2026-12-02): **26/26 proofs behaved
correctly** — each test failed with the mechanism removed and every file
restored to its exact prior hash.

## The proofs

| # | Behaviour removed | Test that failed | Where |
|---|---|---|---|
| 1 | The refusal of a `none`-strategy case in a named suite (a case that would pass by construction) | `TestEveryBuiltinCaseCanGenuinelyPassAndFail` | `internal/eval/suite.go` |
| 2 | `SuiteCases(sch.Suite)` — the run always used the permanent set | `TestScheduleRunsTheNamedSuite` | `internal/eval/schedule.go` |
| 3 | "unknown suite" recorded as `completed` instead of `failed` | `TestUnknownSuiteIsAFailedRunNeverAnEmptyPass` | `internal/eval/schedule.go` |
| 4 | Exact-match scoring (always returned a pass) | `TestStrategyExactRequiresTheExactAnswer` | `internal/eval/strategy.go` |
| 5 | Regex scoring (always returned a pass) | `TestStrategyRegexMatchesAndRejects` | `internal/eval/strategy.go` |
| 6 | The invalid-regex case error (an unparseable pattern became a silent pass) | `TestStrategyInvalidRegexIsACaseErrorNotAPass` | `internal/eval/strategy.go` |
| 7 | `CaseResult.Strategy` — the run record stopped naming the scoring strategy | `TestStrategyIsRecordedInTheRunRecord` | `internal/eval/schedule.go` |
| 8 | The per-strategy expectation requirement in `Case.Validate` | `TestCaseValidateRefusesAnUnscoreableCase` | `internal/eval/strategy.go` |
| 9 | `ComparisonID` on a comparison leg run | `TestComparisonRunsOneSuiteAgainstTwoModels` | `internal/eval/comparison.go` |
| 10 | Empty-non-nil scorecard slices (an empty scorecard rendered `null`) | `TestScorecardWithNoRunsIsEmptyNotZeros` | `internal/eval/comparison.go` |
| 11 | The two-model minimum for a comparison | `TestComparisonNeedsTwoModels` | `internal/eval/comparison.go` |
| 12 | "unknown price ⇒ nil cost" (an unpriced model became $0) | `TestUnpricedModelIsUnknownCostNotFree` | `internal/eval/schedule.go` |
| 13 | Per-model grouping of the model trend (every run under one key) | `TestModelTrendsArePerModel` | `internal/eval/trends.go` |
| 14 | The "scored run" filter (a failed run became a 0% trend point) | `TestModelTrendsSkipFailedRunsAndEmptyModels` | `internal/eval/trends.go` |
| 15 | Excluding unpriced runs from the cost series | `TestCostOverTimeUsesOnlyPricedRuns` | `internal/eval/trends.go` |
| 16 | Persisting/restoring suites and comparisons | `TestComparisonPersists`, `TestSuiteCRUDPersists` | `internal/eval/schedule.go` |
| 17 | The immutability refusal for a built-in suite | `TestSuiteCRUDRefusals` | `internal/eval/suite.go` |
| 18 | Suite validation in the create handler (an unscoreable case was stored) | `TestA12SuiteAPICRUD` | `internal/server/eval_suites_api.go` |
| 19 | `Store.Suites()` in the list handler (the API returned no suites) | `TestA12SuiteAPIListsBuiltinsWithStrategies` | `internal/server/eval_suites_api.go` |
| 20 | Running a comparison on request (a scorecard with no runs) | `TestA12ComparisonAPIBuildsScorecardFromRealRuns` | `internal/server/eval_suites_api.go` |
| 21 | The empty scorecard projection (the API invented a 0% model row) | `TestA12ComparisonWithoutRunsIsEmpty` | `internal/server/eval_suites_api.go` |
| 22 | The per-model trend endpoint's real history | `TestA12TrendEndpointsFromRealRuns` | `internal/server/eval_suites_api.go` |
| 23 | The cost-trend endpoint's priced series | `TestA12TrendEndpointsFromRealRuns` | `internal/server/eval_suites_api.go` |
| 24 | PATCH-ing a schedule's suite | `TestA12ScheduleNamesTheSuiteItRuns` | `internal/server/eval_schedules_api.go` |
| 25 | The dashboard loader wired into the eval-schedules view | `TestA12DashboardServesSuiteComparisonAndTrendSurfaces` | `web/index.html` |
| 26 | The "absent ⇒ em dash" rule (an absent measurement rendered as 0.0%) | `TestA12DashboardRenderersOnRealFeedJSON` | `web/index.html` |

## What each proof does NOT claim

These are machine checks on fixed prompts under a named strategy. A pass is
that strategy's verdict — `contains` can pass a wrong answer that happens to
carry the expected string, `exact` can fail a right answer that differs by
one character. Nothing here is a model-quality score, and no built-in case
exists whose expectation is empty: `TestEveryBuiltinCaseCanGenuinelyPassAndFail`
drives every shipped case twice, once with a competent answer (must pass) and
once with a plausible wrong answer (must fail), so a case that passes by
construction is caught.

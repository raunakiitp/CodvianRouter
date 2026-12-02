#!/usr/bin/env python3
"""A12-S3 removal proofs.

For each behaviour this run added, this script REMOVES the code that makes
it work, runs the named Go test, records that the test FAILED, and restores
the file byte-for-byte (verified by sha256). A test that still passes with
the code removed proves nothing, so the script reports that as a problem.

Usage: python3 scripts/a12-s3-removal-proofs.py
"""
import hashlib
import subprocess
import sys

REPO = __file__.rsplit("scripts", 1)[0]
GO = r"C:\Program Files\Go\bin\go.exe"

PROOFS = []


def proof(label, rel, old, new, test, pkg):
    PROOFS.append(dict(label=label, rel=rel, old=old, new=new, test=test, pkg=pkg))


def sha(path):
    with open(path, "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def write(path, text):
    with open(path, "wb") as f:
        f.write(text.encode("utf-8"))
proof(
    'every built-in case can genuinely pass AND fail (no case passes by construction)',
    'internal/eval/suite.go',
    '\t\tif strat, _ := NormalizeStrategy(c.Strategy); strat == StrategyNone {\n\t\t\treturn fmt.Errorf("eval: suite %q case %q uses strategy none, which passes by construction; name contains, exact or regex", su.ID, c.ID)\n\t\t}',
    '\t\t_ = strat',
    'TestEveryBuiltinCaseCanGenuinelyPassAndFail',
    './internal/eval/',
)

proof(
    'a schedule runs the suite it names, not always the permanent set',
    'internal/eval/schedule.go',
    '\teng := s.engineFor(sch)\n\tcases, known := s.Store.SuiteCases(sch.Suite)',
    '\teng := s.engineFor(sch)\n\tcases, known := PermanentRegressionCases(), true',
    'TestScheduleRunsTheNamedSuite',
    './internal/eval/',
)

proof(
    'an unknown suite is a failed run, never an empty pass',
    'internal/eval/schedule.go',
    '\tif !suiteKnown {\n\t\trun.FinishedAt = time.Now()\n\t\trun.Status = "failed"\n\t\trun.Error = "eval: unknown suite " + strconv.Quote(spec.Suite)\n\t\treturn run\n\t}',
    '\tif !suiteKnown {\n\t\trun.FinishedAt = time.Now()\n\t\trun.Status = "completed"\n\t\treturn run\n\t}',
    'TestUnknownSuiteIsAFailedRunNeverAnEmptyPass',
    './internal/eval/',
)

proof(
    'scoring: exact match rejects a different answer',
    'internal/eval/strategy.go',
    '\tcase StrategyExact:\n\t\tif strings.TrimSpace(body) != strings.TrimSpace(c.ExpectExact) {\n\t\t\treturn string(StrategyExact), []string{c.ExpectExact}, ""\n\t\t}\n\t\treturn string(StrategyExact), nil, ""',
    '\tcase StrategyExact:\n\t\treturn string(StrategyExact), nil, ""',
    'TestStrategyExactRequiresTheExactAnswer',
    './internal/eval/',
)

proof(
    'scoring: regex rejects a non-matching response',
    'internal/eval/strategy.go',
    '\t\tif !re.MatchString(body) {\n\t\t\treturn string(StrategyRegex), []string{c.ExpectRegex}, ""\n\t\t}',
    '\t\t_ = re',
    'TestStrategyRegexMatchesAndRejects',
    './internal/eval/',
)

proof(
    'scoring: an invalid regex is a case error, never a silent pass',
    'internal/eval/strategy.go',
    '\t\tre, err := regexp.Compile(c.ExpectRegex)\n\t\tif err != nil {\n\t\t\treturn string(StrategyRegex), nil, fmt.Sprintf("eval: case %q has an invalid regex: %v", c.ID, err)\n\t\t}',
    '\t\tre, err := regexp.Compile(c.ExpectRegex)\n\t\tif err != nil {\n\t\t\treturn string(StrategyRegex), nil, ""\n\t\t}',
    'TestStrategyInvalidRegexIsACaseErrorNotAPass',
    './internal/eval/',
)

proof(
    'the run record names the strategy that scored each case',
    'internal/eval/schedule.go',
    '\t\trun.CaseResults = append(run.CaseResults, CaseResult{\n\t\t\tCaseID:    r.CaseID,\n\t\t\tStrategy:  r.Strategy,',
    '\t\trun.CaseResults = append(run.CaseResults, CaseResult{\n\t\t\tCaseID:    r.CaseID,\n\t\t\tStrategy:  "",',
    'TestStrategyIsRecordedInTheRunRecord',
    './internal/eval/',
)

proof(
    'a case refuses an unscoreable expectation',
    'internal/eval/strategy.go',
    '\tcase StrategyExact:\n\t\tif c.ExpectExact == "" {\n\t\t\treturn fmt.Errorf("eval: case %q uses strategy exact but has no ExpectExact", c.ID)\n\t\t}',
    '\tcase StrategyExact:',
    'TestCaseValidateRefusesAnUnscoreableCase',
    './internal/eval/',
)

proof(
    'a comparison ties each leg run to the comparison',
    'internal/eval/comparison.go',
    '\t\trun := buildRun(ctx, eng(), cases, known, runSpec{\n\t\t\tComparisonID: cmp.ID,',
    '\t\trun := buildRun(ctx, eng(), cases, known, runSpec{\n\t\t\tComparisonID: "",',
    'TestComparisonRunsOneSuiteAgainstTwoModels',
    './internal/eval/',
)

proof(
    'a scorecard with no runs is empty, never zeros',
    'internal/eval/comparison.go',
    '\tcard := Scorecard{\n\t\tSuite:        suite,\n\t\tComparisonID: comparisonID,\n\t\tModels:       []ModelScore{},\n\t\tCaseTable:    []ModelCaseTable{},\n\t\tCases:        []string{},\n\t}',
    '\tcard := Scorecard{Suite: suite, ComparisonID: comparisonID}',
    'TestScorecardWithNoRunsIsEmptyNotZeros',
    './internal/eval/',
)

proof(
    'one model is not a comparison (needs two)',
    'internal/eval/comparison.go',
    '\tif len(dedup) < 2 {\n\t\treturn nil, ErrComparisonEmptyModels\n\t}',
    '\tif len(dedup) < 1 {\n\t\treturn nil, ErrComparisonEmptyModels\n\t}',
    'TestComparisonNeedsTwoModels',
    './internal/eval/',
)

proof(
    "an unpriced model's cost is unknown, never 0",
    'internal/eval/schedule.go',
    '\tcost, ok := fn(model, promptTokens, completionTokens)\n\tif !ok {\n\t\treturn nil\n\t}',
    '\tcost, ok := fn(model, promptTokens, completionTokens)\n\tif !ok {\n\t\tzero := 0.0\n\t\treturn &zero\n\t}',
    'TestUnpricedModelIsUnknownCostNotFree',
    './internal/eval/',
)

proof(
    'per-model trend: each model gets its own series',
    'internal/eval/trends.go',
    '\t\tbyModel[model] = append(byModel[model], r)',
    '\t\tbyModel["every-model"] = append(byModel["every-model"], r)',
    'TestModelTrendsArePerModel',
    './internal/eval/',
)

proof(
    'per-model trend: a failed run is never a 0% point',
    'internal/eval/trends.go',
    '\t\tif r.Scored && r.Total > 0 {\n\t\t\tbyModel[model] = append(byModel[model], r)\n\t\t}',
    '\t\tif r.Total >= 0 {\n\t\t\tbyModel[model] = append(byModel[model], r)\n\t\t}',
    'TestModelTrendsSkipFailedRunsAndEmptyModels',
    './internal/eval/',
)

proof(
    'cost over time: unpriced runs are counted, never priced',
    'internal/eval/trends.go',
    '\t\tif r.CostUSD == nil {\n\t\t\tif r.PromptTokens > 0 || r.CompletionTokens > 0 {\n\t\t\t\tct.UnpricedRuns++\n\t\t\t}\n\t\t\tcontinue\n\t\t}',
    '\t\tif r.CostUSD == nil {\n\t\t\tif r.PromptTokens > 0 || r.CompletionTokens > 0 {\n\t\t\t\tct.UnpricedRuns++\n\t\t\t}\n\t\t}',
    'TestCostOverTimeUsesOnlyPricedRuns',
    './internal/eval/',
)

proof(
    'suites and comparisons survive a restart',
    'internal/eval/schedule.go',
    '\tif snap.Suites != nil {\n\t\ts.suites = snap.Suites\n\t}\n\tif snap.Comparisons != nil {\n\t\ts.comparisons = snap.Comparisons\n\t}',
    '\t_ = snap.Suites\n\t_ = snap.Comparisons',
    'TestComparisonPersists|TestSuiteCRUDPersists',
    './internal/eval/',
)

proof(
    'a built-in suite is immutable',
    'internal/eval/suite.go',
    '\tif IsBuiltinSuite(su.ID) || su.ID == PermanentSuiteID {\n\t\treturn ErrBuiltinSuite\n\t}\n\tsu.Builtin = false',
    '\t_ = IsBuiltinSuite(su.ID)\n\tsu.Builtin = false',
    'TestSuiteCRUDRefusals',
    './internal/eval/',
)

proof(
    'the API validates a created suite (refuses an unscoreable case)',
    'internal/server/eval_suites_api.go',
    '\tif err := st.UpsertSuite(su); err != nil {\n\t\twriteError(w, http.StatusBadRequest, "invalid suite: "+err.Error())\n\t\treturn\n\t}\n\tgot, _ := st.SuiteDefinition(id)\n\twriteJSON(w, http.StatusCreated, s.evalSuiteViewOf(st, *got))',
    '\t_ = st.UpsertSuite(su)\n\tgot, _ := st.SuiteDefinition(id)\n\twriteJSON(w, http.StatusCreated, s.evalSuiteViewOf(st, *got))',
    'TestA12SuiteAPICRUD',
    './internal/server/',
)

proof(
    'the API lists the shipped suites (general-quality + coding)',
    'internal/server/eval_suites_api.go',
    '\tsuites := st.Suites()',
    '\tsuites := []eval.Suite{}',
    'TestA12SuiteAPIListsBuiltinsWithStrategies',
    './internal/server/',
)

proof(
    'a comparison API call builds a scorecard from its real runs',
    'internal/server/eval_suites_api.go',
    '\tif in.Run {\n\t\tsched := s.evalSchedulerForStore(st)\n\t\tcmp = sched.RunComparison(r.Context(), cmp)\n\t}',
    '\tif in.Run {\n\t\t_ = st\n\t}',
    'TestA12ComparisonAPIBuildsScorecardFromRealRuns',
    './internal/server/',
)

proof(
    'a comparison with no runs reads as empty over the API',
    'internal/server/eval_suites_api.go',
    '\twriteJSON(w, http.StatusOK, st.Scorecard(suite, comparisonID))',
    '\tcard := st.Scorecard(suite, comparisonID)\n\tzero := 0.0\n\tcard.Models = []eval.ModelScore{{Model: "(none)", PassRate: &zero}}\n\twriteJSON(w, http.StatusOK, card)',
    'TestA12ComparisonWithoutRunsIsEmpty',
    './internal/server/',
)

proof(
    'the per-model trend endpoint reads real run history',
    'internal/server/eval_suites_api.go',
    '\twriteJSON(w, http.StatusOK, st.ModelTrends(r.URL.Query().Get("suite"), limit))',
    '\twriteJSON(w, http.StatusOK, []eval.ModelTrend{})',
    'TestA12TrendEndpointsFromRealRuns',
    './internal/server/',
)

proof(
    'the cost trend endpoint returns the priced series',
    'internal/server/eval_suites_api.go',
    '\twriteJSON(w, http.StatusOK, st.CostOverTime(q.Get("suite"), q.Get("schedule"), limit))',
    '\twriteJSON(w, http.StatusOK, eval.CostTrend{Suite: q.Get("suite"), Points: []eval.CostTrendPoint{}})',
    'TestA12TrendEndpointsFromRealRuns',
    './internal/server/',
)

proof(
    'a schedule can change the suite it runs',
    'internal/server/eval_schedules_api.go',
    '\t\tif in.Suite != "" {\n\t\t\tsch.Suite = in.Suite\n\t\t}',
    '\t\t_ = in.Suite',
    'TestA12ScheduleNamesTheSuiteItRuns',
    './internal/server/',
)

proof(
    'the dashboard wires the suites/comparison/trend loaders',
    'web/index.html',
    '    if(view === "eval-schedules"){ a12EvalLoad(false); }',
    '    /* removal proof: loader not wired */',
    'TestA12DashboardServesSuiteComparisonAndTrendSurfaces',
    './internal/server/',
)

proof(
    'the dashboard renderers never turn an absent measurement into 0%',
    'web/index.html',
    '  function a12FmtPct(v){\n    if(v === null || v === undefined || isNaN(Number(v))) return "—";',
    '  function a12FmtPct(v){\n    if(v === null || v === undefined || isNaN(Number(v))) return "0.0%";',
    'TestA12DashboardRenderersOnRealFeedJSON',
    './internal/server/',
)


def main():
    results = []
    problems = 0
    for p in PROOFS:
        path = REPO + p["rel"]
        before = sha(path)
        with open(path, "rb") as f:
            original = f.read()
        text = original.decode("utf-8").replace("\r\n", "\n")
        if text.count(p["old"]) != 1:
            print("!! " + p["label"] + ": snippet not found exactly once in " + p["rel"] + " (count=%d)" % text.count(p["old"]))
            problems += 1
            continue
        patched = text.replace(p["old"], p["new"], 1)
        with open(path, "rb") as f:
            crlf = b"\r\n" in f.read()
        if crlf:
            patched = patched.replace("\n", "\r\n")
        write(path, patched)
        try:
            r = subprocess.run([GO, "test", "-count=1", "-run", p["test"], p["pkg"], "-timeout", "240s"],
                               cwd=REPO, capture_output=True, text=True, timeout=900)
            failed = r.returncode != 0
            combined = (r.stdout or "") + (r.stderr or "")
            tail_lines = [l for l in combined.splitlines() if "--- FAIL" in l][:2]
        finally:
            with open(path, "wb") as f:
                f.write(original)
            after = sha(path)
        restored = before == after
        ok = failed and restored
        if not ok:
            problems += 1
        results.append(ok)
        print(("PASS " if ok else "FAIL ") + "[" + p["test"] + "] " + p["label"] +
              ("" if ok else ("  <-- test did not fail" if not failed else "  <-- file not restored")) +
              (("  :: " + tail_lines[0].strip()) if tail_lines and ok else ""))
    print()
    print("%d/%d removal proofs behaved correctly" % (sum(1 for r in results if r), len(PROOFS)))
    if problems:
        sys.exit(1)


if __name__ == "__main__":
    main()

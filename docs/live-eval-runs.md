# Live-provider eval runs

One line is appended here per REAL run of the gated live-provider
evaluation (`.github/workflows/live-eval.yml`, runner
`cmd/codvian-liveeval`): date, run id, cases run, capped spend, pass
rate. The spend column is the ledger's recorded KindEval spend for the
run window — real, capped spend (LIVE_EVAL_MAX_SPEND_USD, default $5;
hard maximum 20 cases per run), never an estimate. The pass rate is
each case's own scoring-strategy verdict, not a quality score.

No runs have happened yet: the operator has not opened the gate
(`LIVE_EVAL_ENABLED=true` plus a `LIVE_EVAL_API_KEY` secret), so the
table below is empty by honesty — rows appear only when a real,
spend-capped run executes.

| date | run id | cases run | capped spend | pass rate |
|------|--------|-----------|--------------|-----------|

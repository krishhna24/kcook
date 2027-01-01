# Preliminary benchmark results: Gemini 3.5 Flash-Lite, round 1

A first look, not the final benchmark. The full run (31 masked tasks, 5 attempts per agent, round-robin) is still going on the free tier, which allows 500 requests a day.

- Model: `gemini-3.5-flash-lite` on the Gemini API free tier, reasoning effort `low`, `--max-tokens 16384`, $0 billed.
- Runs: 2026-12-30 to 2027-01-01, one binary, `kcook bench --suite masked --agent direct,context,kcook,direct-matched --attempts 5 --validate full`.
- Scope of these files: attempt 1 of 5 only, on the 22 of 31 tasks where all four agents had finished when the daily quota ran out. Records of unfinished tasks are left out, so every agent is compared on the same 22 tasks.
- `records.jsonl`: the 88 records (4 agents × 22 tasks), copied from the run's ledger with local paths made relative.
- `stats.md`: `bench.ComputeStats` over those records, with `direct` as the baseline. It is the same code `kcook bench` uses for its `stats.md` when a run completes.

Agents:

- `direct`: one prompt with the task statement and an excerpt of the file the function belongs in; the reply is a unified diff.
- `context`: the same prompt plus kcook's characterization of the task (related built-ins, ranked dependency context, guards, templates).
- `kcook`: the full pipeline (characterize, plan, synthesize, validate, repair), seeing 2 of each task's test cases while it works. The other cases are hidden and used for scoring.
- `direct-matched`: the `direct` prompt sampled as many times as `kcook` made LLM calls on that task, keeping the sample that does best on building plus the same 2 visible cases. It is the "just retry the plain prompt" baseline.

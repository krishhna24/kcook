# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `kcook measure clang|recall|oracle` and `kcook measure mutation remeasure|corpus|power`: re-run the measurements the README quotes through the same code as the gated tests. Output goes to `.kcook/measure/<name>`; `--update` rewrites the checked-in file under `testdata/`. No LLM is called.
- `make measure` runs the three fast measures (oracle, recall, clang).
- README sections on live model runs (free providers, call caps, the paid `anthropic` provider) and on reproducing each number.
- `testdata/reforacle/README.md` and `testdata/validate/README.md`.
- Preliminary benchmark results (Gemini 3.5 Flash-Lite, attempt 1 of 5, 22 of 31 masked tasks) in `testdata/bench/results/flash-lite-round1/`, with a README section and a results-page card.

### Changed

- Internal cleanup with no change in behaviour: shared C-source helpers moved to `internal/csrc`; `internal/bench` seal and stats code, and `kcook bench`'s command code, split into smaller files; the gated tests now call the same measurement functions as `kcook measure`.
- `_comment` and `note` keys removed from the JSON under `testdata/`; the README next to each file documents them.

### Removed

- `make test-ready`, `make smoke` and `make sqlite-test`. `make gated` covers `sqlite-test`; `smoke` repeated the quick start.
- The asciinema recording pipeline. The demo is recorded with VHS only.

### 0.1.0 (first release, not tagged yet)

What exists, targeting SQLite 3.55.0:

- **CLI:** `index`, `inspect`, `characterize`, `plan`, `run`, `bench`, `measure`, `doctor`, `version`, `completion`.
- **Index:** tree-sitter-c parsing, `#if` guard pass, include graph, TU-scoped resolver, dependency graph and SQLite's function registration tables, stored in one SQLite file.
- **Characterization:** related built-ins, a ranked, token-budgeted dependency context, applicable guards and shared statement templates.
- **Planning:** N plans scored with R-score plus an absolute gate that rejects plans naming symbols or files that don't exist.
- **Synthesis and repair:** unit-by-unit generation in a private git worktree; classified failures route the repair context; re-plan on oscillation; restart with a distilled summary.
- **Validation:** L1 syntax, L2 compliance rules and a full build, L3 the task's SQL through the built shell; at `full`, SQLite's Tcl tests, an ASan/UBSan boundary sweep and a query-path consistency check. Builds and SQL runs under bubblewrap when available, plus rlimits and timeouts.
- **Memory and reports:** quality-gated solution and fix memory; Markdown, HTML and JSON trajectory reports.
- **Benchmark:** 31 masked built-ins, 17 functions SQLite lacks, and contamination tasks pinned to commits before the function existed, run in sealed workspaces. Expected values come from a real 3.55.0 shell and are cross-checked against DuckDB.
- **Measurements:** index coverage and resolver precision/recall against clang, context recall, a mutation corpus for test strength (385 of 478 wrong-but-compiling patches rejected), and the DuckDB reference oracle (0 unexplained disagreements on 201 comparable cases of 229).
- **LLM layer:** provider interface, budget cap checked before every call, record/replay cassettes keyed by provider, host and attempt, and a fake scripted provider used by `make demo` and the tests.
- **Free tiers:** OpenAI-compatible providers `gemini`, `openrouter`, `cloudflare` and `local` (llama-server), with call and token caps instead of a dollar cap, `--fallback-model` chains for overloaded models, and `--effort`/`--max-tokens` for thinking models.
- **Benchmark runner for rate limits:** round-robin attempts, `--resume` after a daily quota, provider outages kept apart from model failures, and a sample-matched direct baseline.
- **Project:** CI (vet, golangci-lint with gofumpt, race tests), GoReleaser config for signed Linux/macOS releases, the results page on GitHub Pages, and a VHS demo.

Not in 0.1.0: model accuracy numbers. No model has been run on the benchmark yet; one live smoke run (gemini-3.8-flash, masked `instr()`, passed L3 on the first attempt) is not an accuracy number.

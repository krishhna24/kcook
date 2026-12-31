# kcook

[![CI](https://github.com/krishhna24/kcook/actions/workflows/ci.yml/badge.svg)](https://github.com/krishhna24/kcook/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/krishhna24/kcook?include_prereleases&sort=semver)](https://github.com/krishhna24/kcook/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/krishhna24/kcook.svg)](https://pkg.go.dev/github.com/krishhna24/kcook)
[![Go version](https://img.shields.io/github/go-mod/go-version/krishhna24/kcook)](go.mod)

kcook is a command-line agent, written entirely in Go, that implements native built-in SQL functions inside a database engine's own C source tree (SQLite 3.55.0 for now) and checks each candidate by building and running the engine.

It is my own reimplementation of the ideas in DBCooker (see [Credits](#credits)). It is not a port of the authors' code, and it is not a reproduction of their results.

> [!IMPORTANT]
> **What has and has not been measured.** The demo below uses **scripted, hand-written replies**, not a model, and says so in its banner. The benchmark is running on free tiers; the only model results so far are **preliminary** (see [Benchmark: first look](#benchmark-first-look)). One live smoke run has been made on a free tier: on 2026-12-30, `gemini-3.8-flash` (reasoning effort low) wrote a masked `instr()` in one call, and it built and passed the task's 5 SQL examples at L3 on the first attempt. That is one run of one task whose original is almost certainly in the model's training data, so it shows the pipeline works end to end, not how accurate it is. The numbers below measure the deterministic parts: the index, context retrieval, the benchmark's tests, the reference oracle and the sealed workspaces. None of this reproduces or compares with the paper's numbers. kcook's benchmark is its own.

![kcook make demo: index, characterize, plan, then a scripted buggy attempt that L3 rejects and a scripted repair that passes](assets/demo/kcook-demo.gif)

*`make demo` on masked `instr()`, in real time with nothing cut: the first candidate builds, fails the task's SQL (`got "4", want "3"`) and is rejected; the repair passes. The bar on top is part of every frame. Made with [VHS](https://github.com/charmbracelet/vhs) from [assets/demo/kcook.tape](assets/demo/kcook.tape) by [assets/demo/render.sh](assets/demo/render.sh); also as an [MP4](assets/demo/kcook-demo.mp4).*

The measured results as charts: [results page (GitHub Pages, from site/)](https://krishhna24.github.io/kcook/).

## What it does

Given a task (a function name, an SQL signature, a description and a few examples, e.g. [testdata/tasks/instr.yaml](testdata/tasks/instr.yaml)), kcook:

1. **indexes** the engine's C tree with tree-sitter: symbols, references, a TU-scoped resolver, a dependency graph and the engine's function registration tables;
2. **characterizes** the request: related built-ins, a ranked and token-budgeted dependency context, the `#if` guards that apply, and statement templates shared by the siblings;
3. **plans**: asks for N plans, one per strategy, and scores them against the index (the paper's R-score, plus an absolute gate that rejects any plan naming a symbol or file that does not exist);
4. **synthesizes** the code unit by unit inside a private git worktree of a snapshot, never in your checkout;
5. **validates** at L1 (syntax), L2 (compliance rules and a full build) and L3 (the task's SQL through the built shell); at `full`, also SQLite's own Tcl tests, a sanitizer (ASan/UBSan) boundary sweep and a query-path consistency check. Benchmark expected values are cross-checked against DuckDB;
6. **repairs** using classified failures (`wrong_result`, `undeclared_identifier`, `crash`, ...), re-plans on oscillation, restarts with a distilled summary;
7. **remembers** passing solutions and fixes behind a quality gate, and **reports** every step (Markdown, HTML, JSON trajectory).

```mermaid
flowchart LR
  T["task.yaml"] --> I["index<br/>tree-sitter-c"]
  I --> C["characterize<br/>related built-ins, context"]
  C --> P["plan<br/>R-score + absolute gate"]
  P --> S["synthesize<br/>in a worktree"]
  S --> V{"validate<br/>L1 syntax, L2 build, L3 SQL,<br/>sanitizer, consistency"}
  V -- fail --> R["repair<br/>failure-routed context"]
  R --> S
  V -- pass --> M["memory"] --> O["report<br/>md, html, json"]
  D[("DuckDB<br/>reference oracle")] -.-> B["bench expected values"]
  B -.-> V
```

The next step is chosen by a deterministic policy over validation results, not by the model. The model only writes plans and code.

## Measured so far

All numbers are on SQLite 3.55.0 (tag `version-3.55.0`) on one machine, and each links to the file it comes from.

**Index** ([internal/index/sqlite_e2e_test.go](internal/index/sqlite_e2e_test.go))
- The full tree (361 files, 468,080 lines) is indexed in about 1.7 s (1.5–1.9 s across runs; 2.7–3.1 s wall time including the store write).
- 194 function registrations found, the same count as a `grep` baseline over `src/{func,date,json,window,alter}.c`, table by table (118 / 14 / 37 / 15 / 10).
- All 2,930 functions that clang compiles from `src/*.c` are matched by symbol ID in the index (2,852 before the extraction fixes that this comparison found).
- Resolver precision / recall against clang's call graph (`internal/clangref`), first version → current TU-scoped resolver:

| edge type | first version (P / R) | current (P / R) |
|---|---|---|
| call  | 0.941 / 0.858 | 0.993 / 0.946 |
| ident | 0.082 / 0.401 | 0.664 / 0.413 |
| type  | 0.829 / 0.214 | 0.952 / 0.272 |
| macro | 0.781 / 0.788 | 0.937 / 0.876 |

Type and identifier recall are low by construction: clang sees implicit types and names reached through macro expansion, which a non-expanding parser cannot. Closing that gap would take a preprocessor pass, which kcook does not have.

**Context recall** ([testdata/characterize/recall.md](testdata/characterize/recall.md); sample `kcook characterize` output: [instr](testdata/characterize/example_instr.md), [yearweek](testdata/characterize/example_yearweek.md))
- Mean recall of a masked function's real dependencies (clang ground truth, 31 masked built-ins) at a token budget:

| strategy | 2k | 4k | 8k |
|---|---|---|---|
| grep/BM25 over the related functions (baseline) | 0.536 | 0.536 | 0.536 |
| fixed 1-hop neighborhood | 0.639 | 0.639 | 0.639 |
| `view` ranker (the default) | 0.733 | 0.749 | 0.752 |

- Precision is low for every strategy (0.08–0.17), and 31 tasks with no repeats is a small sample: differences under about 0.02 are noise.

**Benchmark test strength** ([testdata/mutate/README.md](testdata/mutate/README.md), [corpus.json](testdata/mutate/corpus.json))
- 478 compiling, wrong patches (single-edit mutants of the real implementations of the 31 masked built-ins): the bench's test cases reject 385 of them (0.805; 0.811 excluding the 3 proven equivalent), up from 310 (0.649) before cases were added for the survivors the corpus exposed.
- Many off-by-one kills are crashes from `argv[0]` → `argv[1]`, so the score flatters the tests somewhat. Look at `kill_kind` in the corpus before reading too much into it.

**Reference oracle** ([testdata/reforacle/measurement.md](testdata/reforacle/measurement.md))
- DuckDB v2.0.1 against the correct SQLite 3.55.0 build on the 229 masked-suite cases. 201 are comparable, 18 of them disagree for documented semantic reasons (allowlisted, each with a reason), and **0** disagreements are unexplained.
- Without the mapping and the allowlist, 130 of 229 cases (56.8%) disagree.

**Sealed workspaces** ([internal/bench/seal_test.go](internal/bench/seal_test.go), `TestSealAuditAllTasks`)
- Every masked and contamination task (35) is sealed (no git history, no tests or docs that name the answer, and so on) and audited for leaks: 0 unallowed leaks on all 35. This is a gated test that writes no file; I ran it on 2026-12-29 with the command under [Running the tests](#running-the-tests).
- Builds and SQL runs of generated code run under bubblewrap with no network, plus rlimits and timeouts.

## Benchmark: first look

Preliminary. Gemini 3.5 Flash-Lite on the free tier, attempt 1 of 5, on the 22 of 31 masked tasks that all four agents had finished when the daily quota (500 requests) ran out. Files: [testdata/bench/results/flash-lite-round1/](testdata/bench/results/flash-lite-round1/).

| Agent | Passed | 95% CI | Compiled |
|---|---:|---|---:|
| `direct`: one prompt, reply is a diff | 4/22 (18.2%) | 4.5–36.4% | 40.9% |
| `context`: the prompt plus kcook's characterization | 4/22 (18.2%) | 4.5–36.4% | 50.0% |
| `kcook`: the full pipeline, 2 visible cases | 4/22 (18.2%) | 4.5–36.4% | 72.7% |
| `direct-matched`: the prompt retried as often as kcook called the model, best of the samples on the 2 visible cases | 9/22 (40.9%) | 22.7–63.6% | 72.7% |

What this shows, so far: kcook's loop gets many more patches to compile, but on this small model it passes no more tasks than a single prompt, and spending the same number of calls on retries of the plain prompt did better (+22.7 points; permutation p = 0.06, not significant after Holm correction). One attempt per task cannot separate the first three agents. Masked SQLite functions are very likely in the model's training data, so all of these are upper bounds. The full run, an OpenRouter GLM 5.3 run and a Gemini 3.8 Flash reference run are still going.

## Install

Linux and macOS, amd64 and arm64. kcook uses cgo (tree-sitter), and at run time it needs a C compiler, `make` and `git` anyway, because it builds SQLite.

- **Binaries:** [GitHub releases](https://github.com/krishhna24/kcook/releases). `checksums.txt` is signed with cosign (keyless) and each archive has an SPDX SBOM. To check a download:

  ```sh
  cosign verify-blob --bundle checksums.txt.sigstore.json \
    --certificate-identity-regexp '^https://github.com/krishhna24/kcook/\.github/workflows/release\.yml@refs/tags/v' \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
  sha256sum --ignore-missing -c checksums.txt
  ```

- **From source:** `go install github.com/krishhna24/kcook/cmd/kcook@latest`, or clone and `make build` as below.

No Windows build: the validation loop is Unix-only and I have not tested one.

## Quick start

**Requirements**
- Go 1.27.4 or newer (see [go.mod](go.mod)) and a C compiler: tree-sitter uses cgo.
- `make` and `git`. Validation builds SQLite with its own `configure` and `make`.
- Optional: `bwrap` (the sandbox; without it, rlimits and timeouts only), `tclsh` and `tcl.h` (SQLite's testfixture, `--validate-level full`), `clang` (ground-truth tests), the DuckDB CLI at `.kcook/tools/duckdb` (reference-oracle tests), `patch`.

`kcook doctor` checks all of these and prints a fix for each missing one.

The target is SQLite 3.55.0, kept in `workspace/` (gitignored). kcook only reads it.

```sh
git clone https://github.com/krishhna24/kcook && cd kcook
git clone --depth 1 --branch version-3.55.0 https://github.com/sqlite/sqlite workspace/sqlite
make build
make doctor
./kcook index workspace/sqlite
./kcook inspect instr --hops 2
make demo
```

`make build` writes `./kcook`. `make doctor` says what is installed and how to fix what is not. `kcook index` writes `.kcook/kcook.db` and never touches the tree. `kcook inspect` shows a function's registration, its callback and the dependencies two hops out.

`make demo` takes about a minute. It runs index → characterize → plan → run at L3 on `instr()` masked out of the tree. Its replies are read from [testdata/demo/](testdata/demo/): one hand-written plan, a first attempt with a deliberate off-by-one that builds but fails L3, and `instrFunc` exactly as SQLite ships it as the repair. It shows the pipeline working end to end, not what a model can do. It needs no API key and spends nothing.

Optional, for the gated test suites and the benchmark: a full-history clone for the contamination tasks (agents never see it), and the 3.55.0 shell the benchmark's expected values come from (the build takes about 20 s).

```sh
git clone https://github.com/sqlite/sqlite workspace/sqlite-history
mkdir -p .kcook/bench-oracle && cd .kcook/bench-oracle
../../workspace/sqlite/configure --dev && make -j"$(nproc)" sqlite3 && cd ../..
```

## Live model runs

The default provider is `fake`: it never sends anything. It plays a script with `--script FILE`, answers from cassettes with `--replay DIR`, and otherwise returns empty replies.

For a live run, pick a provider with `--provider` and a model with `--model` (required for all of these):

| provider | key | notes |
|---|---|---|
| `gemini` | `GEMINI_API_KEY` | Google AI Studio free tier |
| `openrouter` | `OPENROUTER_API_KEY` | only models whose ID ends in `:free` are accepted |
| `cloudflare` | `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID` | Workers AI |
| `local` | none (`LLAMA_API_KEY` if your server wants one) | llama-server at `http://127.0.0.1:9931/v1`; `--base-url` for another address |
| `anthropic` | `ANTHROPIC_API_KEY` | paid; refuses to start without an explicit `--budget-usd` |

The first four are billed $0, so the limit that matters is the number of calls. `--max-calls` caps the calls of one command (default 200) and `--max-total-tokens` caps tokens. In `kcook bench`, `--rpm` paces requests and `--max-calls-per-day` stops the run cleanly at a daily count; `kcook bench --resume DIR` continues it the next day. With `anthropic`, the `--budget-usd` cap is checked before every call. `--replay DIR` makes no call with any provider.

```sh
export GEMINI_API_KEY=...
./kcook run --task testdata/tasks/instr.yaml --provider gemini --model gemini-3.8-flash --record .kcook/cassettes
```

## Commands

| command | what it does |
|---|---|
| `kcook index <repo>` | Scan, parse and index a database source tree |
| `kcook inspect <name>` | Show a function's registration, definition and dependency neighborhood |
| `kcook characterize --task FILE` | Characterize a requested function: related built-ins, ranked context, guards, templates (no LLM) |
| `kcook plan --task FILE` | Generate N implementation plans, score them against the index, and approve one |
| `kcook run --task FILE` | Synthesize one function with the full agent loop: characterize, plan, synthesize, validate, repair |
| `kcook bench` | Run agents over the benchmark suites and report Acc_EXE/Acc_RES with small-n statistics |
| `kcook measure` | Re-run the measurements quoted above (resolver P/R, context recall, reference oracle, mutation corpus); no LLM |
| `kcook doctor` | Check the environment: compilers, sandbox, Tcl, reference engines, the SQLite tree and the index |
| `kcook version` | Print the kcook version, the Go toolchain and the SQLite target |
| `kcook completion` | Generate the autocompletion script for the specified shell |

Every command has examples in `kcook <command> --help`. The LLM flags (`--provider`, `--model`, `--max-calls`, `--budget-usd`, `--effort`, `--fallback-model`, `--replay`, `--record`, `--script`) are shared by `plan`, `run` and `bench`, and the characterization flags (`--ranker`, `--context-tokens`, `--hops`, ...) by `characterize`, `plan` and `run`. They behave the same everywhere.

Make targets: `build`, `test`, `race`, `vet`, `lint`, `fmt`, `fmt-check`, `check` (what CI runs), `demo`, `demo-video`, `doctor`, `bench-dry` (benchmark wiring only), `gated`, `measure` (the fast measurements), `release-snapshot` (see the [Makefile](Makefile)).

## How validation works

Every candidate patch is applied in a session worktree and goes through the levels in order; a level runs only if the previous one passed.

| level | check |
|---|---|
| L1 syntax | tree-sitter ERROR nodes in the changed files (compared with that file's pre-change baseline, since SQLite already has some) and `cc -fsyntax-only` with strict `-Werror` flags on the changed translation unit |
| L2 compliance + build | engine rules (the registration macro exists, callback signature, the callback is `static`, no raw `malloc`, results go through `sqlite3_result_*`), then a full `make sqlite3` |
| L3 semantic | the task's SQL examples through the built shell, each in its own temporary directory |
| full | L3 plus selected upstream `test/*.test` files through `testfixture`, a boundary-argument sweep on an ASan/UBSan + `SQLITE_DEBUG` build, and a check that literal, column, view, CTE, trigger, index and window paths give the same answer |

- Builds and SQL runs share one runner: bubblewrap with no network when available, otherwise rlimits and timeouts. A missing tool skips its stage with a reason; it never crashes the run.
- Every failure becomes a classified record (`wrong_result`, `redefinition`, `crash`, `timeout`, ...) that decides which context the repair round gets.
- The benchmark judges a patch on all of a task's cases; the kcook agent sees only the first two as examples, and the LLM baselines see none. Expected values come from a real 3.55.0 shell, and DuckDB cross-checks them ([testdata/bench/README.md](testdata/bench/README.md)).

## Repository layout

```
cmd/kcook/               CLI (cobra): a file per command, with index and inspect in main.go; common.go holds the
                         shared flags and session wiring, bench_*.go the benchmark's agents, manifest, trees, validators
internal/index/          scanner, parser, guards, includes, extraction, resolver, graph
internal/csrc/           C-source helpers (identifiers, lines) shared by index, engine, bench and others
internal/engine/         engine interfaces: adapter, compliance rules, validator, test suite, sanitizer
internal/engine/sqlite/  SQLite adapter: registrations, conventions, build, testfixture, sanitizer
internal/characterize/   related functions, context bundle, templates, recall measurement
internal/plan/           plan schema, prompts, generation, R-score + absolute gate
internal/synth/          per-unit generation, reply parsing, assembly
internal/validate/       L1/L2/L3/full pipeline, sandbox, failure classifier
internal/agent/          orchestrator, operations, deterministic policy, BenchAgent
internal/memory/         quality-gated solution and fix memory
internal/report/         report.md / report.html / trajectory.json
internal/llm/            client interface, budget and call caps, record/replay cassettes, fake + scripted provider
internal/llm/anthropic/  Anthropic Messages API over net/http (no SDK)
internal/llm/openai/     OpenAI-compatible API over net/http: gemini, openrouter, cloudflare, local
internal/repo/           repositories, worktrees, patches
internal/store/          one SQLite file: index, sessions, steps, validations, memory
internal/bench/          tasks, masks, seals, leak audit, runner, schedule, statistics
internal/mutate/         mutation corpus and oracle-power measurement
internal/reforacle/      DuckDB reference oracle
internal/clangref/       clang ground-truth call graph, resolver measurement
testdata/                fixtures, tasks, bench suites, demo scripts, measured results
assets/                  demo recording (tape, GIF, MP4) and the social preview
site/                    the results page, published to GitHub Pages
scripts/demo.sh          make demo
workspace/               target checkouts (gitignored)
.kcook/                  the store, sessions, reports, local tools (gitignored)
```

## Running the tests

Fast suite, no network and no external tree; this is what CI runs ([.github/workflows](.github/workflows)):

```sh
make test
make race
make lint
make check
```

`make test` is `go test ./...`; the gated suites skip themselves. `make race` adds `-race`. `make lint` is golangci-lint v2 with [.golangci.yml](.golangci.yml), gofumpt included. `make check` runs `go vet`, lint and the race tests.

The gated suites run against the real tree and external tools. Each one skips unless its variables are set:

| variable | enables |
|---|---|
| `KCOOK_SQLITE_SRC=$PWD/workspace/sqlite` | real-tree index counts and resolver precision/recall, context recall, real characterization, bench stats, mutation corpus checks |
| `KCOOK_SQLITE_BIN=$PWD/.kcook/bench-oracle/sqlite3` | expected values re-run on the 3.55.0 shell (otherwise modernc's bundled 3.54.1) |
| `KCOOK_SQLITE_HISTORY=$PWD/workspace/sqlite-history` | contamination pins and sealed-workspace audits |
| `KCOOK_DUCKDB_BIN` (or `.kcook/tools/duckdb`) | reference-oracle measurement |
| `KCOOK_CLANG` (or `clang` on `PATH`) | clang ground truth |

`make gated` runs every gated suite at once and builds SQLite several times. One suite at a time:

```sh
KCOOK_SQLITE_SRC=$PWD/workspace/sqlite go test ./internal/index -run SQLite -v
KCOOK_SQLITE_SRC=$PWD/workspace/sqlite go test ./internal/characterize -run TestSQLiteContextRecall
KCOOK_SQLITE_SRC=$PWD/workspace/sqlite KCOOK_SQLITE_HISTORY=$PWD/workspace/sqlite-history \
  go test ./internal/bench -run 'TestSealAuditAllTasks$' -v
```

## Reproducing the numbers

`kcook measure` re-runs each measurement through the same code the gated tests use. It writes to `.kcook/measure/<name>` and leaves `testdata/` alone unless you pass `--update`. No LLM is called.

| measurement | command | writes | time |
|---|---|---|---|
| resolver P/R against clang, function ID match | `kcook measure clang` | `resolver.json`, `resolver.md` | seconds with a warm clang cache, minutes on the first clang build |
| context recall | `kcook measure recall` | [testdata/characterize/recall.md](testdata/characterize/recall.md) and `.json` | about 40 s |
| reference oracle | `kcook measure oracle` | [testdata/reforacle/measurement.md](testdata/reforacle/measurement.md) and `.json` | about 20 s |
| test strength after new bench cases | `kcook measure mutation remeasure` | `remeasure.json`, `remeasure.md` | about 6 min on 12 cores |
| mutation corpus | `kcook measure mutation corpus` | [testdata/mutate/corpus.json](testdata/mutate/corpus.json) and `diffs/` | about 10 min on 12 cores |
| oracle power | `kcook measure mutation power` | [testdata/mutate/power.md](testdata/mutate/power.md) and `.json` | about 40 min with 5 workers |

`make measure` runs the first three. `kcook measure clang` reproduces the current resolver column of the table above; the first-version column is historical and no command re-creates it. The index timings and counts come from the gated test in [internal/index/sqlite_e2e_test.go](internal/index/sqlite_e2e_test.go), and the seal audit from `TestSealAuditAllTasks`. The gated tests can also regenerate the checked-in files with `KCOOK_BENCH_UPDATE=1`, `KCOOK_MUTATE_UPDATE=1` and `KCOOK_REFORACLE_UPDATE=1`; the README next to each result explains how.

## Design decisions and deviations from the paper

Where kcook departs from the DBCooker papers, and why:

- **All Go, one binary**, no agent framework, and the LLM clients (Anthropic and the OpenAI-compatible free providers) are plain `net/http`.
- **tree-sitter instead of a commercial code-understanding tool**, with a separate line-based `#if` guard pass, and clang used only offline as ground truth to measure it.
- **A deterministic orchestration policy** instead of a model choosing the next operation (the paper's Algorithm 1). The operation registry would allow an LLM policy later.
- **An absolute plan gate.** R-score is relative, so a lone plan always scores 1. Plans that reference missing symbols or files are rejected whatever their R.
- **Memory is one local SQLite file** with exact-match keys (category, signature shape, references), as in the paper, and no vector database.
- **Template mining is simplified** to one round of line-level LCS.
- **Validation goes beyond the paper**: a sanitizer boundary sweep, a query-path consistency check, a DuckDB reference oracle, and a mutation corpus that measures how strong the tests are.
- **kcook's own benchmark**, since the paper's was not released: 31 masked built-ins, the paper's 17 functions that SQLite lacks, and contamination tasks pinned to git-verified commits before the function existed, run in sealed workspaces ([testdata/bench/README.md](testdata/bench/README.md)).
- **Edits only in worktrees of a snapshot**; the analyzed tree is never written to.

## How AI was used

I designed and directed kcook: I chose the problem (reimplementing the DBCooker paper's ideas for SQLite), set the constraints (Go only, free-tier models only, no claims beyond what is measured), decided what to build and in what order, and reviewed the results. Most of the code, tests and docs were written with AI coding assistants under my direction: DeepSeek models through opencode, and Claude Sonnet. The benchmark itself measures free-tier models (Gemini 3.8 Flash, Gemini 3.5 Flash-Lite, and GLM 5.3 through OpenRouter) as the agents under test. Every number in this README comes from a file in the repo or a command that re-creates it.

## Credits

- **DBCooker.** kcook's design follows this work:
  - Wei Zhou, Xuanhe Zhou, Qikang He, Guoliang Li, Bingsheng He, Quanqing Xu, Fan Wu. *Automating Database-Native Function Code Synthesis with LLMs*. Proc. ACM Manag. Data 4(3), Art. 141 (SIGMOD 2026). [arXiv:2604.06231](https://arxiv.org/abs/2604.06231), doi [10.1145/3802018](https://doi.org/10.1145/3802018).
  - Wei Zhou, Xuanhe Zhou, Qikang He, Guoliang Li, Bingsheng He, Chao Peng, Yun Lin, Fan Wu. *DBCooker: A Database Kernel-Specialized Coding Agent Harness*. PVLDB 19(12):4842–4845, 2026 (demo). [arXiv:2612.13739](https://arxiv.org/abs/2612.13739), doi [10.14778/3827998.3828136](https://doi.org/10.14778/3827998.3828136).
  - Their released system is [OpenCook](https://github.com/OpenDataBox/OpenCook). No code from it is used here.
- **SQLite** is in the public domain. The demo's repair reply is `instrFunc` from SQLite 3.55.0's `src/func.c`.
- [tree-sitter](https://tree-sitter.github.io/) and [tree-sitter-c](https://github.com/tree-sitter/tree-sitter-c) through [go-tree-sitter](https://github.com/tree-sitter/go-tree-sitter); [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) (pure-Go SQLite for the store); [DuckDB](https://duckdb.org/) (reference engine); [cobra](https://github.com/spf13/cobra); [bubblewrap](https://github.com/containers/bubblewrap); clang/LLVM (ground truth).
- The recording was made with [VHS](https://github.com/charmbracelet/vhs) and [FFmpeg](https://ffmpeg.org/).

## License

No license has been chosen yet; all rights reserved.

# Mutant corpus (oracle power)

Built by `internal/mutate`. The corpus is a set of **wrong patches that still compile**, made from real SQLite 3.55.0 built-ins. It measures how many bad patches an oracle rejects. Today the oracle is the bench test cases in `testdata/bench/masked.json`. Generated tests and differential oracles can be scored the same way.

`corpus.json`, `power.json` and `power.md` are generated: edit the code, not the files.

| File | What |
|---|---|
| `corpus.json` | operators, per-function summary, one entry per compiling mutant, and the rejected (non-compiling) ones |
| `diffs/<id>.diff` | one unified diff per compiling mutant, against `workspace/sqlite` (`patch -p1`, or `git apply`) |

Mutant ids are `<sql_name>.<operator>.<line>.<col>[.p|.m]`. Line and column point into the original file. `.p` and `.m` mark the +1 and -1 variants of an off-by-one mutant.

## Operators
Every mutant is a single edit inside the body of one callback of a masked task. That body is the same one the bench masks (located with `bench.FindFunc`; nodes are found with tree-sitter-c).

| Code | Name | Edit |
|---|---|---|
| ROR | relational boundary | `<` ↔ `<=`, `>` ↔ `>=` |
| OBO | off-by-one | Integer literal `N` → `N+1` and `N-1` (new value written out with the original suffix, hex kept as hex, negatives in parentheses). A subscript `a[i]` with a non-literal index → `a[i+1]` and `a[i-1]`. |
| NCD | dropped NULL check | Removes an `if` whose then-branch returns and whose condition either mentions `SQLITE_NULL` or tests a pointer from `sqlite3_value_text/text16/blob` for `==0`, `==NULL` or `!p`. If there is an else-branch, it takes the if's place. An `if( X!=SQLITE_NULL ){...}` with no else and no other test is replaced by its body. |
| DST | destructor swap | `SQLITE_TRANSIENT` ↔ `SQLITE_STATIC` |
| RTS | result type swap | `sqlite3_result_int64` / `sqlite3_result_int` → `sqlite3_result_double`, and `sqlite3_result_double` → `sqlite3_result_int64` |
| NEG | negated condition | The condition `c` of `if`, `while`, `do`, `for` or `?:` becomes `!(c)` |
| SDL | statement deletion | Deletes an expression statement, `return`, `break`, `continue` or `goto`. A statement alone on its lines in a block loses those lines; anywhere else it becomes `;`. A trailing bare `return;` is never deleted. |

Some sites are never mutated:
- arguments of `assert`, `testcase`, `UNUSED_PARAMETER`, `UNUSED_PARAMETER2` and `VVA_ONLY` (and those statements are never deleted). They are no-ops in a release build.
- comments, string and character literals, and `#if` conditions.
- lines marked `OPTIMIZATION-IF-TRUE/FALSE`. These are speed-only branches, and mutating them gives known-equivalent mutants.

When two edits give the same file, only the first is kept.

**Cap.** Each (function, operator) pair keeps at most `per_operator_cap` mutants (8). They are an evenly spaced, deterministic subset in source order. `candidates` in the summary counts the mutants before the cap.

## Pipeline (per mutant)
1. A worker overlay (`validate.Overlay`) of `workspace/sqlite` restores the original file, then applies the diff with `Overlay.ApplyPatch` (GNU patch).
2. **L1**: the validator's syntax stage (`validate.Pipeline`, `MaxLevel: L1`), which runs `cc -fsyntax-only` with kcook's strict `-Werror=int-conversion` and related flags. A mutant that fails is listed under `rejected` with `stage: syntax`.
3. **L2**: `make sqlite3d` in a build directory that was configured once (`configure --dev`) and is reused. `sqlite3d` is SQLite's own development shell, linked from separate objects, so only the mutated `.o` is rebuilt (about 2 s). It has the same CFLAGS as `make sqlite3`, `-DSQLITE_DEBUG` included, so **asserts are live**. A failure is `stage: build`.
4. **Bench**: every test case of the function's task runs through `bench.CLI` (`CanonicalSQL`, a fresh `:memory:` shell per case). The shell runs under `ulimit -v 4 GiB` and a CPU limit, with a 5 s timeout per case. A mutant that fails any case is `killed`; `killed_by` lists the failing case indices and `kill_kind` the first failure's class:
   - `wrong_result`
   - `wrong_error`
   - `error` (an unexpected SQL error)
   - `crash`
   - `assert`
   - `timeout`

   Otherwise the mutant is `survived`.
5. **Equivalence** (survivors only): trivial compiler equivalence. The mutated file is compiled with `-O2 -g0 -DNDEBUG` (release, no `SQLITE_DEBUG`).
   - An object byte-identical to the original's sets `equivalent: true`: the mutant is provably equivalent in a release build.
   - An object identical to an earlier survivor's sets `duplicate_of`.

   Most real equivalents are not caught this way, because different code can do the same thing. That is why survivors are kept and labelled: they are where oracle power is decided.

Before any mutant runs, the unmutated `sqlite3d` must pass every bench case of every selected task (`baseline_failures` must be empty).

Workers run in parallel, each with its own overlay and build directory (4 by default). Builds run in validate's sandbox (bwrap when available) with the base tree mounted read-only. Nothing is written to `workspace/sqlite`.

## Score
- `score` = killed / compiling.
- `score_non_equivalent` = killed / (compiling − equivalent).

Many off-by-one kills come from `argv[0]` → `argv[1]` / `argv[-1]` in one-argument functions, which crash at once. Look at `kill_kind` before reading too much into a high score.

## Regenerate / check
```sh
export KCOOK_SQLITE_SRC=$PWD/workspace/sqlite
KCOOK_MUTATE_UPDATE=1 go test ./internal/mutate -run TestUpdateCorpus -v -timeout 60m
```

This takes about 10 min on 12 cores. Options:

| variable | effect |
|---|---|
| `KCOOK_MUTATE_OUT=/tmp/x` | write elsewhere (a dry run), then diff |
| `KCOOK_MUTATE_TASKS=masked-abs,masked-hex` | a subset, for trial runs |
| `KCOOK_MUTATE_WORKDIR=$PWD/.kcook/mutate-work` | keep the overlays and builds (default: a test temp dir) |
| `KCOOK_MUTATE_BUDGET=20m` | abort if the run takes longer (default 30m) |

To check the corpus:

```sh
go test ./internal/mutate
KCOOK_SQLITE_SRC=$PWD/workspace/sqlite go test ./internal/mutate
git -C workspace/sqlite status --short
```

The first checks the corpus against itself and needs no tree. The second also regenerates it in memory and checks that every diff applies and matches. The last must print nothing.
Mutant generation is deterministic. Build and bench results are deterministic too, apart from timeouts on a heavily loaded machine.

## Re-measure after new bench cases
`internal/mutate/remeasure.go` re-runs only the bench stage over the mutants already in `corpus.json`. Each mutant is rebuilt from its entry and stored diff, not regenerated (`MutantsFromCorpus` checks that the diff re-renders byte for byte). It uses the same worker pipeline and skips TCE. It reports the score before (corpus.json) and after (the current `masked.json`), and never writes the corpus.
```sh
KCOOK_SQLITE_SRC=$PWD/workspace/sqlite KCOOK_MUTATE_REMEASURE=1 \
  go test ./internal/mutate -run 'TestRemeasure$' -v -timeout 60m
```
This takes about 6 min on 12 cores. `KCOOK_REMEASURE_OUT=dir` also writes `remeasure.json` and `remeasure.md`.

2026-12-29, after the corpus-gap cases were added to `masked.json`: **310 → 385 of 478 killed (score 0.649 → 0.805; non-equivalent 0.653 → 0.811)**, with 0 mutants no longer killed. 64 of the 65 "test gap" survivors in `power.md` are now killed. The remaining one, `json_extract.SDL.4420.1`, is a memory leak with identical output, so a value test cannot kill it. 11 other survivors are killed as well, including several that only the reforacle or the sanitizer had caught before.

**Applied (2026-12-29).** `corpus.json` was regenerated through `TestUpdateCorpus` (the 478 diffs are byte-identical, and the TCE labels are unchanged: 3 equivalent, 3 duplicates). The 64 judgements of now-killed mutants were removed from `power_judgements.go`, and `TestPower` was re-run (36.7 min, 5 workers):
- **Survivors: 168 → 93.** The other oracles kill 42 of the 93 (45%; before: 53 of 168, 32%): ref-boundary 32, consistency 25, boundary 19, ref-bench 0. Their kills on the 93 remaining survivors are the same as in the previous run.
- **Missed by every oracle: 115 → 51.** These are 41 equivalent, 9 OOM-only and 1 test gap (`json_extract.SDL.4420.1`, the leak). Before, they were 41 equivalent, 9 OOM-only and 65 test gaps.
- ref-bench now skips bench cases that have setup statements or limits (6 of 152, in octet_length, replace and upper), as `reforacle.LoadBenchCases` does. The reforacle runs bare statements on both engines and cannot reproduce a UTF-16 database or a length limit.
- 0 false positives on the unmutated trees. json_quote is no longer measured: it has no survivors and no mutant in the sample. The unixepoch 'now' false positive is flaky and did not trigger this time.

When bench cases are added again, repeat these steps in this order:
1. `KCOOK_MUTATE_UPDATE=1 ... -run TestUpdateCorpus` (the regeneration path; the diffs do not change).
2. Remove the judgements of the newly killed mutants from `power_judgements.go`.
3. `KCOOK_MUTATE_POWER=1 ... -run 'TestPower$'` (~40 min, needs DuckDB) to rewrite `power.json`/`power.md`. `TestPowerReportConsistent` fails until all three are done.

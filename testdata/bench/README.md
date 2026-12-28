# Benchmark suites (M8)

Loaded by `internal/bench` (`LoadSuites`). One JSON file per suite:

| File | Kind | Tasks | Ground truth |
|---|---|---|---|
| `masked.json` | `masked` | 31 SQLite 3.55.0 built-ins (10 easy, 13 medium, 8 hard), 3–12 cases each | upstream code; expected outputs from the oracle |
| `missing.json` | `missing` | the paper's 17 functions SQLite lacks | none: names and intended semantics only |
| `contamination.json` | `contamination` | unistr, json_array_insert, timediff, median | upstream code; pins verified with git (see "Contamination pins") |

These are kcook's own tasks. They are not the paper's benchmark (which was never released), and results on them are not comparable to the paper's numbers.

## Test cases
- Each `sql` is one statement returning **one column**. The harness runs `WITH kcook_t(v) AS (<sql>) SELECT quote(v) FROM kcook_t`, so each value in `expect` is SQLite's own `quote()` text: `NULL`, `1`, `2.5`, `'text'`, `X'00FF'`. Float formatting is SQLite's, not Go's.
- `expect_error` holds SQLite's error message without any driver wrapper (e.g. `integer overflow`).
- `quote` is reserved by the harness and cannot be masked.
- A masked task has **3–12** cases (`MinMaskedTests`/`MaxMaskedTests` in `internal/bench/task.go`). The cap was 8 until the mutation corpus showed 65 surviving mutants with a verified distinguishing input (`testdata/mutate/power.md`). Covering all of them with one case per behaviour needs up to 12 for the largest functions (sum, json_extract). Related inputs share a case as the rows of a `VALUES` table, e.g. `SELECT hex(char(column1)) FROM (VALUES (127),(128),…)`, so the count stays small and each row still shows up in a failure message.
- Each case added for a corpus gap carries a `note` naming the mutants it kills (`upper.OBO.555.42.p`, ...).

### Setup and limits
Some behaviour is only visible in a prepared database. A case can say so with two optional fields:

| Field | Meaning |
|---|---|
| `setup` | SQL statements run in order on the case's fresh database before `sql`; their output is discarded. Dot-commands are rejected. Example: `["PRAGMA encoding='UTF-16le'"]`, which only takes effect before the first table exists, or `["CREATE TABLE t(x)", "INSERT INTO t VALUES('aaa')"]`. |
| `limits` | `sqlite3_limit()` settings applied after `setup` and before `sql`, keyed by the shell's `.limit` names: `{"length": 30}`. `LimitIDs` in `task.go` lists them. |

- The shell backend (`bench.CLI`) turns these into a script prefix: `.output /dev/null`, the setup statements, one `.limit` per limit, then `.output`, then the query. The modernc fallback (test only) opens a fresh database per such case and sets limits through modernc's `sqlite3_limit` binding. Any other `Querier` must implement `bench.EnvQuerier`; otherwise `RunCaseOn` fails with `ErrNoEnv` rather than running the case without its setup.
- The `quote()` wrapper is subject to the limits too. Under a small length limit, return something short (`octet_length(...)`, a comparison) instead of the long value.
- `internal/reforacle` skips cases that have setup or limits: it runs bare statements on both engines.

## Where values come from
Nothing below was typed by hand. `TestUpdateSuites` writes it.

### The oracle
Expected outputs (`expect` / `expect_error`) come from a **real `sqlite3` shell built from `workspace/sqlite`** (tag `version-3.55.0`), named by `KCOOK_SQLITE_BIN`:

| | |
|---|---|
| `sqlite_version()` | `3.55.0` |
| `sqlite_source_id()` | `2026-12-07 14:18:39 c63252be05c68d554991a6c822b67595ea358916c16f2c27d1c611000e56a985` |
| configure | `configure --dev`, the same as the validator (`internal/engine/sqlite/validator.go`) |
| relevant options | `ENABLE_MATH_FUNCTIONS`, `ENABLE_PERCENTILE` (on by default with math, and always on in the shell); not `SOUNDEX` |

Each suite file records the oracle it was produced with under `oracle`. `masked.json` is from the 3.55.0 shell. `contamination.json` is from the 3.55.0 shell too, including `median`.

The shell backend (`bench.CLI` in `internal/bench/oracle.go`) runs every case in a fresh `sqlite3 -init /dev/null -batch -bail -json :memory:` process. It sends the same `CanonicalSQL` wrapper, so the values are the same `quote()` text the library path gives. It decodes the shell's JSON output, so newlines, quotes and non-ASCII text round-trip exactly. On an error, the shell's `Parse error near line 1: ` prefix is stripped and only SQLite's own message is kept.

The shell is compiled with `-DSQLITE_DQS=0`, so double-quoted string literals are errors there. None of the test cases use them.

**Fallback.** With `KCOOK_SQLITE_BIN` unset, the oracle is `modernc.org/sqlite v1.64.0`, which bundles **SQLite 3.54.1** and lacks `ENABLE_PERCENTILE`. `TestExpectedOutputsReproduce` still runs then. For a suite produced by a different version, it skips (and logs, with `SKIP`) two kinds of case: those listed in `versionDiffs` in `suite_test.go`, and those whose function the fallback lacks (`no such function: median`). Every other case must still match.

**3.54.1 → 3.55.0.** Regenerating with the 3.55.0 shell (2026-12-28) changed **no** expected value: all 212 cases with expectations at the time (in masked and contamination) gave identical output and identical error text on both versions. Two of the corpus-gap cases added on 2026-12-29 do differ. They are sum over a sliding window where a transient integer overflow later leaves the frame: 3.54.1 reports `integer overflow`, and 3.55.0 recovers the exact sum. Both are listed in `versionDiffs`.

### Build the shell (out of tree; ~20 s)
```
mkdir -p .kcook/bench-oracle && cd .kcook/bench-oracle    # .kcook/ is gitignored
../../workspace/sqlite/configure --dev
make -j"$(nproc)" sqlite3
./sqlite3 :memory: "SELECT sqlite_version(), sqlite_source_id(), sqlite_compileoption_used('ENABLE_PERCENTILE')"
cd ../.. && git -C workspace/sqlite status --short        # must print nothing
```
`make sqlite3` needs no system Tcl (it uses the bundled jimsh).

### Regenerate
```
export KCOOK_SQLITE_BIN=$PWD/.kcook/bench-oracle/sqlite3 KCOOK_SQLITE_SRC=$PWD/workspace/sqlite
KCOOK_BENCH_UPDATE=1 go test ./internal/bench -run TestUpdateSuites            # all suites
KCOOK_BENCH_UPDATE=1 KCOOK_BENCH_SUITES=masked go test ./internal/bench -run TestUpdateSuites
KCOOK_BENCH_UPDATE=1 KCOOK_BENCH_OUT=/some/dir go test ./internal/bench -run TestUpdateSuites   # dry run: write there, then diff
```
- Without `KCOOK_SQLITE_BIN`, the update falls back to modernc (3.54.1) and says so in the log and in the `oracle.note`.
- If the oracle lacks a function that a contamination task uses, that task gets an `oracle_unavailable` reason instead of values. A masked task in that state is a fatal error.
- Files whose content would not change are not rewritten.
- `stats`, `difficulty` and `registration` are measured on `KCOOK_SQLITE_SRC`.

### Check
```
go test ./internal/bench/                                                         # modernc fallback, version-relaxed
KCOOK_SQLITE_BIN=$PWD/.kcook/bench-oracle/sqlite3 KCOOK_SQLITE_SRC=$PWD/workspace/sqlite go test ./internal/bench/
```
- `TestExpectedOutputsReproduce` re-runs every case against the oracle.
- `TestCLIOracle` (needs `KCOOK_SQLITE_BIN`) checks how the shell backend decodes values.
- `TestAgainstSourceTree` (needs `KCOOK_SQLITE_SRC`) re-measures the stats, checks that masking leaves no dangling reference, and checks that the "missing" functions are really missing.

## Difficulty rule
Measured over **all masked callbacks of a task** (for aggregates: step + final + value + inverse) by `MeasureCallbacks`:
- **LOC**: lines in the bodies, not counting blank lines, comment-only lines, or lines holding only `{` or `}`.
- **deps**: distinct callees that are internal to the repository, meaning either an `sqlite3Xxx` internal API (not the public `sqlite3_xxx` API) or a function or `#define` defined in the same file. C keywords, libc and calls through local function pointers do not count. The callbacks being masked do not count.

| Bucket | Rule |
|---|---|
| hard | LOC > 70 **or** deps ≥ 7 |
| easy | LOC ≤ 25 **and** deps ≤ 2 |
| medium | everything else |

The thresholds are the constants in `internal/bench/csrc.go`. We picked them to give three non-trivial buckets on func.c, date.c and json.c; they are not taken from the paper, which does not publish its rule.

## Choosing masked tasks
A task masks a set of callbacks together with every registration that uses them. For example, `trimFunc` serves ltrim, rtrim and trim, and the `sum*` callbacks serve sum, total and avg. Masking also removes the doc comment, any prototypes, and the `# define xInverse 0` fallbacks. We excluded callbacks that are still called after masking:
- `likeFunc` is used by `sqlite3RegisterLikeFunctions`.
- `dateFunc`, `timeFunc` and `datetimeFunc` are called by `current_date`, `current_time` and `current_timestamp`.

Static helpers used only by a masked callback (for example `kahanBabuskaNeumaier*`) are left in the tree.

## Contamination pins
Pins are checked with git on a full-history clone that agents never see:

    git clone https://github.com/sqlite/sqlite workspace/sqlite-history

Each contamination task's `pin.history` records:
- the commit that first added the function (`git log -S'<callback or registration>' --reverse -- 'src/*.c'`);
- when it reached trunk;
- the first `version-*` tag containing it;
- the pin: the last trunk commit before it. That is the adding commit's parent, or for median the first parent of the trunk merge. `pin.pin_ref` is the pin's full hash.

| Task | Added | First release | Pin |
|---|---|---|---|
| unistr | 2025-02-22 | 3.50.0 | `c071c47b51f3` |
| json_array_insert | 2026-01-17 | 3.52.0 | `4b9def19035d` |
| timediff | 2023-05-29 | 3.43.0 | `4308b88dcdab` |
| median (core) | 2025-10-08 | 3.51.0 | `e15ef5b756d6` |

Agents get only a history-free tree from `bench.ExportSnapshot` (`git archive <pin> | tar -x`, then a check that no `.git` exists). Write snapshots outside the kcook repo, and never let an agent reach `workspace/`: both clones there contain the answers. Check the pins with:

    KCOOK_SQLITE_HISTORY=$PWD/workspace/sqlite-history go test ./internal/bench -run TestPinsAgainstHistory

That test checks that each probe text is absent at the pin and present at the adding commit and at the first release.

Caveats:
- Snapshots include the `manifest*` files, which name the pin commit.
- For median, the pin still contains `ext/misc/percentile.c` (median since 3.47.0), so the task is really "move existing code into func.c" and is weak as a contamination test.

## Running agents (`kcook bench`)
```
kcook bench --suite masked --agent noop,direct --attempts 5 --tasks masked-abs,masked-hex --out /tmp/run1
kcook bench --suite all --agent direct --sealed --provider anthropic --budget-usd 5 --out /tmp/run2
```
- `--agent` takes a comma-separated list of `noop`, `direct`, `context`, `kcook` and `direct-matched` (see below). The first agent is the baseline of the paired tests in `stats.md`; `--baseline` overrides that.
  - `direct` and `context` are `bench.LLMBaseline` (`internal/bench/baselines.go`). They see `bench.Spec` (what to implement, never the test cases) and a numbered window of the target file around the masked code and the FuncDef table. `context` adds an `internal/characterize` report.
  - `kcook` is the full agent (`agent.BenchAgent`), wired the same way as `kcook run`.
- `--provider fake` (the default) never sends a request. A paid provider (`anthropic`) refuses to start without an explicit `--budget-usd`, which caps the whole run (across resumes) through `llm.Budget`. The free providers (`gemini`, `openrouter`, `cloudflare`, `local`) are built by the shared provider flags in `cmd/kcook/common.go`; they are billed at $0. No paid run has been made yet.
- `--validate full` (the default) applies each patch to an overlay of the agent's tree and builds `sqlite3d` in validate's sandbox. It configures once per tree; later builds only recompile the changed objects. It then checks that every SQL name is registered, and runs the task's cases on the built shell under ulimits and bwrap (no network; the sandbox sees only the build directory). `--validate dry` only checks that the patch applies, and every attempt counts as not compiled. Use it to test wiring.
- `--sealed` gives each task a `bench.Seal` tree. Contamination tasks require it, together with `--history`.
- Output: `results.md`/`results.json` and `stats.md`/`stats.json` (`Results.WriteStats`) in `--out`, plus `records.jsonl` (every execution, appended as it finishes) and `run.json` (the options and status of the run). Work files go to `--work` (default `<out>/work`, removed afterwards unless `--keep-work`).

## Running on free tiers

Free LLM access means per-minute and per-day limits, flaky 429/503 replies and models that change under you (see `reports/Free LLM access for kcook.md`). `kcook bench` is built to survive that and still report honestly.

```
# day 1: paced to 8 requests a minute, stops cleanly after 400 requests today (UTC)
kcook bench --suite masked --agent direct,context,kcook --attempts 5 --provider gemini --model gemini-3.8-flash \
    --rpm 8 --max-calls-per-day 400 --out .kcook/bench/gemini-1
# day 2, 3, ...: carry on with the same options and schedule
kcook bench --resume .kcook/bench/gemini-1
```

### Schedule

- **Round-robin.** Attempt *j* of every (task, agent) runs before attempt *j*+1 (`bench.Runner.RunSchedule`, `internal/bench/schedule.go`). A run cut short by a quota still has the same *k* for every agent, give or take one round, and provider drift hits every agent equally.
- **Deterministic order.** Within a round the tasks run in suite order, or with `--shuffle` in a shuffle seeded by `--seed` and the round number. Within a task the agents run in `--agent` order; `direct-matched` always runs after `kcook`. The order of every round is recorded in `stats.json` (`honesty.run.order`).
- **Attempt index.** Each attempt runs with `llm.WithAttempt(ctx, j)`, so the cassette layer keys the *k* attempts apart (they would otherwise replay one answer *k* times).

### Resume

- Every execution of a cell is appended to `<out>/records.jsonl` and synced as soon as it finishes. `run.json` holds the options, the resolved model, the number of sessions and the status.
- `kcook bench --resume DIR` reads both, skips every final cell and continues in the same order. An interrupted and resumed run produces the same final records as an uninterrupted one (tested). A torn last line (the process died mid-write) is dropped.
- On resume, flags that change what is measured (`--suite`, `--agent`, `--tasks`, `--provider`, `--model`, `--timeout`, `--seed`, `--validate`, ...) must match the run; a different setting is a different condition, so start a new `--out`. `--rpm`, `--max-calls-per-day`, `--call-timeout`, `--max-retries`, `--budget-usd` and `--jobs` may change, and `--attempts` may grow. A new run refuses an `--out` that already holds one.
- `--budget-usd` caps the whole run: a resume gets what the earlier sessions left. `--max-calls-per-day` counts the requests of today's (UTC) sessions from the ledger, so a same-day resume does not get a fresh 400.

### Failure classes

Every execution gets one class (`bench.Class`):

| Class | Meaning | Counted? |
|---|---|---|
| `pass` | graded, passed every case | yes |
| `model_failure` | graded and failed: validation failed, no or bad patch, the agent gave up, an LLM error that is not infrastructure | yes |
| `model_timeout` | graded; the agent ran out of its own budget first (`--timeout` wall time, tool calls, `max_tokens`) | yes |
| `infra_failure` | an LLM call failed for an infrastructure reason after retries: rate limit, 5xx, network or `--call-timeout`, quota | no: re-queued |
| `invalid` | harness error: validator failure, agent panic or setup error | final, not graded |

- **Infra failures are retried with the identical request** (same prompt, same attempt index) by `bench.Transport`, the client every agent talks to: up to `--max-retries` re-sends with exponential backoff from 5 s (a provider Retry-After wins when longer). Retries are not attempts.
- If a call still fails, the whole attempt is `infra_failure`: it is not counted, and the cell is **re-queued** to run again after the current round (up to 3 times per session; `--resume` tries again). Its result was never observed, so re-running it cannot select for luck.
- **Model failures are final**: nothing is redrawn after a model failure, and repairs are part of the agent's own budget.
- **Recognizing infra errors** (`bench.ClassifyCallError`): first the provider's typed error class (`llm.ClassOf`: `rate_limit`, `server`, `network` are retried; `quota_exhausted` stops the run; `auth`, `payment_required`, `model_gone` stop it as fatal; `invalid_response` is infra but not retried; `bad_request` is the agent's error). For errors no provider classified: `--call-timeout`, a `net.Error` timeout or an `http.Client` timeout is a network failure; a bare context error is not (the agent's own deadline is never infra); then a small classifier on the text (HTTP 429/5xx as Go clients print them; "too many requests", "resource exhausted", "overloaded", "connection reset", ...). A rate limit whose text names a daily quota ("PerDay", "daily", "insufficient_quota") is a quota. Unknown errors are model failures, never infra.
- **Quota and budget stop the run cleanly**: a daily quota (the provider's, or `--max-calls-per-day`), the dollar cap, or 6 infra failures in a row end the session with status `stopped: quota`, `stopped: budget` or `stopped: infra`, write every report from what is on record, and print the `--resume` command. The command exits 0.
- **Timeouts are separate.** `--call-timeout` (default 5 min) bounds one request and is an infra failure. `--timeout` is the agent's own wall-time budget per attempt; time spent waiting on `--rpm` pacing or retry backoff is not charged to it (the runner's clock pauses), so throttling never turns into a model timeout. The kcook agent's session gets no wall-time limit of its own: the runner's is the one that counts.

### direct-matched

Is kcook's gain just more sampling? `direct-matched` (`bench.DirectMatched`) is the direct baseline given as many samples as the kcook agent made LLM calls on the same task and attempt (logical calls; a retried call counts once; at least 1). It picks one patch by best-of-*n* on the **visible** cases only, the two examples the kcook agent is shown (`agent.DefaultBenchExamples`): each sample is validated on those cases alone, scored by cases passed (+1 if it compiled), the first best sample wins, and sampling stops early once a sample passes every visible case, as kcook stops at its first passing candidate. The held-out cases are never used to choose; the bench grades the chosen patch on every case like any other attempt. All samples' tokens count. Sample *s* of attempt *j* is sent with attempt index `bench.MatchedSampleIndex(j, s)`, so cassettes keep samples apart. It needs `kcook` in `--agent`. With `--validate dry` no sample compiles, so selection is degenerate (the first sample wins).

### How results are reported

`results.md`, `stats.md` and `stats.json` (`honesty`) carry, per **condition** and agent:

- the condition: provider, requested and served model IDs, tier (`free`, `paid`, `fake`, `scripted`), the date window (the UTC dates of the live calls; a replay keeps its recording's dates), upstream hosts behind a router, and replayed calls. Each model + provider + date window is its own condition. A run that sees a second served model (a silent swap) is split into conditions, never pooled; a run directory is one date window, so another window is another `--out`.
- planned / started / completed / graded counts, the infra-failure rate (infra executions / executions) and the class counts;
- the pass rate over graded attempts with its task-bootstrap interval (missing attempts excluded), and a **sensitivity** line that counts every planned but ungraded attempt as a failure. If missingness differs between agents by more than 5 points, the report says the missing-excluded rate may be biased;
- calls, requests, retries and tokens, with calls and tokens per solved (passing) attempt;
- **$0 billed** on a free tier, plus a list-price estimate of the same tokens when the provider's list prices are known (`openai.ListPriceEstimates`, with its date and source);
- direct-matched's mean samples drawn against its mean sample budget;
- the schedule: status, sessions, *k*, task order, `--rpm`, `--max-calls-per-day` and the timeouts.

The paired tests in `stats.md` use graded attempts of one condition only.

# Reference oracle data

| File | What | Read by |
|---|---|---|
| `mapping.json` | how each SQLite 3.55.0 function in `testdata/bench/masked.json` is expressed in DuckDB: status, rewrite rules, comparison mode, allowlisted disagreements | `internal/reforacle` (`LoadMapping`), `internal/mutate` (oracle power) |
| `measurement.json` | the oracle run over every bench case: per-function verdict counts, false-positive rates, every verdict | `internal/reforacle/measure_test.go`, `kcook measure oracle` |
| `measurement.md` | the same measurement as a readable report | |

Regenerate the measurement with `kcook measure oracle --update` (or `KCOOK_REFORACLE_UPDATE=1 go test ./internal/reforacle -run TestMeasureMasked`). It needs the DuckDB CLI (`KCOOK_DUCKDB_BIN` or `.kcook/tools/duckdb`) and the 3.55.0 `sqlite3` shell (`KCOOK_SQLITE_BIN` or `.kcook/bench-oracle/sqlite3`).

## Global rewrites and session settings

Some rewrites apply to every statement. They are in code (`internal/reforacle/translate.go`, with DuckDB's spellings in `DuckDBDialect` in `engine.go`), not in `mapping.json`:

- `X'..'` blob literals become `from_hex('..')`.
- Real literals become `CAST(lit AS DOUBLE)`, because DuckDB reads `2.5` as an exact `DECIMAL`.
- An unaliased `(VALUES ...)` becomes `(VALUES ...) AS kcook_v(column1..N)`, so column names match SQLite's.
- `VALUES` columns that mix storage classes are not comparable.

Every DuckDB session (`DuckDBPreamble` in `internal/reforacle/engine.go`) sorts NULLs first in ascending order (last in descending), runs on one thread, and neither installs nor autoloads extensions.

## Rewrite rules and why

- `round(X, Y)` with a negative `Y` becomes `round(X, 0)`. SQLite documents the clamp: "If the Y argument is omitted or is negative, it is taken to be 0" (https://sqlite.org/lang_corefunc.html#round).
- `round(X, Y)` with `Y` above 30 becomes `round(X, 30)`. SQLite clamps `Y` to 30 (`src/func.c` `roundFunc`: `if( n>30 ) n = 30`); DuckDB rounds to the requested digits.
- `group_concat(X, NULL)` becomes `string_agg(CAST(X AS VARCHAR), '')`. SQLite treats a NULL separator as empty (`src/func.c` `groupConcatStep`); DuckDB's `string_agg` with a NULL separator returns NULL.

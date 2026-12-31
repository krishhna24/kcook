# Contributing

Issues and pull requests are welcome. For anything bigger than a small fix, open an issue first so we can agree on the approach.

## Requirements

- Go (the version in [go.mod](go.mod)) and a C compiler, since tree-sitter uses cgo.
- `make` and `git`.
- For the gated suites: a SQLite 3.55.0 checkout in `workspace/sqlite` (see the README's Quick start), and optionally `bwrap`, `tclsh`/`tcl.h`, `clang` and the DuckDB CLI. `make doctor` lists what is missing and how to get it.

## Before you open a PR

```sh
make check
```

It runs `go vet`, golangci-lint (gofumpt included) and `go test -race`. That is what CI runs. `make fmt` fixes formatting. `make lint` uses `.kcook/tools/golangci-lint` if you have it, otherwise it builds the pinned version with `go run`.

## Gated tests

Tests that need the real SQLite tree or external tools skip themselves unless their variables are set (the table is in the README under "Running the tests"). If your change touches the index, characterization, validation or the benchmark, run them:

```sh
make gated
```

It runs every gated suite and builds SQLite several times.

## Reproducing a measured number

Every measured number in the README comes from a file, and `kcook measure` regenerates it. By default it writes to `.kcook/measure/<name>` so you can diff against the checked-in file; `--update` overwrites the file under `testdata/` instead.

```sh
make measure
kcook measure recall --update
kcook measure mutation remeasure --out /tmp/remeasure
```

- `make measure` runs `kcook measure oracle`, `recall` and `clang` with `go run`, so it does not touch `./kcook`.
- `oracle` needs the DuckDB CLI and the 3.55.0 shell in `.kcook/bench-oracle/sqlite3`; `clang` and `recall` need clang. `make doctor` says how to get each one.
- The mutation measures are separate subcommands because they are slow: `kcook measure mutation remeasure` (about 6 min on 12 cores), `corpus` (about 10 min) and `power` (about 40 min, needs DuckDB).
- `kcook measure clang` has no checked-in file, so it refuses `--update`. It reproduces the current resolver column in the README, not the first-version column.

The gated tests can also rewrite the checked-in files with `KCOOK_BENCH_UPDATE=1`, `KCOOK_MUTATE_UPDATE=1` or `KCOOK_REFORACLE_UPDATE=1`. If you change a number in the README, change the file it comes from in the same PR.

## Demo recording

`make demo-video` runs `assets/demo/render.sh`, which renders `assets/demo/kcook.tape` with [VHS](https://github.com/charmbracelet/vhs) into `kcook-demo.gif` (README) and `kcook-demo.mp4`. It needs `vhs` v2 in `.kcook/tools` and `ffmpeg` on PATH or at `.kcook/tools/ffmpeg`; the script says how to install either if it is missing.

- The tape runs in a staging directory outside `$HOME` (`STAGE`, default `/tmp/kcook`) made of copies of and symlinks to this checkout, so no home path appears on screen. An unrecorded first run checks the output for `$HOME`.
- ffmpeg then adds the SCRIPTED RUN bar above the terminal, so it is in every frame of both files, including any clip cut from them.
- Nothing is cut, reordered or sped up.

## Ground rules

- No test or `make` target may call a paid API. Use the fake provider or a recorded cassette.
- Keep PRs to one change, with a test where it makes sense.
- Say in the PR how you checked it (which tests, gated or not).

# Validator corpus

Seeded faulty candidates that the validator must reject, each at a stated level and stage.

| File | What | Read by |
|---|---|---|
| `corpus.json` | one entry per candidate: where it must be rejected (`level`, `stage`) and why (`kind`, `symbol`) | `internal/validate/corpus_test.go` |
| `boundary.json` | what the optional L3 boundary stage (ASan + UBSan + `SQLITE_DEBUG` sweep) and consistency stage (query-path agreement) must report for the seeded patches | `internal/validate/boundary_corpus_test.go` |
| `snippets/` | self-contained C files compiled against `snippets/stub/sqlite_stub.h`; no SQLite checkout needed | |
| `patches/` | unified diffs against SQLite 3.55.0 `src/func.c`; need `KCOOK_SQLITE_SRC` | |
| `tcl/` | kcook's own testfixture test for the seeded `kcook_charat(X,N)` function, listed in `tcl_tests` of `corpus.json` | `internal/validate/corpus_test.go` |
| `sanitizer/` | captured ASan, UBSan, LSan and assert reports | `internal/validate/sanitizer_test.go` |

- `testfixture` in `corpus.json` is what the optional L3 testfixture stage (SQLite's Tcl harness, `tcl_tests` plus the selected upstream `test/*.test` files) must report for a patch when Tcl is available. It is checked even though the sql stage fails first (`Pipeline.RunAllL3`).
- In `boundary.json`, `kind` is the first boundary failure's kind, `fail_file` its file, and `symbol` must appear in its message: the sanitizer report's location mapped back from the amalgamation, and the faulting C function. It needs a working sanitizer toolchain.
- `utf8_offbyone` is a pure value bug. Neither the boundary nor the consistency stage is designed to catch it; the sql stage does.
- `tcl/kcook_charat.test` is kcook's own testfixture test for the seeded `kcook_charat(X,N)` function in `patches/`. It mirrors `corpus.json`'s `sql_cases` and runs in the L3 testfixture stage through `validate.Input.TclTests`, because no upstream `test/*.test` file can know about a function a patch just added. It finds `tester.tcl` through `KCOOK_SQLITE_TESTDIR`, which the stage sets. Non-ASCII text is written with `\u` escapes: the sandbox runs with `LC_ALL=C`, so Tcl would read raw UTF-8 source bytes as Latin-1.

What each snippet is:

- `snippets/aggregate_macro.c`: Rejected at L1 (undeclared identifier): AGGREGATE() does not exist in SQLite 3.55.0. Aggregates are registered with WAGGREGATE().
- `snippets/good.c`: Accepted: kcook_charat(X,N) returns the N-th (1-based) character of X.
- `snippets/missing_registration.c`: Rejected at L2 (registration missing): kcookCharatFunc compiles (gcc only warns "defined but not used"), but it is never added to a FuncDef table, so SQL can never call it.
- `snippets/raw_malloc.c`: Rejected at L2 (compliance): uses malloc()/free() instead of sqlite3_malloc64()/sqlite3_free(), bypassing SQLite's memory accounting.
- `snippets/syntax_error.c`: Rejected at L1 (syntax): a missing semicolon.
- `snippets/type_mismatch.c`: Rejected at L1 (type mismatch): the callback takes (context, value*), but FuncDef.xSFunc is void(*)(sqlite3_context*,int,sqlite3_value**).
- `snippets/stub/sqlite_stub.h`: A tiny stand-in for the parts of sqlite3.h / sqliteInt.h that built-in functions use. It lets kcook's L1 and L2-compliance tests run without a SQLite checkout. Names and signatures match SQLite 3.55.0; the macro bodies are simplified (no flags), but FuncDef's callback fields have the real types, so a wrong callback signature is a real type error.

# Characterization: instr

`instr(haystack text, needle text) -> integer` · scalar · engine sqlite · nArg 2

> Find the first occurrence of string Y within string X and return the number
> of prior characters plus 1, or 0 if Y is nowhere found within X. If both X
> and Y are BLOBs, count bytes instead of characters. If either argument is
> NULL, the result is NULL.

Hints: macro `FUNCTION`, table `aBuiltinFunc`.
Masked (evaluation mode): `instrFunc`.

## Examples

| SQL | Expected |
|---|---|
| `SELECT instr('hello', 'l');` | `3` |
| `SELECT instr('hello', 'z');` | `0` |
| `SELECT instr('héllo', 'l');` | `3` |
| `SELECT instr(x'01020304', x'0304');` | `3` |
| `SELECT instr(NULL, 'a');` | NULL |

## Related functions (2)

| # | SQL name | Macro | nArg | Callback | Registered at | Score | Reasons |
|---|---|---|---|---|---|---|---|
| 1 | substr (substring) | FUNCTION | 2, 3 | substrFunc | src/func.c:153 | 6 | same_macro, same_table, same_category, same_narg |
| 2 | hex | FUNCTION | 1 | hexFunc (missing: xFinal) | src/func.c:152 | 5 | same_macro, same_table, same_category |

## Where it goes

| File | Tables | Score |
|---|---|---|
| src/func.c | aBuiltinFunc | 11 |

Registration guards: none
Callback guards: `SQLITE_ENABLE_X`

## Context (2 items, 16 tokens, budget 20)

| # | Kind | Name | Defined at | Dist | Used by | Score | Tokens |
|---|---|---|---|---|---|---|---|
| 1 | proto | sqlite3_value_bytes | src/sqliteInt.h:26 | 1 | hex, substr | 2.00 | 10 |
| 2 | macro | SQLITE_BLOB | src/sqliteInt.h:16 | 1 | substr | 1.00 | 6 |

```c
// sqlite3_value_bytes (src/sqliteInt.h:26)
int sqlite3_value_bytes(sqlite3_value*);

// SQLITE_BLOB (src/sqliteInt.h:16)
#define SQLITE_BLOB 4
// body:
#define SQLITE_BLOB 4
```

### Cut by budget (1)

| Kind | Name | Defined at | Score | Tokens |
|---|---|---|---|---|
| func | sqlite3Utf8CharLen | src/util.c:4 | 1.00 | 13 |

### Scope corrections (1)

| From | To | Verdict | Was | Now |
|---|---|---|---|---|
| instrFunc (src/func.c) | N | drop | ext/misc/datetool.c | - |

## Templates (1)

### Template 1: hexFunc, lengthFunc (2 content lines)

```
<HOLE>
UNUSED_PARAMETER ( _ ) ;
if ( _ | _ ) return ;
```

## Context recall

Recall 1/2 = 0.500 · precision 1/2 = 0.500 · F1 0.500

Missed: `sqlite3_value_dup` (src/sqliteInt.h:31)

Extra: `SQLITE_BLOB` (src/sqliteInt.h:16)

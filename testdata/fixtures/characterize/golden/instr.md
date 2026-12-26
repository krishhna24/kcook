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

## Related functions (6)

| # | SQL name | Macro | nArg | Callback | Registered at | Score | Reasons |
|---|---|---|---|---|---|---|---|
| 1 | nullif | FUNCTION | 2 | nullifFunc | src/func.c:156 | 6 | same_macro, same_table, same_category, same_narg |
| 2 | substr (substring) | FUNCTION | 2, 3 | substrFunc | src/func.c:153 | 6 | same_macro, same_table, same_category, same_narg |
| 3 | hex | FUNCTION | 1 | hexFunc | src/func.c:152 | 5 | same_macro, same_table, same_category |
| 4 | length | FUNCTION | 1 | lengthFunc | src/func.c:149 | 5 | same_macro, same_table, same_category |
| 5 | printf | FUNCTION | -1 | printfFunc | src/func.c:151 | 5 | same_macro, same_table, same_category |
| 6 | timediff | PURE_DATE | 2 | timediffFunc | src/date.c:117 | 1 | same_category, same_narg |

## Where it goes

| File | Tables | Score |
|---|---|---|
| src/func.c | aBuiltinFunc | 27 |
| src/date.c | aDateTimeFuncs | 1 |

Registration guards: none
Callback guards: none

## Context (13 items, 148 tokens, budget 150)

| # | Kind | Name | Defined at | Dist | Used by | Score | Tokens |
|---|---|---|---|---|---|---|---|
| 1 | typedef | sqlite3_context | src/sqliteInt.h:6 | 1 | hex, length, nullif, printf, substr, timediff | 6.00 | 12 |
| 2 | typedef | sqlite3_value | src/sqliteInt.h:7 | 1 | hex, length, nullif, printf, substr, timediff | 6.00 | 11 |
| 3 | macro | SQLITE_TRANSIENT | src/sqliteInt.h:17 | 1 | hex, printf, substr, timediff | 4.00 | 12 |
| 4 | macro | UNUSED_PARAMETER | src/sqliteInt.h:18 | 1 | hex, length, nullif, timediff | 4.00 | 10 |
| 5 | proto | sqlite3_result_text | src/sqliteInt.h:35 | 1 | hex, printf, substr, timediff | 4.00 | 20 |
| 6 | proto | sqlite3_value_bytes | src/sqliteInt.h:26 | 1 | hex, length, substr | 3.00 | 10 |
| 7 | proto | sqlite3_value_type | src/sqliteInt.h:25 | 1 | length, nullif, substr | 3.00 | 10 |
| 8 | macro | SQLITE_NULL | src/sqliteInt.h:15 | 1 | length, substr | 2.00 | 6 |
| 9 | proto | sqlite3_result_int | src/sqliteInt.h:33 | 1 | length, nullif | 2.00 | 12 |
| 10 | proto | sqlite3_value_blob | src/sqliteInt.h:30 | 1 | hex, substr | 2.00 | 12 |
| 11 | proto | sqlite3_value_int | src/sqliteInt.h:27 | 1 | nullif, substr | 2.00 | 10 |
| 12 | proto | sqlite3_value_text | src/sqliteInt.h:29 | 1 | printf, substr | 2.00 | 14 |
| 13 | typedef | DateTime | src/date.c:5 | 1 | timediff | 1.00 | 9 |

```c
// sqlite3_context (src/sqliteInt.h:6)
typedef struct sqlite3_context sqlite3_context;

// sqlite3_value (src/sqliteInt.h:7)
typedef struct sqlite3_value sqlite3_value;

// SQLITE_TRANSIENT (src/sqliteInt.h:17)
#define SQLITE_TRANSIENT ((void(*)(void*))-1)

// UNUSED_PARAMETER (src/sqliteInt.h:18)
#define UNUSED_PARAMETER(x) (void)(x)

// sqlite3_result_text (src/sqliteInt.h:35)
void sqlite3_result_text(sqlite3_context*, const char*, int, void(*)(void*));

// sqlite3_value_bytes (src/sqliteInt.h:26)
int sqlite3_value_bytes(sqlite3_value*);

// sqlite3_value_type (src/sqliteInt.h:25)
int sqlite3_value_type(sqlite3_value*);

// SQLITE_NULL (src/sqliteInt.h:15)
#define SQLITE_NULL 5

// sqlite3_result_int (src/sqliteInt.h:33)
void sqlite3_result_int(sqlite3_context*, int);

// sqlite3_value_blob (src/sqliteInt.h:30)
const void *sqlite3_value_blob(sqlite3_value*);

// sqlite3_value_int (src/sqliteInt.h:27)
int sqlite3_value_int(sqlite3_value*);

// sqlite3_value_text (src/sqliteInt.h:29)
const unsigned char *sqlite3_value_text(sqlite3_value*);

// DateTime (src/date.c:5)
typedef struct DateTime DateTime;
```

### Cut by budget (5)

| Kind | Name | Defined at | Score | Tokens |
|---|---|---|---|---|
| macro | SQLITE_BLOB | src/sqliteInt.h:16 | 1.00 | 6 |
| func | computeYMD | src/date.c:30 | 1.00 | 9 |
| func | isDate | src/date.c:37 | 1.00 | 23 |
| func | sqlite3Utf8CharLen | src/util.c:4 | 1.00 | 13 |
| proto | sqlite3_result_error_nomem | src/sqliteInt.h:36 | 1.00 | 13 |

## Templates (3)

### Template 1: hexFunc, timediffFunc (4 content lines)

```
<HOLE>
char _ [ # ] ;
<HOLE>
UNUSED_PARAMETER ( _ ) ;
<HOLE>
_ [ # ] = # ;
sqlite3_result_text ( _ , _ , - # , SQLITE_TRANSIENT ) ;
```

### Template 2: hexFunc, substrFunc (3 content lines)

```
const unsigned char * _ ;
<HOLE>
_ = sqlite3_value_blob ( _ [ # ] ) ;
_ = sqlite3_value_bytes ( _ [ # ] ) ;
<HOLE>
}
<HOLE>
```

### Template 3: printfFunc, substrFunc (2 content lines)

```
const unsigned char * _ ;
<HOLE>
_ = sqlite3_value_text ( _ [ # ] ) ;
<HOLE>
```

## Context recall

Recall 9/13 = 0.692 · precision 9/13 = 0.692 · F1 0.692

Missed: `SQLITE_BLOB` (src/sqliteInt.h:16), `sqlite3_value_dup` (src/sqliteInt.h:31), `sqlite3_result_error_nomem` (src/sqliteInt.h:36), `sqlite3_value_free` (src/sqliteInt.h:32)

Extra: `sqlite3_value_int` (src/sqliteInt.h:27), `sqlite3_result_text` (src/sqliteInt.h:35), `DateTime` (src/date.c:5), `SQLITE_TRANSIENT` (src/sqliteInt.h:17)

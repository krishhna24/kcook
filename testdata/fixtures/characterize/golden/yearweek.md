# Characterization: yearweek

`yearweek(time_value text, modifier text, ...) -> text` · scalar · engine sqlite · nArg -1

> Return the ISO 8601 week-numbering year and week of the date, as 'YYYY-WW'.
> Weeks start on Monday, and week 01 is the week that contains the year's
> first Thursday, so the first days of January can belong to the previous
> year's last week. The arguments are the same as date(): a time value
> followed by zero or more modifiers. Returns NULL if the time value is NULL
> or cannot be parsed.

Hints: macro `PURE_DATE`, table `aDateTimeFuncs`.

## Examples

| SQL | Expected |
|---|---|
| `SELECT yearweek('2026-12-27');` | `2026-52` |
| `SELECT yearweek('2027-01-01');` | `2026-53` |
| `SELECT yearweek('2024-12-30');` | `2025-01` |
| `SELECT yearweek('2026-12-27', '+1 day');` | `2026-53` |
| `SELECT yearweek(NULL);` | NULL |
| `SELECT yearweek('not a date');` | NULL |

## Related functions (5)

| # | SQL name | Macro | nArg | Callback | Registered at | Score | Reasons |
|---|---|---|---|---|---|---|---|
| 1 | date | PURE_DATE | -1 | dateFunc | src/date.c:116 | 6 | same_macro, same_table, same_category, same_narg |
| 2 | julianday | PURE_DATE | -1 | juliandayFunc | src/date.c:115 | 6 | same_macro, same_table, same_category, same_narg |
| 3 | timediff | PURE_DATE | 2 | timediffFunc | src/date.c:117 | 5 | same_macro, same_table, same_category |
| 4 | current_date | DFUNCTION | 0 | cdateFunc | src/date.c:118 | 2 | same_table, same_category |
| 5 | printf | FUNCTION | -1 | printfFunc | src/func.c:151 | 1 | same_category, same_narg |

## Where it goes

| File | Tables | Score |
|---|---|---|
| src/date.c | aDateTimeFuncs | 19 |
| src/func.c | aBuiltinFunc | 1 |

Registration guards: `!SQLITE_OMIT_DATETIME_FUNCS`
Callback guards: `!SQLITE_OMIT_DATETIME_FUNCS`

## Context (15 items, 181 tokens, budget unlimited)

| # | Kind | Name | Defined at | Dist | Used by | Score | Tokens |
|---|---|---|---|---|---|---|---|
| 1 | typedef | sqlite3_context | src/sqliteInt.h:6 | 1 | current_date, date, julianday, printf, timediff | 5.00 | 12 |
| 2 | typedef | sqlite3_value | src/sqliteInt.h:7 | 1 | current_date, date, julianday, printf, timediff | 5.00 | 11 |
| 3 | proto | sqlite3_value_text | src/sqliteInt.h:29 | 1 | date, julianday, printf, timediff | 4.00 | 14 |
| 4 | typedef | DateTime | src/date.c:5 | 1 | date, julianday, timediff | 3.00 | 9 |
| 5 | macro | SQLITE_TRANSIENT | src/sqliteInt.h:17 | 1 | date, printf, timediff | 3.00 | 12 |
| 6 | func | isDate | src/date.c:37 | 1 | date, julianday, timediff | 3.00 | 23 |
| 7 | proto | sqlite3_result_text | src/sqliteInt.h:35 | 1 | date, printf, timediff | 3.00 | 20 |
| 8 | macro | UNUSED_PARAMETER | src/sqliteInt.h:18 | 1 | current_date, timediff | 2.00 | 10 |
| 9 | func | computeYMD | src/date.c:30 | 1 | date, timediff | 2.00 | 9 |
| 10 | macro | SQLITE_NULL | src/sqliteInt.h:15 | 2 | date, julianday, timediff | 1.50 | 6 |
| 11 | func | parseDateOrTime | src/date.c:19 | 2 | date, julianday, timediff | 1.50 | 15 |
| 12 | proto | sqlite3_value_type | src/sqliteInt.h:25 | 2 | date, julianday, timediff | 1.50 | 10 |
| 13 | func | computeJD | src/date.c:24 | 1 | julianday | 1.00 | 9 |
| 14 | proto | sqlite3_result_double | src/sqliteInt.h:34 | 1 | julianday | 1.00 | 14 |
| 15 | typedef | i64 | src/sqliteInt.h:5 | 2 | julianday | 0.50 | 7 |

```c
// sqlite3_context (src/sqliteInt.h:6)
typedef struct sqlite3_context sqlite3_context;

// sqlite3_value (src/sqliteInt.h:7)
typedef struct sqlite3_value sqlite3_value;

// sqlite3_value_text (src/sqliteInt.h:29)
const unsigned char *sqlite3_value_text(sqlite3_value*);

// DateTime (src/date.c:5)
typedef struct DateTime DateTime;

// SQLITE_TRANSIENT (src/sqliteInt.h:17)
#define SQLITE_TRANSIENT ((void(*)(void*))-1)

// isDate (src/date.c:37)
static int isDate(sqlite3_context *context, int argc, sqlite3_value **argv, DateTime *p);

// sqlite3_result_text (src/sqliteInt.h:35)
void sqlite3_result_text(sqlite3_context*, const char*, int, void(*)(void*));

// UNUSED_PARAMETER (src/sqliteInt.h:18)
#define UNUSED_PARAMETER(x) (void)(x)

// computeYMD (src/date.c:30)
static void computeYMD(DateTime *p);

// SQLITE_NULL (src/sqliteInt.h:15)
#define SQLITE_NULL 5

// parseDateOrTime (src/date.c:19)
static int parseDateOrTime(const char *zDate, DateTime *p);

// sqlite3_value_type (src/sqliteInt.h:25)
int sqlite3_value_type(sqlite3_value*);

// computeJD (src/date.c:24)
static void computeJD(DateTime *p);

// sqlite3_result_double (src/sqliteInt.h:34)
void sqlite3_result_double(sqlite3_context*, double);

// i64 (src/sqliteInt.h:5)
typedef long long int i64;
```

### Scope corrections (2)

| From | To | Verdict | Was | Now |
|---|---|---|---|---|
| computeJD (src/date.c) | i64 | rebound | ext/misc/datetool.c | src/sqliteInt.h |
| dateFunc (src/date.c) | Y | drop | ext/misc/datetool.c | - |

## Templates (2)

### Template 1: dateFunc, timediffFunc (4 content lines)

```
<HOLE>
char _ [ # ] ;
<HOLE>
computeYMD ( & _ ) ;
<HOLE>
_ [ # ] = # ;
sqlite3_result_text ( _ , _ , - # , SQLITE_TRANSIENT ) ;
<HOLE>
```

### Template 2: dateFunc, juliandayFunc (2 content lines)

```
DateTime _ ;
if ( isDate ( _ , _ , _ , & _ ) == # ) {
<HOLE>
}
```


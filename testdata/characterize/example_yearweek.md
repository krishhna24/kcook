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

## Related functions (8)

| # | SQL name | Macro | nArg | Callback | Registered at | Score | Reasons |
|---|---|---|---|---|---|---|---|
| 1 | date | PURE_DATE | -1 | dateFunc | src/date.c:1929 | 6 | same_macro, same_table, same_category, same_narg |
| 2 | datedebug | PURE_DATE | -1 | datedebugFunc | src/date.c:1935 | 6 | same_macro, same_table, same_category, same_narg |
| 3 | datetime | PURE_DATE | -1 | datetimeFunc | src/date.c:1931 | 6 | same_macro, same_table, same_category, same_narg |
| 4 | julianday | PURE_DATE | -1 | juliandayFunc | src/date.c:1927 | 6 | same_macro, same_table, same_category, same_narg |
| 5 | strftime | PURE_DATE | -1 | strftimeFunc | src/date.c:1932 | 6 | same_macro, same_table, same_category, same_narg |
| 6 | time | PURE_DATE | -1 | timeFunc | src/date.c:1930 | 6 | same_macro, same_table, same_category, same_narg |
| 7 | unixepoch | PURE_DATE | -1 | unixepochFunc | src/date.c:1928 | 6 | same_macro, same_table, same_category, same_narg |
| 8 | timediff | PURE_DATE | 2 | timediffFunc | src/date.c:1933 | 5 | same_macro, same_table, same_category |

## Where it goes

| File | Tables | Score |
|---|---|---|
| src/date.c | aDateTimeFuncs | 47 |

Registration guards: `!SQLITE_OMIT_DATETIME_FUNCS`
Callback guards: none

## Context (58 items, 3668 tokens, budget 8000)

| # | Kind | Name | Defined at | Dist | Used by | Score | Tokens |
|---|---|---|---|---|---|---|---|
| 1 | func | sqlite3_value_text | src/vdbeapi.c:242 | 1 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 17.33 | 16 |
| 2 | typedef | DateTime | src/date.c:66 | 1 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 15.83 | 9 |
| 3 | func | computeJD | src/date.c:266 | 1 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 15.83 | 9 |
| 4 | func | isDate | src/date.c:1210 | 1 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 15.83 | 23 |
| 5 | func | sqlite3_result_text | src/vdbeapi.c:592 | 1 | date, datedebug, datetime, time | 9.50 | 24 |
| 6 | func | sqlite3_value_bytes | src/vdbeapi.c:210 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 9.42 | 12 |
| 7 | func | sqlite3_value_type | src/vdbeapi.c:260 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 9.42 | 11 |
| 8 | func | parseDateOrTime | src/date.c:450 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 7.92 | 22 |
| 9 | func | setDateTimeToCurrent | src/date.c:406 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 7.92 | 18 |
| 10 | func | setRawDateNumber | src/date.c:425 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 7.92 | 13 |
| 11 | func | sqlite3NotPureFunc | src/vdbeaux.c:5716 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 7.92 | 12 |
| 12 | func | sqlite3_value_double | src/vdbeapi.c:216 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 7.92 | 13 |
| 13 | func | validJulianDay | src/date.c:488 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 7.92 | 12 |
| 14 | func | computeHMS | src/date.c:524 | 1 | datetime, strftime, time, timediff | 7.83 | 9 |
| 15 | func | computeYMD | src/date.c:495 | 1 | date, datetime, strftime, timediff | 7.83 | 9 |
| 16 | func | computeYMD_HMS | src/date.c:540 | 1 | datetime, strftime, timediff | 5.83 | 10 |
| 17 | func | parseModifier | src/date.c:765 | 2 | date, datedebug, datetime, julianday, strftime, time, timediff, unixepoch | 5.55 | 65 |
| 18 | func | datetimeError | src/date.c:255 | 2 | date, julianday, strftime, timediff, unixepoch | 4.92 | 10 |
| 19 | typedef | i64 | src/sqliteInt.h:885 | 1 | strftime, unixepoch | 4.00 | 16 |
| 20 | func | sqlite3_free | src/malloc.c:395 | 1 | datedebug, strftime | 4.00 | 7 |
| 21 | func | sqlite3_result_double | src/vdbeapi.c:505 | 1 | julianday, unixepoch | 4.00 | 16 |
| 22 | global | sqlite3_int64 | ext/rbu/sqlite3rbu.h:379 | 2 | julianday, strftime, timediff, unixepoch | 3.92 | 15 |
| 23 | func | sqlite3StrAccumInit | src/printf.c:1456 | 1 | strftime, timediff | 3.83 | 20 |
| 24 | func | sqlite3_result_str | src/vdbeapi.c:759 | 1 | strftime, timediff | 3.83 | 19 |
| 25 | func | sqlite3_str_appendf | src/printf.c:1675 | 1 | strftime, timediff | 3.83 | 16 |
| 26 | func | sqlite3_str_free | src/printf.c:1435 | 1 | strftime, timediff | 3.83 | 10 |
| 27 | func | sqlite3VdbeMemSetDouble | src/vdbemem.c:1122 | 2 | julianday, unixepoch | 2.00 | 13 |
| 28 | func | sqlite3_mutex_held | src/mutex.c:369 | 2 | julianday, unixepoch | 2.00 | 11 |
| 29 | macro | NEVER | src/sqliteInt.h:564 | 1 | strftime | 2.00 | 7 |
| 30 | func | appendYear | src/date.c:1487 | 1 | strftime | 2.00 | 13 |
| 31 | func | daysAfterJan01 | src/date.c:1444 | 1 | strftime | 2.00 | 11 |
| 32 | func | daysAfterMonday | src/date.c:1464 | 1 | strftime | 2.00 | 11 |
| 33 | func | daysAfterSunday | src/date.c:1477 | 1 | strftime | 2.00 | 11 |
| 34 | func | sqlite3_context_db_handle | src/vdbeapi.c:1062 | 1 | strftime | 2.00 | 14 |
| 35 | func | sqlite3_mprintf | src/printf.c:1539 | 1 | datedebug | 2.00 | 12 |
| 36 | func | sqlite3_result_int64 | src/vdbeapi.c:537 | 1 | unixepoch | 2.00 | 15 |
| 37 | func | sqlite3_str_append | src/printf.c:1314 | 1 | strftime | 2.00 | 16 |
| 38 | func | sqlite3_str_appendchar | src/printf.c:1278 | 1 | strftime | 2.00 | 15 |
| 39 | func | sqlite3_str_new | src/printf.c:1467 | 1 | strftime | 2.00 | 11 |
| 40 | struct | sqlite3_str | src/sqliteInt.h:4280 | 1 | strftime, timediff | 2.00 | 118 |
| 41 | macro | SQLITE_DYNAMIC | src/sqliteInt.h:1319 | 2 | strftime, timediff | 1.92 | 18 |
| 42 | macro | isMalloced | src/sqliteInt.h:4293 | 2 | strftime, timediff | 1.92 | 18 |
| 43 | global | sqlite3OomStr | src/global.c:314 | 2 | strftime, timediff | 1.92 | 18 |
| 44 | func | sqlite3_result_error_nomem | src/vdbeapi.c:729 | 2 | strftime, timediff | 1.92 | 14 |
| 45 | func | sqlite3_result_error_toobig | src/vdbeapi.c:718 | 2 | strftime, timediff | 1.92 | 14 |
| 46 | func | sqlite3_str_reset | src/printf.c:1419 | 2 | strftime, timediff | 1.92 | 9 |
| 47 | func | sqlite3_str_value | src/printf.c:1410 | 2 | strftime, timediff | 1.92 | 10 |
| 48 | macro | testcase | src/sqliteInt.h:504 | 2 | strftime, timediff | 1.92 | 5 |
| 49 | macro | UNUSED_PARAMETER | src/sqliteInt.h:1363 | 1 | timediff | 1.83 | 10 |
| 50 | func | clearYMD_HMS_TZ | src/date.c:548 | 1 | timediff | 1.83 | 11 |
| 51 | typedef | u64 | src/sqliteInt.h:886 | 1 | timediff | 1.83 | 16 |
| 52 | typedef | FuncDef | src/sqliteInt.h:1386 | 1 |  | 1.50 | 8 |
| 53 | func | setResultStrOrError | src/vdbeapi.c:405 | 2 | strftime, timediff | 1.38 | 62 |
| 54 | macro | PURE_DATE | src/sqliteInt.h:2213 | 1 |  | 1.18 | 52 |
| 55 | func | sqlite3StrAccumEnlarge | src/printf.c:1221 | 2 | strftime | 1.00 | 12 |
| 56 | struct | sqlite3_context | src/vdbeInt.h:396 | 1 |  | 0.66 | 165 |
| 57 | struct | sqlite3_value | src/vdbeInt.h:233 | 1 |  | 0.45 | 355 |
| 58 | struct | sqlite3 | src/sqliteInt.h:1706 | 1 | strftime | 0.24 | 2177 |

```c
// sqlite3_value_text (src/vdbeapi.c:242)
const unsigned char *sqlite3_value_text(sqlite3_value *pVal);

// DateTime (src/date.c:66)
typedef struct DateTime DateTime;

// computeJD (src/date.c:266)
static void computeJD(DateTime *p);

// isDate (src/date.c:1210)
static int isDate( sqlite3_context *context, int argc, sqlite3_value **argv, DateTime *p );

// sqlite3_result_text (src/vdbeapi.c:592)
void sqlite3_result_text( sqlite3_context *pCtx, const char *z, int n, void (*xDel)(void *) );

// sqlite3_value_bytes (src/vdbeapi.c:210)
int sqlite3_value_bytes(sqlite3_value *pVal);

// sqlite3_value_type (src/vdbeapi.c:260)
int sqlite3_value_type(sqlite3_value* pVal);

// parseDateOrTime (src/date.c:450)
static int parseDateOrTime( sqlite3_context *context, const char *zDate, DateTime *p );

// setDateTimeToCurrent (src/date.c:406)
static int setDateTimeToCurrent(sqlite3_context *context, DateTime *p);

// setRawDateNumber (src/date.c:425)
static void setRawDateNumber(DateTime *p, double r);

// sqlite3NotPureFunc (src/vdbeaux.c:5716)
int sqlite3NotPureFunc(sqlite3_context *pCtx);

// sqlite3_value_double (src/vdbeapi.c:216)
double sqlite3_value_double(sqlite3_value *pVal);

// validJulianDay (src/date.c:488)
static int validJulianDay(sqlite3_int64 iJD);

// computeHMS (src/date.c:524)
static void computeHMS(DateTime *p);

// computeYMD (src/date.c:495)
static void computeYMD(DateTime *p);

// computeYMD_HMS (src/date.c:540)
static void computeYMD_HMS(DateTime *p);

// parseModifier (src/date.c:765)
static int parseModifier( sqlite3_context *pCtx, /* Function context */ const char *z, /* The text of the modifier */ int n, /* Length of zMod in bytes */ DateTime *p, /* The date/time value to be modified */ int idx /* Parameter index of the modifier */ );

// datetimeError (src/date.c:255)
static void datetimeError(DateTime *p);

// i64 (src/sqliteInt.h:885)
typedef sqlite_int64 i64;          /* 8-byte signed integer */

// sqlite3_free (src/malloc.c:395)
void sqlite3_free(void *p);

// sqlite3_result_double (src/vdbeapi.c:505)
void sqlite3_result_double(sqlite3_context *pCtx, double rVal);

// sqlite3_int64 (ext/rbu/sqlite3rbu.h:379)
SQLITE_API sqlite3_int64 sqlite3rbu_temp_size(sqlite3rbu*);

// sqlite3StrAccumInit (src/printf.c:1456)
void sqlite3StrAccumInit(StrAccum *p, sqlite3 *db, char *zBase, int n, int mx);

// sqlite3_result_str (src/vdbeapi.c:759)
void sqlite3_result_str(sqlite3_context *pCtx, sqlite3_str *pStr, int eOwn);

// sqlite3_str_appendf (src/printf.c:1675)
void sqlite3_str_appendf(StrAccum *p, const char *zFormat, ...);

// sqlite3_str_free (src/printf.c:1435)
void sqlite3_str_free(sqlite3_str *p);

// sqlite3VdbeMemSetDouble (src/vdbemem.c:1122)
void sqlite3VdbeMemSetDouble(Mem *pMem, double val);

// sqlite3_mutex_held (src/mutex.c:369)
int sqlite3_mutex_held(sqlite3_mutex *p);

// NEVER (src/sqliteInt.h:564)
# define NEVER(X)       (0)

// appendYear (src/date.c:1487)
static void appendYear(sqlite3_str *pStr, int Y);

// daysAfterJan01 (src/date.c:1444)
static int daysAfterJan01(DateTime *pDate);

// daysAfterMonday (src/date.c:1464)
static int daysAfterMonday(DateTime *pDate);

// daysAfterSunday (src/date.c:1477)
static int daysAfterSunday(DateTime *pDate);

// sqlite3_context_db_handle (src/vdbeapi.c:1062)
sqlite3 *sqlite3_context_db_handle(sqlite3_context *p);

// sqlite3_mprintf (src/printf.c:1539)
char *sqlite3_mprintf(const char *zFormat, ...);

// sqlite3_result_int64 (src/vdbeapi.c:537)
void sqlite3_result_int64(sqlite3_context *pCtx, i64 iVal);

// sqlite3_str_append (src/printf.c:1314)
void sqlite3_str_append(sqlite3_str *p, const char *z, int N);

// sqlite3_str_appendchar (src/printf.c:1278)
void sqlite3_str_appendchar(sqlite3_str *p, int N, char c);

// sqlite3_str_new (src/printf.c:1467)
sqlite3_str *sqlite3_str_new(sqlite3 *db);

// sqlite3_str (src/sqliteInt.h:4280)
struct sqlite3_str {
  sqlite3 *db;         /* Optional database for lookaside.  Can be NULL */
  char *zText;         /* The string collected so far */
  u32  nAlloc;         /* Amount of space allocated in zText */
  u32  mxAlloc;        /* Maximum allowed allocation.  0 for no malloc usage */
  u32  nChar;          /* Length of the string so far */
  u8   accError;       /* SQLITE_NOMEM or SQLITE_TOOBIG */
  u8   printfFlags;    /* SQLITE_PRINTF flags below */
};

// SQLITE_DYNAMIC (src/sqliteInt.h:1319)
#define SQLITE_DYNAMIC   ((sqlite3_destructor_type)sqlite3RowSetClear)

// isMalloced (src/sqliteInt.h:4293)
#define isMalloced(X)  (((X)->printfFlags & SQLITE_PRINTF_MALLOCED)!=0)

// sqlite3OomStr (src/global.c:314)
const sqlite3_str sqlite3OomStr = {
   0, 0, 0, 0, 0, SQLITE_NOMEM, 0
};

// sqlite3_result_error_nomem (src/vdbeapi.c:729)
void sqlite3_result_error_nomem(sqlite3_context *pCtx);

// sqlite3_result_error_toobig (src/vdbeapi.c:718)
void sqlite3_result_error_toobig(sqlite3_context *pCtx);

// sqlite3_str_reset (src/printf.c:1419)
void sqlite3_str_reset(StrAccum *p);

// sqlite3_str_value (src/printf.c:1410)
char *sqlite3_str_value(sqlite3_str *p);

// testcase (src/sqliteInt.h:504)
# define testcase(X)

// UNUSED_PARAMETER (src/sqliteInt.h:1363)
#define UNUSED_PARAMETER(x) (void)(x)

// clearYMD_HMS_TZ (src/date.c:548)
static void clearYMD_HMS_TZ(DateTime *p);

// u64 (src/sqliteInt.h:886)
typedef sqlite_uint64 u64;         /* 8-byte unsigned integer */

// FuncDef (src/sqliteInt.h:1386)
typedef struct FuncDef FuncDef;

// setResultStrOrError (src/vdbeapi.c:405)
static void setResultStrOrError( sqlite3_context *pCtx, /* Function context */ const char *z, /* String pointer */ int n, /* Bytes in string, or negative */ u8 enc, /* Encoding of z. 0 for BLOBs */ void (*xDel)(void*) /* Destructor function */ );

// PURE_DATE (src/sqliteInt.h:2213)
#define PURE_DATE(zName, nArg, iArg, bNC, xFunc) \
  {nArg, SQLITE_FUNC_BUILTIN|\
         SQLITE_FUNC_SLOCHNG|SQLITE_UTF8|SQLITE_FUNC_CONSTANT, \
   (void*)&sqlite3Config, 0, xFunc, 0, 0, 0, #zName, {0} }

// sqlite3StrAccumEnlarge (src/printf.c:1221)
int sqlite3StrAccumEnlarge(StrAccum *p, i64 N);

// sqlite3_context (src/vdbeInt.h:396)
struct sqlite3_context {
  Mem *pOut;              /* The return value is stored here */
  FuncDef *pFunc;         /* Pointer to function information */
  Mem *pMem;              /* Memory cell used to store aggregate context */
  Vdbe *pVdbe;            /* The VM that owns this context */
  int iOp;                /* Instruction number of OP_Function */
  int isError;            /* Error code returned by the function. */
  u8 enc;                 /* Encoding to use for results */
  u8 skipFlag;            /* Skip accumulator loading if true */
  u16 argc;               /* Number of arguments */
  sqlite3_value *argv[FLEXARRAY]; /* Argument set */
};

// sqlite3_value (src/vdbeInt.h:233)
struct sqlite3_value {
  union MemValue {
    double r;           /* Real value used when MEM_Real is set in flags */
    i64 i;              /* Integer value used when MEM_Int is set in flags */
    int nZero;          /* Extra zero bytes when MEM_Zero and MEM_Blob set */
    const char *zPType; /* Pointer type when MEM_Term|MEM_Subtype|MEM_Null */
    FuncDef *pDef;      /* Used only when flags==MEM_Agg */
  } u;
  char *z;            /* String or BLOB value */
  int n;              /* Number of characters in string value, excluding '\0' */
  u16 flags;          /* Some combination of MEM_Null, MEM_Str, MEM_Dyn, etc. */
  u8  enc;            /* SQLITE_UTF8, SQLITE_UTF16BE, SQLITE_UTF16LE */
  u8  eSubtype;       /* Subtype for this value */
  /* ShallowCopy only needs to copy the information above */
  sqlite3 *db;        /* The associated database connection */
  int szMalloc;       /* Size of the zMalloc allocation */
  u32 uTemp;          /* Transient storage for serial_type in OP_MakeRecord */
  char *zMalloc;      /* Space to hold MEM_Str or MEM_Blob if szMalloc>0 */
  void (*xDel)(void*);/* Destructor for Mem.z - only valid if MEM_Dyn */
#ifdef SQLITE_DEBUG
  Mem *pScopyFrom;    /* This Mem is a shallow copy of pScopyFrom */
  u16 mScopyFlags;    /* flags value immediately after the shallow copy */
  u8  bScopy;         /* The pScopyFrom of some other Mem *might* point here */
#endif
};

// sqlite3 (src/sqliteInt.h:1706)
struct sqlite3 {
  sqlite3_vfs *pVfs;            /* OS Interface */
  struct Vdbe *pVdbe;           /* List of active virtual machines */
  CollSeq *pDfltColl;           /* BINARY collseq for the database encoding */
  sqlite3_mutex *mutex;         /* Connection mutex */
  Db *aDb;                      /* All backends */
  int nDb;                      /* Number of backends currently in use */
  u32 mDbFlags;                 /* flags recording internal state */
  u64 flags;                    /* flags settable by pragmas. See below */
  i64 lastRowid;                /* ROWID of most recent insert (see above) */
  i64 szMmap;                   /* Default mmap_size setting */
  u32 nSchemaLock;              /* Do not reset the schema when non-zero */
  unsigned int openFlags;       /* Flags passed to sqlite3_vfs.xOpen() */
  int errCode;                  /* Most recent error code (SQLITE_*) */
  int errByteOffset;            /* Byte offset of error in SQL statement */
  int errMask;                  /* & result codes with this before returning */
  int iSysErrno;                /* Errno value from last system error */
  u8 enc;                       /* Text encoding */
  u8 autoCommit;                /* The auto-commit flag. */
  u8 temp_store;                /* 1: file 2: memory 0: default */
  u8 mallocFailed;              /* True if we have seen a malloc failure */
  u8 bBenignMalloc;             /* Do not require OOMs if true */
  u8 dfltLockMode;              /* Default locking-mode for attached dbs */
  signed char nextAutovac;      /* Autovac setting after VACUUM if >=0 */
  u8 suppressErr;               /* Do not issue error messages if true */
  u8 vtabOnConflict;            /* Value to return for s3_vtab_on_conflict() */
  u8 isTransactionSavepoint;    /* True if the outermost savepoint is a TS */
  u8 mTrace;                    /* zero or more SQLITE_TRACE flags */
  u8 noSharedCache;             /* True if no shared-cache backends */
  u8 nSqlExec;                  /* Number of pending OP_SqlExec opcodes */
  u8 eOpenState;                /* Current condition of the connection */
  u8 nFpDigit;                  /* Significant digits to keep on double->text */
  u8 bPendingSchemaReset;       /* 1 or more schema resets pending */
  int nextPagesize;             /* Pagesize after VACUUM if >0 */
  i64 nChange;                  /* Value returned by sqlite3_changes() */
  i64 nTotalChange;             /* Value returned by sqlite3_total_changes() */
  u64 dbOptFlags;               /* Flags to enable/disable optimizations */
  int aLimit[SQLITE_N_LIMIT];   /* Limits */
  int nMaxSorterMmap;           /* Maximum size of regions mapped by sorter */
  struct sqlite3InitInfo {      /* Information used during initialization */
    Pgno newTnum;               /* Rootpage of table being initialized */
    u8 iDb;                     /* Which db file is being initialized */
    u8 busy;                    /* TRUE if initing. 2 if due to ADD COLUMN */
    unsigned orphanTrigger : 1; /* Last statement is orphaned TEMP trigger */
    unsigned imposterTable : 2; /* Building an imposter table */
    unsigned reopenMemdb : 1;   /* ATTACH is really a reopen using MemDB */
    const char **azInit;        /* "type", "name", and "tbl_name" columns */
  } init;
  int nVdbeActive;              /* Number of VDBEs currently running */
  int nVdbeRead;                /* Number of active VDBEs that read or write */
  int nVdbeWrite;               /* Number of active VDBEs that read and write */
  int nVdbeExec;                /* Number of nested calls to VdbeExec() */
  int nVDestroy;                /* Number of active OP_VDestroy operations */
  int nExtension;               /* Number of loaded extensions */
  void **aExtension;            /* Array of shared library handles */
  union {
    void (*xLegacy)(void*,const char*);   /* mTrace==SQLITE_TRACE_LEGACY */
    int (*xV2)(u32,void*,void*,void*);    /* All other mTrace values */
  } trace;
  void *pTraceArg;                        /* Argument to the trace function */
#ifndef SQLITE_OMIT_DEPRECATED
  void (*xProfile)(void*,const char*,u64);  /* Profiling function */
  void *pProfileArg;                        /* Argument to profile function */
#endif
  void *pCommitArg;                 /* Argument to xCommitCallback() */
  int (*xCommitCallback)(void*);    /* Invoked at every commit. */
  void *pRollbackArg;               /* Argument to xRollbackCallback() */
  void (*xRollbackCallback)(void*); /* Invoked at every commit. */
  void *pUpdateArg;
  void (*xUpdateCallback)(void*,int, const char*,const char*,sqlite_int64);
  void *pAutovacPagesArg;           /* Client argument to autovac_pages */
  void (*xAutovacDestr)(void*);     /* Destructor for pAutovacPAgesArg */
  unsigned int (*xAutovacPages)(void*,const char*,u32,u32,u32);
  Parse *pParse;                /* Current parse */
#ifdef SQLITE_ENABLE_PREUPDATE_HOOK
  void *pPreUpdateArg;          /* First argument to xPreUpdateCallback */
  void (*xPreUpdateCallback)(   /* Registered using sqlite3_preupdate_hook() */
    void*,sqlite3*,int,char const*,char const*,sqlite3_int64,sqlite3_int64
  );
  PreUpdate *pPreUpdate;        /* Context for active pre-update callback */
#endif /* SQLITE_ENABLE_PREUPDATE_HOOK */
#ifndef SQLITE_OMIT_WAL
  int (*xWalCallback)(void *, sqlite3 *, const char *, int);
  void *pWalArg;
#endif
  void(*xCollNeeded)(void*,sqlite3*,int eTextRep,const char*);
  void(*xCollNeeded16)(void*,sqlite3*,int eTextRep,const void*);
  void *pCollNeededArg;
  sqlite3_value *pErr;          /* Most recent error message */
  union {
    volatile int isInterrupted; /* True if sqlite3_interrupt has been called */
    double notUsed1;            /* Spacer */
  } u1;
  Lookaside lookaside;          /* Lookaside malloc configuration */
#ifndef SQLITE_OMIT_AUTHORIZATION
  sqlite3_xauth xAuth;          /* Access authorization function */
  void *pAuthArg;               /* 1st argument to the access auth function */
#endif
#ifndef SQLITE_OMIT_PROGRESS_CALLBACK
  int (*xProgress)(void *);     /* The progress callback */
  void *pProgressArg;           /* Argument to the progress callback */
  unsigned nProgressOps;        /* Number of opcodes for progress callback */
#endif
#ifndef SQLITE_OMIT_VIRTUALTABLE
  int nVTrans;                  /* Allocated size of aVTrans */
  Hash aModule;                 /* populated by sqlite3_create_module() */
  VtabCtx *pVtabCtx;            /* Context for active vtab connect/create */
  VTable **aVTrans;             /* Virtual tables with open transactions */
  VTable *pDisconnect;          /* Disconnect these in next sqlite3_prepare() */
#endif
  Hash aFunc;                   /* Hash table of connection functions */
  Hash aCollSeq;                /* All collating sequences */
  BusyHandler busyHandler;      /* Busy callback */
  Db aDbStatic[2];              /* Static space for the 2 default backends */
  Savepoint *pSavepoint;        /* List of active savepoints */
  int nAnalysisLimit;           /* Number of index rows to ANALYZE */
  int busyTimeout;              /* Busy handler timeout, in msec */
#ifdef SQLITE_ENABLE_SETLK_TIMEOUT
  int setlkTimeout;             /* Blocking lock timeout, in msec. -1 -> inf. */
  int setlkFlags;               /* Flags passed to setlk_timeout() */
#endif
  int nSavepoint;               /* Number of non-transaction savepoints */
  int nStatement;               /* Number of nested statement-transactions  */
  i64 nDeferredCons;            /* Net deferred constraints this transaction. */
  i64 nDeferredImmCons;         /* Net deferred immediate constraints */
  int *pnBytesFreed;            /* If not NULL, increment this in DbFree() */
  DbClientData *pDbData;        /* sqlite3_set_clientdata() content */
  u64 nSpill;                   /* TEMP content spilled to disk */
#ifdef SQLITE_ENABLE_UNLOCK_NOTIFY
  /* The following variables are all protected by the STATIC_MAIN
  ** mutex, not by sqlite3.mutex. They are used by code in notify.c.
  **
  ** When X.pUnlockConnection==Y, that means that X is waiting for Y to
  ** unlock so that it can proceed.
  **
  ** When X.pBlockingConnection==Y, that means that something that X tried
  ** tried to do recently failed with an SQLITE_LOCKED error due to locks
  ** held by Y.
  */
  sqlite3 *pBlockingConnection; /* Connection that caused SQLITE_LOCKED */
  sqlite3 *pUnlockConnection;           /* Connection to watch for unlock */
  void *pUnlockArg;                     /* Argument to xUnlockNotify */
  void (*xUnlockNotify)(void **, int);  /* Unlock notify callback */
  sqlite3 *pNextBlocked;        /* Next in list of all blocked connections */
#endif
};
```

### Scope corrections (2)

| From | To | Verdict | Was | Now |
|---|---|---|---|---|
| sqlite3_result_double (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |
| sqlite3_result_str (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |

## Templates (3)

### Template 1: datedebugFunc, datetimeFunc, juliandayFunc, timeFunc, unixepochFunc (2 content lines)

```
DateTime _ ;
if ( isDate ( _ , _ , _ , & _ ) == # ) {
<HOLE>
}
<HOLE>
```

### Template 2: dateFunc, datedebugFunc, datetimeFunc, juliandayFunc (2 content lines)

```
DateTime _ ;
if ( isDate ( _ , _ , _ , & _ ) == # ) {
<HOLE>
}
```

### Template 3: datetimeFunc, timeFunc (26 content lines)

```
DateTime _ ;
if ( isDate ( _ , _ , _ , & _ ) == # ) {
<HOLE>
char _ [ # ] ;
<HOLE>
_ [ # ] = # + ( _ . _ / # ) % # ;
_ [ # ] = # + ( _ . _ ) % # ;
_ [ # ] = # ;
_ [ # ] = # + ( _ . _ / # ) % # ;
_ [ # ] = # + ( _ . _ ) % # ;
_ [ # ] = # ;
if ( _ . _ ) {
_ = ( int ) ( # * _ . _ + # ) ;
_ [ # ] = # + ( _ / # ) % # ;
_ [ # ] = # + ( _ / # ) % # ;
_ [ # ] = # ;
_ [ # ] = # + ( _ / # ) % # ;
_ [ # ] = # + ( _ / # ) % # ;
_ [ # ] = # + ( _ ) % # ;
_ [ # ] = # ;
_ = # ;
}
else {
_ = ( int ) _ . _ ;
_ [ # ] = # + ( _ / # ) % # ;
_ [ # ] = # + ( _ ) % # ;
_ [ # ] = # ;
_ = # ;
}
<HOLE>
sqlite3_result_text ( _ , _ , _ , _ ) ;
}
<HOLE>
```


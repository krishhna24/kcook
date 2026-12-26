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

## Related functions (8)

| # | SQL name | Macro | nArg | Callback | Registered at | Score | Reasons |
|---|---|---|---|---|---|---|---|
| 1 | log (ln, log10, log2) | FUNCTION | 1, 2 | logFunc | src/func.c:3610 | 6 | same_macro, same_table, same_category, same_narg |
| 2 | ltrim (rtrim, trim) | FUNCTION | 1, 2 | trimFunc | src/func.c:3499 | 6 | same_macro, same_table, same_category, same_narg |
| 3 | nullif | FUNCTION | 2 | nullifFunc | src/func.c:3542 | 6 | same_macro, same_table, same_category, same_narg |
| 4 | round | FUNCTION | 1, 2 | roundFunc | src/func.c:3530 | 6 | same_macro, same_table, same_category, same_narg |
| 5 | substr (substring) | FUNCTION | 2, 3 | substrFunc | src/func.c:3554 | 6 | same_macro, same_table, same_category, same_narg |
| 6 | unhex | FUNCTION | 1, 2 | unhexFunc | src/func.c:3536 | 6 | same_macro, same_table, same_category, same_narg |
| 7 | abs | FUNCTION | 1 | absFunc | src/func.c:3520 | 5 | same_macro, same_table, same_category |
| 8 | char | FUNCTION | -1 | charFunc | src/func.c:3519 | 5 | same_macro, same_table, same_category |

## Where it goes

| File | Tables | Score |
|---|---|---|
| src/func.c | aBuiltinFunc | 46 |

Registration guards: none
Callback guards: none

## Context (91 items, 4554 tokens, budget 8000)

| # | Kind | Name | Defined at | Dist | Used by | Score | Tokens |
|---|---|---|---|---|---|---|---|
| 1 | func | sqlite3_value_type | src/vdbeapi.c:260 | 1 | abs, log, ltrim, round, substr | 11.33 | 11 |
| 2 | typedef | i64 | src/sqliteInt.h:885 | 1 | abs, ltrim, round, substr, unhex | 9.83 | 16 |
| 3 | func | sqlite3_free | src/malloc.c:395 | 1 | char, ltrim, round, unhex | 7.83 | 7 |
| 4 | func | sqlite3_result_error_nomem | src/vdbeapi.c:729 | 1 | char, ltrim, round, unhex | 7.83 | 14 |
| 5 | func | sqlite3_value_int64 | src/vdbeapi.c:222 | 1 | abs, char, round, substr | 7.67 | 14 |
| 6 | func | sqlite3_value_bytes | src/vdbeapi.c:210 | 1 | ltrim, substr, unhex | 7.50 | 12 |
| 7 | func | sqlite3_value_text | src/vdbeapi.c:242 | 1 | ltrim, substr, unhex | 7.50 | 16 |
| 8 | func | sqlite3_mutex_held | src/mutex.c:369 | 2 | abs, char, log, nullif, round, substr | 5.83 | 11 |
| 9 | func | sqlite3_result_double | src/vdbeapi.c:505 | 1 | abs, log, round | 5.83 | 16 |
| 10 | func | sqlite3_value_double | src/vdbeapi.c:216 | 1 | abs, log, round | 5.83 | 13 |
| 11 | typedef | u64 | src/sqliteInt.h:886 | 1 | char, round, substr | 5.83 | 16 |
| 12 | macro | SQLITE_PTR_TO_INT | src/sqliteInt.h:272 | 1 | log, ltrim | 4.00 | 13 |
| 13 | func | contextMalloc | src/func.c:524 | 1 | ltrim, unhex | 4.00 | 16 |
| 14 | func | sqlite3_user_data | src/vdbeapi.c:1044 | 1 | log, ltrim | 4.00 | 11 |
| 15 | typedef | u8 | src/sqliteInt.h:890 | 1 | ltrim, unhex | 4.00 | 16 |
| 16 | macro | UNUSED_PARAMETER | src/sqliteInt.h:1363 | 1 | abs, nullif | 3.83 | 10 |
| 17 | func | sqlite3_result_null | src/vdbeapi.c:544 | 1 | abs, nullif | 3.83 | 12 |
| 18 | func | sqlite3_result_text64 | src/vdbeapi.c:607 | 1 | char, substr | 3.83 | 32 |
| 19 | func | sqlite3_result_int64 | src/vdbeapi.c:537 | 1 | abs | 3.33 | 15 |
| 20 | func | sqlite3_result_error_toobig | src/vdbeapi.c:718 | 2 | ltrim, nullif, unhex | 3.00 | 14 |
| 21 | macro | testcase | src/sqliteInt.h:504 | 2 | ltrim, nullif, unhex | 3.00 | 5 |
| 22 | macro | SQLITE_SKIP_UTF8 | src/sqliteInt.h:4765 | 1 | ltrim, substr | 2.97 | 58 |
| 23 | func | sqlite3VdbeMemSetDouble | src/vdbemem.c:1122 | 2 | abs, log, round | 2.92 | 13 |
| 24 | typedef | Mem | src/vdbe.h:33 | 2 | log, nullif | 2.00 | 9 |
| 25 | func | sqlite3Malloc | src/malloc.c:300 | 2 | ltrim, unhex | 2.00 | 7 |
| 26 | func | sqlite3_context_db_handle | src/vdbeapi.c:1062 | 2 | ltrim, unhex | 2.00 | 14 |
| 27 | typedef | CollSeq | src/sqliteInt.h:1373 | 1 | nullif | 2.00 | 8 |
| 28 | macro | LARGEST_INT64 | src/sqliteInt.h:1062 | 1 | substr | 2.00 | 15 |
| 29 | macro | Utf8Read | src/func.c:711 | 1 | unhex | 2.00 | 11 |
| 30 | func | containsNulOrNonAscii | src/func.c:337 | 1 | substr | 2.00 | 15 |
| 31 | macro | log10 | src/func.c:2592 | 1 | log | 2.00 | 12 |
| 32 | macro | log2 | src/func.c:2595 | 1 | log | 2.00 | 12 |
| 33 | func | sqlite3AtoF | src/util.c:880 | 1 | round | 2.00 | 13 |
| 34 | func | sqlite3GetFuncCollSeq | src/func.c:27 | 1 | nullif | 2.00 | 16 |
| 35 | func | sqlite3HexToInt | src/util.c:1864 | 1 | unhex | 2.00 | 7 |
| 36 | macro | sqlite3Isxdigit | src/sqliteInt.h:4829 | 1 | unhex | 2.00 | 18 |
| 37 | func | sqlite3MemCompare | src/vdbeaux.c:4618 | 1 | nullif | 2.00 | 20 |
| 38 | func | sqlite3_mprintf | src/printf.c:1539 | 1 | round | 2.00 | 12 |
| 39 | func | sqlite3_result_blob | src/vdbeapi.c:469 | 1 | unhex | 2.00 | 24 |
| 40 | func | sqlite3_result_blob64 | src/vdbeapi.c:485 | 1 | substr | 2.00 | 27 |
| 41 | func | sqlite3_result_text | src/vdbeapi.c:592 | 1 | ltrim | 2.00 | 24 |
| 42 | func | sqlite3_result_value | src/vdbeapi.c:662 | 1 | nullif | 2.00 | 18 |
| 43 | func | sqlite3_value_blob | src/vdbeapi.c:197 | 1 | substr | 2.00 | 13 |
| 44 | func | sqlite3_value_numeric_type | src/vdbe.c:437 | 1 | log | 2.00 | 13 |
| 45 | func | strContainsChar | src/func.c:1417 | 1 | unhex | 2.00 | 16 |
| 46 | typedef | u32 | src/sqliteInt.h:887 | 1 | unhex | 2.00 | 16 |
| 47 | macro | SQLITE_DYNAMIC | src/sqliteInt.h:1319 | 2 | char, substr | 1.92 | 18 |
| 48 | macro | SQLITE_UTF16NATIVE | src/sqliteInt.h:1041 | 2 | char, substr | 1.92 | 11 |
| 49 | func | sqlite3VdbeMemZeroTerminateIfAble | src/vdbemem.c:339 | 2 | char, substr | 1.92 | 13 |
| 50 | macro | memcpy | src/sqliteInt.h:679 | 1 | substr | 1.86 | 37 |
| 51 | macro | SMALLEST_INT64 | src/sqliteInt.h:1064 | 1 | abs | 1.83 | 13 |
| 52 | macro | signbit | src/sqliteInt.h:691 | 1 | abs | 1.83 | 7 |
| 53 | func | sqlite3_malloc64 | src/malloc.c:326 | 1 | char | 1.83 | 11 |
| 54 | func | sqlite3_result_error | src/vdbeapi.c:512 | 1 | abs | 1.83 | 18 |
| 55 | func | invokeValueDestructor | src/vdbeapi.c:446 | 2 | char, substr | 1.60 | 46 |
| 56 | typedef | FuncDef | src/sqliteInt.h:1386 | 1 |  | 1.50 | 8 |
| 57 | func | sqlite3_result_int | src/vdbeapi.c:530 | 1 |  | 1.50 | 15 |
| 58 | func | setResultStrOrError | src/vdbeapi.c:405 | 2 | char, substr | 1.38 | 62 |
| 59 | macro | FUNCTION | src/sqliteInt.h:2183 | 1 |  | 1.18 | 52 |
| 60 | macro | INFINITY | src/sqliteInt.h:693 | 2 | round | 1.00 | 11 |
| 61 | macro | LARGEST_UINT64 | src/sqliteInt.h:1063 | 2 | round | 1.00 | 15 |
| 62 | macro | MEM_Int | src/vdbeInt.h:313 | 2 | nullif | 1.00 | 14 |
| 63 | macro | MEM_IntReal | src/vdbeInt.h:316 | 2 | nullif | 1.00 | 19 |
| 64 | macro | MEM_Null | src/vdbeInt.h:311 | 2 | nullif | 1.00 | 17 |
| 65 | macro | MEM_Real | src/vdbeInt.h:314 | 2 | nullif | 1.00 | 15 |
| 66 | macro | MEM_Str | src/vdbeInt.h:312 | 2 | nullif | 1.00 | 14 |
| 67 | macro | P4_COLLSEQ | src/vdbe.h:140 | 2 | nullif | 1.00 | 18 |
| 68 | macro | SQLITE_ASCII | src/sqliteInt.h:840 | 2 | unhex | 1.00 | 6 |
| 69 | macro | SQLITE_EBCDIC | src/sqliteInt.h:838 | 2 | unhex | 1.00 | 6 |
| 70 | macro | SQLITE_THREADSAFE | src/sqliteInt.h:391 | 2 | log | 1.00 | 10 |
| 71 | func | applyNumericAffinity | src/vdbe.c:354 | 2 | log | 1.00 | 15 |
| 72 | func | sqlite3Atoi64 | src/util.c:1180 | 2 | round | 1.00 | 17 |
| 73 | func | sqlite3BlobCompare | src/vdbeaux.c:4547 | 2 | nullif | 1.00 | 18 |
| 74 | func | sqlite3Fp10Convert2 | src/util.c:787 | 2 | round | 1.00 | 12 |
| 75 | func | sqlite3IntFloatCompare | src/vdbeaux.c:4590 | 2 | nullif | 1.00 | 11 |
| 76 | func | sqlite3IsNaN | src/util.c:64 | 2 | round | 1.00 | 7 |
| 77 | macro | sqlite3Isdigit | src/sqliteInt.h:4828 | 2 | round | 1.00 | 18 |
| 78 | macro | sqlite3Isspace | src/sqliteInt.h:4825 | 2 | round | 1.00 | 18 |
| 79 | func | sqlite3StrICmp | src/util.c:423 | 2 | round | 1.00 | 15 |
| 80 | func | sqlite3VdbeChangeEncoding | src/vdbemem.c:215 | 2 | nullif | 1.00 | 15 |
| 81 | func | sqlite3VdbeMemCopy | src/vdbemem.c:1247 | 2 | nullif | 1.00 | 13 |
| 82 | func | sqlite3VdbeMemIsRowSet | src/vdbemem.c:1136 | 2 | nullif | 1.00 | 11 |
| 83 | func | sqlite3VdbeMemTooBig | src/vdbemem.c:1167 | 2 | nullif | 1.00 | 9 |
| 84 | func | sqlite3_mutex_enter | src/mutex.c:328 | 2 | log | 1.00 | 11 |
| 85 | func | sqlite3_mutex_leave | src/mutex.c:354 | 2 | log | 1.00 | 11 |
| 86 | func | vdbeCompareMemString | src/vdbeaux.c:4515 | 2 | nullif | 0.93 | 37 |
| 87 | func | sqlite3VdbeMemSetNull | src/vdbemem.c:1023 | 2 | abs | 0.92 | 10 |
| 88 | struct | sqlite3_context | src/vdbeInt.h:396 | 1 |  | 0.66 | 165 |
| 89 | struct | sqlite3_value | src/vdbeInt.h:233 | 1 |  | 0.45 | 355 |
| 90 | struct | VdbeOp | src/vdbe.h:55 | 2 | nullif | 0.27 | 452 |
| 91 | struct | sqlite3 | src/sqliteInt.h:1706 | 2 | ltrim, unhex | 0.24 | 2177 |

```c
// sqlite3_value_type (src/vdbeapi.c:260)
int sqlite3_value_type(sqlite3_value* pVal);

// i64 (src/sqliteInt.h:885)
typedef sqlite_int64 i64;          /* 8-byte signed integer */

// sqlite3_free (src/malloc.c:395)
void sqlite3_free(void *p);

// sqlite3_result_error_nomem (src/vdbeapi.c:729)
void sqlite3_result_error_nomem(sqlite3_context *pCtx);

// sqlite3_value_int64 (src/vdbeapi.c:222)
sqlite_int64 sqlite3_value_int64(sqlite3_value *pVal);

// sqlite3_value_bytes (src/vdbeapi.c:210)
int sqlite3_value_bytes(sqlite3_value *pVal);

// sqlite3_value_text (src/vdbeapi.c:242)
const unsigned char *sqlite3_value_text(sqlite3_value *pVal);

// sqlite3_mutex_held (src/mutex.c:369)
int sqlite3_mutex_held(sqlite3_mutex *p);

// sqlite3_result_double (src/vdbeapi.c:505)
void sqlite3_result_double(sqlite3_context *pCtx, double rVal);

// sqlite3_value_double (src/vdbeapi.c:216)
double sqlite3_value_double(sqlite3_value *pVal);

// u64 (src/sqliteInt.h:886)
typedef sqlite_uint64 u64;         /* 8-byte unsigned integer */

// SQLITE_PTR_TO_INT (src/sqliteInt.h:272)
# define SQLITE_PTR_TO_INT(X)  ((int)(intptr_t)(X))

// contextMalloc (src/func.c:524)
static void *contextMalloc(sqlite3_context *context, i64 nByte);

// sqlite3_user_data (src/vdbeapi.c:1044)
void *sqlite3_user_data(sqlite3_context *p);

// u8 (src/sqliteInt.h:890)
typedef UINT8_TYPE u8;             /* 1-byte unsigned integer */

// UNUSED_PARAMETER (src/sqliteInt.h:1363)
#define UNUSED_PARAMETER(x) (void)(x)

// sqlite3_result_null (src/vdbeapi.c:544)
void sqlite3_result_null(sqlite3_context *pCtx);

// sqlite3_result_text64 (src/vdbeapi.c:607)
void sqlite3_result_text64( sqlite3_context *pCtx, const char *z, sqlite3_uint64 n, void (*xDel)(void *), unsigned char enc );

// sqlite3_result_int64 (src/vdbeapi.c:537)
void sqlite3_result_int64(sqlite3_context *pCtx, i64 iVal);

// sqlite3_result_error_toobig (src/vdbeapi.c:718)
void sqlite3_result_error_toobig(sqlite3_context *pCtx);

// testcase (src/sqliteInt.h:504)
# define testcase(X)

// SQLITE_SKIP_UTF8 (src/sqliteInt.h:4765)
#define SQLITE_SKIP_UTF8(zIn) {                        \
  if( (*(zIn++))>=0xc0 ){                              \
    while( (*zIn & 0xc0)==0x80 ){ zIn++; }             \
  }                                                    \
}

// sqlite3VdbeMemSetDouble (src/vdbemem.c:1122)
void sqlite3VdbeMemSetDouble(Mem *pMem, double val);

// Mem (src/vdbe.h:33)
typedef struct sqlite3_value Mem;

// sqlite3Malloc (src/malloc.c:300)
void *sqlite3Malloc(u64 n);

// sqlite3_context_db_handle (src/vdbeapi.c:1062)
sqlite3 *sqlite3_context_db_handle(sqlite3_context *p);

// CollSeq (src/sqliteInt.h:1373)
typedef struct CollSeq CollSeq;

// LARGEST_INT64 (src/sqliteInt.h:1062)
#define LARGEST_INT64  (0xffffffff|(((i64)0x7fffffff)<<32))

// Utf8Read (src/func.c:711)
# define Utf8Read(A)               (*(A++))

// containsNulOrNonAscii (src/func.c:337)
static SQLITE_INLINE int containsNulOrNonAscii(u64 word);

// log10 (src/func.c:2592)
# define log10(X) (0.4342944819032517867*log(X))

// log2 (src/func.c:2595)
# define log2(X) (1.442695040888963456*log(X))

// sqlite3AtoF (src/util.c:880)
int sqlite3AtoF(const char *zIn, double *pResult);

// sqlite3GetFuncCollSeq (src/func.c:27)
static CollSeq *sqlite3GetFuncCollSeq(sqlite3_context *context);

// sqlite3HexToInt (src/util.c:1864)
u8 sqlite3HexToInt(int h);

// sqlite3Isxdigit (src/sqliteInt.h:4829)
# define sqlite3Isxdigit(x)  (sqlite3CtypeMap[(unsigned char)(x)]&0x08)

// sqlite3MemCompare (src/vdbeaux.c:4618)
int sqlite3MemCompare(const Mem *pMem1, const Mem *pMem2, const CollSeq *pColl);

// sqlite3_mprintf (src/printf.c:1539)
char *sqlite3_mprintf(const char *zFormat, ...);

// sqlite3_result_blob (src/vdbeapi.c:469)
void sqlite3_result_blob( sqlite3_context *pCtx, const void *z, int n, void (*xDel)(void *) );

// sqlite3_result_blob64 (src/vdbeapi.c:485)
void sqlite3_result_blob64( sqlite3_context *pCtx, const void *z, sqlite3_uint64 n, void (*xDel)(void *) );

// sqlite3_result_text (src/vdbeapi.c:592)
void sqlite3_result_text( sqlite3_context *pCtx, const char *z, int n, void (*xDel)(void *) );

// sqlite3_result_value (src/vdbeapi.c:662)
void sqlite3_result_value(sqlite3_context *pCtx, sqlite3_value *pValue);

// sqlite3_value_blob (src/vdbeapi.c:197)
const void *sqlite3_value_blob(sqlite3_value *pVal);

// sqlite3_value_numeric_type (src/vdbe.c:437)
int sqlite3_value_numeric_type(sqlite3_value *pVal);

// strContainsChar (src/func.c:1417)
static int strContainsChar(const u8 *zStr, int nStr, u32 ch);

// u32 (src/sqliteInt.h:887)
typedef UINT32_TYPE u32;           /* 4-byte unsigned integer */

// SQLITE_DYNAMIC (src/sqliteInt.h:1319)
#define SQLITE_DYNAMIC   ((sqlite3_destructor_type)sqlite3RowSetClear)

// SQLITE_UTF16NATIVE (src/sqliteInt.h:1041)
# define SQLITE_UTF16NATIVE  SQLITE_UTF16BE

// sqlite3VdbeMemZeroTerminateIfAble (src/vdbemem.c:339)
int sqlite3VdbeMemZeroTerminateIfAble(Mem *pMem);

// memcpy (src/sqliteInt.h:679)
# define memcpy(D,S,N) {char*xxd=(char*)(D);const char*xxs=(const char*)(S);\
                        int xxn=(N);while(xxn-->0)*(xxd++)=*(xxs++);}

// SMALLEST_INT64 (src/sqliteInt.h:1064)
#define SMALLEST_INT64 (((i64)-1) - LARGEST_INT64)

// signbit (src/sqliteInt.h:691)
# define signbit(X) ((X)<0)

// sqlite3_malloc64 (src/malloc.c:326)
void *sqlite3_malloc64(sqlite3_uint64 n);

// sqlite3_result_error (src/vdbeapi.c:512)
void sqlite3_result_error(sqlite3_context *pCtx, const char *z, int n);

// invokeValueDestructor (src/vdbeapi.c:446)
static int invokeValueDestructor( const void *p, /* Value to destroy */ void (*xDel)(void*), /* The destructor */ sqlite3_context *pCtx /* Set a SQLITE_TOOBIG error if not NULL */ );

// FuncDef (src/sqliteInt.h:1386)
typedef struct FuncDef FuncDef;

// sqlite3_result_int (src/vdbeapi.c:530)
void sqlite3_result_int(sqlite3_context *pCtx, int iVal);

// setResultStrOrError (src/vdbeapi.c:405)
static void setResultStrOrError( sqlite3_context *pCtx, /* Function context */ const char *z, /* String pointer */ int n, /* Bytes in string, or negative */ u8 enc, /* Encoding of z. 0 for BLOBs */ void (*xDel)(void*) /* Destructor function */ );

// FUNCTION (src/sqliteInt.h:2183)
#define FUNCTION(zName, nArg, iArg, bNC, xFunc) \
  {nArg, SQLITE_FUNC_BUILTIN|\
   SQLITE_FUNC_CONSTANT|SQLITE_UTF8|(bNC*SQLITE_FUNC_NEEDCOLL), \
   SQLITE_INT_TO_PTR(iArg), 0, xFunc, 0, 0, 0, #zName, {0} }

// INFINITY (src/sqliteInt.h:693)
# define INFINITY (9223372036854775807LL)

// LARGEST_UINT64 (src/sqliteInt.h:1063)
#define LARGEST_UINT64 (0xffffffff|(((u64)0xffffffff)<<32))

// MEM_Int (src/vdbeInt.h:313)
#define MEM_Int       0x0004   /* Value is an integer */

// MEM_IntReal (src/vdbeInt.h:316)
#define MEM_IntReal   0x0020   /* MEM_Int that stringifies like MEM_Real */

// MEM_Null (src/vdbeInt.h:311)
#define MEM_Null      0x0001   /* Value is NULL (or a pointer) */

// MEM_Real (src/vdbeInt.h:314)
#define MEM_Real      0x0008   /* Value is a real number */

// MEM_Str (src/vdbeInt.h:312)
#define MEM_Str       0x0002   /* Value is a string */

// P4_COLLSEQ (src/vdbe.h:140)
#define P4_COLLSEQ    (-2)  /* P4 is a pointer to a CollSeq structure */

// SQLITE_ASCII (src/sqliteInt.h:840)
# define SQLITE_ASCII 1

// SQLITE_EBCDIC (src/sqliteInt.h:838)
# define SQLITE_EBCDIC 1

// SQLITE_THREADSAFE (src/sqliteInt.h:391)
#   define SQLITE_THREADSAFE THREADSAFE

// applyNumericAffinity (src/vdbe.c:354)
static void applyNumericAffinity(Mem *pRec, int bTryForInt);

// sqlite3Atoi64 (src/util.c:1180)
int sqlite3Atoi64(const char *zNum, i64 *pNum, int length, u8 enc);

// sqlite3BlobCompare (src/vdbeaux.c:4547)
SQLITE_NOINLINE int sqlite3BlobCompare(const Mem *pB1, const Mem *pB2);

// sqlite3Fp10Convert2 (src/util.c:787)
static double sqlite3Fp10Convert2(u64 d, i64 p);

// sqlite3IntFloatCompare (src/vdbeaux.c:4590)
int sqlite3IntFloatCompare(i64 i, double r);

// sqlite3IsNaN (src/util.c:64)
int sqlite3IsNaN(double x);

// sqlite3Isdigit (src/sqliteInt.h:4828)
# define sqlite3Isdigit(x)   (sqlite3CtypeMap[(unsigned char)(x)]&0x04)

// sqlite3Isspace (src/sqliteInt.h:4825)
# define sqlite3Isspace(x)   (sqlite3CtypeMap[(unsigned char)(x)]&0x01)

// sqlite3StrICmp (src/util.c:423)
int sqlite3StrICmp(const char *zLeft, const char *zRight);

// sqlite3VdbeChangeEncoding (src/vdbemem.c:215)
int sqlite3VdbeChangeEncoding(Mem *pMem, int desiredEnc);

// sqlite3VdbeMemCopy (src/vdbemem.c:1247)
int sqlite3VdbeMemCopy(Mem *pTo, const Mem *pFrom);

// sqlite3VdbeMemIsRowSet (src/vdbemem.c:1136)
int sqlite3VdbeMemIsRowSet(const Mem *pMem);

// sqlite3VdbeMemTooBig (src/vdbemem.c:1167)
int sqlite3VdbeMemTooBig(Mem *p);

// sqlite3_mutex_enter (src/mutex.c:328)
void sqlite3_mutex_enter(sqlite3_mutex *p);

// sqlite3_mutex_leave (src/mutex.c:354)
void sqlite3_mutex_leave(sqlite3_mutex *p);

// vdbeCompareMemString (src/vdbeaux.c:4515)
static int vdbeCompareMemString( const Mem *pMem1, const Mem *pMem2, const CollSeq *pColl, u8 *prcErr /* If an OOM occurs, set to SQLITE_NOMEM */ );

// sqlite3VdbeMemSetNull (src/vdbemem.c:1023)
void sqlite3VdbeMemSetNull(Mem *pMem);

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

// VdbeOp (src/vdbe.h:55)
struct VdbeOp {
  u8 opcode;          /* What operation to perform */
  signed char p4type; /* One of the P4_xxx constants for p4 */
  u16 p5;             /* Fifth parameter is an unsigned 16-bit integer */
  int p1;             /* First operand */
  int p2;             /* Second parameter (often the jump destination) */
  int p3;             /* The third parameter */
  union p4union {     /* fourth parameter */
    int i;                 /* Integer value if p4type==P4_INT32 */
    void *p;               /* Generic pointer */
    char *z;               /* Pointer to data for string (char array) types */
    FuncDef *pFunc;        /* Used when p4type is P4_FUNCDEF */
    sqlite3_context *pCtx; /* Used when p4type is P4_FUNCCTX */
    CollSeq *pColl;        /* Used when p4type is P4_COLLSEQ */
    Mem *pMem;             /* Used when p4type is P4_MEM */
    VTable *pVtab;         /* Used when p4type is P4_VTAB */
    KeyInfo *pKeyInfo;     /* Used when p4type is P4_KEYINFO */
    u32 *ai;               /* Used when p4type is P4_INTARRAY */
    SubProgram *pProgram;  /* Used when p4type is P4_SUBPROGRAM */
    Table *pTab;           /* Used when p4type is P4_TABLE */
    SubrtnSig *pSubrtnSig; /* Used when p4type is P4_SUBRTNSIG */
    Index *pIdx;           /* Used when p4type is P4_INDEX */
#ifdef SQLITE_ENABLE_CURSOR_HINTS
    Expr *pExpr;           /* Used when p4type is P4_EXPR */
#endif
  } p4;
#ifdef SQLITE_ENABLE_EXPLAIN_COMMENTS
  char *zComment;          /* Comment to improve readability */
#endif
#ifdef SQLITE_VDBE_COVERAGE
  u32 iSrcLine;            /* Source-code line that generated this opcode
                           ** with flags in the upper 8 bits */
#endif
#if defined(SQLITE_ENABLE_STMT_SCANSTATUS) || defined(VDBE_PROFILE)
  u64 nExec;
  u64 nCycle;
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

### Scope corrections (7)

| From | To | Verdict | Was | Now |
|---|---|---|---|---|
| unhexFunc (src/func.c) | SQLITE_DEBUG | drop | test/sessionfuzz.c | - |
| sqlite3_value_numeric_type (src/vdbe.c) | sqlite3_mutex | drop | src/mutex_unix.c | - |
| sqlite3_result_blob64 (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |
| sqlite3_result_double (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |
| sqlite3_result_null (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |
| sqlite3_result_text64 (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |
| sqlite3_result_value (src/vdbeapi.c) | SQLITE_ENABLE_API_ARMOR | drop | ext/jni/src/c/sqlite3-jni.c | - |

## Templates (3)

### Template 1: substrFunc, trimFunc (10 content lines)

```
const unsigned char * _ ;
const unsigned char * _ ;
<HOLE>
int _ ;
int _ ;
<HOLE>
}
<HOLE>
_ = sqlite3_value_text ( _ [ # ] ) ;
if ( _ == # ) return ;
<HOLE>
if ( _ == # ) {
<HOLE>
}
<HOLE>
}
<HOLE>
_ = # ;
<HOLE>
_ = # ;
}
<HOLE>
}
else {
<HOLE>
}
<HOLE>
}
<HOLE>
}
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
}
<HOLE>
```

### Template 2: logFunc, substrFunc (7 content lines)

```
<HOLE>
_ ( _ == # || _ == # ) ;
<HOLE>
if ( _ == # ) {
<HOLE>
if ( _ == # ) return ;
<HOLE>
}
<HOLE>
}
else {
<HOLE>
break ;
<HOLE>
break ;
<HOLE>
break ;
}
<HOLE>
}
<HOLE>
```

### Template 3: roundFunc, substrFunc (5 content lines)

```
<HOLE>
_ ( _ == # || _ == # ) ;
<HOLE>
if ( _ == # ) {
<HOLE>
_ = sqlite3_value_int64 ( _ [ # ] ) ;
<HOLE>
}
<HOLE>
if ( sqlite3_value_type ( _ [ # ] ) == _ ) return ;
<HOLE>
}
<HOLE>
else {
<HOLE>
}
<HOLE>
}
<HOLE>
```

## Context recall

Recall 8/10 = 0.800 · precision 8/91 = 0.088 · F1 0.158

Missed: `sqlite3_value_free` (src/vdbeapi.c:386), `sqlite3_value_dup` (src/vdbeapi.c:360)

Extra: `sqlite3HexToInt` (src/util.c:1864), `sqlite3Atoi64` (src/util.c:1180), `LARGEST_INT64` (src/sqliteInt.h:1062), `sqlite3_result_value` (src/vdbeapi.c:662), `u64` (src/sqliteInt.h:886), `contextMalloc` (src/func.c:524), `containsNulOrNonAscii` (src/func.c:337), `memcpy` (src/sqliteInt.h:679), `sqlite3_value_int64` (src/vdbeapi.c:222), `sqlite3VdbeChangeEncoding` (src/vdbemem.c:215), `SQLITE_ASCII` (src/sqliteInt.h:840), `MEM_Int` (src/vdbeInt.h:313), `sqlite3VdbeMemCopy` (src/vdbemem.c:1247), `FUNCTION` (src/sqliteInt.h:2183), `sqlite3Fp10Convert2` (src/util.c:787), `sqlite3_malloc64` (src/malloc.c:326), `MEM_Real` (src/vdbeInt.h:314), `sqlite3VdbeMemTooBig` (src/vdbemem.c:1167), `u32` (src/sqliteInt.h:887), `sqlite3VdbeMemSetNull` (src/vdbemem.c:1023), `sqlite3_result_double` (src/vdbeapi.c:505), `SMALLEST_INT64` (src/sqliteInt.h:1064), `sqlite3_result_null` (src/vdbeapi.c:544), `signbit` (src/sqliteInt.h:691), `sqlite3_mprintf` (src/printf.c:1539), `sqlite3Isspace` (src/sqliteInt.h:4825), `sqlite3_user_data` (src/vdbeapi.c:1044), `LARGEST_UINT64` (src/sqliteInt.h:1063), `SQLITE_EBCDIC` (src/sqliteInt.h:838), `P4_COLLSEQ` (src/vdbe.h:140), `sqlite3_result_text64` (src/vdbeapi.c:607), `sqlite3MemCompare` (src/vdbeaux.c:4618), `CollSeq` (src/sqliteInt.h:1373), `SQLITE_SKIP_UTF8` (src/sqliteInt.h:4765), `INFINITY` (src/sqliteInt.h:693), `testcase` (src/sqliteInt.h:504), `MEM_IntReal` (src/vdbeInt.h:316), `SQLITE_THREADSAFE` (src/sqliteInt.h:391), `log10` (src/func.c:2592), `sqlite3_value_numeric_type` (src/vdbe.c:437), `sqlite3BlobCompare` (src/vdbeaux.c:4547), `sqlite3VdbeMemIsRowSet` (src/vdbemem.c:1136), `Utf8Read` (src/func.c:711), `sqlite3_result_text` (src/vdbeapi.c:592), `sqlite3IsNaN` (src/util.c:64), `MEM_Null` (src/vdbeInt.h:311), `sqlite3_mutex_enter` (src/mutex.c:328), `sqlite3_result_int64` (src/vdbeapi.c:537), `sqlite3_result_blob64` (src/vdbeapi.c:485), `FuncDef` (src/sqliteInt.h:1386), `i64` (src/sqliteInt.h:885), `sqlite3` (src/sqliteInt.h:1706), `setResultStrOrError` (src/vdbeapi.c:405), `sqlite3_context_db_handle` (src/vdbeapi.c:1062), `Mem` (src/vdbe.h:33), `sqlite3_result_blob` (src/vdbeapi.c:469), `sqlite3Malloc` (src/malloc.c:300), `SQLITE_UTF16NATIVE` (src/sqliteInt.h:1041), `invokeValueDestructor` (src/vdbeapi.c:446), `applyNumericAffinity` (src/vdbe.c:354), `vdbeCompareMemString` (src/vdbeaux.c:4515), `log2` (src/func.c:2595), `SQLITE_PTR_TO_INT` (src/sqliteInt.h:272), `SQLITE_DYNAMIC` (src/sqliteInt.h:1319), `VdbeOp` (src/vdbe.h:55), `sqlite3VdbeMemSetDouble` (src/vdbemem.c:1122), `sqlite3StrICmp` (src/util.c:423), `sqlite3_value_double` (src/vdbeapi.c:216), `sqlite3IntFloatCompare` (src/vdbeaux.c:4590), `sqlite3Isxdigit` (src/sqliteInt.h:4829), `sqlite3_result_error` (src/vdbeapi.c:512), `sqlite3AtoF` (src/util.c:880), `sqlite3_result_error_toobig` (src/vdbeapi.c:718), `sqlite3GetFuncCollSeq` (src/func.c:27), `strContainsChar` (src/func.c:1417), `sqlite3_context` (src/vdbeInt.h:396), `sqlite3VdbeMemZeroTerminateIfAble` (src/vdbemem.c:339), `u8` (src/sqliteInt.h:890), `sqlite3Isdigit` (src/sqliteInt.h:4828), `sqlite3_mutex_leave` (src/mutex.c:354), `MEM_Str` (src/vdbeInt.h:312), `sqlite3_mutex_held` (src/mutex.c:369), `sqlite3_free` (src/malloc.c:395)

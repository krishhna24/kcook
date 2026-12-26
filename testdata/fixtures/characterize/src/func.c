/* func.c - built-in scalar and aggregate functions (characterize fixture). */
#include "sqliteInt.h"
#include <string.h>

/* length(X) */
static void lengthFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  UNUSED_PARAMETER(argc);
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  sqlite3_result_int(context, sqlite3_value_bytes(argv[0]));
}

/* instr(HAYSTACK, NEEDLE): masked in testdata/tasks/instr.yaml */
static void instrFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  const unsigned char *zHaystack;
  const unsigned char *zNeedle;
  int nHaystack, nNeedle;
  int typeHaystack, typeNeedle;
  int N = 1;
  sqlite3_value *pC1 = 0;

  UNUSED_PARAMETER(argc);
  typeHaystack = sqlite3_value_type(argv[0]);
  typeNeedle = sqlite3_value_type(argv[1]);
  if( typeHaystack==SQLITE_NULL || typeNeedle==SQLITE_NULL ) return;
  nHaystack = sqlite3_value_bytes(argv[0]);
  nNeedle = sqlite3_value_bytes(argv[1]);
  if( typeHaystack==SQLITE_BLOB && typeNeedle==SQLITE_BLOB ){
    zHaystack = sqlite3_value_blob(argv[0]);
    zNeedle = sqlite3_value_blob(argv[1]);
  }else{
    pC1 = sqlite3_value_dup(argv[0]);
    zHaystack = sqlite3_value_text(pC1);
    zNeedle = sqlite3_value_text(argv[1]);
  }
  if( zNeedle==0 || zHaystack==0 ) goto instr_oom;
  while( nNeedle<=nHaystack && memcmp(zHaystack, zNeedle, nNeedle)!=0 ){
    N++;
    nHaystack--;
    zHaystack++;
  }
  if( nNeedle>nHaystack ) N = 0;
  sqlite3_result_int(context, N);
  sqlite3_value_free(pC1);
  return;
instr_oom:
  sqlite3_value_free(pC1);
  sqlite3_result_error_nomem(context);
}

/* printf(FORMAT, ...): abbreviated */
static void printfFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  const unsigned char *zFormat;
  if( argc<1 ) return;
  zFormat = sqlite3_value_text(argv[0]);
  if( zFormat==0 ) return;
  sqlite3_result_text(context, (const char*)zFormat, -1, SQLITE_TRANSIENT);
}

/* hex(X): abbreviated */
static void hexFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  const unsigned char *pBlob;
  char zHex[64];
  int n;
  UNUSED_PARAMETER(argc);
  pBlob = sqlite3_value_blob(argv[0]);
  n = sqlite3_value_bytes(argv[0]);
  if( pBlob==0 && n>0 ){
    sqlite3_result_error_nomem(context);
    return;
  }
  zHex[0] = (char)(n & 0x0f);
  zHex[1] = 0;
  sqlite3_result_text(context, zHex, -1, SQLITE_TRANSIENT);
}

/* substr(X, Y [, Z]) */
static void substrFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  const unsigned char *z;
  int p1, p2, len;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  p1 = sqlite3_value_int(argv[1]);
  p2 = argc==3 ? sqlite3_value_int(argv[2]) : -1;
  if( sqlite3_value_type(argv[0])==SQLITE_BLOB ){
    z = sqlite3_value_blob(argv[0]);
    len = sqlite3_value_bytes(argv[0]);
  }else{
    z = sqlite3_value_text(argv[0]);
    len = sqlite3Utf8CharLen((const char*)z, -1);
  }
  if( p2<0 || p1+p2>len ) p2 = len - p1;
  sqlite3_result_text(context, (const char*)z + p1, p2, SQLITE_TRANSIENT);
}

/* nullif(X, Y): abbreviated */
static void nullifFunc(
  sqlite3_context *context,
  int NotUsed,
  sqlite3_value **argv
){
  UNUSED_PARAMETER(NotUsed);
  if( sqlite3_value_type(argv[0])!=sqlite3_value_type(argv[1]) ){
    sqlite3_result_int(context, sqlite3_value_int(argv[0]));
  }
}

typedef struct SumCtx SumCtx;
struct SumCtx {
  double rSum;
  i64 cnt;
};

static void sumStep(sqlite3_context *context, int argc, sqlite3_value **argv){
  SumCtx *p;
  UNUSED_PARAMETER(argc);
  p = sqlite3_aggregate_context(context, sizeof(*p));
  if( p && sqlite3_value_type(argv[0])!=SQLITE_NULL ){
    p->rSum += sqlite3_value_double(argv[0]);
    p->cnt++;
  }
}

static void sumFinalize(sqlite3_context *context){
  SumCtx *p = sqlite3_aggregate_context(context, 0);
  if( p && p->cnt ) sqlite3_result_double(context, p->rSum);
}

void sqlite3RegisterBuiltinFunctions(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(length,     1, 0, 0, lengthFunc ),
    FUNCTION(instr,      2, 0, 0, instrFunc  ),
    FUNCTION(printf,    -1, 0, 0, printfFunc ),
    FUNCTION(hex,        1, 0, 0, hexFunc    ),
    FUNCTION(substr,     2, 0, 0, substrFunc ),
    FUNCTION(substr,     3, 0, 0, substrFunc ),
    FUNCTION(substring,  2, 0, 0, substrFunc ),
    FUNCTION(nullif,     2, 0, 1, nullifFunc ),
    WAGGREGATE(sum,      1, 0, 0, sumStep, sumFinalize, sumFinalize, 0, 0),
  };
  sqlite3InsertBuiltinFuncs(aBuiltinFunc, sizeof(aBuiltinFunc)/sizeof(aBuiltinFunc[0]));
}

/* func.c - built-in SQL functions for minidb. */
#include "minidb.h"

static int helper(int x){
  return x + 1;
}

/* length(X): number of bytes in X, or NULL if X is NULL. */
static void lengthFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  (void)argc;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  sqlite3_result_int(ctx, sqlite3_value_bytes(argv[0]));
}

/* hash(X): integer hash of the text of X. */
static void hashFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  const unsigned char *z;
  (void)argc;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  z = sqlite3_value_text(argv[0]);
  sqlite3_result_int(ctx, (int)strHash((const char*)z) + helper(0));
}

#ifdef MINIDB_ENABLE_MATH_FUNCTIONS
/* half(X): X/2.0 */
static void halfFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  (void)argc;
  sqlite3_result_double(ctx, sqlite3_value_double(argv[0]) / 2.0);
}
#endif

typedef struct SumCtx SumCtx;
struct SumCtx {
  double rSum;
  int n;
};

static void sumStep(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  SumCtx *p;
  (void)argc;
  p = (SumCtx*)sqlite3_aggregate_context(ctx, sizeof(*p));
  if( p && sqlite3_value_type(argv[0])!=SQLITE_NULL ){
    p->rSum += sqlite3_value_double(argv[0]);
    p->n++;
  }
}

static void sumFinalize(sqlite3_context *ctx){
  SumCtx *p = (SumCtx*)sqlite3_aggregate_context(ctx, 0);
  if( p && p->n ) sqlite3_result_double(ctx, p->rSum);
}

void minidbRegisterBuiltinFunctions(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(length,  1, 0, 0, lengthFunc),
    FUNCTION(hash,    1, 0, 0, hashFunc),
#ifdef MINIDB_ENABLE_MATH_FUNCTIONS
    FUNCTION(half,    1, 0, 0, halfFunc),
#endif
    WAGGREGATE(sum,   1, 0, 0, sumStep, sumFinalize, sumFinalize, 0, 0),
  };
  minidbInsertBuiltinFuncs(aBuiltinFunc, sizeof(aBuiltinFunc)/sizeof(aBuiltinFunc[0]));
  minidbRegisterDateFunctions();
}

/* date.c - date functions for minidb. */
#include "minidb.h"

#ifndef MINIDB_OMIT_DATETIME_FUNCS
/* year(X): a fake year extractor, enough for registration tests. */
static void yearFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  (void)argc;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return;
  sqlite3_result_int(ctx, 2000 + sqlite3_value_bytes(argv[0]));
}
#endif

void minidbRegisterDateFunctions(void){
  static FuncDef aDateFuncs[] = {
#ifndef MINIDB_OMIT_DATETIME_FUNCS
    PURE_DATE(year, 1, 0, 0, yearFunc),
#endif
  };
  minidbInsertBuiltinFuncs(aDateFuncs, sizeof(aDateFuncs)/sizeof(aDateFuncs[0]));
}

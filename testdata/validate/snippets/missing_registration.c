#include "stub/sqlite_stub.h"

static void kcookCharatFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  const unsigned char *z, *zEnd;
  sqlite3_int64 n;
  UNUSED_PARAMETER(argc);
  if( sqlite3_value_type(argv[0])==SQLITE_NULL
   || sqlite3_value_type(argv[1])==SQLITE_NULL ){
    return;
  }
  z = sqlite3_value_text(argv[0]);
  if( z==0 ) return;
  n = sqlite3_value_int64(argv[1]);
  if( n<1 ) return;
  while( *z && n>1 ){ SQLITE_SKIP_UTF8(z); n--; }
  if( *z==0 ) return;
  zEnd = z;
  SQLITE_SKIP_UTF8(zEnd);
  sqlite3_result_text(context, (const char*)z, (int)(zEnd-z), SQLITE_TRANSIENT);
}

static void kcookOneFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  UNUSED_PARAMETER(argc);
  UNUSED_PARAMETER(argv);
  sqlite3_result_int64(context, 1);
}

FuncDef aKcookFunc[] = {
  FUNCTION(kcook_one,        0, 0, 0, kcookOneFunc     ),
};
